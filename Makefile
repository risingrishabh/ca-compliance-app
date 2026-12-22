.PHONY: db-up db-down migrate sqlc test-backend test-frontend build-backend build-frontend dev-backend dev-frontend

db-up:
	docker compose -f deploy/docker-compose.yml up -d

db-down:
	docker compose -f deploy/docker-compose.yml down

migrate:
	cd backend && go run ./cmd/migrate up

sqlc:
	cd backend && go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.28.0 generate

test-backend:
	cd backend && go test -race -v ./...

build-backend:
	cd backend && go build -o ../bin/server ./cmd/server && go build -o ../bin/connector ./cmd/connector

dev-backend:
	cd backend && go run ./cmd/server

build-frontend:
	cd frontend && npm run build

dev-frontend:
	cd frontend && npm run dev

test-frontend:
	cd frontend && npm run test:e2e
