.PHONY: run build test vet tidy up down

run:
	go run ./cmd/bot

build:
	go build -o bin/bookfinder ./cmd/bot

test:
	go test -race -v ./...

vet:
	go vet ./...

tidy:
	go mod tidy

up:
	docker compose up --build -d

down:
	docker compose down
