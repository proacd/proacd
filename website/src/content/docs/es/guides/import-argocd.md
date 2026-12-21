---
title: Importar desde Argo CD
description: "Convierte tus recursos de Argo CD a ProaCD."
sidebar:
  order: 9
---

`proa import argocd` convierte manifiestos de Argo CD en recursos de ProaCD. Trabaja con **archivos**, no requiere iniciar sesión y no toca ningún clúster. Exporta desde el clúster de Argo CD, convierte, revisa y aplica al hub:

```bash
kubectl -n argocd get applications.argoproj.io,appprojects.argoproj.io -o yaml > argocd.yaml
kubectl -n argocd get secrets -l 'argocd.argoproj.io/secret-type in (repository,cluster)' -o yaml >> argocd.yaml

proa import argocd -f argocd.yaml --hub-namespace proacd-system > proacd.yaml   # los avisos van a la salida de error
kubectl apply -f proacd.yaml
```

## Qué se convierte en qué

| Argo CD | ProaCD |
| --- | --- |
| `AppProject` | `Project`: repositorios, destinos, recursos de clúster y roles (`get` pasa a `view`, `sync` sigue como `sync`, `*` pasa a `admin`) |
| `Application` | `Application`, en el namespace de su proyecto: origen (Git, Helm, Kustomize, directorio), destino, prune y self-heal automáticos, `CreateNamespace=true` y el finalizer de recursos (`deletionPolicy: Delete`) |
| `Secret` de repositorio | `Repository` que apunta a un Secret **que creas tú** |
| `Secret` de clúster | `Cluster` que conectas con un agente |

Las credenciales **nunca se copian**: la salida no tiene tokens, contraseñas ni claves, y el informe indica qué Secrets crear.

## Qué no se convierte

Todo lo que ProaCD no puede expresar se lista en lugar de descartarse en silencio: `ApplicationSet`; aplicaciones con varios orígenes o con un chart de un repositorio Helm (se omiten, como errores); URLs de repositorio SSH (se reescriben a HTTPS); parámetros y valores en línea de Helm; opciones de Kustomize; `ignoreDifferences`; otras opciones de sincronización y reintentos; ventanas de sincronización; políticas por aplicación y políticas de denegación. El comando termina con error si se omitió algo, o ante cualquier aviso con `--strict`.

Nombra un servidor de destino con `--cluster https://10.0.0.5:6443=prod`. Los entornos y los pipelines no tienen equivalente en Argo CD, así que los creas a mano: consulta [Entornos](/es/guides/environments/) y [Pipelines](/es/guides/pipelines/).
