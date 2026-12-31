#!/usr/bin/env bash
set -euo pipefail

# DockWer full node — native Linux binary + systemd.
# Provides the complete DockWer API (containers, Compose, files, logs, host shell)
# on the VPS host, without running DockWer itself inside Docker.
#
# Usage:
#   export DOCKWER_API_TOKEN="<existing token>"
#   bash <(curl -fsSL "https://raw.githubusercontent.com/dayunnas/DockWer/main/agent/install-dockwer-node.sh")

INSTALL_DIR="${DOCKWER_NODE_DIR:-/opt/dockwer-node}"
ENV_FILE="/etc/dockwer-node.env"
SERVICE_NAME="dockwer-node"
DOCKWER_VERSION="${DOCKWER_VERSION:-latest}"

if [ "$(id -u)" -ne 0 ]; then
  echo "请以 root 身份运行（或使用 sudo bash ...）" >&2
  exit 1
fi

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "不支持的 CPU 架构：$ARCH（目前支持 x86_64/amd64 和 aarch64/arm64）" >&2; exit 1 ;;
esac

if [ "$DOCKWER_VERSION" = "latest" ]; then
  RELEASE_BASE="${DOCKWER_RELEASE_BASE_URL:-https://github.com/dayunnas/DockWer/releases/latest/download}"
else
  RELEASE_BASE="${DOCKWER_RELEASE_BASE_URL:-https://github.com/dayunnas/DockWer/releases/download/${DOCKWER_VERSION}}"
fi
RELEASE_BASE="${RELEASE_BASE%/}"
ASSET="dockwer-node-linux-${ARCH}.tar.gz"

# Stop legacy lightweight Agent services/containers that commonly occupy 9029.
if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet dockwer-agent 2>/dev/null; then
  echo "检测到旧的轻量 Agent 服务 dockwer-agent，正在停止并禁用..."
  systemctl disable --now dockwer-agent || true
fi
if command -v docker >/dev/null 2>&1; then
  for old in dockwer-node dockwer-agent; do
    if docker ps -a --format '{{.Names}}' 2>/dev/null | grep -qx "$old"; then
      echo "检测到旧的 Docker 版本 $old，正在移除容器（保留已有卷）..."
      docker rm -f "$old" >/dev/null 2>&1 || true
    fi
  done
fi

prompt_with_default() {
  local var_name="$1" prompt="$2" default_val="$3"
  local val="${!var_name:-}"
  if [ -z "$val" ] && [ -r /dev/tty ]; then
    read -r -p "$prompt" val </dev/tty || true
  fi
  printf -v "$var_name" '%s' "${val:-$default_val}"
}

PORT="${DOCKWER_NODE_PORT:-}"
prompt_with_default PORT "DockWer 完整节点端口 [9029]: " "9029"
STACK_DIR="${DOCKWER_NODE_STACK_DIR:-}"
prompt_with_default STACK_DIR "Compose 项目根目录 [/opt/compose]: " "/opt/compose"
TOKEN="${DOCKWER_API_TOKEN:-}"
DEFAULT_TOKEN="$(openssl rand -hex 24 2>/dev/null || date +%s%N | sha256sum | cut -c1-48)"
prompt_with_default TOKEN "API Token（留空自动生成）: " "$DEFAULT_TOKEN"

# Stop an existing native node service / manually started legacy agent before
# checking the listening port. Previously the port check ran before this stop,
# so upgrading a running binary node always failed with "port still in use".
if command -v systemctl >/dev/null 2>&1; then
  systemctl stop "$SERVICE_NAME" 2>/dev/null || true
fi
if command -v pkill >/dev/null 2>&1; then
  pkill -f 'dockwer-agent.mjs' 2>/dev/null || true
  pkill -f '/opt/dockwer-node/dockwer-go' 2>/dev/null || true
fi
sleep 1

if command -v ss >/dev/null 2>&1 && ss -lnt 2>/dev/null | grep -qE "[:.]${PORT}[[:space:]]"; then
  echo "端口 ${PORT} 仍被占用，占用进程如下：" >&2
  ss -lntp 2>/dev/null | grep -E "[:.]${PORT}[[:space:]]" >&2 || true
  echo "请停止占用进程后重试，或指定其他端口重新安装：" >&2
  echo "  export DOCKWER_NODE_PORT=9030" >&2
  exit 1
fi

if ! command -v docker >/dev/null 2>&1; then
  echo "提示：未检测到 docker 命令。DockWer 节点本身和 SSH 终端可运行，但在安装 Docker CLI 前无法管理容器。" >&2
fi

echo "下载 DockWer 完整节点二进制（${ARCH}）：${RELEASE_BASE}/${ASSET}"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT
if ! curl -fL --retry 3 --retry-delay 2 "${RELEASE_BASE}/${ASSET}" -o "${TMP_DIR}/${ASSET}"; then
  echo "下载失败：${RELEASE_BASE}/${ASSET}" >&2
  echo "请确认版本 ${DOCKWER_VERSION} 的 GitHub Release 已包含 ${ASSET}，且 VPS 可以访问 GitHub。" >&2
  exit 1
fi

if command -v systemctl >/dev/null 2>&1; then
  systemctl stop "$SERVICE_NAME" 2>/dev/null || true
fi
mkdir -p "$INSTALL_DIR" "$STACK_DIR"
tar -xzf "${TMP_DIR}/${ASSET}" -C "$INSTALL_DIR"
chmod +x "$INSTALL_DIR/dockwer-go"

cat > "$ENV_FILE" <<EOF
DOCKWER_HOST=0.0.0.0
DOCKWER_PORT=$PORT
DOCKWER_ROOT_DIR=$INSTALL_DIR
DOCKWER_DATA_DIR=$INSTALL_DIR/data
DOCKWER_RUNTIME=real
DOCKWER_API_TOKEN=$TOKEN
DOCKWER_NODE_ONLY=1
DOCKWER_UPDATE_SERVICE=dockwer-node
DOCKWER_STACK_DIR=$STACK_DIR
DOCKWER_FILE_ROOT=/
DOCKWER_SELF_CONTAINER=dockwer-node
DOCKWER_COMPOSE_FILENAME=compose.yaml
TZ=Asia/Shanghai
EOF
chmod 600 "$ENV_FILE"

if ! command -v systemctl >/dev/null 2>&1; then
  echo "未检测到 systemd，无法注册服务。请手动运行：" >&2
  echo "  set -a; . $ENV_FILE; set +a; $INSTALL_DIR/dockwer-go" >&2
  exit 1
fi

cat > "/etc/systemd/system/${SERVICE_NAME}.service" <<EOF
[Unit]
Description=DockWer Full Node (native binary)
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=$ENV_FILE
ExecStart=$INSTALL_DIR/dockwer-go
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable --now "$SERVICE_NAME"

READY=0
for _ in $(seq 1 40); do
  if curl -fsS "http://127.0.0.1:${PORT}/api/v1/system/theme" >/dev/null 2>&1; then
    READY=1
    break
  fi
  sleep 1
done
if [ "$READY" -ne 1 ]; then
  echo "DockWer 节点启动超时，最近日志：" >&2
  journalctl -u "$SERVICE_NAME" -n 40 --no-pager >&2 || true
  exit 1
fi

IP="$(hostname -I 2>/dev/null | awk '{print $1}')"
IP="${IP:-<服务器IP>}"
cat <<EOF

✅ DockWer 完整节点（二进制）已安装并启动

Agent 地址（公网 VPS 请使用公网 IP）:
  http://${IP}:${PORT}

API Token:
  ${TOKEN}

安装目录:
  ${INSTALL_DIR}

Compose 根目录:
  ${STACK_DIR}

当前版本:
  $(curl -fsS "http://127.0.0.1:${PORT}/api/v1/system/app_version" 2>/dev/null || echo unknown)

管理命令:
  systemctl status ${SERVICE_NAME}
  systemctl restart ${SERVICE_NAME}
  journalctl -u ${SERVICE_NAME} -f
EOF
