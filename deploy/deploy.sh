#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
if [[ ! -f .env ]]; then
  echo 'Configure .env from .env.example and set the exact release tag and generated API key. No configuration was overwritten.' >&2
  exit 1
fi
mkdir -p data
if [[ ! -w data ]]; then
  echo 'Prepare ./data for container UID 10001/GID 10001 before starting.' >&2
  exit 1
fi
docker compose config --quiet
docker compose pull
docker compose up -d --no-build --wait --wait-timeout 120
docker compose ps
