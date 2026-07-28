# Windows users: use make.ps1 instead — same targets, no make/openssl required.
.PHONY: help setup keys up down logs migrate-control migrate-tenants bootstrap build run worker tidy fmt vet test

help:
	@echo "setup             create .env and generate keys"
	@echo "keys              generate RS256 keypair into ./secrets"
	@echo "up / down         docker compose lifecycle"
	@echo "migrate-control   apply control-schema migrations"
	@echo "migrate-tenants   apply tenant migrations to every school schema"
	@echo "run / worker      run api / asynq worker locally"

setup:
	@test -f .env || cp .env.example .env
	@$(MAKE) keys

# Uses Go rather than openssl so the command is identical on every OS.
keys:
	go run ./cmd/keygen

up:
	docker compose up -d --build

down:
	docker compose down

logs:
	docker compose logs -f api worker

migrate-control:
	go run ./cmd/migrate -target=control

migrate-tenants:
	go run ./cmd/migrate -target=tenants

build:
	go build -o bin/api ./cmd/api && go build -o bin/worker ./cmd/worker && go build -o bin/migrate ./cmd/migrate

run:
	go run ./cmd/api

worker:
	go run ./cmd/worker

tidy:
	go mod tidy

fmt:
	go fmt ./...

vet:
	go vet ./...

test:
	go test ./... -count=1
