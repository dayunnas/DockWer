# syntax=docker/dockerfile:1
FROM golang:1.23-alpine AS gobuild
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/dockwer-go .

FROM docker:27-cli AS dockercli

FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app

ENV DOCKWER_HOST=0.0.0.0 \
    DOCKWER_PORT=9028 \
    DOCKWER_DATA_DIR=/app/data \
    DOCKWER_RUNTIME=real \
    DOCKWER_STACK_DIR=/opt/compose \
    DOCKWER_FILE_ROOT=/app \
    DOCKWER_COMPOSE_FILENAME=compose.yaml \
    DOCKWER_SELF_CONTAINER=dockwer

COPY --from=dockercli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=dockercli /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/libexec/docker/cli-plugins/docker-compose
RUN chmod +x /usr/local/bin/docker /usr/local/libexec/docker/cli-plugins/docker-compose

COPY --from=gobuild /out/dockwer-go /app/dockwer-go
COPY public ./public
COPY site ./site
COPY agent ./agent
COPY brand ./brand

RUN mkdir -p /app/data /opt/compose
EXPOSE 9028
VOLUME ["/app/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD wget -qO- "http://127.0.0.1:${DOCKWER_PORT:-9028}/api/v1/system/theme" >/dev/null || exit 1

CMD ["/app/dockwer-go"]
