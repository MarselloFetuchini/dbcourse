# Строка подключения к локальной БД. Можно переопределить: make dbu DATABASE="postgres://..."
DATABASE ?= postgres://hotel:hotel@localhost:5432/hotel?sslmode=disable

.PHONY: up dbu run

up: ## поднять стек PostgreSQL, Redis, Kafka и приложения в Docker
	docker compose up --build -d

dbu: ## применить миграции
	go run ./cmd/api migrate -db-dsn="$(DATABASE)"

run: ## запустить HTTP-сервер
	go run ./cmd/api serve -db-dsn="$(DATABASE)"
