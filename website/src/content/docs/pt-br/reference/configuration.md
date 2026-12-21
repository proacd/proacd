---
title: Configuração do hub
description: "As flags do hub e o que cada uma faz."
sidebar:
  order: 3
---

O hub é configurado com flags no seu contêiner. Edite com `kubectl -n proacd-system edit deploy/proacd-controller-manager`, ou com um patch do kustomize para mantê-las no Git.

| Flag | Padrão | O que faz |
| --- | --- | --- |
| `--local-users` | `true` | Usuários são recursos `User` que entram com senha. |
| `--users-namespace` | o namespace do hub | Onde fica o que os projetos compartilham: recursos `User`, `Project`, `Repository` e `Cluster` e seus Secrets. |
| `--session-ttl` | `12h` | Por quanto tempo um usuário continua logado. |
| `--admin-groups` | vazio | Grupos com todas as permissões em todos os projetos, além de `proacd-admins`. |
| `--oidc-issuer`, `--oidc-client-id`, `--oidc-groups-claim` | vazio, vazio, `groups` | Aceita também ID tokens de um provedor de identidade; os grupos vêm do claim. |
| `--api-bind-address` | `:8082` | A interface e a API REST. `0` as desliga. |
| `--agent-bind-address` | `:8090` | Onde os agentes se conectam. |
| `--agent-cert-file`, `--agent-key-file` | vazio | Serve os agentes com TLS. |
| `--leader-elect` | ligado na instalação | Só uma réplica reconcilia por vez. |

## Secrets que o hub cria

| Secret | O que guarda |
| --- | --- |
| `proacd-session-key` | a chave que assina as sessões. Perdê-la só desconecta todo mundo |
| `<usuário>-password` | a senha gerada de um usuário |
| `<cluster>-agent-token` | o token de um agente |
| `<repositório>-webhook` | o segredo de um webhook de repositório |
| `<pipeline>-pull-request` | o token que um pipeline guarda para abrir pull requests |

Quem pode ler Secrets no namespace do hub pode ler estes, como qualquer outra credencial de lá. Mantenha o RBAC do Kubernetes do cluster do hub limitado a administradores.

## Políticas de admissão

A instalação padrão inclui dois objetos `ValidatingAdmissionPolicy` (Kubernetes 1.30+, sem servidor de webhook nem certificados):

- uma rejeita qualquer mudança nas anotações de aprovação e promoção de um `Pipeline` que não venha da service account do próprio hub, então aprovações não podem ser forjadas com `kubectl`;
- outra faz o mesmo com a anotação que pede uma sincronização manual de uma `Application`.

Elas nomeiam a service account `proacd-system/proacd-controller-manager`: se você instalar o hub em outro namespace ou prefixo, edite-as. Para quebrar o vidro, exclua o `ValidatingAdmissionPolicyBinding`. Os papéis só são verificados pela API, e quem pode editar o spec de uma Application pode mudar o que ela implanta.

## OIDC

Adicione um provedor de identidade ao lado das senhas, ou no lugar delas:

```
--oidc-issuer=https://idp.example.com
--oidc-client-id=proacd
--oidc-groups-claim=groups
--admin-groups=platform-admins
```

Um ID token precisa ter sido emitido para o client ID, pelo emissor, e não estar expirado. Os grupos do token são comparados com os papéis dos projetos, como os de um `User`.
