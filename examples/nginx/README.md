# nginx: promoted from dev to prod with a GitLab merge request

A plain nginx in two namespaces of one cluster. You change the image in `dev`; when it is healthy,
ProaCD proposes the same change for `prod` as a **merge request**, and only a release manager can approve it.

```
gitops-repo/              what you push to GitLab
  base/                   the Deployment and Service
  envs/dev/               image.yaml (promoted), replicas.yaml (not promoted), namespace.yaml
  envs/prod/
proacd/                   what you apply to the hub
```

Only `image.yaml` travels from `dev` to `prod` (`spec.files` of the Pipeline). Replicas and namespaces stay as each environment sets them.

## 1. The Git repository

Create an empty project on GitLab (for example `nginx-config`) and push the repository:

```bash
cd examples/nginx/gitops-repo
git init -b main && git add -A && git commit -m "Initial nginx"
git remote add origin https://gitlab.com/<you>/nginx-config.git
git push -u origin main
```

Create an access token for ProaCD: **Settings → Access tokens** in the project, role *Developer* or higher,
scope `api` (it pushes branches and opens merge requests). Allow `main` to be merged by Developers or
protect it as you prefer: ProaCD never pushes to `main` with this Pipeline, it only opens merge requests.

## 2. One command: kind cluster, hub and example

```bash
GITLAB_TOKEN=<the access token> hack/demo-kind.sh --repo https://gitlab.com/<you>/nginx-config.git
```

The script needs Docker, `kind`, `kubectl`, `git` and `make`. It:

1. creates the kind cluster `proacd-demo` with its **own kubeconfig** (`.demo/proacd-demo.kubeconfig`): your current kubectl context is not changed;
2. pushes `examples/nginx/gitops-repo` to your project **only if the project has no `main` branch yet** (`--no-push` never pushes, `--push` insists and fails on a project that has one);
3. builds the hub image, loads it into kind and deploys it (the first build takes a few minutes);
4. creates the token Secret and applies the Repository, Project, Environments, Applications and Pipeline;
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
kubectl apply -f examples/nginx/proacd/environments.yaml -f examples/nginx/proacd/applications.yaml -f examples/nginx/proacd/pipeline.yaml
```

</details>

## 4. Promote

Change the image in dev and push to `main`:

```bash
sed -i.bak 's#nginx:1.27.0#nginx:1.27.1#' envs/dev/image.yaml && rm envs/dev/image.yaml.bak
git commit -am "Bump nginx in dev" && git push
```

ProaCD syncs dev (within a few minutes; Git is checked every 3 minutes). When dev is healthy the pipeline stops at the
approval of `prod`:

```bash
kubectl -n proj-nginx get pipeline nginx -o jsonpath='{.status.stages[1].phase}'     # WaitingApproval
kubectl -n proj-nginx get pipeline nginx -o jsonpath='{.status.stages[1].proposal}'  # the change to approve
```

Approve it with `proa pipeline approve nginx prod` once the API and OIDC are set up. The demo has no identity provider, and the hub's admission policy rejects an approval written by hand, even from a cluster administrator. To approve without the API, act as the hub's service account, which is what the API does for an authorized person:

```bash
kubectl -n proj-nginx annotate pipeline nginx approve.gitops.proacd.io/prod=<proposal> \
  --as=system:serviceaccount:proacd-system:proacd-controller-manager
```

ProaCD pushes the branch `proacd/nginx/prod-<proposal>` and opens a merge request, whose address is in
`kubectl -n proj-nginx get pipeline nginx -o jsonpath='{.status.stages[1].pullRequest}'`. Review it, merge it in GitLab, and
`nginx-prod` rolls out the new image. Closing the merge request without merging stops the promotion; delete the branch to propose it again.

Switch `strategy: Commit` in `proacd/pipeline.yaml` to skip the merge request and push to `main` directly.
