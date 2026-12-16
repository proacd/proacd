# Contributing to ProaCD

Thanks for helping. This is a small project; the rules are short.

## Setup

You need Go 1.27, Docker, `kubectl`, [kind](https://kind.sigs.k8s.io/), and Node 24 with `yarn` for the web UI.

```bash
make test        # unit and envtest suites (downloads the Kubernetes test binaries on first run)
make lint        # golangci-lint; `make lint-fix` applies what it can
make ui          # builds the web UI that the hub embeds
make test-e2e    # installs the hub on a throwaway kind cluster
```

The web UI has its own checks: `cd web && yarn typecheck && yarn test`.

`make deploy` and `make test-e2e` rewrite `config/manager/kustomization.yaml` to set the image. Do not commit that change (`git checkout config/manager/kustomization.yaml`).

To try the whole thing on kind with a real Git host, run [`hack/demo-kind.sh`](hack/demo-kind.sh) (see [`examples/nginx`](examples/nginx)).

## Before you open a pull request

- Run `make manifests generate` after changing `api/**/*_types.go` or kubebuilder markers, and commit the result. CI fails if generated files are out of date. Never edit `config/crd/bases`, `config/rbac/role.yaml` or `zz_generated.*` by hand.
- Add or update tests. Controllers are tested with envtest, the Git, forge and API layers with fakes.
- Keep log messages in the Kubernetes style: start with a capital letter, no final period, past tense, object type named (`"Created Deployment"`).
- Commit messages are in English. Describe what changed and why in the first line, in the imperative.

## Releases

Releases are cut from tags. Pushing `vX.Y.Z` runs [`release.yml`](.github/workflows/release.yml): it publishes `ghcr.io/proacd/proacd` and `ghcr.io/proacd/proacd-agent` for linux/amd64 and linux/arm64, builds the `proa` CLI for Linux, macOS and Windows, and attaches them, a checksum file and `proacd-install.yaml` to a GitHub release. A tag with a suffix (`v1.0.0-rc.1`) makes a pre-release and leaves `latest` alone.

## Security

Report vulnerabilities as described in [SECURITY.md](SECURITY.md), not in public issues.
