# DockWer 测试说明

## 运行前提

先在项目根目录启动服务：

```bash
npm start
```

默认访问 `http://127.0.0.1:9028`。如改动端口，请设置环境变量 `DOCKWER_URL`，例如：

```powershell
$env:DOCKWER_URL = "http://127.0.0.1:9030"
```

## 自动化测试

### 1. 演示模式后端 API / SSE / WebSocket

```bash
DOCKWER_RUNTIME=demo npm start
npm test
```

`tests/api.test.mjs` 覆盖 25 组接口：登录、用户、仪表盘导航、分组、自定义卡片、容器列表 / 详情 / 统计 / 启停 / 设置 / 元数据 / 更新任务 / Docker Run / 转 Compose、Compose 项目 CRUD / 环境变量替换 / 启停任务 / 备份、镜像拉取与清理、网络与卷 CRUD、Agent CRUD、图标与背景、文件管理沙箱、Docker / 通知 / 搜索设置、系统统计、日志 SSE、备份恢复与 WebSocket。

### 2. 真实 Docker 集成

```bash
# 在 Linux 或 Docker 容器中，确保可访问 /var/run/docker.sock
DOCKWER_RUNTIME=real DOCKWER_STACK_DIR=/tmp/dockwer-stacks npm start
DOCKWER_URL=http://127.0.0.1:9028 node tests/real-docker.mjs
```

`tests/real-docker.mjs` 覆盖 15 组真实操作（设置 `DOCKWER_NODE_URL` 与 `DOCKWER_NODE_TOKEN` 时包含完整远程 Agent 节点验证）：

- 登录与真实系统统计
- Docker Run 创建真实容器、任务查询、SSE、容器 stats、to-compose
- 容器日志 WebSocket、exec TTY WebSocket
- 容器 start / stop / restart、by-name action
- 容器元数据设置、真实重建（环境变量、重启策略与元数据保留）
- 容器镜像更新任务与删除
- 从 spec 创建容器、批量停止与删除
- Compose 创建、环境变量替换预览 / 执行、配置、图标、启动、日志、停止、删除
- Compose 批量启动 / 停止 / 删除、备份 ZIP
- 镜像拉取 / 列表 / 批量删除 / prune
- 网络创建 / 列表 / 详情 / 删除 / 批量删除
- 卷创建 / 列表 / 详情 / 删除 / prune
- 文件管理真实上传 / 读取 / 写入 / 重命名 / 下载 / 批量 ZIP / 复制 / 删除
- 分组、元数据、自定义卡片、置顶、设置与系统备份
- Agent 完整远程节点：Token 认证、列表在线状态、HTTP API 代理、系统统计 / 容器列表 / 设置代理、WebSocket 终端代理

GitHub Actions `ci.yml` 的 `docker-integration` job 会构建 Docker 镜像，挂载真实 Docker socket 启动 DockWer，然后执行上述全部测试。

### 3. 真实模式浏览器逐页验证

```bash
node tests/ui-real.mjs
```

脚本使用 `playwright-core` 启动 Chromium（CI 中通过 `playwright-core/cli.js install --with-deps chromium` 安装），登录后访问 17 个路由并截图到 `screens-real/`，检查页面错误、控制台错误、4xx / 5xx 请求与页面文本。GitHub Actions 会同时上传截图 artifact `dockwer-real-ui-screens`。

演示模式仍可使用本地 Edge 运行 `tests/ui-smoke.mjs` 与 `tests/ui-pages.mjs`。
