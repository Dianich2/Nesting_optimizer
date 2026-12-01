APP_NAME := nesting_optimizer
MIGRATIONS_DIR := migrations
MIGRATIONS_ENV_FILE ?= .env
MIGRATE_CHECK := go run ./cmd/migrate -env-file "$(MIGRATIONS_ENV_FILE)" -expect-database "$(EXPECT_DATABASE)" -expect-user "$(EXPECT_USER)"

.PHONY: up down restart logs ps run build clean \
	    migrate-check migrate-up migrate-down migrate-create migrate-status migrate-reset \
		swag dev lint fmt test

up:
	docker compose up -d --wait

down:
	docker compose down

restart: down up

logs:
	docker compose logs -f

ps:
	docker compose ps

run:
	go run ./cmd/api

build:
	go build -o bin/$(APP_NAME) ./cmd/api

clean:
	rm -rf bin

migrate-check:
	$(MIGRATE_CHECK) check

migrate-up:
	$(MIGRATE_CHECK) -dir $(MIGRATIONS_DIR) up

migrate-down:
	$(MIGRATE_CHECK) -dir $(MIGRATIONS_DIR) down

migrate-create:
	goose -dir $(MIGRATIONS_DIR) create $(name) sql

migrate-status:
	$(MIGRATE_CHECK) -dir $(MIGRATIONS_DIR) status

migrate-reset:
	$(MIGRATE_CHECK) -dir $(MIGRATIONS_DIR) reset

swag:
	swag init -g ./cmd/api/main.go -o ./docs

dev: up migrate-up swag run

lint:
	golangci-lint run ./...

fmt:
	golangci-lint fmt ./...

test:
	go test -v ./...

