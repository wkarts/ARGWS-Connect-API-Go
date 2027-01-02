#!/usr/bin/env bash
set -euo pipefail
tmp="$(mktemp -d "$RUNNER_TEMP/connect-compose-fixture.XXXXXX")"
project="connectstackfixture${GITHUB_RUN_ID:-local}"
compose=(docker compose -p "$project" --env-file "$tmp/.env" -f "$tmp/compose.yaml")
cleanup(){ "${compose[@]}" down -v --remove-orphans >/dev/null 2>&1 || true; sudo rm -rf "$tmp"; }
trap cleanup EXIT
cp deploy/develop/compose.yaml "$tmp/compose.yaml"
cp deploy/develop/.env.example "$tmp/.env"
sudo install -d -m 700 -o 10001 -g 10001 "$tmp/data"
export AUTHENTICATION_API_KEY="$(openssl rand -hex 32)"
export POSTGRES_PASSWORD="$(openssl rand -hex 32)"
export RABBITMQ_PASSWORD="$(openssl rand -hex 32)"
export MINIO_ROOT_PASSWORD="$(openssl rand -hex 32)"
export MINIO_APP_PASSWORD="$(openssl rand -hex 32)"
export POSTGRES_IMAGE="docker.io/library/postgres@sha256:00bc86618629af00d2937fdc5a5d63db3ff8450acf52f0636ec813c7f4902929"
export RABBITMQ_IMAGE="docker.io/library/rabbitmq@sha256:6431bbd0f22df99ace800138399367d7d6181442dfff09feb2795e15d4bd4b7a"
export MINIO_IMAGE=argws-minio-fixture-amd64:local
export CONNECT_IMAGE=argws-connect-api-default-fixture:local
export COMPOSE_PROFILES=postgres,rabbitmq,minio
export CONNECT_BIND=127.0.0.1 CONNECT_PORT=18880 SERVER_URL=http://127.0.0.1:18880 AUTO_CONNECT=false
"${compose[@]}" config --format json | python3 deploy/develop/validate-config.py
"${compose[@]}" up -d --no-build --wait --wait-timeout 300 postgres rabbitmq minio
"${compose[@]}" run --rm --no-deps minio-init
"${compose[@]}" up -d --no-build --wait --wait-timeout 300
curl -fsS http://127.0.0.1:18880/health >/dev/null
for name in fixture-default-one fixture-default-two; do
  curl -fsS -H "apikey: $AUTHENTICATION_API_KEY" -H "Content-Type: application/json" --data "{\"instanceName\":\"$name\",\"integration\":\"WHATSAPP-WHATSMEOW\",\"qrcode\":false}" http://127.0.0.1:18880/instance/create >/dev/null
done
"${compose[@]}" exec -T postgres psql -U connect_api -d connect_api_go -Atqc "SELECT count(*) FROM connect_api_go.whatsapp_session_bindings WHERE device_jid IS NULL" | grep -qx 2
sudo test ! -e "$tmp/data/connect.db"
sudo test ! -e "$tmp/data/sessions"
"${compose[@]}" restart connect-api
for n in {1..60}; do if curl -fsS http://127.0.0.1:18880/health >/dev/null;then break;fi;sleep 2;done
curl -fsS -H "apikey: $AUTHENTICATION_API_KEY" http://127.0.0.1:18880/instance/fetchInstances | python3 -c 'import json,sys; data=json.load(sys.stdin);assert len(data)==2 and {i["name"] for i in data}=={"fixture-default-one","fixture-default-two"}'
echo DEFAULT_POSTGRES_AUTH_RABBIT_MINIO_COMPOSE_BOOT_VERIFIED
