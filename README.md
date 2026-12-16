# BookFinder BY

Telegram bot written in **Go** that searches for books across **Minsk & Belarus physical bookstores** (including **English original editions**, exact store addresses + live stock + prices + map links) and **legal open-access digital libraries** (PDF, EPUB, and online reader links) in parallel.

## Features (v2)
- **Two-Step Interactive Telegram UX:** Sends a scannable numbered list of matching editions (`Author · Language badge · Price · Store summary`) with inline selection buttons; tapping an edition opens its cover, synopsis, exact store addresses for that edition only, and filtered open-library links.
- **Original English Editions & Language Filter (`/lang`):** Integrates `officetonmarket.by` (Minsk retail stock + English originals), `chitatel.by` (wide Bloomsbury/Penguin original catalog), `belkniga.by`, and `bukvaeshka.by`, with one-tap filtering for `🇬🇧 Только оригиналы (EN)`.
- **Stem-Aware Relevance Filtering:** Pre-filters noisy catalog hits before detail fetches and strips non-book results (merch/mugs, textbooks, encyclopedias, decrees) from both bookstores and `wikisource.ru` / `archive.org` / `openlibrary.org`.
- **Browser Test Console & JSON API (`:8080`):** Serves a lightweight test UI on `GET /` and `GET /api/search?q=...&lang=all|en&city=minsk|belarus`, plus `/healthz` and Prometheus `/metrics`.
- **PostgreSQL Storage (`pgx/v5` + `pgxpool`):** JSONB search cache with TTL, persistent user city & language preferences, and `/favorites`.

## Architecture
```text
cmd/bot/main.go                  # Composition root, Telegram menu commands, graceful shutdown
internal/
  domain/book.go                 # Domain models, DetectBookLanguage, stem-aware ComputeMatch
  service/finder.go              # Concurrent fan-out orchestrator + relevance/dedup ranking
  storage/postgres.go            # PostgreSQL (pgxpool): JSONB TTL cache, city/lang prefs, favorites
  server/                        # HTTP /healthz, /metrics, /api/search JSON, and GET / test UI
  provider/
    storeutil/util.go            # Shared HTTP client, price/city normalization, pre-detail ranking
    bitrix/client.go             # Belkniga & Bukvaeshka HTML + AJAX stock parser
    officeton/client.go          # OfficetonMarket.by parser (Minsk store stock & English originals)
    chitatel/client.go           # Chitatel.by parser (English originals & Minsk pickup/delivery)
    archive/client.go            # Internet Archive JSON API (title-filtered PDF / EPUB / reader)
    wikisource/client.go         # Russian Wikisource public-domain works (noise-filtered)
    openlibrary/client.go        # Open Library + Gutendex (relevance-filtered EPUB / reader)
  bot/
    handler.go                   # Telegram commands, 2-step callbacks (pick/list/lang/city/fav)
    format.go                    # Safe HTML cards, cover captions, Yandex Maps deep links
    ratelimit.go                 # Per-user cooldown limiter
```

## Quick Start (Docker Compose)
```bash
cp .env.example .env
# Put your Telegram bot token from @BotFather into .env
docker compose up --build -d
# Open http://localhost:8080 to test searches visually in your browser
```

## Local Development & Tests
```bash
# Run unit tests with race detector
go test -race -v ./...

# Run live upstream integration checks (4 Minsk stores + 3 open archives)
go test -tags=integration -v ./test/...

# Build binary
go build -o bin/bookfinder ./cmd/bot
```

## Bot Commands
- `/start` — welcome, quick demo search buttons, and current filters
- `/lang` — switch between all languages and `🇬🇧 Только оригиналы (EN)`
- `/city` — switch store filter (`Минск` / `Вся Беларусь`)
- `/favorites` — view saved books
- `/help` — how search works
