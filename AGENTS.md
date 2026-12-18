# AGENTS.md

Orientações para agentes e pessoas que trabalham neste repositório.

As decisões, o processo de negócio e os padrões vivem no repositório
[avantpro-architecture](https://github.com/rafabene/avantpro-architecture). Aqui fica
código. Se este arquivo divergir de um padrão de lá, o padrão vence — e o conflito deve
ser apontado, não resolvido em silêncio.

## Primeiro passo depois de clonar

```bash
make setup
```

`setup` baixa dependências, cria `.env` a partir de `.env.example` (só se não existir) e
roda `lefthook install`. Sem os hooks, **nenhum hook roda** e o `lefthook.yml` vira
decoração. O comando é idempotente: rode de novo depois de mexer no `lefthook.yml` ou
quando desconfiar:

```bash
make setup
head -3 .git/hooks/pre-commit   # deve mencionar lefthook; vazio ou ausente = não instalado
```

O `lefthook install` escreve em `.git/hooks`, então `git config --get core.hooksPath`
continuar vazio é o esperado — não use isso como verificação.

O que os hooks fazem:

| Hook | Efeito |
| --- | --- |
| `pre-commit` | `gofmt`, `go vet`, `eslint --fix` no que está staged e secret scan |
| `commit-msg` | bloqueia mensagem fora do Conventional Commits |
| `pre-push` | testes unitários da API |

O secret scan usa `gitleaks protect --staged`. Sem `gitleaks` instalado ele **pula** com
aviso — instale a ferramenta, porque a alternativa é depender só da CI.

Hook é conveniência local; **a garantia é a CI**. Nunca considere um commit validado
porque o hook passou, e nunca conte com o hook para pegar um erro seu.

## Estrutura

```text
apps/api/            # Go 1.27 + Echo + pgx
apps/web/            # React + Vite + TS
packages/contracts/  # OpenAPI: fonte da verdade dos tipos
tools/               # config de geração de código
```

## Comandos

```bash
make help             # lista tudo, com os requisitos da máquina
make setup            # dependências, .env e hooks
make dev              # banco + API + front (Vite com proxy), Ctrl-C encerra os três
make generate         # oapi-codegen (Go) + openapi-typescript (TS)
make generate-check   # falha se o gerado divergir do contrato
make format           # escreve formatação e corrige lint
make lint             # vet, gofmt, eslint, tsc (não escreve)
make test             # unitário
make test-integration # testcontainers, requer Docker rodando
make build            # binário único com o front embutido (apps/api/bin/prospecta)
make start            # roda o binário de build
make run / make web   # só a API ou só o front, para depurar um lado
make db-up / db-down  # Postgres local
make db-reset         # recria o banco local do zero (apaga os dados locais)
```

`make help` é a lista autoritativa; se um alvo citado aqui não existir, corrija este
arquivo.

## Front embutido

Em produção o front não é servido por outro processo: o `dist` do `apps/web` é embutido no
binário da API com `go:embed` ([ADR-020](../avantpro-architecture/products/prospecta/adr/020-front-embutido-no-binario.md)).
Duas consequências para quem mexe aqui:

- `apps/api/internal/webui/dist/` só tem `.gitkeep` no repositório. O conteúdo é gerado por
  `make build` e **não** é versionado. `go build` com o placeholder compila, mas o binário
  responde 404 em toda tela — por isso a validação é `make build`.
- O fallback da SPA nunca responde por `/api`, `/health` ou `/webhooks`: rota de API errada
  precisa dar 404 de API, não HTML 200.

## Contrato primeiro

`packages/contracts/openapi.yaml` é a fonte da verdade. Mudou o contrato:

1. rode `make generate`;
2. commite `apps/api/internal/api/oapi.gen.go` e `apps/web/src/api/schema.d.ts` junto.

O job `contrato` da CI roda `make generate` e falha se o gerado divergir do contrato.
Nunca edite o código gerado à mão.

## Convenções

- Identificadores, rotas, campos e enums em **português, ASCII, sem acento**.
- Commit e título de PR em Conventional Commits (`feat(escopo): ...`): o release-it gera
  versão e changelog a partir deles.
- Commits assinados. Sem `Co-Authored-By` e sem atribuição de ferramenta/IA.
- Nenhum segredo no repositório: `.env` é local, `.env.example` é o contrato.
- Nenhum dado do cliente no código — nome de escola, endereço e preço são placeholders.

## Testes

Unitário é o que a CI roda em todo PR. Integração exige Docker e cobre banco e
repositórios; e2e (Playwright) exige a API de pé. Teste de integração nunca é substituto
do unitário, e vice-versa.

## Fluxo

- Não faça commit nem push sem pedido explícito.
- Antes de apagar arquivo, pasta ou dado, mostre o que sai e espere confirmação.
- Branch `<TICKET>-descricao-curta` ou, sem ticket, `tipo/descricao-curta`; PR contra
  `main`, squash no merge, título da PR no padrão de commit.
