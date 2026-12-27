# Use bash on every OS, so the same Makefile works on Windows (Git Bash),
# in GitHub Actions and on the Linux VPS.
SHELL := bash

# Load variables from .env (the leading '-' ignores a missing file, e.g. in CI).
-include .env
# Export only what the API and goose read from .env. A bare 'export' would
# export everything. A variable that is not in .env is exported as an empty
# string, which the API treats as "use the default".
export DATABASE_URL LOG_FORMAT LOG_LEVEL METRICS_ADDR OTEL_EXPORTER_OTLP_ENDPOINT COOKIE_SECURE TRUSTED_ORIGINS TRUSTED_PROXY_HOPS PROXY_SECRET STORAGE_DRIVER STORAGE_DIR R2_ENDPOINT R2_BUCKET R2_ACCESS_KEY_ID R2_SECRET_ACCESS_KEY WORKER_CONCURRENCY WORKER_POLL_INTERVAL WORKER_EMBEDDED WORKER_PDF_MEMORY_MB LLM_PROVIDER OPENAI_API_KEY OPENAI_MODEL OPENAI_EMBEDDING_MODEL OPENAI_BASE_URL LLM_TIMEOUT LLM_MAX_INPUT_CHARS LLM_DAILY_CALL_LIMIT LLM_DAILY_ASK_LIMIT


APP_NAME := aktenlens-api
# go.mod lives in backend/, so every Go command runs from there.
BACKEND_DIR := backend
FRONTEND_DIR := frontend
# Paths below are relative to backend/ (backend/bin is in .gitignore).
BUILD_DIR := bin
MAIN_PATH := ./cmd/api

.PHONY: all build run worker web web-install dev backend test test-race e2e fmt vet lint clean help observability observability-stop backup restore-test backup-test db db-stop db-logs db-psql db-reset migrate migrate-down migrate-status sqlc

# Default target when running only 'make'
all: help

build: ## Compile the API binary
	@echo "==> Compiling the project..."
	cd $(BACKEND_DIR) && go build -o $(BUILD_DIR)/$(APP_NAME) $(MAIN_PATH)

run: ## Run the API (go run, no binary left behind)
	@echo "==> Running the API..."
	cd $(BACKEND_DIR) && go run $(MAIN_PATH)

worker: ## Run the background worker (needs pdftotext and a storage in .env)
	@echo "==> Running the worker..."
	cd $(BACKEND_DIR) && go run ./cmd/worker

web: ## Run the frontend on http://localhost:3000 (needs npm)
	@echo "==> Running the frontend..."
	cd $(FRONTEND_DIR) && npm run dev

web-install: ## Install the frontend packages
	cd $(FRONTEND_DIR) && npm ci

dev: ## Start everything in Docker (PostgreSQL, API, worker and frontend)
	@echo "==> Starting the full stack in Docker..."
	docker compose up --build

test: ## Run all tests (backend and frontend)
	@echo "==> Running tests..."
	cd $(BACKEND_DIR) && go test ./...
	cd $(FRONTEND_DIR) && npm test

# -race needs a 64-bit C compiler (cgo). The old 32-bit MinGW fails, so the
# race detector is a separate target; CI runs it on Linux.
e2e: ## Run the end-to-end tests (needs "make dev" and "make migrate" first)
	cd $(FRONTEND_DIR) && npm run e2e

test-race: ## Run all backend tests with the race detector
	@echo "==> Running tests with the race detector..."
	cd $(BACKEND_DIR) && go test -race ./...

fmt: ## Format the Go code (gofmt)
	@echo "==> Formatting the code..."
	cd $(BACKEND_DIR) && go fmt ./...

vet: ## Look for suspicious code (go vet)
	@echo "==> Running vet..."
	cd $(BACKEND_DIR) && go vet ./...

lint: ## Run golangci-lint (includes gosec) and ESLint
	@echo "==> Running linters..."
	cd $(BACKEND_DIR) && golangci-lint run
	cd $(FRONTEND_DIR) && npm run lint

clean: ## Remove build artifacts
	@echo "==> Cleaning artifacts..."
	rm -rf $(BACKEND_DIR)/$(BUILD_DIR)

# Lists every target that has a "## description" comment.
help: ## Show the available commands
	@echo "Available commands for $(APP_NAME):"
	@grep -E '^[a-zA-Z0-9_-]+:.*## ' $(firstword $(MAKEFILE_LIST)) | awk 'BEGIN {FS = ":.*## "} {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

backend: ## Start PostgreSQL, API and worker, without the frontend (use with "make web")
	@echo "==> Starting the backend in Docker..."
	docker compose up --build api worker

observability: ## Start everything, plus Prometheus (:9090), Grafana (:3001) and Jaeger (:16686)
	@echo "==> Grafana: http://localhost:3001   Jaeger: http://localhost:16686"
	COMPOSE_OTLP_ENDPOINT=http://jaeger:4318 docker compose --profile observability up --build

observability-stop: ## Stop everything started by "make observability"
	docker compose --profile observability stop

db: ## Start PostgreSQL in Docker
	@echo "==> Starting PostgreSQL..."
	docker compose up -d postgres

db-stop: ## Stop PostgreSQL, keeping the data
	@echo "==> Stopping PostgreSQL..."
	docker compose stop postgres

db-logs: ## Follow the PostgreSQL logs (Ctrl+C to leave)
	docker compose logs -f postgres

# $$ keeps the variables for the container's shell, so the Makefile does not
# need to read .env. If the terminal complains about a TTY, try "winpty make db-psql".
db-psql: ## Open psql inside the container
	docker compose exec postgres sh -c 'psql -U "$$POSTGRES_USER" -d "$$POSTGRES_DB"'

# The URL comes from the environment only, never from .env or the command line.
backup: ## Dump the database in BACKUP_DATABASE_URL to backups/
	bash deploy/backup.sh

restore-test: ## Restore a dump into a throwaway database: make restore-test FILE=backups/x.dump
	bash deploy/restore-test.sh "$(FILE)"

backup-test: ## Test the backup scripts (needs Docker)
	bash deploy/backup-test.sh

db-reset: ## DELETE all database data and start a fresh database
	@echo "==> Deleting the database data and recreating it..."
	docker compose down -v
	$(MAKE) db

migrate: ## Apply all pending database migrations
	@echo "==> Applying migrations..."
	cd $(BACKEND_DIR) && go tool goose -dir db/migrations postgres "$$DATABASE_URL" up

migrate-down: ## Roll back the last migration
	@echo "==> Rolling back the last migration..."
	cd $(BACKEND_DIR) && go tool goose -dir db/migrations postgres "$$DATABASE_URL" down

migrate-status: ## Show which migrations were applied
	cd $(BACKEND_DIR) && go tool goose -dir db/migrations postgres "$$DATABASE_URL" status

# CGO_ENABLED=0 makes sqlc use its pure-Go (WASM) SQL parser. The cgo parser
# needs a 64-bit C compiler, which a plain Windows machine usually lacks.
sqlc: ## Generate Go code from db/queries
	@echo "==> Generating sqlc code..."
	cd $(BACKEND_DIR) && CGO_ENABLED=0 go tool sqlc generate
