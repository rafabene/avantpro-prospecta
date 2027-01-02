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

`setup` baixa dependências, cria `.env` a partir de `.env.example` (só se não existir), roda
`lefthook install` e valida a configuração com `config-check`. Sem os hooks, **nenhum hook roda** e o `lefthook.yml` vira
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
| `pre-push` | testes unitários da API e recusa de push com commit sem assinatura |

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

## Alvos do Makefile

O Makefile é a interface de execução: **a CI chama alvo, nunca comando cru**
(`standards/makefile.md` do repositório de arquitetura). Use `make help` para a lista com
os requisitos da máquina; esta tabela explica **quando** usar cada alvo.

| Alvo | Quando usar |
| --- | --- |
| `help` | dúvida sobre o que existe; é o alvo default |
| `setup` | uma vez por clone: dependências, `.env` a partir do exemplo, hooks e `config-check` |
| `dev` | dia a dia: banco **migrado**, API com recarregamento (`air`), Vite e **provedor falso** juntos; `Ctrl-C` encerra os quatro |
| `config-check` | antes de culpar o código: valida a configuração do ambiente atual |
| `config-help` | não sabe o que uma variável aceita, ou qual valor está em uso: imprime o contrato |
| `web-build` | só o build do front, sem gerar binário: depurar bundle ou embutir à mão |
| `build` | binário único com o front embutido (`apps/api/bin/prospecta`) |
| `start` | roda o binário de `build`, como em produção |
| `generate` | mudou `packages/contracts/openapi.yaml` |
| `generate-check` | antes do PR, para provar que o gerado está em dia |
| `format` | escreve formatação e corrige lint |
| `lint` | API, front e contrato, sem escrever; é o que a CI roda |
| `test` | unitário de todos os apps; sem Docker, sem rede |
| `test-integration` | testcontainers, requer Docker rodando |
| `test-e2e` | jornada no navegador no **Playwright UI**: abre e fica esperando você rodar e inspecionar; banco em container próprio (testcontainers) |
| `test-e2e-headless` | o mesmo, sem browser: é o que a CI roda |
| `run` / `web` | só a API (com recarga) ou só o front, para depurar um lado |
| `db-up` / `db-down` | Postgres local |
| `migrate-up` | aplica as migrações embutidas no banco |
| `migrate-down` | reverte a última migração |
| `migrate-status` | mostra versão aplicada e pendentes |
| `user-create` / `user-reset` | criar o primeiro usuário, ou reemitir a senha de quem já existe |
| `db-seed` | quer ver as telas com dado dentro: cria conversas de exemplo no banco local, pelo caminho de escrita do produto (só em `development`) e deixa **algumas com a janela fechada** (fecha no provedor falso, quando ele está de pé) — são as que abrem o compositor no modo template |
| `db-reset` | recria o banco local do zero (**apaga os dados locais**) |
| `clean` | remove binário e build do front; preserva `.gitkeep` e `node_modules` |

Regras que valem para esta tabela:

- `make help` é a lista autoritativa; alvo novo entra aqui e no `help` no mesmo PR.
- Alvo com sufixo `-check` **falha** e é o que a CI usa; alvo `-help` **relata** e retorna 0,
  mesmo com ambiente inválido.
- Alvo que precisa de Docker ou `.env` falha com mensagem dizendo o que falta.

## Front embutido

Em produção o front não é servido por outro processo: o `dist` do `apps/web` é embutido no
binário da API com `go:embed` ([ADR-020](../avantpro-architecture/products/prospecta/adr/020-front-embutido-no-binario.md)).
Duas consequências para quem mexe aqui:

- `apps/api/internal/webui/dist/` só tem `.gitkeep` no repositório. O conteúdo é gerado por
  `make build` e **não** é versionado. `go build` com o placeholder compila, mas o binário
  responde 404 em toda tela — por isso a validação é `make build`.
- O fallback da SPA nunca responde por `/api`, `/health` ou `/webhooks`: rota de API errada
  precisa dar 404 de API, não HTML 200.

## Documentação da API

- `GET /api/openapi.json` serve a spec embutida (mesma que gera o código) — **registrado só
  com `ENVIRONMENT=development`**, como o visualizador: em produção, servir a spec é
  entregar o inventário de rotas de graça.
- `GET /api/docs` serve o Swagger UI vendorizado, **registrado só com
  `ENVIRONMENT=development`**.
- O bundle em `apps/api/internal/docs/swagger-ui/` é vendorizado e tem versão fixa
  (`docs.VersaoSwagger`): atualizar é PR, nunca CDN. Junto vai o `LICENSE` (Apache 2.0).
- Rota de docs que comece fora de `/api` cai no fallback da SPA e devolve `index.html` em
  vez de documentação.

## Contrato primeiro

`packages/contracts/openapi.yaml` é a fonte da verdade. Mudou o contrato:

1. rode `make generate`;
2. commite `apps/api/internal/api/oapi.gen.go` e `apps/web/src/api/schema.d.ts` junto.

O job `spec` da CI roda `make generate-check` e falha se o gerado divergir do contrato.
Nunca edite o código gerado à mão.

## Configuração

Não existe default no código: variável ausente derruba a subida com todos os erros juntos
(ADR-022). O valor de desenvolvimento vive no `.env.example`, e o contrato de cada variável
vive em `apps/api/internal/config/spec.go`.

- variável nova entra em `spec.go` **e** no `.env.example` no mesmo PR;
- `make config-help` mostra o que cada variável aceita, o valor do exemplo e o valor em uso;
- `make config-check` valida o ambiente; a CI roda o mesmo alvo contra um `.env` copiado do
  exemplo;
- segredo nunca aparece: no help vira `***`, e no `.env.example` fica vazio;
- segredo local se gera com `openssl rand -hex 32` e vai **só** para o `.env`; segredo de
  homologação e produção vem do secret store, nunca de comando na máquina.

## Convenções

- Identificadores, rotas, campos e enums em **português, ASCII, sem acento**.
- Commit e título de PR em Conventional Commits (`feat(escopo): ...`): o release-it gera
  versão e changelog a partir deles.
- Commits assinados. Sem `Co-Authored-By` e sem atribuição de ferramenta/IA.
- Nenhum segredo no repositório: `.env` é local, `.env.example` é o contrato.
- Nenhum dado do cliente no código — nome de escola, endereço e preço são placeholders.

## Banco e migrações

- Migrações são **SQL, embutidas no binário** (`apps/api/internal/store/migrations`,
  `go:embed`) e rodadas por `apps/api/cmd/migrate` com [goose](https://github.com/pressly/goose).
- Forward-only, numeradas (`0001_cria_contato.sql`), uma por PR, nunca editadas depois de
  aplicadas (padrão `dados-e-migracoes.md`).
- Enquanto não existe banco fora das máquinas de desenvolvimento, as migrações são unificadas em
  `0001_esquema_inicial.sql`, e essa migração pode ser **reescrita** (correção, seed, dado do
  piloto). A unificação exige que o esquema resultante seja **idêntico** ao das migrações que ela
  substitui, e a reescrita exige recriar o banco local com `make db-reset`: o goose só olha o
  número da versão e não reaplica nada sozinho. O primeiro banco fora do desenvolvimento encerra a
  exceção.
- O diretório pode começar vazio: `up`/`down` sem migração é no-op e imprime "nenhuma
  migração embutida". A primeira migração entra com a primeira tabela.
- `make test-integration` sobe **Postgres em container descartável** (testcontainers) e prova
  `up` → `down` → tabela sumiu, com migração de fixture — a ferramenta é testada sem
  inventar tabela de negócio.
- O container é **um para o pacote** (`TestMain`), e cada teste ganha um banco **novo e vazio**
  dentro dele, criado do nome do teste: o isolamento passa a ser por banco, e o container deixa de
  ser subido uma vez por teste (a suíte do `store` caiu de ~30 s para ~5 s; todo teste levava ~1,1 s
  qualquer que fosse o corpo). Banco novo é o mesmo que container novo para quem escreve o teste:
  ele recebe um banco vazio e aplica as migrações nele.
- O alvo desabilita o reaper do testcontainers (`TESTCONTAINERS_RYUK_DISABLED=true`): Ryuk
  não funciona no Podman deste ambiente, e o teste termina o container por conta própria — é o
  `TestMain`, com terminação explícita.

## Testes

Unitário é o que a CI roda em todo PR. Integração exige Docker e cobre banco e
repositórios; e2e (Playwright) exige a API de pé. Teste de integração nunca é substituto
do unitário, e vice-versa.

## e2e

- `make test-e2e` sobe a stack inteira: o `globalSetup` sobe o Postgres em **container próprio**
  (testcontainers, porta fixa 5433) e roda `make migrate-up` nele; depois o Playwright inicia
  API e Vite. O banco do `make dev` não é tocado.
- São dois alvos: `test-e2e` abre o **Playwright UI** — fica aberto esperando você escolher,
  rodar e inspecionar — e `test-e2e-headless` roda sem browser, que é o que a CI executa.
  Encerrar o UI é `Ctrl-C`, e o teardown derruba o container. Os dois põem o
  `TESTCONTAINERS_RYUK_DISABLED=true` de que o `npx playwright test` cru precisa no Podman
  (sem ele, o container não sobe).
- O teste **falha** se qualquer peça faltar — era o defeito do smoke anterior, que passava
  com a API desligada.
- Banco recriado a cada execução (container novo e `make migrate-up`), e o setup **não cria
  usuário**: cada teste cria a própria massa.
- **O envio precisa de um provedor que aceite**: o `cmd/provedor-falso` responde catálogo, janela e
  envio, e o `WA_BASE_URL` do ambiente do e2e aponta para ele. Sem isso, todo envio bateria na rede
  de verdade e falharia. Em desenvolvimento quem o sobe é o `make dev`, na mesma porta do e2e; quem
  quiser o falso **sozinho** (para ler o log dele limpo, ou apontar outro processo para ele) roda o
  próprio comando, `go run ./cmd/provedor-falso`.
- **Como cada teste é independente**: o usuário nasce pelo caminho de operação
  (`go run ./cmd/useradd`, com o DSN do e2e — veja `e2e/usuario.ts`), com e-mail próprio, e a sessão
  de admin sai daí. O comando é chamado **direto**, e não pelo alvo `make user-create`: o alvo
  arrasta `db-up` (o Postgres de desenvolvimento, que nenhum teste usa), e com a suíte em paralelo
  isso vira uma corrida de `docker compose up`. Sem isso, um usuário compartilhado amarraria a
  suíte à ordem: a senha temporária deixa de valer no primeiro acesso, e um caso dependeria do que o
  anterior fez.
- A suíte roda com `workers: 4`, e o paralelismo é **por arquivo**: dentro de cada arquivo a ordem é
  preservada — é o que o caso que esvazia a fila precisa —, e arquivos diferentes rodam juntos. A
  exceção é o `conversa.spec.ts`, com casos paralelos entre si: o da posse espera o TTL de verdade
  (~17 s) e, em série, ficava por último e segurava a suíte. Um
  banco só, e quem se isola é o teste, com e-mail e contato próprios; a medição é o que sustenta a
  escolha (19 casos em ~42 s com um worker, contra ~21 s com quatro). Quatro é o núcleo do runner da
  CI; acima disso o ganho some no barulho da máquina.
- Falha publica `playwright-report/` e `test-results/` (trace, screenshot, vídeo) como
  artifact na CI. Sem isso, e2e vermelho vira adivinhação.

## Fluxo

- Não faça commit nem push sem pedido explícito.
- Antes de apagar arquivo, pasta ou dado, mostre o que sai e espere confirmação.
- Branch `<TICKET>-descricao-curta` ou, sem ticket, `tipo/descricao-curta`; PR contra
  `main`, squash no merge, título da PR no padrão de commit.
- O título e o corpo da PR viram o commit na `main`: o corpo diz o que mudou, como testar e a
  issue (`Closes #12` no mesmo repositório; `Refs owner/repo#42` no board, que não fecha), sem
  checklist nem comentário. O check `pr-title` valida o título.
- Antes de abrir a PR, confira o que o revisor procura em `standards/revisao-de-codigo.md` do
  repositório de arquitetura: caso de recusa testado, permissão na rota e no objeto, `code` novo
  catalogado, `down` da migração e nada de PII ou `mediaLink` em log.
