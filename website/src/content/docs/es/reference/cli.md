---
title: Línea de comandos (proa)
description: "Todos los comandos de proa."
sidebar:
  order: 1
---

`proa` habla con la API del hub. Inicia sesión con el usuario y la contraseña de un `User` del hub, o a través de tu proveedor de identidad, y guarda la sesión en el directorio de configuración de tu usuario, legible solo por ti. La CLI está solo en inglés.

## Iniciar sesión

```bash
proa login --server https://proacd.example.com --username dana
proa whoami
proa logout
```

- **Contraseña** (lo habitual cuando el hub no tiene proveedor de identidad): `proa login` pide la contraseña sin mostrarla. En scripts, pásala con `--password-stdin` o define `PROA_PASSWORD`. La contraseña nunca se guarda, solo el token de sesión con el que responde el hub. La sesión dura lo que el `--session-ttl` del hub (12 horas por defecto) y termina antes si cambia la contraseña o se deshabilita al usuario; entonces vuelve a ejecutar `proa login`. Tras cinco contraseñas incorrectas el hub te hace esperar un minuto.
- **Proveedor de identidad**: `proa login --sso` (lo habitual cuando el hub tiene uno y no das nombre de usuario) abre el navegador: código de autorización con PKCE en un puerto local aleatorio, así que el proveedor debe permitir redirecciones loopback como `http://127.0.0.1:<puerto>/callback`. El token se renueva solo. `--scopes` cambia los scopes solicitados.

## Flags globales

| Flag | Significado |
| --- | --- |
| `-p`, `--project` | Solo los recursos de este proyecto. También distingue dos recursos con el mismo nombre en proyectos distintos |
| `-o`, `--output` | `table` (por defecto) o `json`, para scripts |

## Aplicaciones

```bash
proa app list                    # todas las que puedes ver; -p shop para un proyecto
proa app get web                 # incluye por qué está desincronizada
proa app sync web                # pide al hub que sincronice ahora
```

## Pipelines

```bash
proa pipeline list               # alias: proa pipe
proa pipeline get shop-api       # etapa por etapa, con fase, revisión y pull request si lo hay
proa pipeline approve shop-api prod
proa pipeline promote shop-api prod
proa pipeline pause shop-api
proa pipeline resume shop-api
```

- `approve` aprueba **un cambio exacto**. Muestra el cambio pendiente y pregunta antes. `--proposal <id>` aprueba un cambio que ya revisaste; `-y` omite la pregunta.
- `promote` se salta la espera de una etapa en `Scheduled` (`promoteAfter`). Acepta los mismos `--proposal` y `-y`.
- `pause` congela todas las promociones del pipeline hasta `resume`. Las aplicaciones siguen sincronizando.

## Clústeres

```bash
proa cluster list
```

## Importar

```bash
proa import argocd -f argocd.yaml --hub-namespace proacd-system > proacd.yaml
```

| Flag | Significado |
| --- | --- |
| `-f`, `--filename` | Un archivo con manifiestos de Argo CD, o `-` para la entrada estándar. Repetible |
| `--cluster URL=NOMBRE` | Nombra un servidor de destino, por ejemplo `https://10.0.0.5:6443=prod`. Repetible |
| `--hub-namespace` | Namespace del hub, para los proyectos, repositorios y clústeres (por defecto `proacd-system`) |
| `--strict` | Falla cuando algo no se pudo convertir |

Consulta [Importar desde Argo CD](/es/guides/import-argocd/). El comando trabaja con archivos y no requiere iniciar sesión.
