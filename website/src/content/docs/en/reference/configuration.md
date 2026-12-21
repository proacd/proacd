---
title: Hub configuration
description: Flags of the hub and what each one does.
sidebar:
  order: 3
---

The hub is configured with flags on its container. Edit them with `kubectl -n proacd-system edit deploy/proacd-controller-manager`, or with a kustomize patch to keep them in Git.

| Flag | Default | What it does |
| --- | --- | --- |
| `--local-users` | `true` | Users are `User` resources that sign in with a password. |
| `--users-namespace` | the hub's namespace | Where what the projects share lives: `User`, `Project`, `Repository` and `Cluster` resources and their Secrets. |
| `--session-ttl` | `12h` | How long a signed-in user stays signed in. |
| `--admin-groups` | empty | Groups that hold every permission in every project, besides `proacd-admins`. |
| `--oidc-issuer`, `--oidc-client-id`, `--oidc-groups-claim` | empty, empty, `groups` | Also accept ID tokens of an identity provider; the groups come from the claim. |
| `--api-bind-address` | `:8082` | The UI and the REST API. `0` turns them off. |
| `--agent-bind-address` | `:8090` | Where agents connect. |
| `--agent-cert-file`, `--agent-key-file` | empty | Serve agents over TLS. |
| `--leader-elect` | on in the install | Only one replica reconciles at a time. |

## Files the hub creates

| Secret | What it holds |
| --- | --- |
| `proacd-session-key` | the key that signs sessions. Losing it only signs everybody out |
| `<user>-password` | the generated password of a user |
| `<cluster>-agent-token` | the token of an agent |
| `<repository>-webhook` | the secret of a repository webhook |
| `<pipeline>-pull-request` | the token a pipeline keeps to open pull requests |

Anyone who can read Secrets in the hub namespace can read these, as they could any other credential there. Keep Kubernetes RBAC on the hub cluster limited to administrators.

## Admission policies

The default install includes two `ValidatingAdmissionPolicy` objects (Kubernetes 1.30+, no webhook server or certificates):

- one rejects any change to the approval and promotion annotations of a `Pipeline` that does not come from the hub's own service account, so approvals cannot be forged with `kubectl`;
- one does the same for the annotation that requests a manual sync of an `Application`.

They name the service account `proacd-system/proacd-controller-manager`: if you install the hub under another namespace or prefix, edit them. To break the glass, delete the `ValidatingAdmissionPolicyBinding`. Roles are still checked only by the API, and someone who can edit the spec of an Application can change what it deploys.

## OIDC

Add an identity provider next to, or instead of, the passwords:

```
--oidc-issuer=https://idp.example.com
--oidc-client-id=proacd
--oidc-groups-claim=groups
--admin-groups=platform-admins
```

An ID token must be issued for the client ID, by the issuer, and not be expired. The groups of the token are matched with the roles of the projects, like those of a `User`.
