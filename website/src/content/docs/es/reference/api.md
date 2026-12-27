---
title: API REST
description: "Las llamadas detrás de la interfaz y la CLI."
sidebar:
  order: 2
---

La interfaz y la CLI usan la API REST del hub, servida en `--api-bind-address` (por defecto `:8082`) en la misma dirección que la interfaz. Sírvela con TLS: el token viaja en una cabecera.

## Autenticación

Envía `Authorization: Bearer <token>`. El token es el **token de sesión** de un usuario con contraseña, o un **ID token OIDC** emitido para el cliente configurado, por el emisor configurado, y no vencido.

`POST /api/v1/login` con `{"username": "...", "password": "..."}` responde con un token de sesión. Ella y `GET /api/v1/config` (que indica a los clientes qué proveedor de identidad usar y si se aceptan contraseñas) son las únicas llamadas que no necesitan token. Los webhooks de Git tienen su propia autenticación, ver más abajo.

## Llamadas

Los nombres entre llaves son parámetros de ruta. `{ns}` es el namespace del recurso: el del hub para proyectos, repositorios, clústeres y usuarios, y `proj-<proyecto>` para entornos, pipelines y aplicaciones. `GET /api/v1/me` devuelve `hubNamespace` y `projectNamespacePrefix`.

### Lectura

| Llamada | Devuelve |
| --- | --- |
| `GET /api/v1/me` | quién llama y sus permisos por proyecto |
| `GET /api/v1/applications`, `/pipelines`, `/clusters`, `/projects`, `/environments` | lo que quien llama puede ver |
| `GET /api/v1/namespaces/{ns}/applications/{name}` | una aplicación; un pipeline está en `.../pipelines/{name}` |
| `GET /api/v1/namespaces/{ns}/applications/{name}/tree` | los objetos vivos de la aplicación como árbol con su salud; `502` cuando no se llega al clúster |
| `GET /api/v1/repositories` | repositorios (dirección, host, accesible, aplicaciones que lo usan, nunca las credenciales), para administradores |
| `GET /api/v1/users`, `/groups` | usuarios (nunca contraseñas) y grupos, para administradores |

Un recurso que quien llama no puede ver responde `404`.

### Acciones

| Llamada | Requiere |
| --- | --- |
| `POST .../applications/{name}/sync` | `sync` en alguno de los entornos de la aplicación |
| `POST .../pipelines/{name}/stages/{stage}/approve` con `{"proposal": "<id>"}` | `approve` en el entorno de la etapa y un grupo de su `approval.groups` si lista alguno |
| `POST .../pipelines/{name}/stages/{stage}/promote` con `{"proposal": "<id>"}` | `promote` en el entorno; se salta una espera |
| `POST .../pipelines/{name}/pause` con `{"paused": true}` | `promote` en todo el proyecto |

### Gestión

Los administradores de un proyecto (o del hub) gestionan sus aplicaciones, entornos y pipelines con `POST {ns}/applications` (y `environments`, `pipelines`) con `{"name": ..., "spec": ...}`, `PUT .../{name}` con `{"spec": ..., "resourceVersion": ...}` y `DELETE .../{name}`. El hub comprueba lo que un formulario no puede: que el repositorio, el clúster y el namespace existen y el proyecto los permite, y que el proyecto de un recurso nunca cambia.

Solo los administradores del hub gestionan usuarios, grupos, repositorios y destinos de proyectos, repositorios y add-ons:

- `POST|PUT|DELETE /api/v1/users`, `POST /api/v1/users/{name}/password`
- `PUT|DELETE /api/v1/groups/{name}`
- `POST|PUT|DELETE /api/v1/namespaces/{ns}/projects`
- `POST|PUT|DELETE /api/v1/namespaces/{ns}/repositories`, con `credentials` (`username`, `token`, `password`, `sshPrivateKey`, `passphrase`, `knownHosts`) guardadas en un Secret y `removeCredentials` para borrarlas
- `POST|DELETE /api/v1/namespaces/{ns}/repositories/{name}/webhook`
- `GET|POST /api/v1/ssh-keys` y `PUT|DELETE /api/v1/ssh-keys/{name}`, para administradores: claves SSH compartidas por repositorios (`privateKey`, `passphrase`, `knownHosts`). La clave privada nunca se devuelve. Un repositorio usa una con `spec.sshKey`
- `POST|DELETE /api/v1/clusters/{name}/addons/external-secrets`

El cuerpo de un pipeline también puede llevar `pullRequestToken` y `removePullRequestToken`. Los tokens, contraseñas y claves solo se escriben: ninguna llamada los devuelve.

## Webhooks

`POST /api/v1/webhooks/{namespace}/{repository}` no requiere iniciar sesión. Comprueba la firma (`X-Hub-Signature-256`) o el token (`X-Gitlab-Token`) contra el secreto del webhook del repositorio. Los push refrescan lo que usa el repositorio; los pings y otros eventos se responden y se ignoran. Consulta [Repositorios](/es/guides/repositories/#webhooks-ver-un-push-al-instante).
