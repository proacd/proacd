---
title: Command line (proa)
description: Every proa command.
sidebar:
  order: 1
---

`proa` talks to the hub API. It signs in with the user name and password of a `User` of the hub, or through your identity provider, and keeps the session in your user config directory, readable only by you. The CLI is in English only.

## Sign in

```bash
proa login --server https://proacd.example.com --username dana
proa whoami
proa logout
```

- **Password** (default when the hub has no identity provider): `proa login` asks for the password without showing it. In scripts, pipe it with `--password-stdin` or set `PROA_PASSWORD`. The password is never saved, only the session token the hub answers with. The session lasts as long as the hub's `--session-ttl` (12 hours by default) and ends sooner if the password changes or the user is disabled; then run `proa login` again. After five wrong passwords the hub makes you wait a minute.
- **Identity provider**: `proa login --sso` (the default when the hub has one and you give no user name) opens the browser: authorization code with PKCE on a random local port, so the provider must allow loopback redirects such as `http://127.0.0.1:<port>/callback`. The token is refreshed on its own. `--scopes` changes the requested scopes.

## Global flags

| Flag | Meaning |
| --- | --- |
| `-p`, `--project` | Only the resources of this project. Also tells apart two resources with the same name in different projects |
| `-o`, `--output` | `table` (default) or `json`, for scripts |

## Applications

```bash
proa app list                    # all you may see; -p shop for one project
proa app get web                 # includes why it is out of sync
proa app sync web                # asks the hub to sync now
```

## Pipelines

```bash
proa pipeline list               # alias: proa pipe
proa pipeline get shop-api       # stage by stage, with phase, revision and any pull request
proa pipeline approve shop-api prod
proa pipeline promote shop-api prod
proa pipeline pause shop-api
proa pipeline resume shop-api
```

- `approve` approves **one exact change**. It shows the pending change and asks first. `--proposal <id>` approves a change you already reviewed; `-y` skips the question.
- `promote` skips the wait of a stage that is `Scheduled` (`promoteAfter`). It takes the same `--proposal` and `-y`.
- `pause` freezes every promotion of the pipeline until `resume`. Applications keep syncing.

## Clusters

```bash
proa cluster list
```

## Importing

```bash
proa import argocd -f argocd.yaml --hub-namespace proacd-system > proacd.yaml
```

| Flag | Meaning |
| --- | --- |
| `-f`, `--filename` | A file with Argo CD manifests, or `-` for the standard input. Repeatable |
| `--cluster URL=NAME` | Name a destination server, for example `https://10.0.0.5:6443=prod`. Repeatable |
| `--hub-namespace` | Namespace of the hub, for the projects, repositories and clusters (default `proacd-system`) |
| `--strict` | Fail when anything could not be carried over |

See [Importing from Argo CD](/en/guides/import-argocd/). The command works on files and needs no sign-in.
