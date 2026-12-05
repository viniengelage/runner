DATABASE_URL ?= postgres://runner:runner@localhost:5434/runner?sslmode=disable
export DATABASE_URL

.PHONY: db db-down dev migrate test psql build study web

db: ## start the development Postgres
	docker compose up -d --wait db

db-down: ## stop Postgres (keeps data)
	docker compose down

dev: db ## run the server against the development database
	go run ./cmd/runner serve

migrate: db
	go run ./cmd/runner migrate

test: db
	go test -race ./...

psql: ## open a psql shell in the runner schema
	PGOPTIONS='-c search_path=runner' psql "$(DATABASE_URL)"

build:
	go build -o bin/runner ./cmd/runner

study: ## build the study guide EPUBs (English and Portuguese) into dist/
	scripts/build-study.sh en
	scripts/build-study.sh pt-BR

web: ## rebuild the dashboard into internal/dashboard/static (commit the result)
	cd web && bun install && bun run build
