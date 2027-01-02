#!/usr/bin/env bash
set -euo pipefail
root="$PWD"
tmp="$(mktemp -d "$RUNNER_TEMP/connect-minio-fixture.XXXXXX")"
project="miniofixture${GITHUB_RUN_ID:-local}"
compose=(docker compose -p "$project" --env-file "$tmp/.env" -f "$tmp/compose.yaml")
cid=""
cleanup() { if [[ -n "$cid" ]]; then docker rm -f "$cid" >/dev/null 2>&1 || true; fi; "${compose[@]}" down -v --remove-orphans >/dev/null 2>&1 || true; sudo rm -rf "$tmp"; }
trap cleanup EXIT
cp deploy/develop/compose.yaml "$tmp/compose.yaml"
cp deploy/develop/.env.example "$tmp/.env"
export AUTHENTICATION_API_KEY="$(openssl rand -hex 32)"
export MINIO_ROOT_PASSWORD="$(openssl rand -hex 32)"
export MINIO_APP_PASSWORD="$(openssl rand -hex 32)"
export MINIO_IMAGE=argws-minio-fixture-amd64:local
export COMPOSE_PROFILES=minio
cid="$("${compose[@]}" run -d --use-aliases minio)"
# GitHub-hosted Linux runner can reach the isolated bridge directly; no host port.
fixture_ip="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$cid")"
[[ "$fixture_ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]
endpoint="http://$fixture_ip:9000"
for i in {1..60}; do if curl -fsS "$endpoint/minio/health/live" >/dev/null; then break; fi; sleep 2; done
curl -fsS "$endpoint/minio/health/live" >/dev/null
"${compose[@]}" run --rm --no-deps minio-init
"${compose[@]}" run --rm --no-deps minio-init
[[ "$(curl -s -o /dev/null -w '%{http_code}' "$endpoint/connect-api-media/")" == 403 ]]
python3 scripts/prepare-whatsmeow.py
CONNECT_TEST_MINIO_ENDPOINT="$endpoint" CONNECT_TEST_MINIO_KEY=connect-api-media CONNECT_TEST_MINIO_SECRET="$MINIO_APP_PASSWORD" CONNECT_TEST_MINIO_BUCKET=connect-api-media go test ./internal/connect -run '^TestMinIORealMediaRoundtrip$' -count=1
echo MINIO_PRIVATE_BUCKET_ROUNDTRIP_VERIFIED
