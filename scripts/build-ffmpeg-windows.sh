#!/usr/bin/env bash
# Build a separate, replaceable LGPL FFmpeg executable from the pinned source.
# Intended for MSYS2 UCRT64 with GCC, make, NASM, xz, curl and coreutils.
set -euo pipefail
output=${1:?Usage: scripts/build-ffmpeg-windows.sh /absolute/package/dir}
mkdir -p "$output/bin" "$output/third-party/ffmpeg"
output=$(cd "$output" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
version=9.1
archive="ffmpeg-$version.tar.xz"
sha=1a4d394ae63d190a526cd052eb4415c156b5c5e2df37efab41a7de0b8fde2433
cd "$work"
curl --fail --location --silent --show-error --proto '=https' --proto-redir '=https' --retry 2 --max-time 180 "https://ffmpeg.org/releases/$archive" -o "$archive"
printf '%s  %s\n' "$sha" "$archive" | sha256sum -c -
tar -xJf "$archive"
cd "ffmpeg-$version"
args=(--disable-autodetect --disable-network --disable-doc --disable-debug --disable-ffplay --disable-ffprobe --disable-shared --enable-static --extra-ldflags=-static)
./configure "${args[@]}"
make -j"${FFMPEG_BUILD_JOBS:-4}"
test -f ffmpeg.exe
./ffmpeg.exe -version
./ffmpeg.exe -L > "$output/third-party/ffmpeg/license.txt"
if ! tr "\r\n" "  " < "$output/third-party/ffmpeg/license.txt" | grep -Eqi 'GNU[[:space:]]+Lesser[[:space:]]+General[[:space:]]+Public[[:space:]]+License' || ! grep -Eq '^#define CONFIG_GPL 0$' config.h || ! grep -Eq '^#define CONFIG_NONFREE 0$' config.h; then
  echo 'Unexpected GPL FFmpeg configuration' >&2
  exit 1
fi
cp ffmpeg.exe "$output/bin/"
cp ../"$archive" COPYING.LGPLv2.1 LICENSE.md "$output/third-party/ffmpeg/"
printf 'Source: https://ffmpeg.org/releases/%s\nSHA256: %s\nConfiguration: ./configure %s\n' "$archive" "$sha" "${args[*]}" > "$output/third-party/ffmpeg/BUILD.txt"
