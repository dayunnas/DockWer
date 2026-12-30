# DockWer

[![CI](https://github.com/dayunnas/DockWer/actions/workflows/ci.yml/badge.svg)](https://github.com/dayunnas/DockWer/actions/workflows/ci.yml)
[![Publish Docker image](https://github.com/dayunnas/DockWer/actions/workflows/docker-publish.yml/badge.svg)](https://github.com/dayunnas/DockWer/actions/workflows/docker-publish.yml)
[![GitHub](https://img.shields.io/badge/GitHub-dayunnas%2FDockWer-181717?logo=github)](https://github.com/dayunnas/DockWer)
[![License: MIT](https://img.shields.io/badge/License-MIT-5eead4.svg)](LICENSE)

**DockWer** 是对 DockTer 进行逆向分析后完成的功能重实现：保留 DockTer 1.0.2.37 的管理界面、中文文案与交互流程，替换为原创的 **DockWer** 品牌、灯塔「W」Logo、自研 **Go 后端**（`backend/`）、文档站与部署脚本。Go 后端通过 Docker Engine API、Docker CLI 与 Docker Compose v2 真实管理宿主机上的容器、镜像、网络、卷与 Compose 项目；`server/` 下的旧 Node.js 实现保留为无 Docker 的界面演示预览与历史兼容层。

> 本项目仅用于学习、研究与合法的自托管场景。请勿用于任何违法违规用途。

![DockWer 品牌标志](brand/logo-light.png)

**GitHub 仓库**：<https://github.com/dayunnas/DockWer> · **问题反馈**：<https://github.com/dayunnas/DockWer/issues>

## ✨ 功能总览

DockWer 与 DockTer 保持内容和功能一致，涵盖 6 大核心模块及完整资源管理：

| 模块 | 能力 |
| --- | --- |
| **导航页 Dashboard** | 容器卡片 / 自定义卡片、分组管理、拖拽排序、侧边栏 / 标签页导航、网络模式切换、统计卡片与标语时钟视图、背景图片 / 视频、卡片透明度 / 图标形状 / 字号 / 全局标题色、搜索引擎与网络检测设置 |
| **容器管理** | 列表 / 卡片双视图、实时 CPU 与内存、启动 / 停止 / 重启 / 更新 / 删除、批量操作、7 个详情标签页（概览 / 监控 / 日志 / 终端 / 自定义 / 设置 / Compose）、Docker Run 创建、转 Compose、置顶排序、任务进度、缩放、分组与图标匹配 |
| **Compose 管理** | 多项目列表 / 卡片、新建与 YAML 编辑、环境变量 `.env`、启停 / 重启 / 构建 / 更新 / 删除、批量操作、公共环境变量、硬编码值替换预览与执行、一键备份 ZIP、实时日志、置顶、缩放 |
| **Agent 管理** | 节点列表 / 卡片、添加与编辑、Token 鉴权测试、套餐 / 价格 / 周期 / 到期 / 流量配额 / 带宽设置、系统监控与容器列表同步、批量测试 / 删除、节点切换、拖拽排序；`agent/install-dockwer-node.sh` 以静态二进制 + systemd 部署完整远程 DockWer 节点，Agent 作用域下的全部 HTTP / WebSocket API 经代理到远端真实 Docker 与宿主机终端 |
| **文件管理** | 接近 PC 级体验的多标签文件浏览器、收藏夹、目录树与面包屑、隐藏文件、排序、搜索、复制 / 剪切 / 粘贴、重命名、删除、新建目录、文本在线编辑（CodeMirror）、图片预览、拖拽 / 多选上传、整文件夹 ZIP 上传、单文件 / 批量 ZIP 下载 |
| **图标管理** | 18+ 内置矢量图标、单文件 / 批量上传、URL 下载、从网页抓取 favicon、一键匹配容器 / Compose / 自定义卡片图标、手动改选、批量删除、按类型筛选、搜索与排序 |
| **资源管理** | 镜像列表 / 拉取 / 批量删除 / 悬空镜像清理、网络列表 / 创建 / 详情 / 删除、存储卷列表 / 创建 / 详情 / 清理、端口管理、Docker 设置与加速源 / 代理 |
| **系统与通知** | 登录与账号设置、头像上传、修改用户名 / 密码、Telegram / 企业微信通知配置、Telegram 机器人容器管理命令（查看/启停/重启/日志/更新）、Docker Bot 更新检查 / 自动更新、实时系统日志（SSE）、全局备份与恢复、主题切换、页面标题与 Favicon 设置 |

## 📸 界面预览

| 登录页 | 可视化导航页 |
| --- | --- |
| ![登录页](screens/01-login.png) | ![导航页](screens/02-dashboard.png) |

| 容器管理 | Compose 管理 |
| --- | --- |
| ![容器管理](screens/pages/containers.png) | ![Compose 管理](screens/pages/compose.png) |

| Agent 管理 | 文件管理 |
| --- | --- |
| ![Agent 管理](screens/pages/agents.png) | ![文件管理](screens/pages/file-manager.png) |

官网与文档站截图见 [官方社区页](screens/10-landing.png) 与 [Wiki 文档](screens/11-docs.png)。

## 🎨 原创品牌

- **Logo**：[brand/logo-light.png](brand/logo-light.png) / [brand/logo-dark.png](brand/logo-dark.png)
- **图标**：[brand/favicon.png](brand/favicon.png)
- **矢量源文件**：[brand/dockwer-logo.svg](brand/dockwer-logo.svg) / [brand/dockwer-icon.svg](brand/dockwer-icon.svg)
- **设计含义**：深青色灯塔港湾徽章 + 渐变「W」+ 金色航标与海面波纹，代表“为容器导航、让 NAS 管理更简单”。全部图形与字标均由 [scripts/generate-logo.mjs](scripts/generate-logo.mjs) 程序化绘制，未复用 DockTer 的任何 Logo 素材。
- 前端包中所有 DockTer 文案、Logo、favicon、Apple Touch Icon 与安装命令均已替换为 DockWer。替换流程见 [scripts/brand-frontend.mjs](scripts/brand-frontend.mjs)。

## 🚀 快速开始

### 环境要求

- Go 1.23+（Docker 镜像多阶段构建，最终镜像为 Alpine + Go 静态二进制）
- Docker Engine 与 Compose v2（生产真实模式）
- 可选：Node.js 20+ 与 npm（仅运行旧 Node 演示预览、前端品牌/文档脚本与 Playwright 测试）
- npm 9+
- 现代浏览器（Chrome / Edge / Firefox / Safari）

### 启动

```bash
git clone https://github.com/dayunnas/DockWer.git
cd DockWer
cd backend
go build -o ../dockwer-go .
cd ..
sudo DOCKWER_STACK_DIR=/opt/compose ./dockwer-go
```

打开 **http://localhost:9028**

```text
默认账号：admin
默认密码：password
```

首次登录后可在「设置 → 账号设置」修改密码。后端说明：

- **Go 后端（生产，推荐）**：`backend/` 编译出的 `dockwer-go` 二进制；真实 Docker 运行时，所有容器 / Compose / 镜像 / 网络 / 卷 / 日志 / 终端 / 任务 / 文件管理 / Agent 代理均由 Go 服务处理。Docker 镜像默认运行它。
- **Node.js 旧后端（仅演示）**：`npm install && npm start` 启动 `server/index.js`；无 Docker 时使用 `data/state.json` 演示数据集，仅用于本地界面预览。演示模式需要 `DOCKWER_RUNTIME=demo` 强制启用。

数据与配置持久化在 `./data/` 或 `DOCKWER_DATA_DIR` 中，Compose 项目保存在 `DOCKWER_STACK_DIR`（默认 `data/compose`，Docker 镜像为 `/opt/compose`）。

### DockTer 数据导入与已有 Compose 项目

- `DOCKWER_IMPORT_DOCKTER_DIR=/dockter-import`：首次启动时从挂载的 DockTer 配置目录读取 `config.json` 与 `dockter.db`，导入用户、分组、容器卡片元数据、自定义卡片、Agent、Compose 图标、置顶、页面设置与 network_detection，并保留重复启动幂等。
- `DOCKWER_EXTEND_STACK_DIRS`：以冒号/逗号分隔的额外 Compose 项目根目录；与 `DOCKWER_STACK_DIR` 一起扫描。
- `DOCKWER_EXTEND_HOST_DIRS`：与 `DOCKWER_EXTEND_STACK_DIRS` 一一对应的宿主机路径，用于扩展目录项目的相对绑定挂载映射。
- `HOST_STACK_DIR`：当 Compose 项目目录在容器内为 `/opt/compose`、宿主机路径不同时，用它把 `--project-directory` 映射回宿主机路径，保证相对绑定挂载正确。
- Compose 自身保护：项目名或 `container_name` 指向 DockWer 自身容器时，启动/停止/重启/更新/删除会拒绝执行，避免误伤管理面板。
- Docker daemon 设置页现在读写真实 `/etc/docker/daemon.json`（registry-mirrors / proxy），容器内无法自动重启宿主 Docker 时会明确提示手动重启。
- 镜像更新检查通过 Registry v2 manifest 的 `Docker-Content-Digest` 对比本地 RepoDigest，并写入容器的 `has_update`；容器更新成功后立即清除对应标记。Docker Bot 通知支持 Telegram 与企业微信；Telegram Bot 自动注册命令菜单：`/dockwer`、`/lets_update`、`/check_update_all`、`/search`、`/get_userid`、`/get_version`、`/logs`、`/restart`，并支持“启动/停止/重启/搜索 容器名”等中文指令。Docker Bot 的容器别名映射支持 `容器名;别名` 和 `容器名:别名1;别名2` 两种写法，Telegram 所有容器命令都会自动解析别名。Docker Bot 的“发现新版本时发送通知”按 `update_notification_cron` 定时执行，只通知 `update_notification_containers` 中选中的容器，并按版本状态去重，避免同一版本重复推送。

### 官网与文档

- 官网首页：<http://localhost:9028/home>
- Wiki 文档：<http://localhost:9028/docs>
- 文件管理：<http://localhost:9028/#/file-manager>
- GitHub 上的官网页面：[site/index.html](site/index.html)；文档：[site/docs.html](site/docs.html)

## 🧭 页面路由

| 路由 | 页面 |
| --- | --- |
| `/login` | 登录 |
| `/dashboard`（或 `/#/dashboard`） | 导航页 |
| `/containers` | 容器管理 |
| `/compose` | Compose 管理 |
| `/agents` | Agent 管理 |
| `/file-manager` | 文件管理 |
| `/icons` | 图标管理 |
| `/images` | 镜像管理 |
| `/networks` | 网络管理 |
| `/volumes` | 存储管理 |
| `/ports` | 端口管理 |
| `/logs` | 实时日志 |
| `/tasks` | 任务进度 |
| `/settings` | 账号设置 |
| `/docker-settings` | Docker / 系统设置 |
| `/notification` | 通知与 Bot |
| `/backgrounds` | 背景管理 |
| `/groups` | 分组管理 |

## 🏗️ 架构

```text
┌─────────────────────────────────────────────────────────────┐
│  DockWer Web Client  (Vue 3 + Vuetify, public/)             │
│  DockTer 1.0.2.37 客户端 · 已替换 DockWer 品牌与 Logo        │
└───────────────┬──────────────────────────────┬──────────────┘
                │ REST /api/v1                 │ SSE + WebSocket
┌───────────────▼──────────────────────────────▼──────────────┐
│  DockWer Go Server (backend/, net/http + Gorilla WebSocket) │
│  JWT/API Token · bcrypt · Docker Engine API (raw v1.41)     │
│  TaskManager · Docker CLI · Compose v2 · `/proc` 统计       │
│  真实容器 / 镜像 / 网络 / 卷 / 文件系统 · 日志与 exec TTY   │
└───────────────┬─────────────────────────────────────────────┘
                │ Docker Engine API / CLI / 持久化 JSON / 文件系统
        ┌───────▼────────┐         ┌─────────────────────────┐
        │ data/          │         │ site/  官网与 Wiki 文档  │
        │ state.json ... │         │ brand/ 原创 Logo 源文件  │
        └────────────────┘         │ agent/ 远程节点组件脚本  │
                                   └─────────────────────────┘
```

### 后端文件

| 文件 | 职责 |
| --- | --- |
| [backend/main.go](backend/main.go) | Go 服务入口、路由装配、静态资源与 SPA 回退 |
| [backend/state.go](backend/state.go) | `state.json` 持久化、默认设置、分组/卡片/Agent 元数据、日志 |
| [backend/auth.go](backend/auth.go) | HMAC-SHA256 JWT、bcrypt 密码校验与迁移、机器 API Token、鉴权中间件 |
| [backend/docker_client.go](backend/docker_client.go) | 原生 Docker Engine API v1.41 客户端（Unix socket / TCP）、stats、exec hijack、镜像/网络/卷 |
| [backend/runtime.go](backend/runtime.go) | 真实容器同步、创建/重建/更新、to-compose、任务、镜像/网络/卷高层操作 |
| [backend/compose.go](backend/compose.go) | Compose 项目扫描、YAML/.env、环境变量替换、Docker Compose v2 任务、备份 |
| [backend/tasks.go](backend/tasks.go) | 真实子进程任务管理、原版 SSE 事件协议与日志 |
| [backend/routes_core.go](backend/routes_core.go) | 登录、用户、分组、导航、置顶、设置、图标、背景、系统、备份、日志 SSE |
| [backend/routes_docker.go](backend/routes_docker.go) | 容器 / Compose / 镜像 / 网络 / 卷 REST 接口 |
| [backend/files.go](backend/files.go) | 真实文件系统浏览、上传、下载、ZIP、复制 / 移动与删除 |
| [backend/ws.go](backend/ws.go) | Docker 日志、容器 exec TTY、Compose 日志、本地终端与 Agent WebSocket 代理 |
| [backend/system_linux.go](backend/system_linux.go) | 从 `/proc`、`statfs` 读取真实系统统计 |
| [backend/agents.go](backend/agents.go) | Agent CRUD、Token 探活、系统监控、HTTP 代理 |
| [server/](server/) | 旧 Node.js 后端，仅作无 Docker 界面演示与历史兼容 |

## 🔐 安全设计

- 除登录、主题、版本与静态图标 / 背景外，所有 `/api/v1/*` 接口均校验 `Authorization: Bearer <token>` 或查询参数 `token`。
- 密码使用 bcrypt 哈希保存（兼容旧版 SHA-256 状态文件的校验迁移）；JWT 密钥首次启动随机生成并持久化。
- Go 后端的文件管理器直接浏览容器 / 宿主进程可访问的真实文件系统（Docker 部署中为容器内 `/app` 与已挂载目录）；`DOCKWER_FILE_ROOT` 可指定默认根目录。旧 Node 演示模式仍使用 `data/files/` 沙箱。
- 上传限制为单文件 512MB、最多 200 个文件；图标上限 10MB、网页抓取上限 2MB。
- 容器终端通过 Docker exec TTY 实时连接真实容器 shell；容器日志与 Compose 日志由 `docker logs` / `docker compose logs` 流式读取。
- 容器 settings 中修改端口、卷、环境变量、命令、网络、特权模式或资源限制会真实重建容器并保留元数据与回滚路径；更新镜像会真实拉取并重建。
- 网页抓取接口只允许 `http/https` 并限制响应大小与超时时间。

## 🧪 测试

项目附带自动化测试：

```bash
# 启动服务后（另开终端）执行
npm test                      # 25 组后端 API / SSE / WebSocket 测试
node tests/ui-smoke.mjs       # 登录 + 导航页首屏冒烟
node tests/ui-pages.mjs       # 逐页遍历 17 个模块并截图
node tests/real-docker.mjs    # 真实 Docker 集成测试（需 DOCKWER_URL 指向真实模式实例）
```

本次实现验证结果（GitHub Actions Ubuntu runner + 真实 `/var/run/docker.sock`）：

- Go 后端真实 Docker 集成：**15 / 15 步通过**，覆盖真实 Docker Run、启停重启、元数据与重建、镜像更新、镜像拉取 / 删除 / 清理、Compose 创建 / 环境变量替换 / 启动 / 日志 / 停止 / 删除 / 备份、网络与卷 CRUD、真实文件上传 / 读写 / ZIP / 复制、容器日志与终端 WebSocket，以及完整远程 Agent 节点的 Token 认证、HTTP 代理与 WebSocket 终端代理
- Go 后端真实模式浏览器逐页遍历：**17 / 17 个路由加载成功，0 页面错误、0 未处理请求**
- 旧 Node 演示后端 API / SSE / WebSocket：**25 / 25 组通过**（历史兼容）
- Go 镜像多阶段构建、Docker CLI 与 Compose v2 插件、健康检查均在 CI 中实际验证

完整测试说明见 [tests/README.md](tests/README.md)。

## 🔍 逆向工程说明

完整过程、Docker 镜像分层、前端 bundle 分析、API 映射与协议细节见 **[docs/REVERSE-ENGINEERING.md](docs/REVERSE-ENGINEERING.md)**。

简要结论：

1. 官方站点 `https://dockter.symedia.top/` 是 VitePress 官网/文档；Docker 部署文档指向镜像 `shenxianmq/dockter:latest`。
2. 拉取镜像并解包（amd64，版本 `1.0.2.37`）后发现 `/public` 目录为完整的 Vue 3 + Vuetify 编译产物，`/app/dockter` 为受保护的 Go 二进制。
3. 对编译产物进行格式化与字符串扫描，还原出 100+ 个 REST 端点、7 类 WebSocket 协议、SSE 日志 / 任务流数据格式与全部页面数据结构。
4. 使用原编译产物作为 Web 客户端并仅替换品牌 / Logo，重写全部后端接口与持久化层；不依赖原 Go 二进制及许可证校验。
5. 附加实现官网首页、Wiki 文档站、原创 Logo 生成器、Dockerfile / Compose、远程 Agent 组件与安装脚本。

## 🐳 Docker 部署

### 方式 A：单条 `docker run`（最快）

```bash
docker run -d \
  --name dockwer \
  --restart unless-stopped \
  -p 9028:9028 \
  -e DOCKWER_RUNTIME=real \
  -e DOCKWER_STACK_DIR=/opt/compose \
  -e DOCKWER_SELF_CONTAINER=dockwer \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v dockwer_data:/app/data \
  -v dockwer_stacks:/opt/compose \
  ghcr.io/dayunnas/dockwer:latest
```

访问 `http://服务器IP:9028`，使用 `admin / password` 登录。数据保存在 Docker 命名卷 `dockwer_data` 中，Compose 项目保存在 `dockwer_stacks` 中。若要使用 Compose 项目内的相对绑定挂载（如 `./data:/data`），请把命名卷替换为与容器内路径一致的宿主绑定：`-v /opt/compose:/opt/compose`。

### 方式 B：Docker Compose 使用预构建镜像

```bash
git clone https://github.com/dayunnas/DockWer.git
cd DockWer
docker compose pull
docker compose up -d
docker compose logs -f dockwer
```

也可以完全本地构建，不依赖 GHCR：

```bash
docker compose up -d --build
```

Compose 方式会挂载 `/var/run/docker.sock`、`./data:/app/data` 与 `dockwer-stacks:/opt/compose`；Dockerfile 内置 Docker CLI 与 Compose v2 插件。真实部署需要挂载 socket：**不要在没有权限控制的公网环境暴露 DockWer，因为它等价于宿主 Docker 控制面**。

### 方式 C：克隆后源码运行

```bash
git clone https://github.com/dayunnas/DockWer.git
cd DockWer
npm install
npm start
```

Docker 镜像由 GitHub Actions 多阶段构建（Go 1.23 编译静态二进制 + Docker CLI/Compose v2 插件 + Alpine 运行层）并发布到 GitHub Container Registry：<https://github.com/dayunnas/DockWer/pkgs/container/dockwer>。

飞牛 OS 生产部署使用 `docker-compose.fnos.yml`（host 9028）。DockWer 已通过 Compose 管理，并挂载 `/vol2/1000/Nvme/docker` 与 `/vol1/1000/Docker` 作为 Compose 项目根目录，因此能直接看到比 DockTer 默认挂载更多的现有项目。首次从 DockTer 迁移时才需要临时挂载旧配置目录并设置 `DOCKWER_IMPORT_DOCKTER_DIR`；迁移完成后可移除该挂载。

> Go 后端始终使用真实 Docker 运行时（读取 `DOCKER_HOST` 或 `/var/run/docker.sock`）；Docker 镜像默认 `DOCKWER_RUNTIME=real`。旧 Node 后端支持 `DOCKWER_RUNTIME=auto/demo/real`，仅用于无 Docker 界面演示或历史兼容。CI 的 `Real Docker integration` job 会构建 Go 镜像并在真实 Docker 守护进程上验证容器、Compose、镜像、网络、卷、文件系统、日志、终端与远程 Agent 节点。

## 📁 目录结构

```text
DockWer/
├── agent/                 # 远程节点服务与安装脚本
├── backend/               # Go 后端（生产运行时）
├── brand/                 # 原创 Logo 源文件与 PNG 导出
├── data/                  # 运行数据（首次启动自动生成）
├── docs-src/              # Wiki 文档 Markdown 源
├── docs/                  # 逆向工程报告
├── public/                # 管理客户端（DockWer 品牌化后的编译产物）
├── scripts/               # 品牌替换 / Logo 生成 / 文档构建脚本
├── server/                # 旧 Node.js 演示后端（历史兼容）
├── site/                  # 官网首页与 Wiki 文档站
├── screens/               # 实际运行截图
├── tests/                 # API 与浏览器自动化测试
├── Dockerfile
├── docker-compose.yml
├── .github/workflows/       # CI 与 GHCR 镜像自动构建
├── LICENSE                  # MIT
├── NOTICE.md                # 来源与第三方说明
├── package.json
└── README.md
```

## ⚠️ 已知边界

- Go 后端需要能够访问 Docker 守护进程（推荐挂载 `/var/run/docker.sock` 或设置 `DOCKER_HOST`），并遵守“容器内路径 = 宿主机路径”的 Compose 相对挂载约定。
- 轻量 `agent/dockwer-agent.mjs` 仅提供健康检查、系统统计、容器列表与启停；需要完整远程管理能力时，请使用 `agent/install-dockwer-node.sh` 把 DockWer 作为完整二进制节点（systemd）部署，并在主界面用节点 URL + `DOCKWER_API_TOKEN` 注册。远程节点代理支持 `/api/v1/*` 与 WebSocket（日志 / exec / 宿主机终端）。完整远程节点默认处于 API-only 模式：禁用 Web UI、登录接口与 JWT，仅接受机器 Token，避免节点端口暴露默认账号密码登录页。
- Agent 节点的 Telegram 通知配置自动沿用主 DockWer 的本地 Telegram 设置：代理读取节点通知配置时返回本地配置并同步到远端节点，本地保存 Telegram 设置时也会推送到已启用的 Agent 节点，无需在每个节点重复填写 Bot Token 与 Chat ID。
- 远程节点模式（`DOCKWER_NODE_ONLY=1` 或设置 `DOCKWER_API_TOKEN`）只使用 Telegram 配置发送通知，不启动 Telegram Bot `getUpdates` 命令轮询；Bot 命令与容器别名解析仅由主 DockWer 处理，避免同一 Bot Token 被多个节点同时轮询。
- Docker Bot 的自动更新按 `auto_update_cron` 定时执行，只处理 `auto_update_containers` 中勾选且确实有新版本的容器；`auto_update_cron` 留空表示关闭，`auto_update_notify` 控制更新任务是否发送 Telegram 通知。
- Agent 节点卡片上的“更新节点”更新的是该节点自身的 DockWer 二进制软件（不是容器）：主 DockWer 调用远端 `POST /api/v1/system/self-update`，远端下载最新 GitHub Release 的 `dockwer-node-linux-<arch>.tar.gz`，原子替换二进制与静态资源后通过 systemd 重启；主任务会轮询远端版本直到节点恢复。v1.7.2 之前的旧节点需要先手动执行一次 `install-dockwer-node.sh` 获得自更新能力。
- 截图中包含演示数据，仅用于界面展示；真实模式的界面验证截图见 GitHub Actions 的 `dockwer-real-ui-screens` artifact。
- `server/` 的 Node.js 实现不再作为生产后端镜像入口，仅保留用于无 Docker 的界面演示预览、历史状态迁移参考与既有演示测试。
