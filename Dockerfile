# syntax=docker/dockerfile:1
FROM node:24-alpine AS manager-build
WORKDIR /manager
COPY manager/package.json manager/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY manager/ ./
RUN npm run build
FROM golang:1.27.5-alpine AS build
RUN apk add --no-cache build-base ca-certificates curl
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY scripts/build-mlow.sh ./scripts/build-mlow.sh
RUN sh scripts/build-mlow.sh /opt/connect-mlow
COPY cmd ./cmd
COPY internal ./internal
COPY docs ./docs
COPY tools ./tools
RUN CGO_ENABLED=1 CGO_CFLAGS="-I/opt/connect-mlow/include" CGO_LDFLAGS="-L/opt/connect-mlow/lib" go build -tags mlow -buildvcs=false -trimpath -ldflags="-s -w" -o /out/connect-api ./cmd/connect-api
# The deployer is a separate Windows executable, downloaded from Manager.
# No Windows runtime or extra container is needed on the Docker server.
RUN mkdir -p /out/findhub-downloads && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags="-s -w -H=windowsgui" -o /out/findhub-downloads/Connect-FindHub-Auth-Deploy.exe ./cmd/findhub-extension-deployer && (cd /out/findhub-downloads && sha256sum Connect-FindHub-Auth-Deploy.exe > Connect-FindHub-Auth-Deploy.exe.sha256)
FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata ffmpeg && addgroup -S -g 10001 connect && adduser -S -D -H -u 10001 -G connect connect && mkdir -p /data && chown 10001:10001 /data
COPY --from=build /out/connect-api /usr/local/bin/connect-api
COPY --from=manager-build /manager/dist /usr/share/connect-manager
COPY --from=build /out/findhub-downloads /usr/share/connect-manager/downloads
COPY THIRD_PARTY_NOTICES.md /usr/share/doc/connect-api/THIRD_PARTY_NOTICES.md
COPY licenses /usr/share/doc/connect-api/licenses
USER 10001:10001
ENV DATA_DIR=/data LISTEN_ADDR=:8080
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 CMD wget -q -O /dev/null http://127.0.0.1:8080/health || exit 1
ENTRYPOINT ["/usr/local/bin/connect-api"]
