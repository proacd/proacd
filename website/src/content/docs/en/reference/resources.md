---
title: Resources
description: The fields of every ProaCD resource.
sidebar:
  order: 4
---

All resources are `gitops.proacd.io/v1alpha1`. Projects, repositories, clusters and users live in the hub namespace (`proacd-system`); environments, pipelines and applications live in `proj-<project>`.

## Project

| Field | Meaning |
| --- | --- |
| `description` | free text |
| `sourceRepositories` | names of repositories applications may use; `*` for all |
| `destinations[]` | `cluster` and `namespace` pairs applications may deploy to; `*` for any namespace |
| `clusterResources` | cluster-scoped kinds allowed; none by default |
| `display` | `icon`, `iconURL`, `color` |
| `roles[]` | `name`, `groups`, `permissions`, `environments` |

## Repository

| Field | Meaning |
| --- | --- |
| `url` | `https://`, `http://`, `ssh://` or `git@host:path` |
| `secretRef` | Secret with the credentials |
| `provider` | `github` or `gitlab`, for pull requests |
| `apiURL` | API address, when not the same as the repository |
| `insecureSkipTLSVerify` | accept a self-signed certificate |

## Cluster

| Field | Meaning |
| --- | --- |
| `displayName` | friendly name |
| `agentTokenSecretRef` | Secret with the token of the agent; generated when omitted |

Status: `connected`, `kubernetesVersion`, `agentVersion`, `lastSeen`.

## Environment

`project`, `cluster`, `namespace`.

## Application

| Field | Meaning |
| --- | --- |
| `project` | the project |
| `source.repository`, `source.path`, `source.targetRevision` | what to deploy |
| `source.type` | `Directory`, `Helm` or `Kustomize`; detected when omitted |
| `source.helm` | `releaseName`, `valueFiles` |
| `environment` | the destination by environment |
| `destination` | `cluster` and `namespace`, instead of an environment |
| `syncPolicy.automated` | `prune`, `selfHeal`; omit for manual sync |
| `syncPolicy.createNamespace` | create the destination namespace |
| `deletionPolicy` | `Orphan` (default) or `Delete` |

Status: `sync`, `health`, `revision`, `conditions`.

## Pipeline

`project`, `repository` (the configuration repository), `branch`, `strategy` (`Commit` or `PullRequest`), `pullRequest.secretRef`, `paused`, `images[]`, `templates`, and `stages[]` with `name`, `environment`, `path` (the `release.yaml` of the application in that environment), `requireHealthy`, `promoteAfter` and `approval` (`required`, `groups`).

Status: one entry per stage with its phase, revision, the pending proposal, the pull request address and the time a scheduled promotion is due.

## User

`displayName`, `email`, `groups`, `passwordSecretRef` and `disabled`.
