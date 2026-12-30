#!/usr/bin/env bash
set -euo pipefail

# DockWer full remote node. Runs a real DockWer instance with its own Docker
# socket mount; add http://<host>:9029 + the printed API token as an Agent in
# the main DockWer. All agent-scoped Docker/Compose/file/terminal APIs are then
# served by that remote DockWer instance.
IMAGE="${DOCKWER_IMAGE:-ghcr.io/dayunnas/dockwer:latest}"
PORT="${DOCKWER_NODE_PORT:-9029}"
NAME="${DOCKWER_NODE_NAME:-dockwer-node}"
DATA_VOLUME="${DOCKWER_NODE_DATA_VOLUME:-dockwer_node_data}"
STACK_VOLUME="${DOCKWER_NODE_STACK_VOLUME:-dockwer_node_stacks}"
TOKEN="${DOCKWER_API_TOKEN:-$(openssl rand -hex 24 2>/dev/null || date +%s%N | sha256sum | cut -c1-48)}"

if ! command -v docker >/dev/null 2>&1; then
  echo "Docker is required on this node" >&2
  exit 1
fi
if ! docker info >/dev/null 2>&1; then
  echo "Cannot access Docker daemon. Run as root or join the docker group." >&2
  exit 1
fi

docker rm -f "$NAME" >/dev/null 2>&1 || true
docker volume create "$DATA_VOLUME" >/dev/null
docker volume create "$STACK_VOLUME" >/dev/null
if ! docker run -d \
  --name "$NAME" \
  --restart unless-stopped \
  -p "${PORT}:9028" \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v "${DATA_VOLUME}:/app/data" \
  -v "${STACK_VOLUME}:/opt/compose" \
  -e TZ=Asia/Shanghai \
  -e DOCKWER_RUNTIME=real \
  -e DOCKWER_SELF_CONTAINER="$NAME" \
  -e DOCKWER_STACK_DIR=/opt/compose \
  -e DOCKWER_FILE_ROOT=/app \
  -e DOCKWER_API_TOKEN="$TOKEN" \
  "$IMAGE" >/dev/null; then
  cat >&2 <<EOF
DockWer 完整节点启动失败。常见原因：
1. 端口 ${PORT} 已被占用（例如之前安装的轻量 Agent 服务或容器）。
   如果之前使用二进制安装：systemctl disable --now dockwer-agent
   如果之前使用 Docker 安装：docker rm -f dockwer-agent
2. 无法拉取镜像 ${IMAGE}，可以设置 DOCKWER_IMAGE 使用可访问的镜像地址。
EOF
  exit 1
fi

for i in $(seq 1 40); do
  if curl -fsS "http://127.0.0.1:${PORT}/api/v1/system/theme" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

IP="$(hostname -I 2>/dev/null | awk '{print $1}')"
IP="${IP:-<SERVER_IP>}"
cat <<EOF

DockWer full node is running.

Agent address: http://${IP}:${PORT}
API token:     ${TOKEN}

In the main DockWer dashboard: Agents -> Add Agent -> use the address and token
above. The remote node exposes the full Docker / Compose / file / terminal API.
Default web login on the node itself: admin / password (change it if exposed).

Logs: docker logs -f ${NAME}
Stop: docker rm -f ${NAME}
EOF
