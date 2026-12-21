# avantpro-prospecta

Monorepo do Prospecta: API em Go, inbox em React, contrato em `packages/contracts`.

Decisões de arquitetura, processo de negócio e padrões vivem no repositório
[avantpro-architecture](https://github.com/rafabene/avantpro-architecture). Aqui fica
código.

## Estrutura

```text
apps/api/            # Go 1.27 + Echo + pgx; serve o front embutido em produção
apps/web/            # React + Vite + TS
packages/contracts/  # OpenAPI: fonte da verdade dos tipos
tools/               # config de geração de código
```

Em produção é **um binário**: `make build` compila o front e embute o `dist` na API, numa
origem só. Em desenvolvimento o Vite roda separado, com proxy para `/api`.

## Como rodar

```bash
make setup          # dependências, .env e hooks
make dev            # banco + API + front; Ctrl-C encerra os três
```

Em desenvolvimento o front responde em `http://localhost:5173` (Vite, com proxy para a API)
e a API em `http://localhost:8080`. `make help` lista todos os alvos.

Configuração não tem default no código: o valor de desenvolvimento está no
`.env.example`. Para saber o que cada variável aceita e o que está em uso:

```bash
make config-help    # contrato das variáveis
make config-check   # valida o ambiente atual
```

## Documentação da API

A spec servida é a mesma que gera o código, então não tem como divergir do contrato:

| Rota | O que é |
| --- | --- |
| `GET /api/openapi.json` | OpenAPI 3.1 embutida no binário; importe no Postman/Insomnia ou na IDE |
| `GET /api/docs` | visualizador Swagger UI vendorizado, **só com `ENVIRONMENT=development`** |

```bash
make run            # API em :8080
open http://localhost:8080/api/docs
```

Em produção o visualizador não é registrado (404): schema exposto é mapa para quem procura
rota esquecida. O bundle vendorizado (`apps/api/internal/docs/swagger-ui/`) tem versão fixa
e sobe por PR, sem CDN.

## Geração de código

O contrato é a fonte da verdade:

```bash
make generate       # oapi-codegen (Go) + openapi-typescript (TS)
```

Rodar `make generate` depois de mudar `packages/contracts/openapi.yaml` e commitar o
resultado — a CI falha se contrato e código gerado divergirem.

## Testes

```bash
make test               # unitário (API e front)
make test-integration   # Postgres em container descartável (testcontainers)
make test-e2e           # Playwright UI: fica aberto para rodar e inspecionar (requer Docker)
make test-e2e-headless  # o mesmo, sem browser: é o que a CI roda
make migrate-up         # aplica migrações embutidas
make migrate-down       # reverte a última
```

## Hooks

```bash
make setup
```

Passo obrigatório depois de clonar: sem ele nenhum hook roda. Pre-commit roda format, lint
do que está staged e secret scan; detalhes e demais convenções para quem trabalha no repo
estão em [`AGENTS.md`](AGENTS.md). Regras em `standards/git-workflow.md` do repositório de
arquitetura.

## Convenções

- Commit e título de PR: Conventional Commits (`feat(escopo): ...`), porque o release-it
  gera versão e changelog a partir deles.
- Identificadores, rotas e campos em **português, ASCII, sem acento**.
- Nenhum segredo no repositório: `.env` é local, `.env.example` é o contrato.
