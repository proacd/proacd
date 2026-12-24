# nginx: two environments synced from a GitLab repository

A plain nginx in two namespaces of one cluster, applied from the manifests of a repository: you change them in Git and
ProaCD brings the cluster to them. Manifests are not promoted between environments; for promotion with approvals, use an
application managed by ProaCD (see the managed repository guide in the documentation).

```
gitops-repo/              what you push to GitLab
  base/                   the Deployment and Service
  envs/dev/               image.yaml, replicas.yaml, namespace.yaml
  envs/prod/
proacd/                   what you apply to the hub
```

## 1. The Git repository

Create an empty project on GitLab (for example `nginx-config`) and push the repository:

```bash
cd examples/nginx/gitops-repo
git init -b main && git add -A && git commit -m "Initial nginx"
git remote add origin https://gitlab.com/<you>/nginx-config.git
git push -u origin main
```

Create an access token for ProaCD: **Settings → Access tokens** in the project, with `read_repository` (and
`write_repository` if the script is to push the example).

## 2. One command: kind cluster, hub and example

```bash
GITLAB_TOKEN=<the access token> hack/demo-kind.sh --repo https://gitlab.com/<you>/nginx-config.git
```

The script needs Docker, `kind`, `kubectl`, `git` and `make`. It:

1. creates the kind cluster `proacd-demo` with its **own kubeconfig** (`.demo/proacd-demo.kubeconfig`): your current kubectl context is not changed;
2. pushes `examples/nginx/gitops-repo` to your project **only if the project has no `main` branch yet** (`--no-push` never pushes, `--push` insists and fails on a project that has one);
3. builds the hub image, loads it into kind and deploys it (the first build takes a few minutes);
4. creates the token Secret and applies the Repository, Project, Environments and Applications;
5. waits until `nginx-dev` (1 replica) and `nginx-prod` (2 replicas) are `Synced` and `Healthy`, or tells you why they are not (for example, that the repository cannot be read).

The token is read from `GITLAB_TOKEN`, or asked for with the input hidden. It never appears in a command line or in the script output: Git receives it through an askpass helper. For a self-hosted GitLab add `--api-url https://gitlab.example.com`, and `--insecure` for a self-signed certificate. `--name` picks another cluster name.

Then use the cluster with `export KUBECONFIG=$PWD/.demo/proacd-demo.kubeconfig`, and remove everything with `hack/demo-kind.sh --delete`.

<details>
<summary>The same, step by step</summary>

```bash
kind create cluster --name proacd-demo --kubeconfig .demo/proacd-demo.kubeconfig
export KUBECONFIG=$PWD/.demo/proacd-demo.kubeconfig
docker build -t proacd:demo . && kind load docker-image proacd:demo --name proacd-demo
bin/kustomize build config/default | sed 's#image: controller:latest#image: proacd:demo#' | kubectl apply -f -

kubectl -n proacd-system create secret generic nginx-gitlab --from-literal=username=oauth2 --from-literal=token=<the access token>
# edit examples/nginx/proacd/repository.yaml first: your project URL
# The repository, the project and the people are shared by the hub: they live in its namespace.
kubectl -n proacd-system apply -f examples/nginx/proacd/repository.yaml -f examples/nginx/proacd/project.yaml
# The hub makes a namespace for the project, proj-nginx, and what the project holds goes there.
kubectl wait --for=jsonpath='{.status.namespace}'=proj-nginx -n proacd-system project/nginx --timeout=60s
kubectl apply -f examples/nginx/proacd/environments.yaml -f examples/nginx/proacd/applications.yaml
```

</details>

## 3. Change something

Change the image and push to `main`:

```bash
sed -i.bak 's#nginx:1.27.0#nginx:1.27.1#' envs/dev/image.yaml && rm envs/dev/image.yaml.bak
git commit -am "Bump nginx in dev" && git push
```

ProaCD syncs dev within a few minutes (Git is checked every 3 minutes). Prod changes when you change `envs/prod`.
