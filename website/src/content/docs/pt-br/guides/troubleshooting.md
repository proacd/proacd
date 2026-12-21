---
title: Solução de problemas
description: "O que verificar quando algo não funciona."
sidebar:
  order: 10
---

| O que você vê | O que verificar |
| --- | --- |
| O Deployment nunca fica pronto | `kubectl -n proacd-system logs deploy/proacd-controller-manager`, e se a imagem pode ser baixada. |
| `admin-password` não existe | O hub só o cria quando ainda não há nenhum `User`: liste com `kubectl -n proacd-system get users`. |
| O login diz que a senha está errada | Leia a senha de novo do Secret. Depois de cinco erros o hub faz você esperar um minuto. |
| Um cluster continua `Disconnected` | O log do agente, e se o endereço do hub dele chega à porta 8090 do hub pelo seu ingress, com TLS e websockets permitidos. |
| Uma aplicação está `Unknown` | As condições dizem por quê: `RepositoryNotFound`, `FetchFailed`, `ClusterUnavailable`. Rode `proa app get NOME`. |
| `ProjectDenied` | O projeto não permite o repositório, o cluster ou o namespace. Adicione-o ao projeto. |
| "Secret does not exist" ao salvar um repositório | O Secret pode demorar um instante para ser criado; o hub tenta algumas vezes antes de dizer isso. |
| Uma aprovação ou sincronização manual é rejeitada | É a política de admissão trabalhando. Use a interface, `proa pipeline approve` ou `proa app sync`. |
| Um pull request não é aberto | O repositório precisa de `provider` definido e de um token que possa enviar branches e abrir pull requests, no repositório ou no pipeline (`PullRequestTokenNotFound`). |
| Um push não aparece na hora | Sem webhook o hub consulta a cada 3 minutos. Veja [Repositórios](/pt-br/guides/repositories/). |
| Habilitar secrets responde com conflito | Um operator instalado por outra pessoa nunca é assumido, ou o cluster não pode ser acessado. |
| `spec.source.repository: Required value` | Os CRDs do cluster são mais antigos que o hub. Aplique de novo os CRDs da nova versão. |
