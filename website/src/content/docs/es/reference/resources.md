---
title: Recursos
description: "Los campos de cada recurso de ProaCD."
sidebar:
  order: 4
---

Todos los recursos son `gitops.proacd.io/v1alpha1`. Los proyectos, repositorios, clústeres y usuarios viven en el namespace del hub (`proacd-system`); los entornos, pipelines y aplicaciones viven en `proj-<proyecto>`.

## Project

| Campo | Significado |
| --- | --- |
| `description` | texto libre |
| `sourceRepositories` | nombres de repositorios que las aplicaciones pueden usar; `*` para todos |
| `destinations[]` | pares `cluster` y `namespace` a los que las aplicaciones pueden desplegar; `*` para cualquier namespace |
| `clusterResources` | tipos de ámbito de clúster permitidos; ninguno por defecto |
| `display` | `icon`, `iconURL`, `color` |
| `roles[]` | `name`, `groups`, `permissions`, `environments` |

## Repository

| Campo | Significado |
| --- | --- |
| `url` | `https://`, `http://`, `ssh://` o `git@host:ruta` |
| `secretRef` | Secret con las credenciales |
| `provider` | `github` o `gitlab`, para pull requests |
| `apiURL` | dirección de la API, cuando no es la del repositorio |
| `insecureSkipTLSVerify` | acepta un certificado autofirmado |

## Cluster

| Campo | Significado |
| --- | --- |
| `displayName` | nombre amigable |
| `agentTokenSecretRef` | Secret con el token del agente; se genera si se omite |

Status: `connected`, `kubernetesVersion`, `agentVersion`, `lastSeen`.

## Environment

`project`, `cluster`, `namespace`.

## Application

| Campo | Significado |
| --- | --- |
| `project` | el proyecto |
| `source.repository`, `source.path`, `source.targetRevision` | qué desplegar |
| `source.type` | `Directory`, `Helm` o `Kustomize`; se detecta si se omite |
| `source.helm` | `releaseName`, `valueFiles` |
| `environment` | el destino, por entorno |
| `destination` | `cluster` y `namespace`, en lugar de un entorno |
| `syncPolicy.automated` | `prune`, `selfHeal`; omítelo para sincronización manual |
| `syncPolicy.createNamespace` | crea el namespace de destino |
| `deletionPolicy` | `Orphan` (por defecto) o `Delete` |

Status: `sync`, `health`, `revision`, `conditions`.

## Pipeline

`project`, `repository` (el repositorio de configuración), `branch`, `strategy` (`Commit` o `PullRequest`), `pullRequest.secretRef`, `paused`, `images[]`, `templates` y `stages[]` con `name`, `environment`, `path` (el `release.yaml` de la aplicación en ese entorno), `requireHealthy`, `promoteAfter` y `approval` (`required`, `groups`).

Status: una entrada por etapa con su fase, revisión, la propuesta pendiente, la dirección del pull request y la hora en que vence una promoción programada.

## User

`displayName`, `email`, `groups`, `passwordSecretRef` y `disabled`.
