# DockWer Agent

DockWer Agent 是 DockWer 分布式架构中的远程节点组件，通过 API Token 保护远程 Docker 控制能力。

## 安装

在 DockWer 的「Agent 节点」页面点击“安装命令”，复制其中一条在目标服务器执行（页面命令从 GitHub 仓库获取本目录脚本）；也可以直接使用 GitHub 上的本目录脚本：

- `install-dockwer-node.sh`：完整 DockWer 远程节点（Linux Static Binary + systemd，无需 Node.js，终端直连宿主机 Shell）
- `install-dockwer-agent.sh`：Linux + systemd，安装 `dockwer-agent.mjs` 为系统服务
- `install-dockwer-agent-docker.sh`：Docker 模式，适合 Linux / macOS / Unraid / OpenWrt
- `install-dockwer-agent-macos.sh`：macOS launchd 用户服务
- `install-dockwer-agent-unraid.sh`：Unraid 上的 Docker 安装封装

直接执行 GitHub 版本时，脚本默认从 `https://raw.githubusercontent.com/dayunnas/DockWer/main/agent` 下载 `dockwer-agent.mjs`。如需走自己的服务器，可设置：

```bash
export GITHUB_BASE_URL="http://192.168.1.10:9028/agent"  # 替换为你的 DockWer 内网地址
```

## 运行要求

- Node.js 18+（Docker 模式使用 `node:20-alpine`）
- Docker CLI / Docker socket
- 放行 Agent 端口（默认 `19029/TCP`）

## 配置

`dockwer-agent.mjs` 支持以下环境变量：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `DOCKWER_API_TOKEN` | 必填 | API 认证令牌 |
| `DOCKWER_API_PORT` | `19029` | Agent 监听端口 |
| `DOCKWER_STACK_DIR` | `/opt/docker-compose` | Compose 项目根目录 |
| `DOCKWER_SELF_CONTAINER` | `dockwer-agent` | Agent 自身容器名 |

Agent 提供 `/health`、`/system/stats`、`/containers/list`、`/containers/:id/action` 与 `/compose/list` 接口。DockWer 默认的本地演示运行时不依赖 Agent；在真实节点上部署后，可使用同一套安装脚本作为远程节点组件。
