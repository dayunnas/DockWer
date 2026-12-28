FROM docker:27-cli AS dockercli

FROM node:22-alpine

WORKDIR /app
ENV NODE_ENV=production \
    DOCKWER_HOST=0.0.0.0 \
    DOCKWER_PORT=9028 \
    DOCKWER_DATA_DIR=/app/data \
    DOCKWER_RUNTIME=auto \
    DOCKWER_STACK_DIR=/opt/compose \
    DOCKWER_FILE_ROOT=/app \
    DOCKWER_COMPOSE_FILENAME=compose.yaml \
    DOCKWER_SELF_CONTAINER=dockwer

# Docker CLI + Compose v2 plugin: real container / compose control uses the
# mounted /var/run/docker.sock, never a simulated state machine.
COPY --from=dockercli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=dockercli /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/libexec/docker/cli-plugins/docker-compose
RUN chmod +x /usr/local/bin/docker /usr/local/libexec/docker/cli-plugins/docker-compose

COPY package*.json ./
RUN npm ci --omit=dev --no-audit --no-fund

COPY server ./server
COPY public ./public
COPY site ./site
COPY agent ./agent
COPY brand ./brand

RUN mkdir -p /app/data /opt/compose
EXPOSE 9028
VOLUME ["/app/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD wget -qO- http://127.0.0.1:9028/api/v1/system/theme >/dev/null || exit 1

CMD ["node", "server/index.js"]
