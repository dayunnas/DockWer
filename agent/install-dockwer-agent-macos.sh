#!/usr/bin/env bash
set -euo pipefail

# DockWer Agent for macOS (launchd user agent).
BASE_URL="${GITHUB_BASE_URL:-https://raw.githubusercontent.com/dayunnas/DockWer/main/agent}"
BASE_URL="${BASE_URL%/}"
INSTALL_DIR="$HOME/.dockwer-agent"
PLIST="$HOME/Library/LaunchAgents/top.symedia.dockwer.agent.plist"
mkdir -p "$INSTALL_DIR" "$HOME/Library/LaunchAgents"
if ! command -v node >/dev/null 2>&1; then
  echo "请先安装 Node.js 18+：brew install node" >&2
  exit 1
fi
curl -fsSL "$BASE_URL/dockwer-agent.mjs" -o "$INSTALL_DIR/dockwer-agent.mjs"

read -r -p "API 端口 [19029]: " INPUT_PORT || true
PORT="${INPUT_PORT:-19029}"
read -r -p "Compose 根目录 [$HOME/docker]: " INPUT_STACK || true
STACK_DIR="${INPUT_STACK:-$HOME/docker}"
read -r -p "API Token（留空自动生成）: " INPUT_TOKEN || true
TOKEN="${INPUT_TOKEN:-$(openssl rand -hex 24)}"
mkdir -p "$STACK_DIR"

cat > "$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>top.symedia.dockwer.agent</string>
  <key>ProgramArguments</key><array><string>$(command -v node)</string><string>$INSTALL_DIR/dockwer-agent.mjs</string></array>
  <key>EnvironmentVariables</key><dict>
    <key>DOCKWER_API_PORT</key><string>$PORT</string>
    <key>DOCKWER_API_TOKEN</key><string>$TOKEN</string>
    <key>DOCKWER_STACK_DIR</key><string>$STACK_DIR</string>
  </dict>
  <key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>$INSTALL_DIR/agent.out.log</string>
  <key>StandardErrorPath</key><string>$INSTALL_DIR/agent.err.log</string>
</dict></plist>
EOF
launchctl unload "$PLIST" 2>/dev/null || true
launchctl load "$PLIST"

IP="$(ipconfig getifaddr en0 2>/dev/null || echo '<Mac的IP>')"
cat <<EOF

✅ DockWer Agent (macOS) 安装完成

Agent 地址:
  http://$IP:$PORT

API Token:
  $TOKEN

Compose 目录:
  $STACK_DIR

管理命令:
  launchctl list | grep dockwer
  tail -f $INSTALL_DIR/agent.out.log
EOF
