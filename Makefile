# Makefile do monorepo. Padrão em standards/makefile.md (repo de arquitetura).
# A CI chama alvo daqui, nunca comando cru.

SHELL := /bin/bash
API_DIR := apps/api
WEB_DIR := apps/web
REDOCLY := @redocly/cli@2.96.0
# Analisador externo: ele lê o `export data` do compilador com uma cópia do
# golang.org/x/tools, então a versão precisa conhecer o formato do Go em uso — a v0.6.1
# (2025.1.1) recusa o do Go 1.27 com "export data version 5 is greater than maximum
# supported version 2". Subir o Go obriga a subir esta versão no mesmo PR.
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2
FRONT_EMBUTIDO := $(API_DIR)/internal/webui/dist

# Versões fixas: gerador que muda sozinho quebra a CI sem commit.
OAPI_CODEGEN := github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0
OPENAPI_TS := openapi-typescript@7.13.0
AIR := github.com/air-verse/air@v1.68.0
# O `air` põe o binário que constrói num grupo de processo próprio, então `kill 0` sozinho
# não o alcança: o órfão segura a porta. A limpeza derruba o grupo e o binário.
LIMPA_API := kill 0 2>/dev/null || true; pkill -f "$(API_DIR)/tmp/api" 2>/dev/null || true

.DEFAULT_GOAL := help

.PHONY: help
help: ## Lista os alvos
	@echo "Alvos:"
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'
	@echo ""
	@echo "Requisitos: Go 1.27, Node 22, npm, Docker (banco e integração),"
	@echo "            lefthook e gitleaks (hooks locais)."

.PHONY: setup
setup: ## Instala dependências, cria .env e instala os hooks
	cd $(API_DIR) && go mod download
	npm ci
	@test -f .env || (cp .env.example .env && echo ".env criado a partir de .env.example")
	lefthook install
	@$(MAKE) --no-print-directory config-check
	@echo "Pronto. Próximo passo: make db-up && make dev"

.PHONY: dev
dev: seed-dev db-up migrate-up ## Banco migrado + API (recarrega ao salvar) + front
	@echo "API em http://localhost:8080 — front em http://localhost:5173 (Ctrl-C encerra os dois)"
	@trap '$(LIMPA_API)' INT TERM HUP EXIT; \
		( cd $(API_DIR) && go run $(AIR) ) & \
		( cd $(WEB_DIR) && npm run dev ) & \
		wait

.PHONY: config-check
config-check: ## Valida a configuração do ambiente atual
	cd $(API_DIR) && go run ./cmd/api -config-check

.PHONY: config-help
config-help: ## Mostra o que cada variável aceita e o valor em uso
	cd $(API_DIR) && go run ./cmd/api -config-help

.PHONY: generate
generate: ## Gera código a partir do contrato (Go + TS)
	cd $(API_DIR) && go run $(OAPI_CODEGEN) -config ../../tools/oapi-codegen.yaml ../../packages/contracts/openapi.yaml
	cd $(WEB_DIR) && npx --yes $(OPENAPI_TS) ../../packages/contracts/openapi.yaml -o src/api/schema.d.ts

.PHONY: generate-check
generate-check: generate ## Falha se o código gerado divergir do contrato
	@if ! git diff --exit-code --quiet -- $(API_DIR)/internal/api $(WEB_DIR)/src/api; then \
		echo "Código gerado divergente do contrato. Rode 'make generate' e commite."; \
		git --no-pager diff --stat -- $(API_DIR)/internal/api $(WEB_DIR)/src/api; \
		exit 1; \
	fi

.PHONY: format
format: ## Escreve formatação e corrige lint
	cd $(API_DIR) && gofmt -w .
	cd $(WEB_DIR) && npx eslint . --fix

.PHONY: lint
lint: lint-api lint-web ## Verifica estilo, tipos e análise estática (não escreve)

.PHONY: lint-api
lint-api: ## Lint só da API
	cd $(API_DIR) && go vet ./...
	cd $(API_DIR) && go vet -tags=integration ./...
	cd $(API_DIR) && go run $(STATICCHECK) ./...
	cd $(API_DIR) && test -z "$$(gofmt -l .)" || (echo "gofmt pendente: rode 'make format'"; gofmt -l .; exit 1)

.PHONY: lint-web
lint-web: ## Lint só do front
	cd $(WEB_DIR) && npx eslint .
	cd $(WEB_DIR) && npx tsc --noEmit

.PHONY: lint-contrato
lint-contrato: ## Valida a spec OpenAPI
	npx --yes $(REDOCLY) lint packages/contracts/openapi.yaml

.PHONY: test
test: test-api test-web ## Testes unitários de todos os apps (sem Docker)

.PHONY: test-api
test-api: ## Teste unitário só da API
	cd $(API_DIR) && go test ./...

.PHONY: test-web
test-web: ## Teste unitário só do front
	npm --workspace $(WEB_DIR) run test --if-present

.PHONY: test-integration
test-integration: ## Testes de integração (Docker/testcontainers)
	@# Ryuk (reaper do testcontainers) falha em Podman, que é o Docker deste ambiente; o
	@# próprio teste termina o container com CleanupContainer. No CI o runner é efêmero.
	cd $(API_DIR) && TESTCONTAINERS_RYUK_DISABLED=true go test -tags=integration ./...

.PHONY: test-migracoes
test-migracoes: ## Só o teste de migração (Docker/testcontainers): isola o check `migrations`
	@# O filtro por nome roda um punhado de testes, e `test-integration` roda estes também:
	@# a sobreposição é barata e mantém o alvo agregado inteiro. O que o filtro não pode é
	@# calar: a contagem com `-list` falha se um rename deixar o alvo verde sem rodar nada.
	@cd $(API_DIR) && n=$$(go test -tags=integration -list 'Migrations|ComandoInvalido' ./internal/store/ | grep -c '^Test'); \
	 if [ "$$n" -lt 3 ]; then echo "esperava 3 testes de migração e o filtro achou $$n: nome mudou?"; exit 1; fi; \
	 echo "$$n testes de migração"; \
	 TESTCONTAINERS_RYUK_DISABLED=true go test -tags=integration -run 'Migrations|ComandoInvalido' ./internal/store/

.PHONY: e2e
e2e: ## Playwright com stack determinística (requer Docker)
	cd $(WEB_DIR) && npx playwright test

.PHONY: web-build
web-build: ## Build do front para embutir no binário
	npm --workspace $(WEB_DIR) run build

.PHONY: build
build: web-build ## Binário único com o front embutido
	@mkdir -p $(FRONT_EMBUTIDO)
	@find $(FRONT_EMBUTIDO) -mindepth 1 ! -name .gitkeep -delete
	@cp -R $(WEB_DIR)/dist/. $(FRONT_EMBUTIDO)/
	@test -f $(FRONT_EMBUTIDO)/index.html || (echo "front não gerado: 'make web-build' falhou"; exit 1)
	cd $(API_DIR) && go build -trimpath -ldflags "-s -w" -o bin/prospecta ./cmd/api
	@echo "binário em $(API_DIR)/bin/prospecta"

.PHONY: start
start: ## Roda o binário de build
	@test -x $(API_DIR)/bin/prospecta || (echo "binário ausente: rode 'make build'"; exit 1)
	$(API_DIR)/bin/prospecta

.PHONY: run
run: ## Sobe só a API, recarregando ao salvar (sem o front)
	@trap '$(LIMPA_API)' INT TERM HUP EXIT; cd $(API_DIR) && go run $(AIR)

.PHONY: web
web: ## Sobe só o front em modo dev
	cd $(WEB_DIR) && npm run dev

.PHONY: db-up
db-up: ## Sobe o Postgres local
	@command -v docker >/dev/null || (echo "Docker não encontrado: instale para subir o banco"; exit 1)
	docker compose up -d --wait postgres

.PHONY: db-down
db-down: ## Derruba o Postgres local
	docker compose down

.PHONY: migrate-up
migrate-up: ## Aplica as migrações embutidas
	cd $(API_DIR) && go run ./cmd/migrate up

# O seed de desenvolvimento: um usuário **conhecido** com senha **forte**, gerada agora e guardada
# num arquivo que o repositório ignora. O que ele resolve e "onde eu leio a senha depois" — e o que
# ele **nao** faz e fixar senha fraca: `123` seria recusado pela propria API (12 caracteres), e um
# usuario semeado nao sai do banco quando o ambiente muda.
#
# O arquivo so e escrito quando o alvo **aprende** uma senha (criacao, ou `SENHA_NOVA=1`), e sempre
# por temporario + `mv`: um `>` que trunca quando o `grep` nao acha nada ja zerou o arquivo uma vez
# — justamente numa execucao que nao criou usuario nenhum.
#
# A guarda do ambiente nao e sobre codigo — e sobre **qual banco** o `.env` aponta: rodar isto
# contra um banco de homologacao criaria um usuario de dev la.
.PHONY: seed-dev
seed-dev: ## Cria o usuario de desenvolvimento (EMAIL=dev@dev.test) e escreve a senha em .dev-senha
	@if [ "$$(sed -n 's/^ENVIRONMENT=//p' .env 2>/dev/null | tail -1)" != "development" ]; then \
		echo "o seed de dev so roda com ENVIRONMENT=development no .env (ele escreve no banco apontado)"; exit 1; \
	fi
	@comando=user-create; [ -n "$(SENHA_NOVA)" ] && comando=user-reset; \
	if $(MAKE) --no-print-directory $$comando EMAIL=$(or $(EMAIL),dev@dev.test) > /tmp/seed-dev.log 2>&1; then \
		senha=$$(sed -n 's/.*senha temporária (aparece uma vez): //p' /tmp/seed-dev.log); \
		if [ -n "$$senha" ]; then \
			printf '%s\n' "$$senha" > .dev-senha.tmp && mv .dev-senha.tmp .dev-senha; \
			echo "$(or $(EMAIL),dev@dev.test): senha em .dev-senha (o git ignora), troca obrigatoria no primeiro acesso"; \
		else \
			if [ -s .dev-senha ]; then \
				echo "$(or $(EMAIL),dev@dev.test): ja existe — a senha em .dev-senha continua valendo; para renovar, 'make seed-dev SENHA_NOVA=1'"; \
			else \
				echo "$(or $(EMAIL),dev@dev.test): ja existe, e o .dev-senha esta **vazio** — renove com 'make seed-dev SENHA_NOVA=1'"; \
			fi; \
		fi; \
	elif grep -q 'existe' /tmp/seed-dev.log; then \
		if [ -s .dev-senha ]; then \
			echo "$(or $(EMAIL),dev@dev.test): ja existe — a senha em .dev-senha continua valendo; para renovar, 'make seed-dev SENHA_NOVA=1'"; \
		else \
			echo "$(or $(EMAIL),dev@dev.test): ja existe, e o .dev-senha esta **vazio** — renove com 'make seed-dev SENHA_NOVA=1'"; \
		fi; \
	else \
		cat /tmp/seed-dev.log; exit 1; \
	fi

# O e-mail pode vir como variável (`make user-create EMAIL=ana@escola.test`) ou como argumento
# (`make user-create ana@escola.test`). O argumento vira um **alvo** para o make, e sem uma regra
# para ele o make pararia em "No rule to make target" — mensagem que não diz o que fazer.
#
# A regra é só para o argumento do `user-create`: alvo digitado errado continua falhando, que é o
# que impede o Makefile de aceitar qualquer coisa em silêncio.
ifneq ($(filter user-create user-reset,$(firstword $(MAKECMDGOALS))),)
ifneq ($(word 2,$(MAKECMDGOALS)),)
EMAIL ?= $(word 2,$(MAKECMDGOALS))
$(word 2,$(MAKECMDGOALS)):
	@:
endif
endif

# O banco que os alvos de operação gerenciam: sobe (idempotente) e migra **sempre** — container
# de pé não garante schema, porque volume novo sobe sem tabela. E **fica de pé**: o próximo passo
# de quem cria um usuário é entrar no sistema, e derrubar aqui só faria o `make dev` subir de novo.
# `$1` é o comando que roda com o banco pronto.
define com-banco
$(MAKE) --no-print-directory db-up; \
$(MAKE) --no-print-directory migrate-up && ( $1 )
endef

# O bootstrap não é rota: criar o primeiro usuário é ato deliberado de operação (ADR-018), e
# este alvo é o caminho. A senha temporária aparece uma vez, e a troca é obrigatória no acesso.
.PHONY: user-create
user-create: ## Cria o primeiro usuário (EMAIL=... ou o e-mail como argumento) e imprime a senha temporária
	@if [ -z "$(EMAIL)" ]; then echo "informe o e-mail: make user-create EMAIL=ana@escola.test"; exit 1; fi
	@$(call com-banco,cd $(API_DIR) && go run ./cmd/useradd -email "$(EMAIL)" -role "$(or $(ROLE),admin)")

# Alvo irmão, e não um `--reset` no `user-create`: o make lê `--reset` como **opção dele** e para
# antes de olhar o alvo. E o padrão da casa pede alvo próprio para o que é decisão humana.
.PHONY: user-reset
user-reset: ## Reemite a senha temporária de quem já existe (EMAIL=... ou o e-mail como argumento)
	@if [ -z "$(EMAIL)" ]; then echo "informe o e-mail: make user-reset EMAIL=ana@escola.test"; exit 1; fi
	@$(call com-banco,cd $(API_DIR) && go run ./cmd/useradd -reset -email "$(EMAIL)")

.PHONY: migrate-down
migrate-down: ## Reverte a última migração
	cd $(API_DIR) && go run ./cmd/migrate down

.PHONY: migrate-status
migrate-status: ## Mostra o estado das migrações
	cd $(API_DIR) && go run ./cmd/migrate status

.PHONY: db-reset
db-reset: ## Recria o banco local do zero (apaga os dados locais)
	@echo "Isto apaga o volume do Postgres local e todos os dados de desenvolvimento."
	docker compose down -v
	docker compose up -d --wait postgres

.PHONY: clean
clean: ## Remove binário e build do front (mantém node_modules)
	rm -rf $(API_DIR)/bin $(WEB_DIR)/dist
	@find $(FRONT_EMBUTIDO) -mindepth 1 ! -name .gitkeep -delete 2>/dev/null || true
