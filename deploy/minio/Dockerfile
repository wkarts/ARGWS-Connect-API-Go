# syntax=docker/dockerfile:1
# Official open-source MinIO release source (not an old vulnerable OCI mirror).
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS source
RUN apk add --no-cache ca-certificates curl git tar gzip
ARG SOURCE_DATE_EPOCH=1760549395
WORKDIR /src
RUN set -eux; \
    curl -fLsS --retry 3 https://codeload.github.com/minio/minio/tar.gz/9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a -o /tmp/minio.tar.gz; \
    printf '%s  %s\n' '45521908307306e925c98d629e1c17d78c8b72b6ee242b1bfb1409f7d8ee5841' /tmp/minio.tar.gz | sha256sum -c -; \
    mkdir minio; tar -xzf /tmp/minio.tar.gz --strip-components=1 -C minio; rm /tmp/minio.tar.gz; \
    curl -fLsS --retry 3 https://codeload.github.com/minio/mc/tar.gz/7394ce0dd2a80935aded936b09fa12cbb3cb8096 -o /tmp/mc.tar.gz; \
    printf '%s  %s\n' '95cd293c7119f16921a6dc515a1fb74a2227f19fd994b9c8b770a154e802ac44' /tmp/mc.tar.gz | sha256sum -c -; \
    mkdir mc; tar -xzf /tmp/mc.tar.gz --strip-components=1 -C mc; rm /tmp/mc.tar.gz
RUN mkdir -p /offer/recipe /offer/minio /offer/mc
COPY deploy/minio/Dockerfile deploy/minio/build-lock.json deploy/minio/SOURCE-OFFER.md /offer/recipe/
WORKDIR /src/minio
# Vendored dependency source is included, along with upstream notices and
# build recipe, rather than distributing only an AGPL binary.
RUN set -eux; sha256sum go.mod go.sum > /tmp/modules.sha; \
    go mod download; go mod verify; go list -m -json all > /offer/minio/modules.json; go mod vendor; \
    sha256sum -c /tmp/modules.sha; cp LICENSE CREDITS /offer/minio/; \
    tar --sort=name --mtime="@${SOURCE_DATE_EPOCH}" --owner=0 --group=0 --numeric-owner -cf - . | gzip -n > /offer/minio/corresponding-source.tar.gz
WORKDIR /src/mc
RUN set -eux; sha256sum go.mod go.sum > /tmp/modules.sha; \
    go mod download; go mod verify; go list -m -json all > /offer/mc/modules.json; go mod vendor; \
    sha256sum -c /tmp/modules.sha; cp LICENSE CREDITS /offer/mc/; \
    tar --sort=name --mtime="@${SOURCE_DATE_EPOCH}" --owner=0 --group=0 --numeric-owner -cf - . | gzip -n > /offer/mc/corresponding-source.tar.gz
RUN go install aead.dev/minisign/cmd/minisign@v0.2.1
FROM source AS binaries
ARG TARGETARCH
WORKDIR /src/minio
RUN set -eux; mkdir /out; \
    CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" go build -mod=vendor -trimpath -buildvcs=false \
      -ldflags="-s -w -X github.com/minio/minio/cmd.Version=2025-10-15T17:29:55Z -X github.com/minio/minio/cmd.ReleaseTag=RELEASE.2025-10-15T17-29-55Z -X github.com/minio/minio/cmd.CommitID=9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a -X github.com/minio/minio/cmd.ShortCommitID=9e49d5e7a648 -X github.com/minio/minio/cmd.CopyrightYear=2025" \
      -o /out/minio .; \
    case "$TARGETARCH" in amd64) hash=01f866e9c5f9b87c2b09116fa5d7c06695b106242d829a8bb32990c00312e891; sig=74fa8588655245d60a6d2ee441ff8a5905fc0369922465ebea9469fcd4f02d1f;; arm64) hash=14c8c9616cfce4636add161304353244e8de383b2e2752c0e9dad01d4c27c12c; sig=c99f2a102e2a2d73d13e324839b68bf3504eaaba1dc815c456fc2346896dabf1;; *) exit 1;; esac; \
    base="https://github.com/minio/mc/releases/download/RELEASE.2025-08-13T08-35-41Z/mc.linux-$TARGETARCH.RELEASE.2025-08-13T08-35-41Z"; \
    curl -fLsS --retry 3 "$base" -o /out/mc; curl -fLsS --retry 3 "$base.minisig" -o /out/mc.minisig; \
    printf '%s  /out/mc\n' "$hash" | sha256sum -c -; printf '%s  /out/mc.minisig\n' "$sig" | sha256sum -c -; \
    minisign -Vqm /out/mc -x /out/mc.minisig -P 'RWTx5Zr1tiHQLwG9keckT0c45M3AGeHD6IvimQHpyRywVWGbP1aVSGav'; chmod 755 /out/mc; \
    go version -m /out/minio > /out/minio-buildinfo.txt; go version -m /out/mc > /out/mc-buildinfo.txt
FROM docker.io/library/alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
LABEL org.opencontainers.image.title="MinIO Community / Connect API Go distribution" \
      org.opencontainers.image.source="https://github.com/wkarts/ARGWS-Connect-API-Go" \
      org.opencontainers.image.version="RELEASE.2025-10-15T17-29-55Z-wkarts.1" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later" \
      org.opencontainers.image.description="Unmodified archived MinIO upstream source and signed mc client with corresponding source; distribution by Connect API Go, no upstream maintenance guarantee." \
      io.argws.minio.upstream="9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a" \
      io.argws.minio.mc.upstream="7394ce0dd2a80935aded936b09fa12cbb3cb8096"
COPY --from=binaries /out/minio /usr/local/bin/minio
COPY --from=binaries /out/mc /usr/local/bin/mc
COPY --from=binaries /out/minio-buildinfo.txt /out/mc-buildinfo.txt /out/mc.minisig /usr/share/minio-source/
COPY --from=source /offer/ /usr/share/minio-source/
ENV MINIO_UPDATE=off MINIO_BROWSER=off
WORKDIR /data
EXPOSE 9000
CMD ["minio","server","/data","--console-address",":9001"]
