---
title: Recursos
description: "Os campos de cada recurso do ProaCD."
sidebar:
  order: 4
---

Todos os recursos são `gitops.proacd.io/v1alpha1`. Projetos, repositórios, clusters e usuários ficam no namespace do hub (`proacd-system`); ambientes, pipelines e aplicações ficam em `proj-<projeto>`.

## Project

| Campo | Significado |
| --- | --- |
| `description` | texto livre |
| `sourceRepositories` | nomes de repositórios que as aplicações podem usar; `*` para todos |
| `destinations[]` | pares `cluster` e `namespace` para os quais as aplicações podem fazer deploy; `*` para qualquer namespace |
| `clusterResources` | tipos de escopo de cluster permitidos; nenhum por padrão |
| `display` | `icon`, `iconURL`, `color` |
| `roles[]` | `name`, `groups`, `permissions`, `environments` |

## Repository

| Campo | Significado |
| --- | --- |
| `url` | `https://`, `http://`, `ssh://` ou `git@host:caminho` |
| `secretRef` | Secret com as credenciais |
| `provider` | `github` ou `gitlab`, para pull requests |
| `apiURL` | endereço da API, quando não é o do repositório |
| `insecureSkipTLSVerify` | aceita certificado autoassinado |

## Cluster

| Campo | Significado |
| --- | --- |
| `displayName` | nome amigável |
| `agentTokenSecretRef` | Secret com o token do agente; gerado quando omitido |

Status: `connected`, `kubernetesVersion`, `agentVersion`, `lastSeen`.

## Environment

`project`, `cluster`, `namespace`.

## Application

| Campo | Significado |
| --- | --- |
| `project` | o projeto |
| `source.repository`, `source.path`, `source.targetRevision` | o que implantar |
| `source.type` | `Directory`, `Helm` ou `Kustomize`; detectado quando omitido |
| `source.helm` | `releaseName`, `valueFiles` |
| `environment` | o destino, por ambiente |
| `destination` | `cluster` e `namespace`, no lugar de um ambiente |
| `syncPolicy.automated` | `prune`, `selfHeal`; omita para sincronização manual |
| `syncPolicy.createNamespace` | cria o namespace de destino |
| `deletionPolicy` | `Orphan` (padrão) ou `Delete` |

Status: `sync`, `health`, `revision`, `conditions`.

## Pipeline

`project`, `repository` (o repositório de configuração), `branch`, `strategy` (`Commit` ou `PullRequest`), `pullRequest.secretRef`, `paused`, `images[]`, `templates` e `stages[]` com `name`, `environment`, `path` (o `release.yaml` da aplicação naquele ambiente), `requireHealthy`, `promoteAfter` e `approval` (`required`, `groups`).

Status: uma entrada por etapa com a fase, a revisão, a proposta pendente, o endereço do pull request e a hora em que uma promoção agendada vence.

## User

`displayName`, `email`, `groups`, `passwordSecretRef` e `disabled`.
