---
title: Installing ProaCD
description: Requirements, install, first sign-in and exposing the hub.
sidebar:
  order: 2
---

ProaCD has one part you install in a cluster, the **hub**, and two you add when you need them: the `proa` command line, and an **agent** in every other cluster you want to deploy to.

## Before you start

- A Kubernetes cluster to run the hub, version **1.30 or newer**. The install uses `ValidatingAdmissionPolicy` to stop anyone but the hub from approving a promotion or starting a sync by editing resources by hand.
- `kubectl` with a cluster-admin context for that cluster: the install creates CRDs, cluster roles and admission policies.
- Outbound access from the hub to your Git hosts. Workload clusters only need outbound access to the hub.

## Install the hub

Apply the manifest of a release. It creates the namespace `proacd-system` and everything the hub needs:

```bash
kubectl apply -f https://github.com/proacd/proacd/releases/latest/download/proacd-install.yaml
kubectl -n proacd-system rollout status deploy/proacd-controller-manager
```

Use the manifest of a specific version (`.../releases/download/v1.10.0/proacd-install.yaml`) for anything that matters, so that an upgrade is a decision and not a surprise. The images are published to GitHub Container Registry (`ghcr.io/proacd/proacd`, `ghcr.io/proacd/proacd-agent`) and to Docker Hub (`proacd/proacd`, `proacd/proacd-agent`), for linux/amd64 and linux/arm64.

### With Helm

The chart is an OCI artifact and installs the same things as the manifest (CRDs, RBAC, the hub, its Service and the admission policies):

```bash
helm install proacd oci://ghcr.io/proacd/charts/proacd --version 1.10.0 \
  --namespace proacd-system --create-namespace
```

Settings are in `values.yaml` (`helm show values oci://ghcr.io/proacd/charts/proacd`): the image (`manager.image.repository`, for example `docker.io/proacd/proacd` to pull from Docker Hub), the flags of the hub (`manager.args`), resources, and `admissionPolicies.enabled`. Upgrade with `helm upgrade` and the new `--version`. The CRDs are kept when the release is uninstalled.

### From source

To run your own build, push an image to a registry the cluster can pull from and generate the manifest for it:

```bash
make docker-build docker-push IMG=registry.example.com/proacd:dev
make build-installer IMG=registry.example.com/proacd:dev   # writes dist/install.yaml
kubectl apply -f dist/install.yaml
```

On a kind cluster, `kind load docker-image <image> --name <cluster>` replaces the push.

### Try it on your laptop

To develop or try ProaCD without installing it in a cluster, `hack/dev-local.sh up` creates a kind cluster with only the CRDs; then run the hub and the UI locally:

```bash
hack/dev-local.sh up
go run ./cmd/main.go --leader-elect=false       # the hub, on :8082
cd web && yarn install && yarn dev              # the UI, with hot reload
```

## Sign in for the first time

The first start creates a user called `admin`, in the group `proacd-admins`, with a random password. Read it from the cluster and open the UI:

```bash
kubectl -n proacd-system get secret admin-password -o jsonpath='{.data.password}' | base64 -d; echo
kubectl -n proacd-system port-forward svc/proacd-hub 8082:8082
```

With the CLI, on a machine whose kubeconfig points at that cluster, `proa admin password` does the same, without signing in.

Open <http://localhost:8082> and sign in as `admin`. The first thing to do is create your own user (**Users → New user**, in a group of administrators) and then change or delete the password of `admin`. The `admin` user is created only when the hub finds **no user at all**, so deleting it later does not bring it back.

## Install the `proa` command line

With Homebrew (macOS and Linux): `brew install proacd/tap/proa`. Or download the archive for your system from the release page (`proa_<version>_<os>_<arch>`), check it against `SHA256SUMS`, and put `proa` on your `PATH`. Or build it with `go build -o proa ./cmd/proa`. Then:

```bash
proa login --server http://localhost:8082 --username admin
proa whoami
```

## Reach the hub from outside the cluster

The Service `proacd-hub` has two ports. `api` (8082) serves the UI, the REST API and the CLI; `agent` (8090) is where agents connect, on the path `/connect`. Both are plain HTTP, so put TLS in front of them: passwords, session tokens and agent tokens travel in requests.

With the Helm chart, turn the Ingresses on in the values. Both are off by default:

```yaml
# values.yaml
ingress:
  enabled: true
  className: nginx
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
  host: proacd.example.com
  tls:
    secretName: proacd-tls
agentIngress:           # only for clusters other than the hub's
  enabled: true
  className: nginx
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
  host: agents.proacd.example.com
  tls:
    secretName: proacd-agents-tls
```

```bash
helm upgrade --install proacd oci://ghcr.io/proacd/charts/proacd --version 1.10.0 \
  --namespace proacd-system --create-namespace -f values.yaml
```

The agents keep one websocket open, so the controller must not close idle connections too early: the two `proxy-*-timeout` annotations do that for ingress-nginx.

Without Helm, create the Ingress yourself. An example with ingress-nginx and cert-manager (adapt the class, the issuer and the host names):

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: proacd
  namespace: proacd-system
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
spec:
  ingressClassName: nginx
  tls:
    - hosts: [proacd.example.com, agents.proacd.example.com]
      secretName: proacd-tls
  rules:
    - host: proacd.example.com
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: proacd-hub, port: {name: api}}}}
    - host: agents.proacd.example.com
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: proacd-hub, port: {name: agent}}}}
```

Agents then use `https://agents.proacd.example.com/connect` as their hub address. Alternatively the hub can terminate TLS for agents itself, with `--agent-cert-file` and `--agent-key-file`.

## Upgrade

Apply the manifest of the new version over the old one and wait for the rollout. The CRDs are updated by the same `kubectl apply`. Read the release notes first: while ProaCD is `v1alpha1`, a release can change a resource.

```bash
kubectl apply -f https://github.com/proacd/proacd/releases/download/<version>/proacd-install.yaml
kubectl -n proacd-system rollout status deploy/proacd-controller-manager
```

Edits you made to the Deployment with `kubectl edit` are overwritten when the new manifest sets the same fields. Keep them in a kustomize overlay.

## Uninstall

1. Delete the `Application` resources first. An application with `deletionPolicy: Delete` keeps its finalizer until the hub has deleted what it deployed, which needs the hub and the cluster to be running.
2. Then remove the hub. This deletes the CRDs, and with them **every** ProaCD resource, including users:

   ```bash
   kubectl delete -f https://github.com/proacd/proacd/releases/download/<version>/proacd-install.yaml
   ```

## Back up

Everything the hub knows is in Kubernetes: the resources above, and Secrets in `proacd-system` (passwords of users, the session key `proacd-session-key`, tokens of agents). Back up that namespace, and the `proj-*` namespaces that hold the environments, pipelines and applications of each project, with the tool you already use. Losing only `proacd-session-key` just signs everybody out.
