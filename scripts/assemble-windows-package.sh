#!/usr/bin/env bash
# Run from repository root in MSYS2 UCRT64, after building Manager.
set -euo pipefail
out=${1:?Usage: scripts/assemble-windows-package.sh /absolute/package/dir}
prefix=${2:?Specify MLow build prefix}
python scripts/prepare-whatsmeow.py
mkdir -p "$out"
out=$(cd "$out" && pwd)
prefix_win=$(cygpath -m "$prefix")
export CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC=gcc
export CGO_CFLAGS="-I$prefix_win/include"
export CGO_LDFLAGS="-L$prefix_win/lib -static"
# The Go executable uses external FFmpeg (no link-time dependency). Build it
# once and exercise the actual offline CLI before the expensive media build.
go build -tags mlow -buildvcs=false -trimpath -ldflags='-s -w' -o "$(cygpath -m "$out")/ConnectApiGo.exe" ./cmd/connect-api
export CONNECT_SESSION_MIGRATION_TEST_BINARY="$(cygpath -m "$out/ConnectApiGo.exe")"
# Fail fast on the actual Windows ACL/SQLite/import/backup/service paths
# before spending time building FFmpeg. Final full MLow+FFmpeg suite still
# runs below, and the same compiler flags are used for both stages.
echo 'Preflight: native Windows private storage, session migration and service tests'
go test -tags mlow -count=1 -timeout 5m ./internal/connect ./cmd/connect-api \
  -run '^(TestNodeSession|TestSpeechSpool|TestPortableBackup|TestBackup|TestStorageMigration|TestWindows|TestService)'
bash scripts/build-ffmpeg-windows.sh "$out"
export PATH="$out/bin:$PATH"
# Full suite must test the just-built package binary, never a runner copy.
export FFMPEG_PATH="$(cygpath -m "$out/bin/ffmpeg.exe")"
export CONNECT_REQUIRE_PACKAGED_FFMPEG=true
go test -tags mlow -count=1 ./...
go test -count=1 go.mau.fi/whatsmeow -run '^TestCatalogOwner'
test -f manager/dist/index.html
cp -a manager/dist "$out/manager"
# Native, non-elevated browser-extension installation helper. No browser
# profiles or cookies are accessed; it installs an explicitly selected ZIP.
mkdir -p "$out/manager/downloads"
cp -a licenses "$out/licenses"
cp vendor-build-cache/whatsmeow-catalog-source.zip vendor-build-cache/whatsmeow-catalog-source.zip.sha256 "$out/licenses/"
cp THIRD_PARTY_NOTICES.md "$out/"
cp docs/WINDOWS.md "$out/LEIA-ME.md"
cp deploy/windows/Start-ConnectApi.ps1 "$out/"
