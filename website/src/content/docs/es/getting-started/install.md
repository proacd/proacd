---
title: Instalar ProaCD
description: "Requisitos, instalación, primer inicio de sesión y cómo exponer el hub."
sidebar:
  order: 2
---

ProaCD tiene una parte que instalas en un clúster, el **hub**, y dos que añades cuando las necesitas: la línea de comandos `proa` y un **agente** en cada otro clúster al que quieras desplegar.

## Antes de empezar

- Un clúster de Kubernetes para ejecutar el hub, versión **1.30 o superior**. La instalación usa `ValidatingAdmissionPolicy` para impedir que nadie, salvo el hub, apruebe una promoción o inicie una sincronización editando recursos a mano.
- `kubectl` con un contexto de cluster-admin de ese clúster: la instalación crea CRDs, cluster roles y políticas de admisión.
- Acceso de salida del hub a tus servidores Git. Los clústeres de trabajo solo necesitan acceso de salida al hub.

## Instalar el hub

Aplica el manifiesto de una versión. Crea el namespace `proacd-system` y todo lo que el hub necesita:

```bash
kubectl apply -f https://github.com/proacd/proacd/releases/latest/download/proacd-install.yaml
kubectl -n proacd-system rollout status deploy/proacd-controller-manager
```

Usa el manifiesto de una versión concreta (`.../releases/download/v1.10.0/proacd-install.yaml`) en todo lo que importe, para que actualizar sea una decisión y no una sorpresa. Las imágenes se publican en GitHub Container Registry (`ghcr.io/proacd/proacd`, `ghcr.io/proacd/proacd-agent`) y en Docker Hub (`proacd/proacd`, `proacd/proacd-agent`), para linux/amd64 y linux/arm64.

### Con Helm

El chart es un artefacto OCI e instala lo mismo que el manifiesto (CRDs, RBAC, el hub, su Service y las políticas de admisión):

```bash
helm install proacd oci://ghcr.io/proacd/charts/proacd --version 1.10.0 \
  --namespace proacd-system --create-namespace
```

Los ajustes están en `values.yaml` (`helm show values oci://ghcr.io/proacd/charts/proacd`): la imagen (`manager.image.repository`, por ejemplo `docker.io/proacd/proacd` para descargar de Docker Hub), los flags del hub (`manager.args`), los recursos y `admissionPolicies.enabled`. Actualiza con `helm upgrade` y la nueva `--version`. Los CRDs se conservan al desinstalar la release.

### Desde el código fuente

Para ejecutar tu propia compilación, sube una imagen a un registro que el clúster pueda leer y genera el manifiesto para ella:

```bash
make docker-build docker-push IMG=registry.example.com/proacd:dev
make build-installer IMG=registry.example.com/proacd:dev   # escribe dist/install.yaml
kubectl apply -f dist/install.yaml
```

En un clúster kind, `kind load docker-image <imagen> --name <clúster>` sustituye al push.

### Pruébalo en tu equipo

Para desarrollar o probar ProaCD sin instalarlo en un clúster, `hack/dev-local.sh up` crea un clúster kind solo con los CRDs; después ejecuta el hub y la interfaz en local:

```bash
hack/dev-local.sh up
go run ./cmd/main.go --leader-elect=false       # el hub, en :8082
cd web && yarn install && yarn dev              # la interfaz, con hot reload
```

## Iniciar sesión por primera vez

El primer arranque crea un usuario llamado `admin`, en el grupo `proacd-admins`, con una contraseña aleatoria. Léela del clúster y abre la interfaz:

```bash
kubectl -n proacd-system get secret admin-password -o jsonpath='{.data.password}' | base64 -d; echo
kubectl -n proacd-system port-forward svc/proacd-hub 8082:8082
```

Con el CLI, en una máquina cuyo kubeconfig apunte a ese clúster, `proa admin password` hace lo mismo, sin iniciar sesión.

Abre <http://localhost:8082> e inicia sesión como `admin`. Lo primero es crear tu propio usuario (**Users → New user**, en un grupo de administradores) y después cambiar o eliminar la contraseña de `admin`. El usuario `admin` solo se crea cuando el hub **no encuentra ningún usuario**, así que eliminarlo después no lo trae de vuelta.

## Instalar la línea de comandos `proa`

Con Homebrew (macOS y Linux): `brew install proacd/tap/proa`. O descarga el archivo para tu sistema desde la página de la versión (`proa_<versión>_<so>_<arquitectura>`), compáralo con `SHA256SUMS` y pon `proa` en tu `PATH`. O compílalo con `go build -o proa ./cmd/proa`. Después:

```bash
proa login --server http://localhost:8082 --username admin
proa whoami
```

## Acceder al hub desde fuera

El Service `proacd-hub` tiene dos puertos. `api` (8082) sirve la interfaz, la API REST y la CLI; `agent` (8090) es donde se conectan los agentes, en la ruta `/connect`. Ambos son HTTP plano, así que pon TLS delante: las contraseñas, los tokens de sesión y los tokens de los agentes viajan en las peticiones.

Con el chart de Helm, activa los Ingress en los valores. Los dos vienen desactivados:

```yaml
# values.yaml
ingress:
  enabled: true
  className: nginx
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
  host: proacd.example.com
  tls:
    secretName: proacd-tls
agentIngress:           # solo para clústeres distintos al del hub
  enabled: true
  className: nginx
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
  host: agents.proacd.example.com
  tls:
    secretName: proacd-agents-tls
```

```bash
helm upgrade --install proacd oci://ghcr.io/proacd/charts/proacd --version 1.10.0 \
  --namespace proacd-system --create-namespace -f values.yaml
```

Los agentes mantienen un websocket abierto, así que el controlador no debe cerrar pronto las conexiones inactivas: las dos anotaciones `proxy-*-timeout` lo resuelven en ingress-nginx.

Sin Helm, crea el Ingress tú mismo. Un ejemplo con ingress-nginx y cert-manager (adapta la clase, el emisor y los nombres de host):

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: proacd
  namespace: proacd-system
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
spec:
  ingressClassName: nginx
  tls:
    - hosts: [proacd.example.com, agents.proacd.example.com]
      secretName: proacd-tls
  rules:
    - host: proacd.example.com
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: proacd-hub, port: {name: api}}}}
    - host: agents.proacd.example.com
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: proacd-hub, port: {name: agent}}}}
```

Los agentes usan entonces `https://agents.proacd.example.com/connect` como dirección del hub. También puede ser el propio hub quien termine el TLS para los agentes, con `--agent-cert-file` y `--agent-key-file`.

## Actualizar

Aplica el manifiesto de la nueva versión sobre el anterior y espera el rollout. Los CRDs se actualizan con el mismo `kubectl apply`. Lee antes las notas de la versión: mientras ProaCD sea `v1alpha1`, una versión puede cambiar un recurso.

```bash
kubectl apply -f https://github.com/proacd/proacd/releases/download/<versión>/proacd-install.yaml
kubectl -n proacd-system rollout status deploy/proacd-controller-manager
```

Las ediciones que hiciste al Deployment con `kubectl edit` se sobrescriben cuando el nuevo manifiesto define los mismos campos. Mantenlas en un overlay de kustomize.

## Desinstalar

1. Elimina primero los recursos `Application`. Una aplicación con `deletionPolicy: Delete` conserva su finalizer hasta que el hub haya eliminado lo que desplegó, lo que requiere que el hub y el clúster estén funcionando.
2. Después elimina el hub. Esto borra los CRDs y, con ellos, **todos** los recursos de ProaCD, incluidos los usuarios:

   ```bash
   kubectl delete -f https://github.com/proacd/proacd/releases/download/<versión>/proacd-install.yaml
   ```

## Copias de seguridad

Todo lo que el hub sabe está en Kubernetes: los recursos de arriba y los Secrets de `proacd-system` (contraseñas de usuarios, la clave de sesión `proacd-session-key`, tokens de agentes). Haz copia de ese namespace y de los namespaces `proj-*` que guardan los entornos, pipelines y aplicaciones de cada proyecto, con la herramienta que ya uses. Perder solo `proacd-session-key` simplemente cierra la sesión de todos.
