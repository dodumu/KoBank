# KoBank

Multi-currency wallet backend (Go + PostgreSQL). Learning project; no real money.

## Run

    docker compose up -d
    export DATABASE_URL="postgres://wallet:wallet@localhost:5432/wallet?sslmode=disable"
    go run ./cmd/api
    curl localhost:8080/health