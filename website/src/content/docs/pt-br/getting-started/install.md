---
title: Instalando o ProaCD
description: "Requisitos, instalação, primeiro login e como expor o hub."
sidebar:
  order: 2
---

O ProaCD tem uma parte que você instala em um cluster, o **hub**, e duas que você adiciona quando precisar: a linha de comando `proa` e um **agente** em cada outro cluster para onde você quer fazer deploy.

## Antes de começar

- Um cluster Kubernetes para rodar o hub, versão **1.30 ou superior**. A instalação usa `ValidatingAdmissionPolicy` para impedir que qualquer pessoa, exceto o hub, aprove uma promoção ou inicie uma sincronização editando recursos à mão.
- `kubectl` com um contexto de cluster-admin desse cluster: a instalação cria CRDs, cluster roles e políticas de admissão.
- Acesso de saída do hub aos seus servidores Git. Os clusters de trabalho só precisam de acesso de saída ao hub.

## Instalar o hub

Aplique o manifesto de uma versão. Ele cria o namespace `proacd-system` e tudo de que o hub precisa:

```bash
kubectl apply -f https://github.com/proacd/proacd/releases/latest/download/proacd-install.yaml
kubectl -n proacd-system rollout status deploy/proacd-controller-manager
```

Use o manifesto de uma versão específica (`.../releases/download/v1.10.0/proacd-install.yaml`) em tudo que importa, para que atualizar seja uma decisão e não uma surpresa. As imagens são publicadas no GitHub Container Registry (`ghcr.io/proacd/proacd`, `ghcr.io/proacd/proacd-agent`) e no Docker Hub (`proacd/proacd`, `proacd/proacd-agent`), para linux/amd64 e linux/arm64.

### Com Helm

O chart é um artefato OCI e instala o mesmo que o manifesto (CRDs, RBAC, o hub, seu Service e as políticas de admissão):

```bash
helm install proacd oci://ghcr.io/proacd/charts/proacd --version 1.10.0 \
  --namespace proacd-system --create-namespace
```

As configurações estão no `values.yaml` (`helm show values oci://ghcr.io/proacd/charts/proacd`): a imagem (`manager.image.repository`, por exemplo `docker.io/proacd/proacd` para baixar do Docker Hub), as flags do hub (`manager.args`), os recursos e `admissionPolicies.enabled`. Atualize com `helm upgrade` e a nova `--version`. Os CRDs são mantidos ao desinstalar a release.

### A partir do código-fonte

Para rodar a sua própria build, envie uma imagem a um registry que o cluster consiga acessar e gere o manifesto para ela:

```bash
make docker-build docker-push IMG=registry.example.com/proacd:dev
make build-installer IMG=registry.example.com/proacd:dev   # escreve dist/install.yaml
kubectl apply -f dist/install.yaml
```

Em um cluster kind, `kind load docker-image <imagem> --name <cluster>` substitui o push.

### Experimente no seu computador

Para desenvolver ou testar o ProaCD sem instalá-lo em um cluster, `hack/dev-local.sh up` cria um cluster kind só com os CRDs; depois rode o hub e a interface localmente:

```bash
hack/dev-local.sh up
go run ./cmd/main.go --leader-elect=false       # o hub, em :8082
cd web && yarn install && yarn dev              # a interface, com hot reload
```

## Entrar pela primeira vez

A primeira inicialização cria um usuário chamado `admin`, no grupo `proacd-admins`, com uma senha aleatória. Leia-a do cluster e abra a interface:

```bash
kubectl -n proacd-system get secret admin-password -o jsonpath='{.data.password}' | base64 -d; echo
kubectl -n proacd-system port-forward svc/proacd-hub 8082:8082
```

Com o CLI, numa máquina cujo kubeconfig aponte para esse cluster, `proa admin password` faz o mesmo, sem fazer login.

Abra <http://localhost:8082> e entre como `admin`. A primeira coisa a fazer é criar o seu próprio usuário (**Users → New user**, em um grupo de administradores) e depois trocar ou excluir a senha do `admin`. O usuário `admin` só é criado quando o hub **não encontra nenhum usuário**, então excluí-lo depois não o traz de volta.

## Instalar a linha de comando `proa`

Com Homebrew (macOS e Linux): `brew install proacd/tap/proa`. Ou baixe o arquivo para o seu sistema na página da versão (`proa_<versão>_<so>_<arquitetura>`), confira com o `SHA256SUMS` e coloque o `proa` no seu `PATH`. Ou compile com `go build -o proa ./cmd/proa`. Depois:

```bash
proa login --server http://localhost:8082 --username admin
proa whoami
```

## Acessar o hub de fora

O Service `proacd-hub` tem duas portas. `api` (8082) serve a interface, a API REST e a CLI; `agent` (8090) é onde os agentes se conectam, no caminho `/connect`. As duas são HTTP puro, então coloque TLS na frente: senhas, tokens de sessão e tokens de agentes trafegam nas requisições.

Com o chart Helm, ligue os Ingress nos values. Os dois vêm desligados:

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
agentIngress:           # só para clusters diferentes do cluster do hub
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

Os agentes mantêm um websocket aberto, então o controller não pode fechar cedo as conexões ociosas: as duas anotações `proxy-*-timeout` resolvem isso no ingress-nginx.

Sem Helm, crie o Ingress você mesmo. Um exemplo com ingress-nginx e cert-manager (adapte a classe, o emissor e os nomes de host):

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

Os agentes então usam `https://agents.proacd.example.com/connect` como endereço do hub. Como alternativa, o próprio hub pode terminar o TLS dos agentes, com `--agent-cert-file` e `--agent-key-file`.

## Atualizar

Aplique o manifesto da nova versão sobre o antigo e espere o rollout. Os CRDs são atualizados pelo mesmo `kubectl apply`. Leia antes as notas da versão: enquanto o ProaCD for `v1alpha1`, uma versão pode mudar um recurso.

```bash
kubectl apply -f https://github.com/proacd/proacd/releases/download/<versão>/proacd-install.yaml
kubectl -n proacd-system rollout status deploy/proacd-controller-manager
```

As edições que você fez no Deployment com `kubectl edit` são sobrescritas quando o novo manifesto define os mesmos campos. Mantenha-as em um overlay do kustomize.

## Desinstalar

1. Exclua primeiro os recursos `Application`. Uma aplicação com `deletionPolicy: Delete` mantém o finalizer até o hub ter excluído o que implantou, o que exige que o hub e o cluster estejam funcionando.
2. Depois remova o hub. Isso exclui os CRDs e, com eles, **todos** os recursos do ProaCD, inclusive os usuários:

   ```bash
   kubectl delete -f https://github.com/proacd/proacd/releases/download/<versão>/proacd-install.yaml
   ```

## Backup

Tudo o que o hub sabe está no Kubernetes: os recursos acima e os Secrets em `proacd-system` (senhas de usuários, a chave de sessão `proacd-session-key`, tokens de agentes). Faça backup desse namespace e dos namespaces `proj-*` que guardam os ambientes, pipelines e aplicações de cada projeto, com a ferramenta que você já usa. Perder só o `proacd-session-key` apenas desconecta todo mundo.
