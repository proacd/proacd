---
title: Linha de comando (proa)
description: "Todos os comandos do proa."
sidebar:
  order: 1
---

O `proa` conversa com a API do hub. Ele entra com o usuário e a senha de um `User` do hub, ou pelo seu provedor de identidade, e guarda a sessão no diretório de configuração do seu usuário, legível só por você. A CLI existe apenas em inglês.

## Entrar

```bash
proa login --server https://proacd.example.com --username dana
proa whoami
proa logout
```

- **Senha** (o padrão quando o hub não tem provedor de identidade): `proa login` pede a senha sem mostrá-la. Em scripts, passe-a com `--password-stdin` ou defina `PROA_PASSWORD`. A senha nunca é salva, só o token de sessão com que o hub responde. A sessão dura o `--session-ttl` do hub (12 horas por padrão) e termina antes se a senha mudar ou o usuário for desabilitado; então rode `proa login` de novo. Depois de cinco senhas erradas o hub faz você esperar um minuto.
- **Provedor de identidade**: `proa login --sso` (o padrão quando o hub tem um e você não informa usuário) abre o navegador: authorization code com PKCE em uma porta local aleatória, então o provedor precisa permitir redirecionamentos loopback como `http://127.0.0.1:<porta>/callback`. O token é renovado sozinho. `--scopes` muda os escopos pedidos.

## Flags globais

| Flag | Significado |
| --- | --- |
| `-p`, `--project` | Só os recursos deste projeto. Também distingue dois recursos com o mesmo nome em projetos diferentes |
| `-o`, `--output` | `table` (padrão) ou `json`, para scripts |

## Aplicações

```bash
proa app list                    # todas que você pode ver; -p shop para um projeto
proa app get web                 # inclui por que está fora de sincronia
proa app sync web                # pede ao hub que sincronize agora
```

## Pipelines

```bash
proa pipeline list               # alias: proa pipe
proa pipeline get shop-api       # etapa por etapa, com fase, revisão e pull request se houver
proa pipeline approve shop-api prod
proa pipeline promote shop-api prod
proa pipeline pause shop-api
proa pipeline resume shop-api
```

- `approve` aprova **uma mudança exata**. Mostra a mudança pendente e pergunta antes. `--proposal <id>` aprova uma mudança que você já revisou; `-y` pula a pergunta.
- `promote` pula a espera de uma etapa em `Scheduled` (`promoteAfter`). Aceita os mesmos `--proposal` e `-y`.
- `pause` congela todas as promoções do pipeline até o `resume`. As aplicações continuam sincronizando.

## Clusters

```bash
proa cluster list
```

## Importar

```bash
proa import argocd -f argocd.yaml --hub-namespace proacd-system > proacd.yaml
```

| Flag | Significado |
| --- | --- |
| `-f`, `--filename` | Um arquivo com manifestos do Argo CD, ou `-` para a entrada padrão. Repetível |
| `--cluster URL=NOME` | Nomeia um servidor de destino, por exemplo `https://10.0.0.5:6443=prod`. Repetível |
| `--hub-namespace` | Namespace do hub, para os projetos, repositórios e clusters (padrão `proacd-system`) |
| `--strict` | Falha quando algo não pôde ser convertido |

Veja [Importando do Argo CD](/pt-br/guides/import-argocd/). O comando trabalha com arquivos e não exige login.
