---
title: O que é o ProaCD
description: "As ideias de que você precisa antes de começar."
sidebar:
  order: 1
---

O ProaCD é um motor GitOps para Kubernetes. Você guarda no Git o que quer rodar. O ProaCD lê, renderiza (YAML puro, Helm ou Kustomize), compara com o cluster e aplica a diferença. O que o diferencia é que **promover uma mudança de um ambiente para o próximo faz parte do produto** para as aplicações que ele gerencia, com aprovações e verificações de saúde, e não algo que você monta com scripts.

> O ProaCD é um projeto novo. A API é `v1alpha1` e ainda pode mudar entre versões.

## As partes

- **O hub** é o plano de controle. Roda em um cluster, como um único Deployment com os controladores, a API REST e a interface web.
- **Os agentes** rodam em cada um dos outros clusters para onde você faz deploy. O agente se conecta ao hub, então um cluster de trabalho só precisa de acesso de saída. O hub envia por essa conexão as chamadas à API do Kubernetes de que precisa e o agente as executa com a própria service account. **O hub nunca guarda credenciais dos seus clusters.**
- **A linha de comando `proa`** conversa com a API do hub. A interface web conversa com a mesma API.

O cluster que roda o hub está sempre disponível como `in-cluster` e não precisa de agente.

## Os recursos

Tudo o que o ProaCD conhece é um recurso do Kubernetes do grupo `gitops.proacd.io/v1alpha1`. Você pode criá-los na interface ou aplicá-los como manifestos: o resultado é o mesmo.

| Recurso | O que é |
| --- | --- |
| `Project` | Um tenant. Lista de quais repositórios suas aplicações podem usar, para quais clusters e namespaces podem fazer deploy e qual grupo pode fazer o quê. |
| `Repository` | Um repositório Git e suas credenciais. Compartilhado por todos os projetos. |
| `Cluster` | Um cluster para onde você pode fazer deploy e o token que seu agente usa para se conectar. Compartilhado por todos os projetos. |
| `Environment` | Um lugar com nome dentro de um projeto: um cluster e um namespace. Por exemplo `dev`, `stg`, `prod`. |
| `Application` | O que fazer deploy (um caminho de um repositório) e onde (um ambiente, ou um cluster e um namespace). |
| `Pipeline` | As etapas ordenadas de ambientes por onde uma mudança passa, com aprovações, exigência de saúde e tempos de espera. |
| `User` | Uma pessoa que entra com usuário e senha. |

### Onde ficam

O hub guarda o que todos os projetos compartilham (`Project`, `Repository`, `Cluster`, `User`) no seu próprio namespace, `proacd-system`. Cada projeto guarda seus `Environment`, `Pipeline` e `Application` em um namespace próprio, `proj-<nome do projeto>`, que o hub cria junto com o projeto. Por isso dois projetos podem ter um ambiente chamado `dev`.

## Como uma mudança viaja

1. Uma imagem nova é publicada, ou os templates da aplicação mudam. O ProaCD grava essa versão no `release.yaml` de `dev`, no repositório de configuração.
2. A aplicação de `dev` sincroniza. Quando está saudável, o pipeline propõe a mesma versão para `stg`.
3. Se a etapa exige aprovação, alguém do grupo certo aprova **aquela mudança exata**. Se a etapa tem tempo de espera, ela espera.
4. O pipeline grava a versão no `release.yaml` de `stg`, como um commit ou um pull request, e a aplicação de `stg` sincroniza. O mesmo se repete para `prod`.

É assim que viajam as [aplicações gerenciadas pelo ProaCD](/pt-br/guides/managed-repository/). Uma aplicação que aplica manifestos de um repositório muda quando você muda esses manifestos.

## Permissões

Um papel (role) de um projeto dá permissões a grupos: `view`, `sync`, `promote`, `approve` e `admin`, opcionalmente limitadas a alguns ambientes. Uma pessoa pertence a grupos, então um desenvolvedor pode sincronizar e promover em `dev` e `stg` enquanto só os release managers aprovam `prod`.

## Interface, CLI ou manifestos

Cada guia desta documentação mostra dois caminhos: **Interface** e **Manifestos**. Escolha um no topo de qualquer guia e a escolha acompanha você pelas outras páginas. O comando `proa` está descrito na [referência da CLI](/pt-br/reference/cli/).
