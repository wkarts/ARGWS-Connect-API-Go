#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
if [[ ! -f .env ]]; then
  echo 'Copie .env.example para .env, gere credenciais e ajuste CONNECT_PORT/SERVER_URL. Nenhum arquivo foi sobrescrito.' >&2
  exit 1
fi
if [[ ! -d data ]] || [[ "$(stat -c '%u:%g' data)" != 10001:10001 ]]; then
  echo 'Prepare ./data com UID/GID 10001:10001. Para pasta nova: sudo install -d -m 700 -o 10001 -g 10001 data. Não altere a permissão de dados existentes sem verificar backup.' >&2
  exit 1
fi
if [[ -L data ]]; then echo 'Não use link simbólico para ./data.' >&2; exit 1; fi
mode="${1:-sqlite}"
if (( $# > 0 )); then shift; fi
args=(-f compose.yaml)
case "$mode" in
  sqlite) ;;
  postgres|mysql) args+=(-f "compose.$mode.yaml" --profile "$mode");;
  *) echo 'Uso: bash deploy.sh [sqlite|postgres|mysql] [rabbitmq]' >&2; exit 1;;
esac
if (( $# > 1 )); then echo 'Apenas um banco e RabbitMQ opcional.' >&2; exit 1; fi
if (( $# == 1 )); then
  [[ "$1" == rabbitmq ]] || { echo 'Perfil adicional permitido: rabbitmq.' >&2; exit 1; }
  args+=(-f compose.rabbitmq.yaml --profile rabbitmq)
fi
# Validate interpolated values in a pipe, never print/retain resolved secret values.
docker compose "${args[@]}" config --format json | python3 validate-config.py "$mode" "${1:-}"
docker compose "${args[@]}" pull
docker compose "${args[@]}" up -d --no-build --wait --wait-timeout 240
docker compose "${args[@]}" ps
