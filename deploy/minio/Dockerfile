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
# Exact upstream source with reviewed dependency upgrades for CI76 findings.
# Go checksum database and pinned sums independently protect new modules.
RUN set -eux; mkdir -p /offer/minio/upstream-lock; cp go.mod go.sum /offer/minio/upstream-lock/; \
    test "$(go env GOVERSION)" = go1.27.5; \
    go get google.golang.org/grpc@v1.79.3 github.com/rabbitmq/amqp091-go@v1.13.0; \
    grep -Fx 'google.golang.org/grpc v1.79.3 h1:sybAEdRIEtvcD68Gx7dmnwjZKlyfuc61Dyo9pGXXkKE=' go.sum; \
    grep -Fx 'google.golang.org/grpc v1.79.3/go.mod h1:KmT0Kjez+0dde/v2j9vzwoAScgEPx/Bw1CYChhHLrHQ=' go.sum; \
    grep -Fx 'github.com/rabbitmq/amqp091-go v1.13.0 h1:L8NA1WtF76C6KA3LAoufjfLgbist/If1UQYcsOjtxXA=' go.sum; \
    grep -Fx 'github.com/rabbitmq/amqp091-go v1.13.0/go.mod h1:Hy4jKW5kQART1u+JkDTF9YYOQUHXqMuhrgxOEeS7G4o=' go.sum; \
    go mod download; go mod verify; go list -m -json all > /offer/minio/modules.json; go mod vendor; \
    cp go.mod go.sum /offer/minio/; cp LICENSE CREDITS /offer/minio/; \
    diff -u /offer/minio/upstream-lock/go.mod go.mod > /offer/minio/go.mod.patch || test "$?" -eq 1; \
    diff -u /offer/minio/upstream-lock/go.sum go.sum > /offer/minio/go.sum.patch || test "$?" -eq 1; \
    tar --sort=name --mtime="@${SOURCE_DATE_EPOCH}" --owner=0 --group=0 --numeric-owner -cf - . | gzip -n > /offer/minio/corresponding-source.tar.gz
WORKDIR /src/mc
RUN set -eux; mkdir -p /offer/mc/upstream-lock; cp go.mod go.sum /offer/mc/upstream-lock/; \
    test "$(go env GOVERSION)" = go1.27.5; \
    go get google.golang.org/grpc@v1.79.3; \
    grep -Fx 'google.golang.org/grpc v1.79.3 h1:sybAEdRIEtvcD68Gx7dmnwjZKlyfuc61Dyo9pGXXkKE=' go.sum; \
    grep -Fx 'google.golang.org/grpc v1.79.3/go.mod h1:KmT0Kjez+0dde/v2j9vzwoAScgEPx/Bw1CYChhHLrHQ=' go.sum; \
    go mod download; go mod verify; go list -m -json all > /offer/mc/modules.json; go mod vendor; \
    cp go.mod go.sum /offer/mc/; cp LICENSE CREDITS /offer/mc/; \
    diff -u /offer/mc/upstream-lock/go.mod go.mod > /offer/mc/go.mod.patch || test "$?" -eq 1; \
    diff -u /offer/mc/upstream-lock/go.sum go.sum > /offer/mc/go.sum.patch || test "$?" -eq 1; \
    tar --sort=name --mtime="@${SOURCE_DATE_EPOCH}" --owner=0 --group=0 --numeric-owner -cf - . | gzip -n > /offer/mc/corresponding-source.tar.gz
FROM source AS binaries
ARG TARGETARCH
WORKDIR /src/minio
RUN set -eux; mkdir /out; \
    case "$TARGETARCH" in amd64|arm64) ;; *) exit 1;; esac; \
    CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" go build -mod=vendor -trimpath -buildvcs=false \
      -ldflags="-s -w -X github.com/minio/minio/cmd.Version=2025-10-15T17:29:55Z -X github.com/minio/minio/cmd.ReleaseTag=RELEASE.2025-10-15T17-29-55Z.wkarts.2 -X github.com/minio/minio/cmd.CommitID=9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a -X github.com/minio/minio/cmd.ShortCommitID=9e49d5e7a648 -X github.com/minio/minio/cmd.CopyrightYear=2025" \
      -o /out/minio .; \
    go version -m /out/minio > /out/minio-buildinfo.txt; \
    grep -F 'google.golang.org/grpc' /out/minio-buildinfo.txt | grep -F 'v1.79.3'; \
    grep -F 'github.com/rabbitmq/amqp091-go' /out/minio-buildinfo.txt | grep -F 'v1.13.0'
WORKDIR /src/mc
RUN set -eux; \
    CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" go build -mod=vendor -tags kqueue -trimpath -buildvcs=false \
      -ldflags="-s -w -X github.com/minio/mc/cmd.Version=2025-08-13T08:35:41Z -X github.com/minio/mc/cmd.ReleaseTag=RELEASE.2025-08-13T08-35-41Z.wkarts.2 -X github.com/minio/mc/cmd.CommitID=7394ce0dd2a80935aded936b09fa12cbb3cb8096 -X github.com/minio/mc/cmd.ShortCommitID=7394ce0dd2a8 -X github.com/minio/mc/cmd.CopyrightYear=2025" \
      -o /out/mc .; \
    go version -m /out/mc > /out/mc-buildinfo.txt; \
    grep -F 'google.golang.org/grpc' /out/mc-buildinfo.txt | grep -F 'v1.79.3'
FROM docker.io/library/alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
LABEL org.opencontainers.image.title="MinIO Community / Connect API Go distribution" \
      org.opencontainers.image.source="https://github.com/wkarts/ARGWS-Connect-API-Go" \
      org.opencontainers.image.version="RELEASE.2025-10-15T17-29-55Z-wkarts.2" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later" \
      org.opencontainers.image.description="Archived official MinIO and mc source with reviewed security dependency upgrades; derived binaries and corresponding source, no upstream maintenance guarantee." \
      io.argws.minio.upstream="9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a" \
      io.argws.minio.mc.upstream="7394ce0dd2a80935aded936b09fa12cbb3cb8096"
COPY --from=binaries /out/minio /usr/local/bin/minio
COPY --from=binaries /out/mc /usr/local/bin/mc
COPY --from=binaries /out/minio-buildinfo.txt /out/mc-buildinfo.txt /usr/share/minio-source/
COPY --from=source /offer/ /usr/share/minio-source/
ENV MINIO_UPDATE=off MINIO_BROWSER=off
WORKDIR /data
EXPOSE 9000
CMD ["minio","server","/data","--console-address",":9001"]
