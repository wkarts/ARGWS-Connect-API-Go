#!/bin/sh
# Build the same SMPL/MLow codec family used by the existing audio driver.
# Pinned source, hash checked before extraction; static library, no runtime download.
set -eu
prefix=${1:?Usage: scripts/build-mlow.sh /absolute/install/prefix}
case "$prefix" in /*) ;; *) echo "Install prefix must be absolute" >&2; exit 2;; esac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT HUP INT TERM
version=1.0.1
archive="opus-mlow-$version.tar.gz"
url="https://github.com/edgardmessias/opus_mlow/releases/download/v$version/$archive"
sha=2b730f9ccbc13b02b9360e889079ef2ca831cbf181fa8cb2dae634f532f76ca0
curl --fail --location --silent --show-error --proto '=https' --proto-redir '=https' --retry 2 --max-time 120 --output "$work/$archive" "$url"
(cd "$work" && printf '%s  %s\n' "$sha" "$archive" | sha256sum -c -)
tar -xzf "$work/$archive" -C "$work"
cd "$work/opus-mlow-$version"
./configure --prefix="$prefix" --disable-shared --enable-static --disable-doc --disable-extra-programs
make -j"${MLow_BUILD_JOBS:-2}"
make install
test -f "$prefix/lib/libopus.a"
grep -q 'OPUS_SET_USE_SMPL_REQUEST' "$prefix/include/opus-mlow/opus_defines.h"
