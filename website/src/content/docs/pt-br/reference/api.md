---
title: API REST
description: "As chamadas por trás da interface e da CLI."
sidebar:
  order: 2
---

A interface e a CLI usam a API REST do hub, servida em `--api-bind-address` (padrão `:8082`) no mesmo endereço da interface. Sirva com TLS: o token trafega em um cabeçalho.

## Autenticação

Envie `Authorization: Bearer <token>`. O token é o **token de sessão** de um usuário com senha, ou um **ID token OIDC** emitido para o cliente configurado, pelo emissor configurado, e não expirado.

`POST /api/v1/login` com `{"username": "...", "password": "..."}` responde com um token de sessão. Ela e `GET /api/v1/config` (que diz aos clientes qual provedor de identidade usar e se senhas são aceitas) são as únicas chamadas que não precisam de token. Os webhooks do Git têm autenticação própria, veja abaixo.

## Chamadas

Nomes entre chaves são parâmetros de caminho. `{ns}` é o namespace do recurso: o do hub para projetos, repositórios, clusters e usuários, e `proj-<projeto>` para ambientes, pipelines e aplicações. `GET /api/v1/me` devolve `hubNamespace` e `projectNamespacePrefix`.

### Leitura

| Chamada | Devolve |
| --- | --- |
| `GET /api/v1/me` | quem chama e as permissões por projeto |
| `GET /api/v1/applications`, `/pipelines`, `/clusters`, `/projects`, `/environments` | o que quem chama pode ver |
| `GET /api/v1/namespaces/{ns}/applications/{name}` | uma aplicação; um pipeline está em `.../pipelines/{name}` |
| `GET /api/v1/namespaces/{ns}/applications/{name}/tree` | os objetos vivos da aplicação como árvore com saúde; `502` quando o cluster não pode ser acessado |
| `GET /api/v1/repositories` | repositórios (endereço, host, acessível, aplicações que o usam, nunca as credenciais), para administradores |
| `GET /api/v1/users`, `/groups` | usuários (nunca senhas) e grupos, para administradores |

Um recurso que quem chama não pode ver responde `404`.

### Ações

| Chamada | Exige |
| --- | --- |
| `POST .../applications/{name}/sync` | `sync` em um dos ambientes da aplicação |
| `POST .../pipelines/{name}/stages/{stage}/approve` com `{"proposal": "<id>"}` | `approve` no ambiente da etapa e um grupo do `approval.groups` dela quando houver algum |
| `POST .../pipelines/{name}/stages/{stage}/promote` com `{"proposal": "<id>"}` | `promote` no ambiente; pula uma espera |
| `POST .../pipelines/{name}/pause` com `{"paused": true}` | `promote` no projeto todo |

### Gerenciamento

Administradores de um projeto (ou do hub) gerenciam suas aplicações, ambientes e pipelines com `POST {ns}/applications` (e `environments`, `pipelines`) com `{"name": ..., "spec": ...}`, `PUT .../{name}` com `{"spec": ..., "resourceVersion": ...}` e `DELETE .../{name}`. O hub verifica o que um formulário não consegue: que o repositório, o cluster e o namespace existem e o projeto os permite, e que o projeto de um recurso nunca muda.

Só administradores do hub gerenciam usuários, grupos, repositórios e destinos de projetos, repositórios e add-ons:

- `POST|PUT|DELETE /api/v1/users`, `POST /api/v1/users/{name}/password`
- `PUT|DELETE /api/v1/groups/{name}`
- `POST|PUT|DELETE /api/v1/namespaces/{ns}/projects`
- `POST|PUT|DELETE /api/v1/namespaces/{ns}/repositories`, com `credentials` (`username`, `token`, `password`, `sshPrivateKey`, `passphrase`, `knownHosts`) guardadas em um Secret e `removeCredentials` para limpá-las
- `POST|DELETE /api/v1/namespaces/{ns}/repositories/{name}/webhook`
- `GET|POST /api/v1/ssh-keys` e `PUT|DELETE /api/v1/ssh-keys/{name}`, para administradores: chaves SSH compartilhadas por repositórios (`privateKey`, `passphrase`, `knownHosts`). A chave privada nunca é devolvida. Um repositório usa uma delas com `spec.sshKey`
- `POST|DELETE /api/v1/clusters/{name}/addons/external-secrets`

O corpo de um pipeline também pode levar `pullRequestToken` e `removePullRequestToken`. Tokens, senhas e chaves só são escritos: nenhuma chamada os devolve.

## Webhooks

`POST /api/v1/webhooks/{namespace}/{repository}` não exige login. Ela verifica a assinatura (`X-Hub-Signature-256`) ou o token (`X-Gitlab-Token`) contra o segredo do webhook do repositório. Pushes atualizam o que usa o repositório; pings e outros eventos são respondidos e ignorados. Veja [Repositórios](/pt-br/guides/repositories/#webhooks-veja-um-push-na-hora).
