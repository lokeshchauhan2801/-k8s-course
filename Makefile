# Local development helpers. See README.md.
DB_URL ?= postgres://helpdesk:helpdesk@localhost:5433/helpdesk?sslmode=disable
TEST_DB_URL ?= $(DB_URL)
LLM_URL ?= http://localhost:11434/v1

.PHONY: run seed triage build vet test test-race cover up down logs docker-seed docker-test

run: ## run the API locally (Postgres + Ollama from `docker compose up -d postgres ollama`)
	DATABASE_URL=$(DB_URL) LLM_BASE_URL=$(LLM_URL) APP_ENV=development ADMIN_PASSWORD=Admin12345! go run ./cmd/api

seed: ## load demo data
	DATABASE_URL=$(DB_URL) go run ./cmd/seed

triage: ## triage one ticket with the real model: make triage ID=1
	DATABASE_URL=$(DB_URL) LLM_BASE_URL=$(LLM_URL) go run ./cmd/triage -ticket $(ID)

build:
	go build -o bin/ ./cmd/...

vet:
	go vet ./...

test: ## unit + integration tests (integration tests need Postgres)
	TEST_DATABASE_URL=$(TEST_DB_URL) go test -cover ./...

test-race: ## the submission check (needs cgo / a C compiler)
	TEST_DATABASE_URL=$(TEST_DB_URL) go test -race -cover ./...

cover: ## total coverage across internal packages
	TEST_DATABASE_URL=$(TEST_DB_URL) go test -coverpkg=./internal/... -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

up:
	docker compose up --build -d

down:
	docker compose down

logs:
	docker compose logs -f api

docker-seed:
	docker compose exec api /app/seed

docker-test: ## go test -race -cover ./... in Docker against the Compose Postgres
	docker compose --profile test run --rm test
