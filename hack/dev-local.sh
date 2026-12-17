#!/usr/bin/env bash
# Development loop without deploying anything to the cluster: a throwaway kind cluster holds
# only the CRDs and your resources, while the hub and the UI run on this machine.
#
#   hack/dev-local.sh up        create the cluster (once) and install the CRDs
#   hack/dev-local.sh hub       run the hub here, on :8082 (Ctrl-C stops it; re-run after Go changes)
#   hack/dev-local.sh ui        run the UI with hot reload on :5173, talking to the hub
#   hack/dev-local.sh password  print the password of the admin user
#   hack/dev-local.sh down      delete the cluster and its kubeconfig
#
# The cluster has its own kubeconfig file (.demo/<name>.kubeconfig): your current kubectl
# context is never changed. To use it yourself: export KUBECONFIG=$PWD/.demo/proacd-dev.kubeconfig
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
name="${PROACD_DEV_CLUSTER:-proacd-dev}"
ns="proacd-system"
state="${root}/.demo"
kubeconfig="${state}/${name}.kubeconfig"

die() { echo "error: $*" >&2; exit 1; }
cmd="${1:-}"

case "${cmd}" in
  up)
    command -v kind >/dev/null || die "kind is not installed"
    mkdir -p "${state}"
    if kind get clusters 2>/dev/null | grep -qx "${name}"; then
      [[ -f "${kubeconfig}" ]] || kind get kubeconfig --name "${name}" > "${kubeconfig}"
    else
      kind create cluster --name "${name}" --kubeconfig "${kubeconfig}" --wait 120s
    fi
    chmod 600 "${kubeconfig}"
    export KUBECONFIG="${kubeconfig}"
    kubectl --context "kind-${name}" get nodes >/dev/null || die "cannot reach the cluster with ${kubeconfig}"
    kubectl --context "kind-${name}" apply --server-side -k "${root}/config/crd"
    kubectl --context "kind-${name}" create namespace "${ns}" --dry-run=client -o yaml | kubectl --context "kind-${name}" apply -f -
    echo "Ready. Next: hack/dev-local.sh hub   (and, in another terminal: hack/dev-local.sh ui)"
    ;;
  hub)
    [[ -f "${kubeconfig}" ]] || die "no cluster yet: run '$0 up' first"
    cd "${root}"
    # The kubeconfig is passed by environment only to this process. No agents or TLS here:
    # the agent endpoint is only needed for remote clusters.
    KUBECONFIG="${kubeconfig}" exec go run ./cmd/main.go \
      --users-namespace "${ns}" --api-bind-address :8082 --agent-bind-address :8090 \
      --health-probe-bind-address :8081 --leader-elect=false
    ;;
  ui)
    cd "${root}/web"
    [[ -d node_modules ]] || yarn install --frozen-lockfile
    exec yarn dev
    ;;
  password)
    [[ -f "${kubeconfig}" ]] || die "no cluster yet: run '$0 up' first"
    KUBECONFIG="${kubeconfig}" kubectl --context "kind-${name}" -n "${ns}" get secret admin-password -o jsonpath='{.data.password}' | base64 -d
    echo
    ;;
  down)
    kind delete cluster --name "${name}" || true
    rm -f "${kubeconfig}"
    ;;
  *)
    sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'
    exit 1
    ;;
esac
