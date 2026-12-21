---
title: Solución de problemas
description: "Qué revisar cuando algo no funciona."
sidebar:
  order: 10
---

| Qué ves | Qué revisar |
| --- | --- |
| El Deployment nunca queda listo | `kubectl -n proacd-system logs deploy/proacd-controller-manager`, y que la imagen se pueda descargar. |
| `admin-password` no existe | El hub lo crea solo cuando aún no hay ningún `User`: lístalos con `kubectl -n proacd-system get users`. |
| El inicio de sesión dice que la contraseña es incorrecta | Léela de nuevo del Secret. Tras cinco intentos fallidos el hub te hace esperar un minuto. |
| Un clúster sigue `Disconnected` | El log del agente, y que su dirección del hub llegue al puerto 8090 del hub a través de tu ingress, con TLS y websockets permitidos. |
| Una aplicación está `Unknown` | Sus condiciones dicen por qué: `RepositoryNotFound`, `FetchFailed`, `ClusterUnavailable`. Ejecuta `proa app get NOMBRE`. |
| `ProjectDenied` | El proyecto no permite el repositorio, el clúster o el namespace. Añádelo al proyecto. |
| "Secret does not exist" al guardar un repositorio | El Secret puede tardar un momento en crearse; el hub reintenta varias veces antes de decirlo. |
| Se rechaza una aprobación o sincronización a mano | Es la política de admisión haciendo su trabajo. Usa la interfaz, `proa pipeline approve` o `proa app sync`. |
| No se abre un pull request | El repositorio necesita `provider` definido y un token que pueda subir ramas y abrir pull requests, en el repositorio o en el pipeline (`PullRequestTokenNotFound`). |
| Un push no aparece al instante | Sin webhook el hub consulta cada 3 minutos. Consulta [Repositorios](/es/guides/repositories/). |
| Habilitar secretos responde con un conflicto | Un operador instalado por otra persona nunca se adopta, o no se puede acceder al clúster. |
| `spec.source.repository: Required value` | Los CRDs del clúster son más antiguos que el hub. Vuelve a aplicar los CRDs de la nueva versión. |
