#!/usr/bin/env bash
# Runs the nginx example on a throwaway kind cluster: builds ProaCD, deploys the hub,
# optionally pushes the example repository to your GitLab project, and applies the
# ProaCD resources so that you can watch a promotion become a merge request.
#
#   GITLAB_TOKEN=<token> hack/demo-kind.sh --repo https://gitlab.com/<you>/nginx-config.git
#   hack/demo-kind.sh --delete
#
# The cluster gets its own kubeconfig file (.demo/<name>.kubeconfig): your current
# kubectl context is never changed.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
name="proacd-demo"
repo=""
api_url=""
insecure="false"
push="auto"
delete="false"
image="proacd:demo"

usage() {
  cat <<USAGE
Usage: GITLAB_TOKEN=<token> $0 --repo <git url> [options]
       $0 --delete [--name <cluster>]

  --repo URL        GitLab project to promote through, e.g. https://gitlab.com/you/nginx-config.git
  --api-url URL     Web address of a self-hosted GitLab, if different from the host of --repo
  --insecure        Skip TLS verification (self-signed certificates)
  --name NAME       kind cluster name (default: ${name})
  --no-push         Do not push the example repository, even if the project is empty
  --push            Push the example repository; fails instead of touching a project that already has a main branch
  --delete          Delete the kind cluster and its kubeconfig, then stop

The token is read from GITLAB_TOKEN (or asked for, hidden). Use a project access token with
the 'api' scope: it pushes branches and opens merge requests.
USAGE
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --repo) repo="${2:?--repo needs a value}"; shift 2 ;;
    --api-url) api_url="${2:?--api-url needs a value}"; shift 2 ;;
    --insecure) insecure="true"; shift ;;
    --name) name="${2:?--name needs a value}"; shift 2 ;;
    --no-push) push="no"; shift ;;
    --push) push="yes"; shift ;;
    --delete) delete="true"; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

state="${root}/.demo"
kubeconfig="${state}/${name}.kubeconfig"

if [[ "${delete}" == "true" ]]; then
  kind delete cluster --name "${name}"
  rm -f "${kubeconfig}"
  echo "Deleted cluster ${name}."
  exit 0
fi

step() { printf '\n\033[1m==> %s\033[0m\n' "$*"; }
die() { echo "Error: $*" >&2; exit 1; }

[[ -n "${repo}" ]] || { usage >&2; die "--repo is required"; }
[[ "${repo}" =~ ^https?:// ]] || die "--repo must be an http(s) URL: ProaCD reads Git over HTTPS with a token"
[[ "${name}" =~ ^[a-z0-9][a-z0-9-]*$ ]] || die "--name must be lowercase letters, digits and dashes"

for tool in docker kind kubectl git make; do
  command -v "${tool}" >/dev/null || die "${tool} is required but was not found"
done
docker info >/dev/null 2>&1 || die "Docker is not running"

token="${GITLAB_TOKEN:-}"
if [[ -z "${token}" ]]; then
  [[ -t 0 ]] || die "set GITLAB_TOKEN (there is no terminal to ask on)"
  read -r -s -p "GitLab access token (hidden): " token; echo
fi
[[ -n "${token}" ]] || die "a token is required"

export KUBECONFIG="${kubeconfig}"
mkdir -p "${state}"
tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT

# --- 1. cluster -------------------------------------------------------------
step "kind cluster ${name}"
if kind get clusters 2>/dev/null | grep -qx "${name}"; then
  echo "Cluster ${name} already exists; reusing it."
  [[ -f "${kubeconfig}" ]] || kind get kubeconfig --name "${name}" > "${kubeconfig}"
else
  kind create cluster --name "${name}" --kubeconfig "${kubeconfig}" --wait 120s
fi
chmod 600 "${kubeconfig}"
kubectl --context "kind-${name}" get nodes >/dev/null || die "cannot reach the cluster with ${kubeconfig}"
k() { kubectl --context "kind-${name}" "$@"; }

# --- 2. example repository --------------------------------------------------
# The token reaches git through an askpass helper, so it is never in a URL or in process arguments.
askpass="${tmp}/askpass.sh"
cat > "${askpass}" <<'ASK'
#!/bin/sh
case "$1" in
  Username*) echo "oauth2" ;;
  *) echo "${PROACD_DEMO_TOKEN}" ;;
esac
ASK
chmod 700 "${askpass}"
git_remote() { PROACD_DEMO_TOKEN="${token}" GIT_ASKPASS="${askpass}" GIT_TERMINAL_PROMPT=0 git "$@"; }

if [[ "${push}" != "no" ]]; then
  step "example repository"
  if heads="$(git_remote ls-remote --heads "${repo}" 2>&1)"; then
    if grep -q 'refs/heads/main$' <<<"${heads}"; then
      if [[ "${push}" == "yes" ]]; then die "${repo} already has a main branch; not pushing over it"; fi
      echo "${repo} already has a main branch; leaving it as it is."
    else
      work="${tmp}/gitops-repo"
      # Copy without any .git of its own: you may have initialised the folder yourself.
      mkdir -p "${work}"
      (cd "${root}/examples/nginx/gitops-repo" && tar --exclude=.git -cf - .) | (cd "${work}" && tar -xf -)
      git -C "${work}" init -q -b main
      git -C "${work}" add -A
      git -C "${work}" -c user.name="ProaCD demo" -c user.email="demo@proacd.invalid" commit -q -m "Initial nginx"
      PROACD_DEMO_TOKEN="${token}" GIT_ASKPASS="${askpass}" GIT_TERMINAL_PROMPT=0 git -C "${work}" push -q "${repo}" main
      echo "Pushed examples/nginx/gitops-repo to ${repo}."
    fi
  else
    die "cannot read ${repo}: ${heads}"
  fi
fi

# --- 3. the hub -------------------------------------------------------------
step "building ProaCD (the first build takes a few minutes)"
(cd "${root}" && docker build -t "${image}" .)
kind load docker-image "${image}" --name "${name}"

step "deploying the hub"
# Not "make deploy": it rewrites config/manager/kustomization.yaml to set the image.
(cd "${root}" && make --no-print-directory kustomize >/dev/null)
"${root}/bin/kustomize" build "${root}/config/default" \
  | sed "s#image: controller:latest#image: ${image}#" \
  | k apply -f - >/dev/null
# The image tag never changes, so a rebuilt image needs a restart to be picked up.
k -n proacd-system rollout restart deployment/proacd-controller-manager >/dev/null
k -n proacd-system rollout status deployment/proacd-controller-manager --timeout=180s

# --- 4. the example resources -----------------------------------------------
step "applying the nginx example"
k -n proacd-system create secret generic nginx-gitlab --from-literal=username=oauth2 --from-literal="token=${token}" \
  --dry-run=client -o yaml | k -n proacd-system apply -f - >/dev/null

repo_yaml="${tmp}/repository.yaml"
{
  echo "apiVersion: gitops.proacd.io/v1alpha1"
  echo "kind: Repository"
  echo "metadata:"
  echo "  name: nginx-config"
  echo "spec:"
  echo "  url: ${repo}"
  echo "  provider: gitlab"
  [[ -z "${api_url}" ]] || echo "  apiURL: ${api_url}"
  [[ "${insecure}" != "true" ]] || echo "  insecureSkipTLSVerify: true"
  echo "  secretRef:"
  echo "    name: nginx-gitlab"
} > "${repo_yaml}"
# The repository and the project are shared by the whole hub, so they live in its namespace. What the
# project holds (environments, applications, pipeline) lives in the namespace the hub makes for it.
k -n proacd-system apply -f "${repo_yaml}"
k -n proacd-system apply -f "${root}/examples/nginx/proacd/project.yaml"
until k get namespace proj-nginx >/dev/null 2>&1; do sleep 1; done
for f in environments applications pipeline; do
  k apply -f "${root}/examples/nginx/proacd/${f}.yaml"
done

step "waiting for the applications to sync"
start=${SECONDS}
deadline=$((SECONDS + 240))
until [[ "$(k -n proj-nginx get application nginx-dev nginx-prod -o jsonpath='{range .items[*]}{.status.syncStatus}/{.status.healthStatus} {end}' 2>/dev/null)" == "Synced/Healthy Synced/Healthy " ]]; do
  # A repository that cannot be read will never sync: say why now instead of waiting.
  if (( SECONDS > start + 45 )) && [[ "$(k -n proacd-system get repository nginx-config -o jsonpath='{.status.conditions[0].status}' 2>/dev/null)" == "False" ]]; then
    die "ProaCD cannot read the repository: $(k -n proacd-system get repository nginx-config -o jsonpath='{.status.conditions[0].message}')"
  fi
  if (( SECONDS > deadline )); then
    k -n proacd-system get repository; k -n proj-nginx get application
    die "the applications did not become Synced and Healthy in time; check: kubectl --kubeconfig ${kubeconfig} -n proacd-system describe repository nginx-config"
  fi
  sleep 5
done
k -n proacd-system get repository; k -n proj-nginx get application,pipeline
k get pods -n nginx-dev -n nginx-prod 2>/dev/null || true

cat <<DONE

Ready. Both environments run nginx from ${repo}.

Use this cluster (your own kubectl context is untouched):
  export KUBECONFIG=${kubeconfig}

Now promote a change:
  1. In your project, edit envs/dev/image.yaml (nginx:1.27.0 -> nginx:1.27.1) and push to main.
  2. Git is checked every 3 minutes. Watch the pipeline stop at the approval of prod:
       kubectl -n proj-nginx get pipeline nginx -o jsonpath='{.status.stages[1].phase}{"\n"}{.status.stages[1].proposal}{"\n"}'
  3. Approve it. The demo has no identity provider, and the hub's admission policy rejects approvals
     written by hand, so act as the hub's service account (the API does this for an authorized person):
       kubectl -n proj-nginx annotate pipeline nginx approve.gitops.proacd.io/prod=<proposal> \\
         --as=system:serviceaccount:proacd-system:proacd-controller-manager
  4. The merge request address appears at:
       kubectl -n proj-nginx get pipeline nginx -o jsonpath='{.status.stages[1].pullRequest}{"\n"}'
     Merge it in GitLab and nginx-prod rolls out the new image.

The UI (the hub signs in the User resources by default; leave this running):
  kubectl -n proacd-system port-forward svc/proacd-hub 8082:8082
Open http://localhost:8082 and sign in as admin with the password from:
  kubectl -n proacd-system get secret admin-password -o jsonpath='{.data.password}' | base64 -d; echo
Add a person: kubectl apply -f examples/nginx/proacd/users.yaml   (passwords are generated, see the README)

Hub logs:  kubectl -n proacd-system logs deploy/proacd-controller-manager -f
Clean up:  $0 --delete --name ${name}
DONE
