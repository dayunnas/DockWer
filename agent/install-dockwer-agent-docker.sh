#!/usr/bin/env bash
set -euo pipefail

# DockWer Agent (Docker mode) — works on Linux, macOS, Unraid and OpenWrt with Docker.
BASE_URL="${GITHUB_BASE_URL:-https://raw.githubusercontent.com/dayunnas/DockWer/main/agent}"
BASE_URL="${BASE_URL%/}"
WORK_DIR="${DOCKWER_AGENT_DIR:-$HOME/.dockwer-agent}"
mkdir -p "$WORK_DIR"
curl -fsSL "$BASE_URL/dockwer-agent.mjs" -o "$WORK_DIR/dockwer-agent.mjs"

prompt_with_default() {
  local var_name="$1" prompt="$2" default_val="$3"
  local val="${!var_name:-}"
  if [ -z "$val" ] && [ -r /dev/tty ]; then
    read -r -p "$prompt" val </dev/tty || true
  fi
  printf -v "$var_name" '%s' "${val:-$default_val}"
}

PORT="${DOCKWER_API_PORT:-}"
prompt_with_default PORT "API 端口 [19029]: " "19029"
STACK_DIR="${DOCKWER_STACK_DIR:-}"
prompt_with_default STACK_DIR "宿主机 Compose 根目录 [/mnt/compose]: " "/mnt/compose"
TOKEN="${DOCKWER_API_TOKEN:-}"
DEFAULT_TOKEN="$(openssl rand -hex 24 2>/dev/null || date +%s%N | md5sum | cut -c1-32)"
prompt_with_default TOKEN "API Token（留空自动生成）: " "$DEFAULT_TOKEN"
mkdir -p "$STACK_DIR"

cat > "$WORK_DIR/docker-compose.yml" <<EOF
services:
  dockwer-agent:
    image: node:20-alpine
    container_name: dockwer-agent
    restart: unless-stopped
    network_mode: host
    environment:
      - DOCKWER_API_PORT=$PORT
      - DOCKWER_API_TOKEN=$TOKEN
      - DOCKWER_STACK_DIR=/opt/docker-compose
      - DOCKWER_SELF_CONTAINER=dockwer-agent
      - DOCKER_SOCKET=/var/run/docker.sock
      - TZ=Asia/Shanghai
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - $WORK_DIR/dockwer-agent.mjs:/app/dockwer-agent.mjs:ro
      - $STACK_DIR:/opt/docker-compose
    command: ["node", "/app/dockwer-agent.mjs"]
EOF

(cd "$WORK_DIR" && docker compose -f docker-compose.yml up -d)

IP="$(hostname -I 2>/dev/null | awk '{print $1}')"
IP="${IP:-<服务器IP>}"
cat <<EOF

✅ DockWer Agent (Docker) 已启动

Agent 地址:
  http://$IP:$PORT

API Token:
  $TOKEN

Compose 目录:
  $STACK_DIR

查看日志:
  docker logs -f dockwer-agent
EOF
