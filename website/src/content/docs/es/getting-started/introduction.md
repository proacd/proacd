---
title: Qué es ProaCD
description: "Las ideas que necesitas antes de empezar."
sidebar:
  order: 1
---

ProaCD es un motor GitOps para Kubernetes. Guardas en Git lo que quieres ejecutar. ProaCD lo lee, lo renderiza (YAML plano, Helm o Kustomize), lo compara con el clúster y aplica la diferencia. Lo que lo distingue es que **promover un cambio de un entorno al siguiente es parte del producto** para las aplicaciones que gestiona, con aprobaciones y comprobaciones de salud, y no algo que armas con scripts.

> ProaCD es un proyecto joven. La API es `v1alpha1` y aún puede cambiar entre versiones.

## Las partes

- **El hub** es el plano de control. Se ejecuta en un clúster, como un único Deployment con los controladores, la API REST y la interfaz web.
- **Los agentes** se ejecutan en cada uno de los otros clústeres a los que despliegas. El agente se conecta al hub, así que un clúster de trabajo solo necesita acceso de salida. El hub envía por esa conexión las llamadas a la API de Kubernetes que necesita y el agente las ejecuta con su propia service account. **El hub nunca guarda credenciales de tus clústeres.**
- **La línea de comandos `proa`** habla con la API del hub. La interfaz web habla con la misma API.

El clúster que ejecuta el hub siempre está disponible como `in-cluster` y no necesita agente.

## Los recursos

Todo lo que ProaCD conoce es un recurso de Kubernetes del grupo `gitops.proacd.io/v1alpha1`. Puedes crearlos en la interfaz o aplicarlos como manifiestos: el resultado es el mismo.

| Recurso | Qué es |
| --- | --- |
| `Project` | Un inquilino. Lista de qué repositorios pueden desplegar sus aplicaciones, a qué clústeres y namespaces, y qué grupo puede hacer qué. |
| `Repository` | Un repositorio Git y sus credenciales. Compartido por todos los proyectos. |
| `Cluster` | Un clúster al que puedes desplegar y el token que usa su agente para conectarse. Compartido por todos los proyectos. |
| `Environment` | Un lugar con nombre dentro de un proyecto: un clúster y un namespace. Por ejemplo `dev`, `stg`, `prod`. |
| `Application` | Qué desplegar (una ruta de un repositorio) y dónde (un entorno, o un clúster y un namespace). |
| `Pipeline` | Las etapas ordenadas de entornos por las que pasa un cambio, con aprobaciones, requisitos de salud y tiempos de espera. |
| `User` | Una persona que inicia sesión con usuario y contraseña. |

### Dónde viven

El hub guarda lo que comparten todos los proyectos (`Project`, `Repository`, `Cluster`, `User`) en su propio namespace, `proacd-system`. Cada proyecto guarda sus `Environment`, `Pipeline` y `Application` en un namespace propio, `proj-<nombre del proyecto>`, que el hub crea junto con el proyecto. Por eso dos proyectos pueden tener un entorno llamado `dev`.

## Cómo viaja un cambio

1. Se publica una imagen nueva, o cambian las plantillas de la aplicación. ProaCD escribe esa versión en el `release.yaml` de `dev`, en el repositorio de configuración.
2. La aplicación de `dev` lo sincroniza. Cuando está saludable, el pipeline propone la misma versión para `stg`.
3. Si la etapa requiere aprobación, alguien del grupo correcto aprueba **ese cambio exacto**. Si la etapa tiene tiempo de espera, espera.
4. El pipeline escribe la versión en el `release.yaml` de `stg`, como un commit o como un pull request, y la aplicación de `stg` la sincroniza. Lo mismo se repite para `prod`.

Así viajan las [aplicaciones gestionadas por ProaCD](/es/guides/managed-repository/). Una aplicación que aplica manifiestos de un repositorio cambia cuando cambias esos manifiestos.

## Permisos

Un rol de un proyecto da permisos a grupos: `view`, `sync`, `promote`, `approve` y `admin`, opcionalmente limitados a algunos entornos. Una persona pertenece a grupos, así que un desarrollador puede sincronizar y promover en `dev` y `stg` mientras solo los release managers aprueban `prod`.

## Interfaz, CLI o manifiestos

Cada guía de esta documentación muestra dos caminos: **Interfaz** y **Manifiestos**. Elige uno arriba en cualquier guía y la elección te acompaña en las demás páginas. El comando `proa` se describe en la [referencia de la CLI](/es/reference/cli/).
