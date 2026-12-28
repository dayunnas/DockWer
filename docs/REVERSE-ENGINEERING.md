# DockTer 逆向分析与 DockWer 重实现报告

## 1. 目标与范围

- 目标站点：`https://dockter.symedia.top/`
- 目标产品：DockTer 1.0.2.37（Docker 镜像 `shenxianmq/dockter:latest`，amd64）
- 目标：在不依赖原商业后端二进制的前提下，重实现功能等价的 **DockWer**，保留全套界面、中文文案、交互与协议，并替换为原创 Logo 与品牌。

## 2. 侦察路径

### 2.1 官网与 Wiki

官网是 VitePress 单页应用，导航包含：

- `/`：产品宣传首页（Hero、6 个功能模块、8 条用户评价、开始使用）
- `/archive/dockter`：Wiki 入口
- `/donate`：捐赠页
- GitHub：`https://github.com/shenxianmq/DockterWiki`

Wiki 目录（从 GitHub 原始 Markdown 与站点侧边栏获得）：

| 文档 | 内容 |
| --- | --- |
| `1.dockter部署.md` | Docker Compose 部署、卷、环境变量、默认账号 |
| `2.导航页.md` | Dashboard 卡片、分组、导航、样式、背景、标语 |
| `3.容器管理.md` | 容器列表、操作、详情 7 个标签页、批量、Docker Run、任务 |
| `4.Compose.md` | Compose 项目、YAML / 环境变量、公共变量、替换与备份 |
| `5.Agents.md` | Agent 节点、套餐、流量、终端、切换与排序 |
| `6.图标管理.md` | 图标上传、URL 下载、匹配、筛选排序 |
| `frp+lucky透传IP教程.md` | frp Proxy Protocol v2 + Lucky 可信 CIDR |

部署文档给出的关键运行参数：

```yaml
image: shenxianmq/dockter:latest
container_name: dockter
network_mode: host
privileged: true
# 默认端口 9028，默认账号 admin / password
# 容器内 /app/config、/app/static、/opt/compose
```

### 2.2 获取容器镜像（不依赖 Docker 客户端）

通过 Docker Hub Registry v2 API 匿名获取 token 与 manifest：

```text
GET https://auth.docker.io/token?service=registry.docker.io&scope=repository:shenxianmq/dockter:pull
GET https://registry-1.docker.io/v2/shenxianmq/dockter/manifests/latest
Accept: application/vnd.oci.image.index.v1+json
```

amd64 manifest：`sha256:aa256c8d0c002bb7d10e9a34cd6b446a4f6ddbca56a4f96499fc0432dba9108e`
镜像配置：`sha256:09cd8c9a059db1f6f30810ae2b0cfdb49897dbab40b112eed8a10e59506b3d30`
共 20 个 layer，合计约 186 MB。

镜像构建元数据（`.config.Labels`）：

```text
org.opencontainers.image.title       Dockter-Backend
org.opencontainers.image.source      https://github.com/shenxianmq/Dockter-Backend
org.opencontainers.image.version     1.0.2.37
```

该仓库不公开（GitHub API 返回 404），因此采用镜像与发布产物分析。

### 2.3 识别关键层

镜像 history 与 layer 对应关系：

| 层 | 大小 | 关键内容 |
| --- | --- | --- |
| base / apt / docker cli / nginx | — | Debian bookworm、docker-ce-cli、docker-compose-plugin、nginx、gosu、dumb-init |
| `COPY public` | 5.46 MB | `/public`：完整 Vue 3 + Vuetify 编译前端（374 个文件，11.3 MB 解压后） |
| `COPY bin/dockter` | ~13 MB | Go 后端二进制（约 33 MB，经符号混淆/壳保护） |
| 后续层 | — | `/public` 移动到根目录、`/app/nginx.conf`、`/entrypoint` |

前端 `/public/index.html` 明确加载 `/assets/index-uT1pONUy.js` 与 `/assets/index-BfjwKuhS.css`，后续路由懒加载 `dashboard`、`containers`、`compose`、`agents`、`file-manager`、`icons`、`images`、`networks`、`volumes`、`ports`、`logs`、`tasks`、`settings`、`backgrounds`、`groups`、`notification` 等 chunk。

### 2.4 前端 bundle 分析方法

1. 复制前端产物到 `public/`。
2. 使用 Prettier 3.4.2（`--parser babel`）格式化关键 JS chunk，恢复可读缩进。
3. 用 Node 脚本扫描 REST 调用、字符串字面量、WebSocket/EventSource URL、Pinia store 调用与表单提交对象。
4. 在真实浏览器中运行前端，对每个路由截图并收集 4xx/5xx 与控制台错误，据错误定位接口缺口。
5. 对 Jinja 化/模板化的路径参数，通过周边代码推断请求体与响应数据结构。

### 2.5 Go 二进制观察

对 `/app/dockter` 做 ASCII 字符串扫描（108,128 条，约 106 KB 的“感兴趣”子集）：

- 确认后端使用 Gin、gorilla/websocket、JWT、Docker SDK（`ContainerStart`、`ContainerStop`、`ContainerStatsOneShot`、`ContainersPrune` 等类型名）。
- 发现 `VerifyLicense`、`GetAgentLimit`、`license`、`DOCKTER`、`/api/v1` 等字符串，表明存在许可证校验与套餐等级。
- 二进制函数名与常量经过混淆，继续硬逆成本高；且前端 bundle 已包含全部契约，因此选择**重新实现后端**而非 patch 原二进制。

DockWer 不包含、不运行原 Go 二进制，也不实现许可证校验拦截；直接按照客户端实际调用的 API 语义提供自有后端。

## 3. 前后端协议还原

### 3.1 基础约定

- API 前缀：`/api/v1`（前端 axios `baseURL: "api/v1"`，页面使用 hash router：`/#/dashboard`）。
- 登录：`POST /api/login`（JSON `{username,password}`）与登录页使用的 `POST /api/v1/login/access-token`（FormData），返回 `access_token/token` 与 `username`。
- 鉴权：`Authorization: Bearer <JWT>`；成功响应多使用 `{success:true, data:..., message?:...}` 信封；部分 GET 直接返回裸对象或数组（如 `/containers/list`、`/compose/list`、`/images/list`、`/networks/list`、`/volumes/list`、`/finder/listfile`、`/system/settings/:name`、`/system/config/:name`、`/system/theme`、`/system/app_version`）。
- 错误：401/403 时前端响应拦截器清理登录态并跳转登录页；Agent 连接类错误码为 `AGENT_CONNECTION_FAILED`、`AGENT_NOT_FOUND`、`AGENT_DISABLED`、`AGENT_AUTH_FAILED`。
- 路由：Vue Router 使用 hash history，因此地址形式为 `/#/containers`、`/#/compose` 等；登录后默认进入 `/dashboard`。
- 图标的特殊约定：容器的 `icon_url` 为**裸文件名**（如 `nginx.svg`）；客户端 `iconUtils` 会拼接为 `api/v1/icons/local/nginx.svg`，编辑表单再剥离为文件名。若后端直接返回完整 API URL，会被二次拼接。

### 3.2 页面模块与主要 API

#### 登录 / 主题 / 用户

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/login` | JSON 登录，返回 `{token,username}` |
| POST | `/api/v1/login/access-token` | FormData 登录，返回 `{access_token,token_type,username}` |
| GET | `/api/v1/system/theme` | 登录页主题（`dark/light/auto`） |
| GET | `/api/v1/system/settings/page_settings` | 页面标题与 favicon；前端启动时在未登录阶段调用 |
| GET | `/api/v1/user/info` | `{success,data:{username,level}}`；`level` 取 `Basic / Standard / Master / Professional` |
| PUT | `/api/v1/user/info` | 修改 `{username?,password?}` |
| GET | `/api/v1/user/avatar` | 头像二进制；无头像时 DockWer 返回内置 Logo 兜底 |
| POST | `/api/v1/user/avatar/upload` | multipart 字段 `avatar` |
| GET/POST | `/api/v1/system/save_settings`、`/system/save_config` | 请求体 `{name,settings}`；按名称写入设置 / 配置表 |

#### Dashboard 导航页

当前前端版本的实际数据入口是 `GET /api/v1/dashboard/navigation?include_hidden=false`，响应：

```json
{
  "success": true,
  "data": {
    "groups": [{"id": 1, "group_name": "影音娱乐", "priority": 1, "icon": "mdi-...", "icon_color": "..."}],
    "cards": [{"id": "...", "card_type": "container_card", "show_on_homepage": true, "group_id": 1, "...": "..."}],
    "container_base_url": "http://localhost",
    "cache_ready": true
  }
}
```

关键点：`cards` 而非 `items`；缺少 `cards` 时前端会把容器数组覆盖成 `undefined`，导致只显示分组标题而不显示卡片。这是实际调试中定位到的一个兼容性要点。

其他 Dashboard 接口：

- `GET/POST/PUT /search_engines/settings`：搜索引擎配置；响应为扁平 snake_case 对象。
- `GET /ip`、`GET /ping?target=`、`GET /ip/geolocation?ip=&fields=`：网络检测与 Agent 国旗。
- `GET /system/stats`：直接返回 `{cpu_percent,memory_used,memory_total,upload_speed,download_speed,disk_used,disk_total,...}`。
- `GET /groups/list|default`、`POST /groups/create`、`PUT/DELETE /groups/:id`、`POST /groups/priorities/batch`。
- `GET /metadata/list?all=`、`POST /metadata/batch`：容器元数据与自定义卡片的统一批量读写。
- `POST /dashboard_cards/create|update/:id|delete/:id`：自定义卡片 CRUD。
- `GET/POST /pinned/containers`、`DELETE /pinned/containers/:title`、`POST /pinned/containers/batch-update`；`/pinned/compose/*` 同构。

#### 容器管理

| 方法 | 路径 | 关键响应 / 请求 |
| --- | --- | --- |
| GET | `/containers/list?all=true` | `{success,data:[container]}`；容器含 `id,name,title,image,status,exit_code,has_update,created,started_at,finished_at,ports,group_id,group_name,priority,show_on_homepage,open_in_new_tab,access_url,internal_url,icon_url,card_type,compose_project,cpu_percent,memory_usage` |
| GET | `/containers/:id` | `{success,data: dockerInspectLike}`；同时带 `access_url/internal_url/title` 等元数据 |
| POST | `/containers/:id/action` 或 `/containers/by-name/:name/action` | `{action:"start"|"stop"|"restart"}` |
| POST | `/containers/:id/update` | `{pull_image,remove_old,target_image}` → `{success,data:{task_id}}` |
| POST | `/containers/:id/settings` | 容器名称、资源限制、端口、卷、环境变量、网络、命令、启动策略、元数据与图标 |
| DELETE | `/containers/:id?force&remove_image` | 删除；可选删镜像 |
| POST | `/containers/batch` | `{container_ids,action:"start"|"stop"|"restart"|"remove",remove_image?}` |
| POST | `/containers/stats/batch` | `{container_ids}` → `{success,data:{[id]:{cpu_percent,memory_usage,network_rx,network_tx}}}` |
| GET | `/containers/:id/to-compose` | `{success,data:{compose_content}}` |
| POST | `/containers/create-from-docker-run` | `{docker_run_command}` → `{success,data:{task_id}}` |
| GET | `/containers/tasks/:id` / `/containers/tasks/:id/stream` | 任务查询与 SSE 流 |
| WS | `/containers/ws/exec/:id?token&command=` | 交互终端；首连尝试 `/bin/bash,/bin/sh,/bin/ash,/bin/zsh` |
| WS | `/containers/ws/logs/:id?token&tail&follow&timestamps&protocol=v2` | 日志流 |

容器详情标签页数据依赖：

- **Overview**：`State.StartedAt`、`HostConfig.Memory/RestartPolicy`、`Mounts[]`、`NetworkSettings.Networks`、`Config.Env`
- **Monitoring**：每 2 秒调用 `POST /containers/stats/batch`，字段 `cpu_percent,memory_usage,network_rx,network_tx`
- **Settings**：`HostConfig.Binds`、`HostConfig.PortBindings`、`Mounts`、`NetworkSettings.Networks`

#### Compose 管理

- `GET /compose/list`、`GET /compose/:name`（附加 `config` 与 `env_content`）
- `POST /compose/create`：`{name, content?, environment?}`
- `POST /compose/:name/start?force_rebuild=`、`/stop`、`/restart`、`/update` → `{success,data:{task_id}}`；操作日志走 `GET /tasks/:id/stream?token=`
- `DELETE /compose/:name?delete_project_folder=`
- `POST /compose/batch`：`{project_names,action}`（`start/stop/restart/update/delete`）
- `POST /compose/:name/config`：`{name,path,content}`；`POST /compose/:name/env`：`{env_content}`；`POST /compose/:name/settings`：`{icon_type,icon_value}`
- `GET/POST /compose/public-env`：`{success,data:{content}}` / `{content}`
- `POST /compose/env-replace/preview`：`{project_names}` → `{success,data:[{project_name,replacements:[{env_key,old_value,new_value,count}]}]}`
- `POST /compose/env-replace/execute`：`{project_names}`
- `GET /compose/backup`：ZIP blob

环境变量替换逻辑在 DockWer 中按行作用域重写，避免把项目名、服务名等普通单词全局替换；只替换端口映射、绝对路径卷挂载、环境字面量与版本标签。

#### Agent 管理

- `GET /agent_management` → `{success,data:[agent]}`；Agent 字段：`id,name,remote_address,homepage,token,enabled,type,meta,order`，列表附带 `traffic`。
- `POST /agent_management`、`PUT/DELETE /agent_management/:id`；`meta` 为 JSON 字符串（价格、货币、周期、到期、流量限制类型、重置日、带宽、缺省流量）。
- `POST /agent_management/:id/test` → `{success,data:{reachable,authenticated,message}}`
- `POST /agent_management/orders/batch`：`{updates:[{id,order}]}`
- `POST /agent_management/containers/batch-update`：`{agent_ids}`；`POST /agent_management/:id/containers/update`
- `GET /agent_management/:id/traffic/stats|daily?start_date&end_date` → `upload_bytes/download_bytes/upload_gb/download_gb` 或 `{upload:[{date,gb}],download:[{date,gb}]}`
- `GET /agents/:id/system/stats` → `{success,data:{system_name,uptime_seconds,cpu_percent,memory_percent,memory_used,memory_total,disk_percent,disk_used,disk_total,upload_speed,download_speed,...}}`
- 当前选中 Agent 后，前端会给容器 / Compose 等路径加 `/agents/:id` 前缀；DockWer 在演示运行时的中间件将其重写回本地路由，`/agents/:id/system/stats` 保留专用处理。
- Agent 列表切换到 `/agents/:id/containers` 等路由时由同一套界面呈现远程节点视图。

#### 文件管理

- `GET /finder/initial_dirs?show_hidden` → `{success,data:{files:[entry],segments:[{name,path}]}}`
- `GET /finder/listfile?path=&show_hidden` → **直接返回 entry 数组**（`name,path,type:"dir"|"file",extension,size,mtime`，`mtime` 为 Unix 秒）
- `GET/POST /finder/settings`（`show_hidden_files`）、`GET/POST /finder/default_dir`
- `GET /finder/readfile?path=` → `{success,content}`；`POST /finder/writefile`（`path,content`）
- `GET /finder/delete|mkdir|rename` 通过查询参数工作（前端使用 GET 执行写操作）
- `POST /finder/upload`（`file`+`target_path`）、`POST /finder/upload-folder-package`（`file,target_path,is_folder_package,folder_name`）
- `POST /finder/paste`：`{source_path,target_path,operation:"copy"|"cut"}`
- `GET /finder/preview?path=`：带 Authorization 的 Blob 预览；`GET /finder/download?path=&token=`、`POST /finder/download-batch?token=`（`{paths}` → ZIP）
- 收藏夹通过 `GET/POST /system/settings/favorite_directory` 读写（数组 `[{name,path}]`，`Lo("favorite_directory")` 默认走 settings 而非 config）。

#### 图标 / 背景 / 镜像 / 网络 / 卷 / 端口 / 任务 / 日志

- 图标：`/icons/local/list` 返回 `{success,data:{icons:[{name,display_name,size,modified}]}}`；上传 / 下载 / 抓取 / 匹配 / 删除接口见 `server/routes/core.js`。
- 背景：`/backgrounds/local/list` 返回 `{success,data:{backgrounds:[...]}}`；`GET/POST /backgrounds/current`、`batch-upload`、`batch-delete`、`download-from-urls`。
- 镜像：`GET /images/list` 返回 `{id,name,tag,tags,size,in_use,created}`；`POST /images/pull`（`image_ref`）返回 task_id；`images/:id`、`images/batch-delete`、`images/prune?prune_type=`。
- 网络：`GET /networks/list` 返回 `{id,name,driver,subnet,gateway,containers_count,created}`；详情返回 Docker inspect 风格（`Name,Id,IPAM.Config,Containers,...`）；创建 `{name,driver,subnet,gateway,ipv6,internal,options,labels}`。
- 存储卷：`GET /volumes/list`、`POST /volumes/create`、`DELETE /volumes/:id`、`POST /volumes/batch`、`POST /volumes/prune`。
- 端口：没有独立后端接口；`ports` 页面调用 `/containers/list?all=true` 在前端展开 `ports`。
- 任务 SSE：`data: {"type":"log","data":"..."}`、`{"type":"progress","data":{"message":"...","percentage":40}}`、`{"type":"done","data":{"status":"completed"|"failed","error?":...}}`。
- 系统日志 SSE：`GET /system/logging?token=&logfile=&length=`；每条 `data:` 为一行日志（前端还会按 `HHF` 分隔符拆分）。
- 备份恢复：`GET /system/backup`（ZIP blob）、`POST /system/restore`（multipart `file`）、`GET /system/restart`。

### 3.3 WebSocket 协议细节

1. **容器终端** `/api/v1/containers/ws/exec/:id`
   - 浏览器发送原始按键字符串（非 JSON）；Enter 为 `\r`，退格 `\x7f`，Ctrl+C `\x03`。
   - 后端返回 ANSI 文本流；DockWer 提供安全模拟 Shell（`help/ls/pwd/whoami/hostname/uname/cat /etc/os-release/env/ps/df/free/exit`）。
   - 若首条返回包含 `exec failed`、`no such file or directory` 等，前端会按 `[/bin/bash, /bin/sh, /bin/ash, /bin/zsh]` 顺序重试。
2. **日志** `/api/v1/containers/ws/logs/:id` 与 `/api/v1/compose/ws/logs/:name`
   - 查询参数：`token,tail,follow,timestamps,protocol=v2,service`（Compose）。
   - 后端可发送纯文本行（按换行展示），也可发送 JSON 批次或控制帧：

     ```json
     {"__dockwer_log":1,"type":"control","event":"eof"}
     {"__dockwer_log":1,"type":"batch","entries":[{"stream":"stdout","line":"..."}]}
     ```

   - 注意：DockWer 的品牌替换同时将协议字段 `__dockter_log` 规范化为 `__dockwer_log`，后端发送端与替换后的客户端保持一致。
3. **Agent 终端** `/api/v1/ssh/terminal?shell=%2Fbash&token=...`（或带 `/agents/:id` 前缀）
   - 与容器终端相同，输入原始字符；服务端发送 ANSI 文本；前端发送 `{"type":"resize","rows":..,"cols":..}` 时后端忽略即可。
4. **容器日志 / Compose 日志** 的 `eof` 控制帧在容器或项目停止后发送；前端会据此停止自动重连。

## 4. 品牌替换与原创 Logo

### 4.1 前端替换

`scripts/brand-frontend.mjs` 对 `public/` 内 HTML/JS/CSS 做大小写敏感替换：

```text
Dockter / DockTer -> DockWer
DOCKTER -> DOCKWER
dockter -> dockwer
shenxianmq/Dockter-Agent -> 由 DockWer 自带 /agent 地址
```

共替换 12 个文件。品牌替换也会把客户端内部协议键 `__dockter_log` 改为 `__dockwer_log`，因此后端 WebSocket 控制帧同样使用 `__dockwer_log`，两端保持一致。

### 4.2 Logo 设计

- 结构：深青色圆角徽章、虚线雷达圈、顶部金色菱形航标、青蓝渐变「W」、中心金色信标点、底部金色与薄荷色海面波纹。
- 字标：`Dock` 使用深色/白色实心，`Wer` 使用青绿→天蓝渐变；由 `opentype.js` 读取系统粗体字体生成轮廓，避免运行时字体依赖。
- 导出：
  - 6398×1300：`brand/logo-light.png`、`brand/logo-dark.png`，并覆盖前端打包产物中的 `logo-light-Cq_ETfZI.png`、`logo-dark-CMYIzqjh.png`。
  - 1024 / 993 / 976：`brand/favicon.png`、`brand/apple-touch-icon.png`，覆盖 `favicon-CZaGVrKW.png`、`apple-touch-icon-_jMz4hz_.png`、`public/favicon.png`、`public/apple-touch-icon.png`。
- 所有路径均为程序生成，未复制 DockTer Logo 的位图或矢量结构。

## 5. DockWer 后端实现要点

- **技术栈**：Node.js ESM、Express 4、ws、multer、adm-zip、js-yaml、mime-types。
- **持久化**：`data/state.json`（原子写入：临时文件 + rename）；文件系统保存上传图标、背景、文件、头像、日志与 Compose 副本。
- **任务系统**：`TaskManager` 将每个操作建模为步骤序列（延迟、日志、进度、apply），通过 EventEmitter 向 SSE 客户端重放历史并推送实时事件；完成后发送 `done`。
- **演示运行时**：状态机管理 15 个容器、6 个 Compose 项目、3 个 Agent、18 个镜像、4 个网络、5 个存储卷；支持启停、更新镜像、Docker Run、Compose 启停构建、镜像拉取、网络 / 卷创建删除、文件真实读写、图标 / 背景上传等完整业务流。
- **指标模拟**：每次 `/containers/list` 或 `/stats/batch` 轻微抖动 CPU / 内存并累计网络字节，保证图表和卡片有动态表现；系统统计读取当前机器的真实 CPU / 内存 / 磁盘，再用演示流量补齐网络指标。
- **安全**：
  - 文件路径规范化并约束到 `data/files` 根目录内。
  - JWT 使用 HMAC-SHA256 常量时间校验。
  - 上传大小限制与超时；URL 下载禁止非 http(s) 协议。
  - 终端为白名单模拟 Shell，不执行宿主机命令。
- **前端静态资源**：保留 hash 文件名与 SPA 回退；`index.html` 禁用缓存。

## 6. 手工与自动化验证

1. **API 测试** `tests/api.test.mjs`：25 组覆盖登录、仪表盘、容器、Compose、镜像、网络、卷、Agent、分组、卡片、图标、背景、文件、设置、日志、备份恢复与全部 WebSocket。全部通过。
2. **浏览器遍历** `tests/ui-pages.mjs`：Playwright + 系统 Edge headless，17 个路由；全部无 console error、无失败响应，并保存截图到 `screens/pages/`。
3. **交互测试**：
   - 容器详情 7 个标签页切换；
   - 容器更新 SSE 任务与镜像版本变化；
   - Compose 详情及日志流；
   - 环境变量替换预览；
   - Agent 远程终端键入 `whoami` 返回 `root`；
   - 文件浏览进入 `documents`、打开 `welcome.md` 编辑器；
   - 图标一键匹配弹窗；
   - Dashboard 设置抽屉保存；
   - 登录页 / 官网首页 / Wiki 文档加载与文档锚点跳转。
4. **Logo 与品牌**：替换后的登录页显示 DockWer Logo；侧边栏、头像兜底、favicon 均为新品牌；`public` 中已无 `dockter` 残留（仅 docs 中作为来源说明保留）。

## 7. 局限与后续

- 演示运行时是当前交付的默认模式；真实 Docker CLI / Engine API 适配尚未完成端到端验证。
- 图标“一键匹配”的相似度算法为 DockWer 自实现（精确 / 包含 / 关键词），并非原后端私有算法；对已有图标的种子容器可准确匹配。
- 原 Go 二进制的许可证与套餐逻辑未复刻；DockWer 默认账号等级设为 `Professional`，避免前端 `Basic` 等级隐藏 Agent 页面。
- 原 `Dockter-Agent` 二进制仅做公开信息侦察；DockWer 的 `agent/` 是独立实现的最小化远程 Agent，本地演示后端默认使用内置样例节点。

## 8. 分析证据文件

- [docs/evidence/manifest-amd64.json](evidence/manifest-amd64.json)：Docker Hub amd64 镜像 manifest
- [docs/evidence/image-config.json](evidence/image-config.json)：镜像配置、环境变量、构建历史与层 digest
- [docs/evidence/frontend-api-extract.txt](evidence/frontend-api-extract.txt)：前端 bundle 的 API 调用提取结果
- [docs/evidence/binary-strings-interesting.txt](evidence/binary-strings-interesting.txt)：Go 二进制中与路由、许可证、容器和 Agent 相关的字符串节选
