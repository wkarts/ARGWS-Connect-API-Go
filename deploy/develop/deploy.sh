#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
if [[ -e RESTORE-INCOMPLETE || -e RESTORE-VERIFIED ]]; then
  echo "Restauração em staging. Não inicie/puxe versões por deploy.sh antes do cutover explícito; leia BACKUP.md." >&2
  exit 1
fi
if (( $# != 0 )); then echo 'Configure COMPOSE_PROFILES e conexões diretamente em .env; execute bash deploy.sh sem argumentos.' >&2; exit 1; fi
if [[ ! -f .env ]]; then
  echo 'Copie .env.example para .env, gere credenciais e ajuste CONNECT_PORT/SERVER_URL. Nenhum arquivo foi sobrescrito.' >&2
  exit 1
fi
if [[ ! -d data ]] || [[ "$(stat -c '%u:%g' data)" != 10001:10001 ]]; then
  echo 'Prepare ./data com UID/GID 10001:10001. Para pasta nova: sudo install -d -m 700 -o 10001 -g 10001 data. Não altere a permissão de dados existentes sem verificar backup.' >&2
  exit 1
fi
if [[ -L data ]]; then echo 'Não use link simbólico para ./data.' >&2; exit 1; fi
# Resolve profile and credential relationships without printing or storing values.
selected="$(docker compose config --format json | python3 validate-config.py --services)"
read -r -a infrastructure <<< "$selected"
docker compose pull
# Explicitly wait for selected infrastructure before starting the application.
if (( ${#infrastructure[@]} > 0 )); then
  docker compose up -d --no-build --wait --wait-timeout 240 "${infrastructure[@]}"
fi
if [[ " $selected " == *" minio "* ]]; then
  docker compose run --rm --no-deps minio-init
fi
docker compose up -d --no-build --wait --wait-timeout 240
docker compose ps
