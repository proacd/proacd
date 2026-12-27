---
title: REST API
description: The calls behind the UI and the CLI.
sidebar:
  order: 2
---

The UI and the CLI use the REST API of the hub, served on `--api-bind-address` (default `:8082`) at the same address as the UI. Serve it over TLS: the token travels in a header.

## Authentication

Send `Authorization: Bearer <token>`. The token is either the **session token** of a user with a password, or an **OIDC ID token** issued for the configured client, by the configured issuer, and not expired.

`POST /api/v1/login` with `{"username": "...", "password": "..."}` answers with a session token. It and `GET /api/v1/config` (which tells clients which identity provider to use, and whether passwords are accepted) are the only calls that need no token. Git webhooks have their own authentication, see below.

## Calls

Names in braces are path parameters. `{ns}` is the namespace of the resource: the hub namespace for projects, repositories, clusters and users, and `proj-<project>` for environments, pipelines and applications. `GET /api/v1/me` returns `hubNamespace` and `projectNamespacePrefix`.

### Read

| Call | Returns |
| --- | --- |
| `GET /api/v1/me` | the caller, and the permissions per project |
| `GET /api/v1/applications`, `/pipelines`, `/clusters`, `/projects`, `/environments` | what the caller may view |
| `GET /api/v1/namespaces/{ns}/applications/{name}` | one application; a pipeline is at `.../pipelines/{name}` |
| `GET /api/v1/namespaces/{ns}/applications/{name}/tree` | the live objects of the application as a tree with health; `502` when the cluster cannot be reached |
| `GET /api/v1/repositories` | repositories (address, host, reachable, applications that use it, never the credentials), to administrators |
| `GET /api/v1/users`, `/groups` | users (never passwords) and groups, to administrators |

A resource the caller may not see answers `404`.

### Act

| Call | Needs |
| --- | --- |
| `POST .../applications/{name}/sync` | `sync` on one of the environments of the application |
| `POST .../pipelines/{name}/stages/{stage}/approve` with `{"proposal": "<id>"}` | `approve` on the environment of the stage, and a group listed in its `approval.groups` when it has any |
| `POST .../pipelines/{name}/stages/{stage}/promote` with `{"proposal": "<id>"}` | `promote` on the environment; skips a wait |
| `POST .../pipelines/{name}/pause` with `{"paused": true}` | `promote` on the whole project |

### Manage

Administrators of a project (or of the hub) manage its applications, environments and pipelines with `POST {ns}/applications` (and `environments`, `pipelines`) with `{"name": ..., "spec": ...}`, `PUT .../{name}` with `{"spec": ..., "resourceVersion": ...}`, and `DELETE .../{name}`. The hub checks what a form cannot: the repository, cluster and namespace exist and the project allows them, and the project of a resource never changes.

Only administrators of the hub manage users, groups, projects' repositories and destinations, repositories and add-ons:

- `POST|PUT|DELETE /api/v1/users`, `POST /api/v1/users/{name}/password`
- `PUT|DELETE /api/v1/groups/{name}`
- `POST|PUT|DELETE /api/v1/namespaces/{ns}/projects`
- `POST|PUT|DELETE /api/v1/namespaces/{ns}/repositories`, with `credentials` (`username`, `token`, `password`, `sshPrivateKey`, `passphrase`, `knownHosts`) kept in a Secret and `removeCredentials` to clear them
- `POST|DELETE /api/v1/namespaces/{ns}/repositories/{name}/webhook`
- `GET|POST /api/v1/ssh-keys` and `PUT|DELETE /api/v1/ssh-keys/{name}`, for administrators: SSH keys shared by repositories (`privateKey`, `passphrase`, `knownHosts`). The private key is never returned. A repository uses one with `spec.sshKey`
- `POST|DELETE /api/v1/clusters/{name}/addons/external-secrets`

A pipeline body can also carry `pullRequestToken` and `removePullRequestToken`. Tokens, passwords and keys are only ever written: no call returns them.

## Webhooks

`POST /api/v1/webhooks/{namespace}/{repository}` needs no sign-in. It checks the signature (`X-Hub-Signature-256`) or the token (`X-Gitlab-Token`) against the secret of the repository's webhook. Pushes refresh what uses the repository; pings and other events are answered and ignored. See [Repositories](/en/guides/repositories/#webhooks-see-a-push-at-once).
