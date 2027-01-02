#!/usr/bin/env bash
set -euo pipefail
work="$(mktemp -d "$RUNNER_TEMP/connect-compose-fixture.XXXXXX")"
tmp="$work/source"
mkdir "$tmp"
project="connectstackfixture${GITHUB_RUN_ID:-local}"
compose=(docker compose --project-directory "$tmp" -p "$project" --env-file "$tmp/.env" -f "$tmp/compose.yaml")
restored="$work/restored"
restore_project="${project}restored"
restore=(sudo -n docker compose --project-directory "$restored" -p "$restore_project" --env-file "$restored/.env" -f "$restored/compose.yaml")
cleanup(){ "${compose[@]}" down -v --remove-orphans >/dev/null 2>&1 || true; if sudo test -f "$restored/compose.yaml"; then "${restore[@]}" down -v --remove-orphans >/dev/null 2>&1 || true; fi; sudo rm -rf "$work"; }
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
python3 - "$tmp/.env" <<'PY'
import os,sys
from pathlib import Path
p=Path(sys.argv[1]);values=("AUTHENTICATION_API_KEY","POSTGRES_PASSWORD","RABBITMQ_PASSWORD","MINIO_ROOT_PASSWORD","MINIO_APP_PASSWORD","POSTGRES_IMAGE","RABBITMQ_IMAGE","MINIO_IMAGE","CONNECT_IMAGE","COMPOSE_PROFILES","CONNECT_BIND","CONNECT_PORT","SERVER_URL","AUTO_CONNECT")
lines=p.read_text().splitlines()
for k in values:
    lines=[line for line in lines if not line.startswith(k+"=")]
    lines.insert(0,k+"="+os.environ[k])
p.write_text("\n".join(lines)+"\n");p.chmod(0o600)
PY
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

# Validate real host maintenance entry point. Seed two synthetic paired
# credentials through guarded DeviceContainer; no WhatsApp connection.
"${compose[@]}" stop -t 120 connect-api
sudo install -m 600 -o 10001 -g 10001 /dev/null "$tmp/data/backup-fixture-only"
CGO_ENABLED=1 go test -c -tags netgo,osusergo -ldflags='-s -w -linkmode external -extldflags -static' -o "$work/backup-fixture-test" ./internal/connect
chmod 755 "$work/backup-fixture-test"
"${compose[@]}" run --rm --no-deps -T -v "$work/backup-fixture-test:/fixture-test:ro" \
  -e CONNECT_DOCKER_BACKUP_FIXTURE=seed --entrypoint /fixture-test connect-api -test.run '^TestDockerBackupFixture$' -test.v
for name in fixture-default-one fixture-default-two; do
  printf 'fixture data' | "${compose[@]}" exec -T minio sh -ec 'export MC_HOST_local="http://$MINIO_ROOT_USER:$MINIO_ROOT_PASSWORD@127.0.0.1:9000"; exec mc pipe "$1"' backup "local/connect-api-media/connect-go/backup-fixture-$name"
done
pass="$(openssl rand -hex 32)"
backup="$work/stack.connectstack.gpg"
tool="$GITHUB_WORKSPACE/deploy/develop/backup-stack.py"
printf '%s\n%s\n' "$pass" "$pass" | sudo -n python3 "$tool" create --root "$tmp" --project "$project" --archive "$backup" --confirm SOURCE-STOPPED --passphrase-stdin
printf '%s\n' "$pass" | sudo -n python3 "$tool" verify --archive "$backup" --passphrase-stdin
# Existing target must be refused (no destructive restore).
if printf '%s\n' "$pass" | sudo -n python3 "$tool" restore --archive "$backup" --target "$tmp" --project "$restore_project" --confirm NEW-ISOLATED --passphrase-stdin; then
  echo 'Existing source unexpectedly accepted' >&2; exit 1
fi
printf '%s\n' "$pass" | sudo -n python3 "$tool" restore --archive "$backup" --target "$restored" --project "$restore_project" --confirm NEW-ISOLATED --passphrase-stdin
sudo test -f "$restored/RESTORE-VERIFIED"
sudo test ! -e "$restored/RESTORE-INCOMPLETE"
test "$(sudo docker ps -q --filter "label=com.docker.compose.project=$restore_project" | wc -l)" -eq 0
"${restore[@]}" up -d --no-build --pull never --wait --wait-timeout 300 postgres minio
"${restore[@]}" run --rm --no-deps -T -v "$work/backup-fixture-test:/fixture-test:ro" \
  -e CONNECT_DOCKER_BACKUP_FIXTURE=verify --entrypoint /fixture-test connect-api -test.run '^TestDockerBackupFixture$' -test.v
"${restore[@]}" run --rm --no-deps -T -v "$work/backup-fixture-test:/fixture-test:ro" \
  -e CONNECT_DOCKER_BACKUP_FIXTURE=delete --entrypoint /fixture-test connect-api -test.run '^TestDockerBackupFixture$' -test.v
# Source unchanged; target deletion is scoped.
"${compose[@]}" exec -T postgres psql -U connect_api -d connect_api_go -Atqc "SELECT count(*) FROM connect_api_go.whatsapp_session_bindings WHERE device_jid IS NOT NULL" | grep -qx 2
"${restore[@]}" exec -T postgres psql -U connect_api -d connect_api_go -Atqc "SELECT count(*) FROM connect_api_go.whatsapp_session_bindings WHERE device_jid IS NOT NULL" | grep -qx 1
echo DOCKER_ENCRYPTED_BACKUP_TWO_NATIVE_SESSIONS_MINIO_RESTORE_VERIFIED
