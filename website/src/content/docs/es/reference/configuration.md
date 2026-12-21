---
title: Configuración del hub
description: "Los flags del hub y qué hace cada uno."
sidebar:
  order: 3
---

El hub se configura con flags en su contenedor. Edítalos con `kubectl -n proacd-system edit deploy/proacd-controller-manager`, o con un patch de kustomize para mantenerlos en Git.

| Flag | Por defecto | Qué hace |
| --- | --- | --- |
| `--local-users` | `true` | Los usuarios son recursos `User` que inician sesión con contraseña. |
| `--users-namespace` | el namespace del hub | Dónde vive lo que comparten los proyectos: recursos `User`, `Project`, `Repository` y `Cluster` y sus Secrets. |
| `--session-ttl` | `12h` | Cuánto tiempo permanece abierta la sesión de un usuario. |
| `--admin-groups` | vacío | Grupos con todos los permisos en todos los proyectos, además de `proacd-admins`. |
| `--oidc-issuer`, `--oidc-client-id`, `--oidc-groups-claim` | vacío, vacío, `groups` | Acepta también ID tokens de un proveedor de identidad; los grupos vienen del claim. |
| `--api-bind-address` | `:8082` | La interfaz y la API REST. `0` las desactiva. |
| `--agent-bind-address` | `:8090` | Dónde se conectan los agentes. |
| `--agent-cert-file`, `--agent-key-file` | vacío | Sirve a los agentes con TLS. |
| `--leader-elect` | activado en la instalación | Solo una réplica reconcilia a la vez. |

## Secrets que crea el hub

| Secret | Qué guarda |
| --- | --- |
| `proacd-session-key` | la clave que firma las sesiones. Perderla solo cierra la sesión de todos |
| `<usuario>-password` | la contraseña generada de un usuario |
| `<clúster>-agent-token` | el token de un agente |
| `<repositorio>-webhook` | el secreto de un webhook de repositorio |
| `<pipeline>-pull-request` | el token que un pipeline guarda para abrir pull requests |

Quien pueda leer Secrets en el namespace del hub puede leer estos, como cualquier otra credencial de allí. Mantén el RBAC de Kubernetes del clúster del hub limitado a administradores.

## Políticas de admisión

La instalación por defecto incluye dos objetos `ValidatingAdmissionPolicy` (Kubernetes 1.30+, sin servidor webhook ni certificados):

- una rechaza cualquier cambio en las anotaciones de aprobación y promoción de un `Pipeline` que no venga de la service account del propio hub, de modo que las aprobaciones no se pueden falsificar con `kubectl`;
- otra hace lo mismo con la anotación que pide una sincronización manual de una `Application`.

Nombran la service account `proacd-system/proacd-controller-manager`: si instalas el hub con otro namespace o prefijo, edítalas. Para romper el cristal, elimina el `ValidatingAdmissionPolicyBinding`. Los roles solo los comprueba la API, y quien pueda editar el spec de una Application puede cambiar lo que despliega.

## OIDC

Añade un proveedor de identidad junto a las contraseñas, o en su lugar:

```
--oidc-issuer=https://idp.example.com
--oidc-client-id=proacd
--oidc-groups-claim=groups
--admin-groups=platform-admins
```

Un ID token debe estar emitido para el client ID, por el emisor, y no estar vencido. Los grupos del token se comparan con los roles de los proyectos, igual que los de un `User`.
