# DockWer

[![CI](https://github.com/dayunnas/DockWer/actions/workflows/ci.yml/badge.svg)](https://github.com/dayunnas/DockWer/actions/workflows/ci.yml)
[![Publish Docker image](https://github.com/dayunnas/DockWer/actions/workflows/docker-publish.yml/badge.svg)](https://github.com/dayunnas/DockWer/actions/workflows/docker-publish.yml)
[![GitHub](https://img.shields.io/badge/GitHub-dayunnas%2FDockWer-181717?logo=github)](https://github.com/dayunnas/DockWer)
[![License: MIT](https://img.shields.io/badge/License-MIT-5eead4.svg)](LICENSE)

**DockWer** 是对 DockTer 进行逆向分析后完成的功能重实现：保留 DockTer 1.0.2.37 的管理界面、中文文案与交互流程，替换为原创的 **DockWer** 品牌、灯塔「W」Logo、自研 Node.js 后端、文档站与部署脚本。后端通过 Docker Engine API、Docker CLI 与 Docker Compose v2 真实管理宿主机上的容器、镜像、网络、卷与 Compose 项目。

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
| **Agent 管理** | 节点列表 / 卡片、添加与编辑、Token 鉴权测试、套餐 / 价格 / 周期 / 到期 / 流量配额 / 带宽设置、系统监控与容器列表同步、批量测试 / 删除、节点切换、拖拽排序；`agent/install-dockwer-node-docker.sh` 可部署完整远程 DockWer 节点，Agent 作用域下的全部 HTTP / WebSocket API 经代理到远端真实 Docker |
| **文件管理** | 接近 PC 级体验的多标签文件浏览器、收藏夹、目录树与面包屑、隐藏文件、排序、搜索、复制 / 剪切 / 粘贴、重命名、删除、新建目录、文本在线编辑（CodeMirror）、图片预览、拖拽 / 多选上传、整文件夹 ZIP 上传、单文件 / 批量 ZIP 下载 |
| **图标管理** | 18+ 内置矢量图标、单文件 / 批量上传、URL 下载、从网页抓取 favicon、一键匹配容器 / Compose / 自定义卡片图标、手动改选、批量删除、按类型筛选、搜索与排序 |
| **资源管理** | 镜像列表 / 拉取 / 批量删除 / 悬空镜像清理、网络列表 / 创建 / 详情 / 删除、存储卷列表 / 创建 / 详情 / 清理、端口管理、Docker 设置与加速源 / 代理 |
| **系统与通知** | 登录与账号设置、头像上传、修改用户名 / 密码、Telegram / 企业微信通知配置、Docker Bot 更新检查 / 自动更新、实时系统日志（SSE）、全局备份与恢复、主题切换、页面标题与 Favicon 设置 |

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

- Node.js 20+（Docker 镜像使用 Node.js 22）
- npm 9+
- 现代浏览器（Chrome / Edge / Firefox / Safari）
- 真实模式：Docker Engine 与 Compose v2；无 Docker 环境时自动回退到界面演示模式

### 启动

```bash
git clone https://github.com/dayunnas/DockWer.git
cd DockWer
npm install
npm start
```

打开 **http://localhost:9028**

```text
默认账号：admin
默认密码：password
```

首次登录后可在「设置 → 账号设置」修改密码。运行时会自动选择：

- **真实模式（real）**：检测到 `DOCKER_HOST` 或 `/var/run/docker.sock` 时启用，容器 / Compose / 镜像 / 网络 / 卷 / 日志 / 终端 / 任务 / 文件管理全部执行真实操作。Docker 镜像部署默认运行于该模式。
- **演示模式（demo）**：没有 Docker 守护进程时自动启用，使用 `data/state.json` 中的演示数据集，仅用于预览界面；可设置 `DOCKWER_RUNTIME=demo` 强制启用。

数据与配置持久化在 `./data/` 或 `DOCKWER_DATA_DIR` 中，Compose 项目保存在 `DOCKWER_STACK_DIR`（默认 `data/compose`，Docker 镜像为 `/opt/compose`）。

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
│  DockWer Server (Node.js ESM, server/)                      │
│  Express 路由 · JWT 鉴权 · Multer 上传 · ws 服务             │
│  RealTaskManager · dockerode · Docker CLI · Compose v2      │
│  真实容器 / 镜像 / 网络 / 卷 / 文件系统 · 真实日志与终端    │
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
| [server/index.js](server/index.js) | 应用装配、静态资源、SPA 回退、鉴权、错误处理、启动 |
| [server/seed.js](server/seed.js) | 演示数据、内置图标、背景与文件空间种子 |
| [server/store.js](server/store.js) | 状态持久化、容器元数据、Compose、统计指标、设置读写 |
| [server/tasks.js](server/tasks.js) | 演示模式任务状态机与 SSE 流 |
| [server/logs.js](server/logs.js) | 容器与 Compose 日志生成 |
| [server/routes/core.js](server/routes/core.js) | 登录、用户、分组、导航、置顶、图标、背景、系统、日志、备份 |
| [server/routes/docker.js](server/routes/docker.js) | 演示模式容器、Compose、镜像、网络、存储卷 |
| [server/routes/agents.js](server/routes/agents.js) | 演示模式 Agent 节点、流量、系统统计 |
| [server/routes/files.js](server/routes/files.js) | 演示模式虚拟文件空间与上传 / 下载 |
| [server/real/docker.js](server/real/docker.js) | 真实 Docker Runtime：dockerode、Docker CLI、Compose v2、真实容器重建与更新 |
| [server/real/tasks.js](server/real/tasks.js) | 真实子进程任务、日志与原始 SSE 事件协议 |
| [server/real/routes-docker.js](server/real/routes-docker.js) | 真实容器 / Compose / 镜像 / 网络 / 卷 REST 接口 |
| [server/real/routes-files.js](server/real/routes-files.js) | 真实文件系统浏览、上传、下载、ZIP、复制 / 移动与删除 |
| [server/real/ws.js](server/real/ws.js) | 真实 Docker 日志、容器 exec TTY、Compose 日志与本地终端 WebSocket |
| [server/real/system.js](server/real/system.js) | 从 `/proc`、`statfs` 与 `os` 读取真实系统统计 |
| [server/real/routes-agents.js](server/real/routes-agents.js) | Agent Token 探活、真实系统监控与 HTTP 代理 |
| [server/auth.js](server/auth.js) | HMAC-SHA256 JWT 签发 / 校验、bcrypt 密码校验与迁移 |

## 🔐 安全设计

- 除登录、主题、版本与静态图标 / 背景外，所有 `/api/v1/*` 接口均校验 `Authorization: Bearer <token>` 或查询参数 `token`。
- 密码使用 bcrypt 哈希保存（兼容旧版 SHA-256 状态文件的校验迁移）；JWT 密钥首次启动随机生成并持久化。
- 真实模式的文件管理器直接浏览 DockWer 所在容器 / 宿主进程可访问的真实文件系统（Docker 部署中为容器内 `/app` 与已挂载目录）；`DOCKWER_FILE_ROOT` 可指定默认根目录。演示模式仍使用 `data/files/` 沙箱。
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

- 演示模式后端 API / SSE / WebSocket：**25 / 25 组通过**
- 真实 Docker 集成：**15 / 15 组通过**，覆盖真实 Docker Run、启停重启、元数据与重建、镜像更新、镜像拉取 / 删除 / 清理、Compose 创建 / 环境变量替换 / 启动 / 日志 / 停止 / 删除 / 备份、网络与卷 CRUD、真实文件上传 / 读写 / ZIP / 复制、容器日志与终端 WebSocket，以及完整远程 Agent 节点的 Token 认证、HTTP 代理与 WebSocket 终端代理
- 真实模式浏览器逐页遍历：**17 / 17 个路由加载成功，0 页面错误、0 失败请求**
- 真实模式的容器列表、统计、任务 SSE、Compose 日志、CLI 与 Compose 插件均在 CI 中实际验证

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

Docker 镜像由 GitHub Actions 自动构建并发布到 GitHub Container Registry：<https://github.com/dayunnas/DockWer/pkgs/container/dockwer>。

> `DOCKWER_RUNTIME=auto`（默认）在检测到 `/var/run/docker.sock` 或 `DOCKER_HOST` 时使用真实运行时；无 Docker 的机器自动回退到演示运行时。`DOCKWER_RUNTIME=real` 可强制真实模式（Docker 镜像中已设置），`DOCKWER_RUNTIME=demo` 可强制演示模式。CI 的 `Real Docker integration` job 会在真实 Docker 守护进程上验证容器、Compose、镜像、网络、卷、文件系统、日志与终端。

## 📁 目录结构

```text
DockWer/
├── agent/                 # 远程节点服务与安装脚本
├── brand/                 # 原创 Logo 源文件与 PNG 导出
├── data/                  # 运行数据（首次启动自动生成）
├── docs-src/              # Wiki 文档 Markdown 源
├── docs/                  # 逆向工程报告
├── public/                # 管理客户端（DockWer 品牌化后的编译产物）
├── scripts/               # 品牌替换 / Logo 生成 / 文档构建脚本
├── server/                # Node.js 后端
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

- 真实模式需要 DockWer 进程或容器能够访问 Docker 守护进程（推荐挂载 `/var/run/docker.sock`），并遵守“容器内路径 = 宿主机路径”的 Compose 相对挂载约定。
- 轻量 `agent/dockwer-agent.mjs` 仅提供健康检查、系统统计、容器列表与启停；需要完整远程管理能力时，请使用 `agent/install-dockwer-node-docker.sh` 把 DockWer 作为完整节点部署，并在主界面用节点 URL + `DOCKWER_API_TOKEN` 注册。远程节点代理支持 `/api/v1/*` 与 WebSocket（日志 / exec / 终端）。
- 截图中包含演示数据，仅用于界面展示；真实模式的界面验证截图见 GitHub Actions 的 `dockwer-real-ui-screens` artifact。
