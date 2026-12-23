# Comandos habituales de desarrollo. Requiere GNU Make y un shell POSIX (en Windows: Git Bash).
# CI ejecuta los mismos comandos subyacentes (ver .github/workflows/ci.yml).

# Carga .env si existe, para que backend-run y backend-test-integration usen la configuración local.
-include .env
export

TEST_DATABASE_URL ?= $(DATABASE_URL)
# Flags extra para go test. CI pasa -v para que el log muestre cada test (PASS/SKIP) por nombre.
GO_TEST_FLAGS ?=

.DEFAULT_GOAL := help
.PHONY: help up down logs ps \
	backend-run backend-fmt backend-fmt-check backend-vet backend-lint backend-test backend-test-integration backend-build \
	db-migrate db-rollback db-status db-bootstrap \
	frontend-install frontend-dev frontend-lint frontend-format-check frontend-typecheck frontend-test frontend-build \
	openapi-lint openapi-types openapi-types-check \
	check

help: ## Lista los comandos disponibles
	@grep -E '^[a-zA-Z_-]+:.*?## ' Makefile | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-26s %s\n", $$1, $$2}'

# --- Docker Compose ---
up: ## Levanta PostgreSQL, aplica migraciones y arranca el API (build incluido)
	docker compose up -d --build

down: ## Detiene los servicios (conserva el volumen de datos)
	docker compose down

logs: ## Sigue los logs de los servicios
	docker compose logs -f

ps: ## Estado de los servicios
	docker compose ps

# --- Backend ---
backend-run: ## Corre el API localmente (requiere PostgreSQL: docker compose up -d postgres)
	cd backend && go run ./cmd/api

backend-fmt: ## Formatea el código Go
	cd backend && gofmt -w .

backend-fmt-check: ## Falla si hay código Go sin formatear
	@cd backend && unformatted="$$(gofmt -l .)" && if [ -n "$$unformatted" ]; then echo "Unformatted files:"; echo "$$unformatted"; exit 1; fi

backend-vet: ## Análisis estático con go vet
	cd backend && go vet ./...

backend-lint: ## golangci-lint (misma versión que CI, ver ci.yml)
	cd backend && golangci-lint run ./...

backend-test: ## Tests unitarios (los de integración se saltean sin base)
	cd backend && go test -race $(GO_TEST_FLAGS) ./...

backend-test-integration: ## Tests incluyendo integración contra PostgreSQL (usa DATABASE_URL de .env)
	cd backend && ORKESTRIA_TEST_DATABASE_URL="$(TEST_DATABASE_URL)" go test -race -count=1 $(GO_TEST_FLAGS) ./...

backend-build: ## Compila los binarios (api, migrate, bootstrap) en backend/bin/
	cd backend && go build -o bin/ ./cmd/...

# --- Migraciones (usan DATABASE_URL de .env) ---
db-migrate: ## Aplica las migraciones pendientes
	cd backend && go run ./cmd/migrate up

db-rollback: ## Revierte la última migración aplicada
	cd backend && go run ./cmd/migrate down

db-status: ## Lista las migraciones y su estado
	cd backend && go run ./cmd/migrate status

db-bootstrap: ## Crea una cuenta owner con su workspace: make db-bootstrap EMAIL=... WORKSPACE=... (pide la contraseña)
	@if [ -z "$(EMAIL)" ] || [ -z "$(WORKSPACE)" ]; then echo "usage: make db-bootstrap EMAIL=ana@example.com WORKSPACE=Acme"; exit 1; fi
	cd backend && go run ./cmd/bootstrap -email "$(EMAIL)" -workspace "$(WORKSPACE)"

# --- Frontend ---
frontend-install: ## Instala dependencias exactas desde package-lock.json
	cd frontend && npm ci

frontend-dev: ## Servidor de desarrollo de Vite
	cd frontend && npm run dev

frontend-lint: ## ESLint
	cd frontend && npm run lint

frontend-format-check: ## Verifica formato con Prettier
	cd frontend && npm run format:check

frontend-typecheck: ## Chequeo de tipos de TypeScript
	cd frontend && npm run typecheck

frontend-test: ## Tests con Vitest
	cd frontend && npm test

frontend-build: ## Build de producción
	cd frontend && npm run build

# --- Agregado ---
# --- Contrato del API ---

# Versión exacta, como golangci-lint: una release nueva puede traer reglas
# nuevas y romper el CI sin que haya cambiado el contrato.
REDOCLY_VERSION := 2.98.0

openapi-lint: ## Valida docs/api/openapi.yaml con Redocly (config en redocly.yaml; requiere Node)
	npx --yes @redocly/cli@$(REDOCLY_VERSION) lint docs/api/openapi.yaml

# Con npx y no como devDependency: su peer es TypeScript 5 y el front usa 6.
# Corre desde frontend/ a propósito: en la raíz tomaría redocly.yaml y aplicaría
# sus reglas estrictas sin las excepciones; de eso ya se ocupa openapi-lint.
OPENAPI_TYPES := cd frontend && npx --yes openapi-typescript@7.13.0 ../docs/api/openapi.yaml -o src/api/schema.gen.ts --empty-objects-unknown

openapi-types: ## Genera los tipos TypeScript del contrato (frontend/src/api/schema.gen.ts)
	$(OPENAPI_TYPES)

openapi-types-check: ## Falla si los tipos generados no coinciden con docs/api/openapi.yaml
	$(OPENAPI_TYPES) --check

check: backend-fmt-check backend-vet backend-lint backend-test backend-build frontend-format-check frontend-lint frontend-typecheck frontend-test frontend-build openapi-lint openapi-types-check ## Todos los checks de CI
