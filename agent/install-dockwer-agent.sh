#!/usr/bin/env bash
set -euo pipefail

# DockWer Agent installer for Linux (systemd).
# One-line usage:
#   curl -fsSL http://YOUR_DOCKWER_HOST:9028/agent/install-dockwer-agent.sh | bash
BASE_URL="${GITHUB_BASE_URL:-https://raw.githubusercontent.com/dayunnas/DockWer/main/agent}"
BASE_URL="${BASE_URL%/}"
INSTALL_DIR="${DOCKWER_AGENT_DIR:-/opt/dockwer-agent}"
ENV_FILE="/etc/dockwer-agent.env"
SERVICE_NAME="dockwer-agent"

if [ "$(id -u)" -ne 0 ]; then
  echo "请以 root 身份运行（或使用 sudo bash ...）" >&2
  exit 1
fi
if ! command -v node >/dev/null 2>&1; then
  echo "未检测到 Node.js 18+，请先安装：curl -fsSL https://deb.nodesource.com/setup_20.x | bash - && apt-get install -y nodejs" >&2
  exit 1
fi
if ! command -v docker >/dev/null 2>&1; then
  echo "提示：未检测到 docker 命令，Agent 将启动，但在安装 Docker 之前无法管理容器。" >&2
fi

read -r -p "API 端口 [19029]: " INPUT_PORT || true
PORT="${INPUT_PORT:-19029}"
read -r -p "Compose 项目根目录 [/mnt/compose]: " INPUT_STACK || true
STACK_DIR="${INPUT_STACK:-/mnt/compose}"
read -r -p "API Token（留空自动生成）: " INPUT_TOKEN || true
TOKEN="${INPUT_TOKEN:-$(openssl rand -hex 24 2>/dev/null || date +%s%N | sha256sum | cut -c1-48)}"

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
