#!/usr/bin/env bash
set -euo pipefail

# One-command deploy of BookFinder BY (Go + PostgreSQL) on Ubuntu via Docker Compose.
# Usage on Ubuntu:
#   chmod +x scripts/deploy_ubuntu.sh && ./scripts/deploy_ubuntu.sh

if ! command -v docker >/dev/null 2>&1; then
  echo "Installing Docker & Docker Compose plugin..."
  sudo apt-get update -y
  sudo apt-get install -y ca-certificates curl gnupg
  curl -fsSL https://get.docker.com | sudo sh
  sudo usermod -aG docker "$USER" || true
fi

if [ ! -f .env ]; then
  cp .env.example .env
  echo "Created .env from .env.example — fill in TELEGRAM_BOT_TOKEN and re-run this script."
  exit 1
fi

docker compose up --build -d
docker compose ps
echo "BookFinder BY is running on Ubuntu (restart: unless-stopped)."
