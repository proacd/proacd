# Security policy

ProaCD applies changes to Kubernetes clusters and holds credentials for Git hosts, so security reports matter.

## Reporting a vulnerability

Please do not open a public issue. Use GitHub's private vulnerability reporting on the repository
(**Security → Report a vulnerability**). Include what you found, how to reproduce it, and the version.

You can expect an acknowledgement within a few days. Fixes are released as patch versions and credited
in the release notes unless you prefer otherwise.

## Supported versions

The project has not had a stable release yet: only the latest version receives fixes.

## Things worth knowing

- The hub never stores credentials for the clusters it deploys to; remote clusters run an agent that connects to the hub.
- Approvals can only be granted by the hub's API: an admission policy rejects them from anyone else. See
  *Users and permissions* in the [README](README.md).
- Serve the hub API over TLS.
