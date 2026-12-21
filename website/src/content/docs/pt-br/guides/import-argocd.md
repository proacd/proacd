---
title: Importando do Argo CD
description: "Converta seus recursos do Argo CD para o ProaCD."
sidebar:
  order: 9
---

O `proa import argocd` converte manifestos do Argo CD em recursos do ProaCD. Ele trabalha com **arquivos**, não exige login e não toca em nenhum cluster. Exporte do cluster do Argo CD, converta, revise e aplique no hub:

```bash
kubectl -n argocd get applications.argoproj.io,appprojects.argoproj.io -o yaml > argocd.yaml
kubectl -n argocd get secrets -l 'argocd.argoproj.io/secret-type in (repository,cluster)' -o yaml >> argocd.yaml

proa import argocd -f argocd.yaml --hub-namespace proacd-system > proacd.yaml   # os avisos vão para a saída de erro
kubectl apply -f proacd.yaml
```

## O que vira o quê

| Argo CD | ProaCD |
| --- | --- |
| `AppProject` | `Project`: repositórios, destinos, recursos de cluster e papéis (`get` vira `view`, `sync` continua `sync`, `*` vira `admin`) |
| `Application` | `Application`, no namespace do projeto dela: origem (Git, Helm, Kustomize, diretório), destino, prune e self-heal automáticos, `CreateNamespace=true` e o finalizer de recursos (`deletionPolicy: Delete`) |
| `Secret` de repositório | `Repository` apontando para um Secret **que você mesmo cria** |
| `Secret` de cluster | `Cluster` que você conecta com um agente |

As credenciais **nunca são copiadas**: a saída não tem tokens, senhas nem chaves, e o relatório diz quais Secrets criar.

## O que não é convertido

Tudo o que o ProaCD não consegue expressar é listado em vez de descartado em silêncio: `ApplicationSet`; aplicações com várias origens ou com um chart de um repositório Helm (ignoradas, como erros); URLs de repositório SSH (reescritas para HTTPS); parâmetros e valores inline do Helm; opções do Kustomize; `ignoreDifferences`; outras opções de sincronização e retentativas; janelas de sincronização; políticas por aplicação e políticas de negação. O comando termina com erro se algo foi ignorado, ou em qualquer aviso com `--strict`.

Nomeie um servidor de destino com `--cluster https://10.0.0.5:6443=prod`. Ambientes e pipelines não têm equivalente no Argo CD, então você os cria à mão: veja [Ambientes](/pt-br/guides/environments/) e [Pipelines](/pt-br/guides/pipelines/).
