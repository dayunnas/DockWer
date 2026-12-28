#!/usr/bin/env bash
set -euo pipefail

# Unraid: install as a root-level systemd service using Node from the NerdTools/User Scripts ecosystem.
echo "DockWer Agent · Unraid 安装"
echo "将使用 Docker 模式安装到 /mnt/user/appdata/dockwer-agent"
export DOCKWER_AGENT_DIR="/mnt/user/appdata/dockwer-agent"
BASE_URL="${GITHUB_BASE_URL:-https://raw.githubusercontent.com/dayunnas/DockWer/main/agent}"
export GITHUB_BASE_URL="$BASE_URL"
curl -fsSL "$BASE_URL/install-dockwer-agent-docker.sh" | bash
