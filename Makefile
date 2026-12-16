# Makefile do monorepo.
# Alvos principais: help, generate, lint, test, run, db-up/db-down, web, e2e.

SHELL := /bin/bash
API_DIR := apps/api
WEB_DIR := apps/web

.DEFAULT_GOAL := help

.PHONY: help
help: ## Lista os alvos
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

.PHONY: generate
generate: ## Gera código a partir do contrato (Go + TS)
	cd $(API_DIR) && go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@latest -config ../../tools/oapi-codegen.yaml ../../packages/contracts/openapi.yaml
	cd $(WEB_DIR) && npx --yes openapi-typescript ../../packages/contracts/openapi.yaml -o src/api/schema.d.ts

.PHONY: lint
lint: ## Lint do back e do front
	cd $(API_DIR) && go vet ./...
	cd $(API_DIR) && test -z "$$(gofmt -l .)" || (echo "gofmt pendente:"; gofmt -l .; exit 1)
	cd $(WEB_DIR) && npx eslint . && npx tsc --noEmit

.PHONY: test
test: ## Testes unitários
	cd $(API_DIR) && go test ./...

.PHONY: test-integration
test-integration: ## Testes de integração (Docker/testcontainers)
	cd $(API_DIR) && go test -tags=integration ./...

.PHONY: run
run: ## Sobe a API em modo dev
	cd $(API_DIR) && go run ./cmd/api

.PHONY: web
web: ## Sobe o front em modo dev
	cd $(WEB_DIR) && npm run dev

.PHONY: e2e
e2e: ## Playwright (requer API de pé)
	cd $(WEB_DIR) && npx playwright test

.PHONY: db-up
db-up: ## Sobe o Postgres local
	docker compose up -d --wait postgres

.PHONY: db-down
db-down: ## Derruba o Postgres local
	docker compose down

.PHONY: migrate-up
migrate-up: ## Aplica migrações
	cd $(API_DIR) && go run ./cmd/migrate up

.PHONY: migrate-down
migrate-down: ## Reverte a última migração
	cd $(API_DIR) && go run ./cmd/migrate down
