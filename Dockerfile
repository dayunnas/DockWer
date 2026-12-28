FROM node:20-alpine

WORKDIR /app
ENV NODE_ENV=production \
    DOCKWER_HOST=0.0.0.0 \
    DOCKWER_PORT=9028 \
    DOCKWER_DATA_DIR=/app/data

COPY package*.json ./
RUN npm ci --omit=dev --no-audit --no-fund

COPY server ./server
COPY public ./public
COPY site ./site
COPY agent ./agent
COPY brand ./brand

RUN mkdir -p /app/data
EXPOSE 9028
VOLUME ["/app/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD wget -qO- http://127.0.0.1:9028/api/v1/system/theme >/dev/null || exit 1

CMD ["node", "server/index.js"]
