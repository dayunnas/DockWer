# DockWer

[![CI](https://github.com/dayunnas/DockWer/actions/workflows/ci.yml/badge.svg)](https://github.com/dayunnas/DockWer/actions/workflows/ci.yml)
[![Publish Docker image](https://github.com/dayunnas/DockWer/actions/workflows/docker-publish.yml/badge.svg)](https://github.com/dayunnas/DockWer/actions/workflows/docker-publish.yml)
[![GitHub](https://img.shields.io/badge/GitHub-dayunnas%2FDockWer-181717?logo=github)](https://github.com/dayunnas/DockWer)
[![License: MIT](https://img.shields.io/badge/License-MIT-5eead4.svg)](LICENSE)

**DockWer** 是对 DockTer 进行逆向分析后完成的功能等价重实现：保留 DockTer 1.0.2.37 的全套管理界面、中文文案、交互流程与前后端协议，替换为原创的 **DockWer** 品牌、灯塔「W」Logo、自研 Node.js 后端、文档站与部署脚本。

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
| **Agent 管理** | 节点列表 / 卡片、添加与编辑、Token 鉴权测试、套餐 / 价格 / 周期 / 到期 / 流量配额 / 带宽设置、7 / 15 / 30 天流量趋势、系统监控、远程终端、批量测试 / 更新 / 删除、节点切换、拖拽排序、国旗与地址模糊 |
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

- Node.js 18+（当前验证环境：Node.js 25.2.1 / Windows）
- npm 9+
- 现代浏览器（Chrome / Edge / Firefox / Safari）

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

首次登录后可在「设置 → 账号设置」修改密码。默认以**本地演示运行时**启动，数据持久化在 `./data/`；本机已预置 15 个容器、6 个 Compose 项目、3 个 Agent 节点、18 个镜像、4 个网络、5 个存储卷、18 个图标与 3 张背景。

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
│  TaskManager 异步任务 · 日志/终端流 · 文件沙箱              │
└───────────────┬─────────────────────────────────────────────┘
                │ 持久化 JSON / 文件系统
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
| [server/tasks.js](server/tasks.js) | 异步任务状态机与 SSE 流（容器更新 / 镜像拉取 / Compose / Docker Run） |
| [server/ws.js](server/ws.js) | 容器日志、Compose 日志、容器终端、Agent 终端 WebSocket |
| [server/logs.js](server/logs.js) | 容器与 Compose 日志生成 |
| [server/routes/core.js](server/routes/core.js) | 登录、用户、分组、导航、置顶、图标、背景、系统、日志、备份 |
| [server/routes/docker.js](server/routes/docker.js) | 容器、Compose、镜像、网络、存储卷 |
| [server/routes/agents.js](server/routes/agents.js) | Agent 节点、流量、系统统计 |
| [server/routes/files.js](server/routes/files.js) | 文件管理沙箱与上传 / 下载 |
| [server/auth.js](server/auth.js) | HMAC-SHA256 JWT 签发 / 校验 |

## 🔐 安全设计

- 除登录、主题、版本与静态图标 / 背景外，所有 `/api/v1/*` 接口均校验 `Authorization: Bearer <token>` 或查询参数 `token`。
- 密码以 SHA-256 摘要形式保存（生产使用建议改为 Argon2/bcrypt 并加盐）；JWT 密钥首次启动随机生成并持久化。
- 文件管理器将所有虚拟路径映射到 `data/files/` 并使用 `path.resolve` 越界检查，`/../../etc` 等穿越路径无法读取宿主机文件。
- 上传限制为单文件 512MB、最多 200 个文件；图标上限 10MB、网页抓取上限 2MB。
- 终端与定时任务是**安全模拟终端 / 状态机**，不会在宿主机执行任意 shell 命令。
- 网页抓取接口只允许 `http/https` 并限制响应大小与超时时间。

## 🧪 测试

项目附带自动化测试：

```bash
# 启动服务后（另开终端）执行
npm test                      # 25 组后端 API / SSE / WebSocket 测试
node tests/ui-smoke.mjs       # 登录 + 导航页首屏冒烟
node tests/ui-pages.mjs       # 逐页遍历 17 个模块并截图
```

本次实现验证结果：

- 后端 API / SSE / WebSocket：**25 / 25 组通过**
- 桌面浏览器逐页遍历：**17 / 17 个路由加载成功，0 控制台错误、0 失败请求**
- 已实际演练：登录、导航页卡片与设置保存、容器详情 7 个标签页、容器更新任务流、Compose 详情与日志、环境变量替换预览、Agent 远程终端、文件浏览与在线编辑器、图标匹配、官网与文档站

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
  -v dockwer_data:/app/data \
  ghcr.io/dayunnas/dockwer:latest
```

访问 `http://服务器IP:9028`，使用 `admin / password` 登录。数据保存在 Docker 命名卷 `dockwer_data` 中。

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

Compose 方式的数据目录映射为 `./data:/app/data`。

### 方式 C：克隆后源码运行

```bash
git clone https://github.com/dayunnas/DockWer.git
cd DockWer
npm install
npm start
```

Docker 镜像由 GitHub Actions 自动构建并发布到 GitHub Container Registry：<https://github.com/dayunnas/DockWer/pkgs/container/dockwer>。

> 当前版本默认使用本地演示运行时：容器 / Compose / Agent / 镜像 / 网络 / 卷操作作用于持久化状态机，未在真实 Docker daemon 上做端到端实测；适合界面与流程演示、功能验收和二次开发，不建议直接作为生产环境的真实 Docker 控制面。文件、图标、背景、用户、配置、备份与任务流均为真实持久化实现。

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

- 当前构建的容器 / Compose / Agent 等 Docker 资源操作由内置演示运行时提供，**没有连接真实 Docker daemon**；真实 Docker 适配需在 `server/routes/docker.js` 上接入 Docker CLI / Engine API。
- `agent/` 提供了可独立运行的轻量 Agent 组件与安装脚本，但本地演示后端默认使用内置 3 个样例节点。
- 截图中包含演示数据，仅用于界面展示。
