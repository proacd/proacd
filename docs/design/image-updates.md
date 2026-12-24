# Desenho: atualização automática de imagens

Status: proposta, nada implementado.

## Problema

Hoje o CI publica a imagem e alguém precisa editar a tag no Git para o pipeline começar. Queremos que o ProaCD perceba a versão nova e faça essa primeira edição sozinho.

## Princípios

1. **O Git continua sendo a fonte da verdade.** A atualização é um commit (ou pull request). Nada é alterado direto no cluster.
2. **Não é um segundo sistema de promoção.** Só a primeira etapa é escrita. Saúde, aprovação, espera e pausa continuam valendo para as seguintes.
3. **Previsível.** Só entram as tags que o usuário aceitou, e toda escrita diz de onde veio.

## API

Um campo novo no `Pipeline`, sem CRD novo:

```yaml
spec:
  layout: Directory
  files: [image.yaml]
  images:
    - name: api                          # identifica no status e nos commits
      repository: registry.example.com/shop/api
      secretRef: {name: registry-auth}   # opcional, Secret dockerconfigjson do namespace do pipeline
      policy:
        semver: ">=1.0.0 <2.0.0"         # ou pattern, nunca os dois
        # pattern: '^main-(\d+)$'        # vence o maior número capturado
      write:
        file: image.yaml                 # relativo ao path da primeira etapa
        key: image.tag
        value: Tag                       # Tag | Image (repositório:tag) | Digest
  imageCheckInterval: 2m                 # mínimo 1m
  stages: [...]
```

`write.key` é um caminho dentro do YAML. Para um patch de Kustomize, aceita seletor de lista: `spec.template.spec.containers[name=api].image` com `value: Image`. No layout `File`, `write.file` é omitido: o arquivo é o `path` da primeira etapa.

### Como escolher a tag

| Política | Comportamento |
| --- | --- |
| `semver` | A maior versão dentro da faixa. Pré-releases só entram se a faixa as citar. |
| `pattern` | Expressão regular com um grupo numérico (número de build ou data). Vence o maior. |

Não há política "a mais recente por data" na primeira versão: descobrir a data exige baixar os metadados de cada tag, o que é lento e esbarra nos limites do registry. `latest` é recusada, porque não diz o que mudou e não permite voltar.

### Registry privado

A credencial é do **registry de imagens**, separada da do repositório Git.

- **Na interface**, o formulário pede **usuário** e **senha ou token**. O hub grava um Secret `kubernetes.io/dockerconfigjson` no namespace do projeto e preenche o `secretRef`. A senha nunca é devolvida: o campo só informa que há uma salva, e permite trocar ou remover, como já acontece com o token de pull request.
- **Por manifesto**, o Secret é criado com `kubectl create secret docker-registry` e referenciado em `secretRef`.
- **Sem `secretRef`**, o acesso é anônimo, para imagens públicas.
- A credencial só é enviada ao servidor do `repository` configurado.
- Recomendamos um token só de leitura: no GitHub com `read:packages`, no GitLab com `read_registry`, no Docker Hub um access token "Read-only".

Credencial recusada aparece no status da imagem como `message`, sem interromper as promoções.

### Status

```yaml
status:
  images:
    - name: api
      latest: "1.5.0"        # melhor tag encontrada
      written: "1.5.0"       # última que o ProaCD gravou
      checkedAt: "..."
      message: ""
```

## Fluxo

1. A cada `imageCheckInterval`, o controller lista as tags do repositório e aplica a política.
2. Compara a escolhida com `status.images[].written` e com o valor no arquivo.
3. Se há versão nova, edita só a chave indicada, preservando comentários e formatação.
4. Faz o commit (ou abre o pull request, seguindo a `strategy` do pipeline):

   ```
   Update api to 1.5.0 in dev

   Image: registry.example.com/shop/api:1.5.0@sha256:...
   ```

5. A partir daí o fluxo atual assume: a aplicação de dev sincroniza e o pipeline promove.

Várias imagens que mudam na mesma verificação entram em **um** commit.

## Regras que evitam surpresa

- **Não desfaz um revert.** Se alguém reverter o commit no Git, a melhor tag continua igual à `written`, e o ProaCD não grava de novo. Só uma tag ainda mais nova é gravada.
- **Nunca rebaixa** a versão que está no arquivo (política `semver`).
- **Pipeline pausado não escreve.**
- **Falha não escreve nada.** Registry fora do ar, credencial errada ou chave inexistente viram mensagem no status, e o resto do pipeline continua funcionando.

**Comportamento a documentar:** uma versão nova em dev substitui a que esperava em prod. A aprovação pendente deixa de valer e o `promoteAfter` recomeça. Em um time que publica várias vezes por dia, uma espera longa pode nunca terminar.

## Segurança

Quem consegue publicar no registry passa a conseguir fazer deploy. Por isso:

- A documentação recomenda aprovação antes de produção e uma faixa de tags restrita.
- O `Project` ganha `allowedImages` (padrões como `ghcr.io/acme/*`). Sem isso, um administrador de projeto poderia fazer o hub acessar qualquer endereço de rede.
- A credencial do registry é só de leitura e fica em um Secret do namespace do projeto.
- Só quem administra o projeto configura `images`, como o resto do pipeline.

## Implementação

| Peça | Escolha |
| --- | --- |
| Cliente OCI | `oras.land/oras-go/v2`, que já está na árvore de dependências |
| Versões | `github.com/Masterminds/semver/v3`, que também já está |
| Edição de YAML | pacote novo `internal/imageupdate`, preservando comentários |
| Onde roda | no `PipelineReconciler`, antes de avaliar as etapas |

Também muda: CRD (e o **chart**, que é atualizado à mão), API REST, formulário do pipeline na interface, `proa pipeline get` e o guia nos três idiomas.

## Entregas

1. **Núcleo:** políticas `semver` e `pattern`, escrita com `Commit`, registries OCI públicos e privados (usuário e senha ou token), status. Por manifesto e com os campos de usuário e senha no formulário do pipeline.
2. **Uso:** pull request. (`allowedImages`, o formulário e a página de documentação entraram na entrega 1.)
3. **Depois:** webhook de registry, autenticação de nuvem (ECR, GAR, ACR), política por digest para tags móveis.

## Documentação no site

A feature ganha uma **página própria**, "Atualização automática de imagens", em inglês, português e espanhol, com abas de interface e de manifesto. Faz parte da primeira entrega: ela não termina sem a página, e a página só é publicada junto com a versão que contém a feature.

Conteúdo:

- o que ela faz, com o caminho completo do CI até a produção;
- passo a passo para imagem pública e privada, com a criação do token só de leitura em GitHub, GitLab e Docker Hub;
- as políticas de tag (`semver` e `pattern`), com exemplos;
- exemplos com Kustomize e com Helm;
- o que acontece em um revert, com o pipeline pausado e com uma versão nova enquanto outra espera aprovação;
- segurança e solução de problemas, pelas mensagens do status.

O guia de pipelines ganha um link para ela.

## Perguntas em aberto

1. A verificação deve ter um botão "verificar agora" na interface?
2. `allowedImages` vazio significa "nenhuma" (mais seguro) ou "qualquer uma"? Proposta: nenhuma.
3. Precisamos gravar `Image` e `Digest` já na primeira entrega, ou só `Tag`?
