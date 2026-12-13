# BookFinder BY

Telegram bot written in **Go** that searches for books across **Minsk & Belarus physical bookstores** (exact store addresses + live stock + prices + map links) and **legal open-access digital libraries** (PDF, EPUB, and online reader links) in parallel.

## Features
- **Concurrent Fan-Out Search:** Queries `belkniga.by`, `bukvaeshka.by`, `archive.org`, `openlibrary.org`, and `gutendex.com` concurrently with a shared `context.WithTimeout` and graceful degradation (a slow or failing upstream never breaks the rest of the results).
- **Minsk / All-Belarus Store Availability:** Extracts per-store addresses and stock counts via Bitrix AJAX endpoints, prioritizes Minsk stores by default, and provides one-tap region switching (`Минск` / `Вся Беларусь`) plus Yandex Maps links.
- **Legal Digital Formats:** Resolves direct `PDF`, `EPUB`, and online reader URLs from open public APIs (`Internet Archive`, `Open Library`, `Gutendex`).
- **PostgreSQL Storage (`pgx/v5` + `pgxpool`):** JSONB search cache with TTL, persistent user city preferences, and `/favorites` list.
- **Production Hygiene:** Structured logging (`log/slog`), per-user rate limiter, graceful shutdown (`signal.NotifyContext`), multi-stage Alpine Docker build (~20 MB), race-checked tests (`go test -race ./...`), and GitHub Actions CI with PostgreSQL service.

## Architecture
```text
cmd/bot/main.go                  # Composition root, env config, graceful shutdown
internal/
  domain/book.go                 # Domain models (BookOffer, StoreStock, DigitalBook)
  service/finder.go              # Concurrent fan-out orchestrator + consumer interfaces
  storage/postgres.go            # PostgreSQL (pgxpool): JSONB TTL cache, prefs, favorites
  provider/
    bitrix/client.go             # Belkniga & Bukvaeshka HTML + AJAX stock parser
    archive/client.go            # Internet Archive JSON API (PDF / EPUB / reader)
    openlibrary/client.go        # Open Library (metadata/covers) + Gutendex (EPUB/HTML)
  bot/
    handler.go                   # Telegram commands, callbacks, inline keyboards
    format.go                    # Safe HTML formatting + Yandex Maps deep links
    ratelimit.go                 # Per-user cooldown limiter
```

## Quick Start (Docker Compose)
```bash
cp .env.example .env
# Put your Telegram bot token from @BotFather into .env
docker compose up --build -d
```

## Local Development & Tests
```bash
# Run unit tests with race detector
go test -race -v ./...

# Run with PostgreSQL integration tests
TEST_DATABASE_URL="postgres://bookfinder:bookfinder@localhost:5432/bookfinder?sslmode=disable" go test -race -v ./...

# Build binary
go build -o bin/bookfinder ./cmd/bot
```

## Bot Commands
- `/start` — welcome & usage instructions
- `/city` — switch default store filter (`Минск` / `Вся Беларусь`)
- `/favorites` — view saved books
- *Any text message* — search by book title or author
