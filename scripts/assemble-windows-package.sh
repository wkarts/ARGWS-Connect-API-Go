#!/usr/bin/env bash
# Run from repository root in MSYS2 UCRT64, after building Manager.
set -euo pipefail
out=${1:?Usage: scripts/assemble-windows-package.sh /absolute/package/dir}
prefix=${2:?Specify MLow build prefix}
mkdir -p "$out"
out=$(cd "$out" && pwd)
prefix_win=$(cygpath -m "$prefix")
export CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC=gcc
export CGO_CFLAGS="-I$prefix_win/include"
export CGO_LDFLAGS="-L$prefix_win/lib -static"
bash scripts/build-ffmpeg-windows.sh "$out"
export PATH="$out/bin:$PATH"
go test -tags mlow -count=1 ./...
go build -tags mlow -buildvcs=false -trimpath -ldflags='-s -w' -o "$(cygpath -m "$out")/ConnectApiGo.exe" ./cmd/connect-api
test -f manager/dist/index.html
cp -a manager/dist "$out/manager"
cp -a licenses "$out/licenses"
cp THIRD_PARTY_NOTICES.md "$out/"
cp docs/WINDOWS.md "$out/LEIA-ME.md"
cp deploy/windows/Start-ConnectApi.ps1 "$out/"
