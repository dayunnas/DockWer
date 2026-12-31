#!/usr/bin/env bash
set -euo pipefail

# DockWer Agent installer for Linux (systemd).
# One-line usage:
#   curl -fsSL http://<DockWer地址>:9028/agent/install-dockwer-agent.sh | bash
BASE_URL="${GITHUB_BASE_URL:-https://raw.githubusercontent.com/dayunnas/DockWer/main/agent}"
BASE_URL="${BASE_URL%/}"
INSTALL_DIR="${DOCKWER_AGENT_DIR:-/opt/dockwer-agent}"
ENV_FILE="/etc/dockwer-agent.env"
SERVICE_NAME="dockwer-agent"

if [ "$(id -u)" -ne 0 ]; then
  echo "请以 root 身份运行（或使用 sudo bash ...）" >&2
  exit 1
fi

node_supported() {
  command -v node >/dev/null 2>&1 || return 1
  local major
  major="$(node -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0)"
  [ "${major:-0}" -ge 18 ] 2>/dev/null
}

docker_install_hint() {
  cat >&2 <<'EOF'
可以改用 Docker 安装（无需宿主机 Node.js，只需已安装 Docker）：
  export GITHUB_BASE_URL="https://raw.githubusercontent.com/dayunnas/DockWer/main/agent"
  bash <(curl -fsSL "$GITHUB_BASE_URL/install-dockwer-agent-docker.sh")
EOF
}

if ! node_supported; then
  echo "未检测到 Node.js 18+，正在尝试自动安装 Node.js 20..."
  if command -v apt-get >/dev/null 2>&1; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -y >/dev/null 2>&1 || true
    apt-get install -y ca-certificates curl gnupg >/dev/null 2>&1 || true
    curl -fsSL https://deb.nodesource.com/setup_20.x | bash - || true
    apt-get install -y nodejs || true
  elif command -v dnf >/dev/null 2>&1; then
    curl -fsSL https://rpm.nodesource.com/setup_20.x | bash - || true
    dnf install -y nodejs || true
  elif command -v yum >/dev/null 2>&1; then
    curl -fsSL https://rpm.nodesource.com/setup_20.x | bash - || true
    yum install -y nodejs || true
  elif command -v apk >/dev/null 2>&1; then
    apk add --no-cache nodejs || true
  fi
  if ! node_supported; then
    echo "自动安装 Node.js 18+ 失败（可能是系统源或网络不可用）。" >&2
    docker_install_hint
    exit 1
  fi
  echo "Node.js 安装完成：$(node -v)"
fi
if ! command -v docker >/dev/null 2>&1; then
  echo "提示：未检测到 docker 命令，Agent 将启动，但在安装 Docker 之前无法管理容器。" >&2
fi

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
prompt_with_default STACK_DIR "Compose 项目根目录 [/mnt/compose]: " "/mnt/compose"
TOKEN="${DOCKWER_API_TOKEN:-}"
DEFAULT_TOKEN="$(openssl rand -hex 24 2>/dev/null || date +%s%N | sha256sum | cut -c1-48)"
prompt_with_default TOKEN "API Token（留空自动生成）: " "$DEFAULT_TOKEN"

mkdir -p "$INSTALL_DIR"
curl -fsSL "$BASE_URL/dockwer-agent.mjs" -o "$INSTALL_DIR/dockwer-agent.mjs"
chmod +x "$INSTALL_DIR/dockwer-agent.mjs"
mkdir -p "$STACK_DIR"
cat > "$ENV_FILE" <<EOF
DOCKWER_API_PORT=$PORT
DOCKWER_API_HOST=0.0.0.0
DOCKWER_API_TOKEN=$TOKEN
DOCKWER_STACK_DIR=$STACK_DIR
DOCKWER_SELF_CONTAINER=dockwer-agent
TZ=Asia/Shanghai
EOF
chmod 600 "$ENV_FILE"

cat > "/etc/systemd/system/$SERVICE_NAME.service" <<EOF
[Unit]
Description=DockWer Agent
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=$ENV_FILE
ExecStart=$(command -v node) $INSTALL_DIR/dockwer-agent.mjs
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable --now "$SERVICE_NAME"

IP="$(hostname -I 2>/dev/null | awk '{print $1}')"
IP="${IP:-<服务器IP>}"
cat <<EOF

✅ DockWer Agent 安装完成

Agent 地址:
  http://$IP:$PORT

API Token:
  $TOKEN

Compose 目录:
  $STACK_DIR

管理命令:
  systemctl status $SERVICE_NAME
  systemctl restart $SERVICE_NAME
  journalctl -u $SERVICE_NAME -f
EOF
