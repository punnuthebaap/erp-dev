.PHONY: help keys up down logs migrate-control migrate-tenants build run worker tidy fmt vet test

help:
	@echo "keys              generate RS256 keypair into ./secrets"
	@echo "up / down         docker compose lifecycle"
	@echo "migrate-control   apply control-schema migrations"
	@echo "migrate-tenants   apply tenant migrations to every school schema"
	@echo "run / worker      run api / asynq worker locally"

keys:
	@mkdir -p secrets
	openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out secrets/jwt_private.pem
	openssl rsa -in secrets/jwt_private.pem -pubout -out secrets/jwt_public.pem
	@echo "keys written to ./secrets (gitignored)"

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
