# AGENTS.md

> 本文件是 Docompose 的项目工作规则，与全局 `~/.dsh/AGENTS.md` 叠加；冲突时以用户当次指令为准，并在回复中说明。项目文档与对话统一使用中文。

## 1. 项目定位

Docompose 是**单机 Compose 管理面板**：单个 Go 二进制 + 内嵌 SPA，与 Caddy 在同一个 Compose 中启动；业务 Stack 的 `compose.yaml` / `.env` 以普通文件落盘并作为真实来源，SQLite 只存元数据、站点期望状态、Token 和部署历史。

- 业务编排只通过 **Docker Compose SDK**，不调用 `docker compose` CLI。
- Caddy 通过 **Admin API 原子推送全量 JSON 配置** 管理入口，不靠 Caddyfile 热加载。
- 单实例、单机部署；不做多主机、Swarm、Kubernetes、HA。
- 目标环境：Linux x86_64/arm64，2c4g，Docker 24+（落地前需按 Compose SDK 实际要求校准）。

当前仓库已落地 Go 后端、Vue 前端和部署入口；本文中的命令以实际脚本为准。

## 2. 文档与事实源

| 文档 | 职责 |
|---|---|
| `AGENTS.md` | 工作规则、命令、禁区、代码规范 |
| `docs/PRD.md` | 当前需求、范围、验收标准 |
| `docs/TAD.md` | 当前架构、数据模型、部署设计 |
| `docs/CHANGELOG.md` | 变更历史 |
| `docs/ROADMAP.md` | 二期规划与明确暂不安排的能力 |
| `docs/API.md` | REST API、Token 生命周期与 CI 部署约定 |
| `docs/RELEASE.md` | GitHub Actions 二进制、Runner ACR 镜像与发布流程 |
| `docs/UPGRADE.md` | 宿主机 Shell 升级、回滚、systemd 请求与生产目录布局 |
| `docs/STANDALONE.md` | 单 compose 文件零配置启动、随机管理员和自动密钥 |

- 先读后改：不了解项目时先读 `AGENTS.md`、PRD、TAD 的相关部分，再改代码。
- 需求不确定先问；方案有疑问先给分析、选项、推荐和影响，**确认后再编码**。
- PRD 与 TAD 冲突以 PRD 为准并更新 TAD；代码与 TAD 冲突先确认代码是否为正确现状。
- 文档短小精炼、各司其职，不复制其他文档内容；`docs/` 新增文档必须在本文件链接。
- 代码改动必须判断文档影响；用户可见功能或重要变化必须更新 `docs/CHANGELOG.md`（倒序，Keep a Changelog，含日期、类型、简述、关联需求）。
- 开发期**不做**旧键、旧路径、旧接口、双写、旧入口兼容；改名/重构同步改函数名、文件名、目录名、配置键。

## 3. 部署根与仓库布局

部署入口固定在仓库根，不再建 `deploy/` 目录，也不维护第二份 Compose：

```text
/
├── Dockerfile
├── compose.yaml              # Docompose + Caddy 本地开发 Stack
├── compose.release.yaml      # 生产发布镜像 Stack
├── .dockerignore
├── .env.example
├── .gitignore
├── go.mod / go.sum
├── cmd/docompose/            # 入口：配置加载、迁移、HTTP 启动
├── internal/
│   ├── api/                  # REST + SSE + WebSocket + SPA 托管
│   ├── auth/                 # 管理员会话、Token 哈希、RBAC
│   ├── stack/                # Stack CRUD、修订、部署、回滚
│   ├── compose/              # Compose SDK / compose-go 封装、网络接入
│   ├── caddy/                # Admin API 客户端、配置构建器、面板路由
│   ├── cert/                 # 手动证书池、解析/轮换、到期扫描
│   ├── logs/                 # 多容器日志合并
│   ├── health/               # Docker 事件 watcher、unhealthy 检测
│   ├── alerts/               # Webhook
│   ├── terminal/             # exec 会话
│   ├── store/                # SQLite + 迁移
│   ├── config/               # 配置加载与校验
│   │   └── config.default.yaml
│   └── web/                  # 静态资源解析、SPA fallback；embed 构建产物
├── web/                      # Vue 3 + Vite + TS 源码（不提交构建产物）
├── data/                     # 运行时（忽略）
├── stacks/                   # 业务 Stack 文件（忽略）
├── caddy/                    # Caddy data/config/admin（忽略）
├── config.yaml               # 可选，忽略
└── .env                      # 可选，忽略
```

- **唯一纳入版本管理的默认配置**是 `internal/config/config.default.yaml`；根目录不再放第二份默认配置。
- 根 `config.yaml` 只作部署覆盖，可选、必须忽略；`.env.example` 必须保留，`.env` 必须忽略。
- 前端源码在 `web/`；构建产物输出到 `internal/web/dist/` 并 `//go:embed` 打包，**不提交 dist**。
- `data/`、`stacks/`、`caddy/`、`web/node_modules/`、`internal/web/dist/` 不入库；`.dockerignore` 必须排出 `.git`、`data`、`stacks`、`caddy`、`node_modules`、`dist`、`.env`、`config.yaml`。
- 容器部署中 `stacks/`、`data/` 使用宿主机路径挂载；不要在容器内生成第二份业务文件源。

## 4. 配置

### 4.1 配置分类

| 类别 | 存放 | 后台可改 |
|---|---|---|
| 启动基础设施 | `config.default.yaml` / `config.yaml` / 环境变量 | **否** |
| 业务配置 | SQLite 后台配置表 | 是（仅 allowlist 键） |
| 领域数据 | SQLite 普通表（Stack、站点、Token、部署历史、会话） | 按业务接口，不算配置 |
| 文件源 | `stacks/<name>/compose.yaml`、`.env` | 通过 Stack 编辑接口 |

启动基础设施包括：HTTP 监听地址、SQLite 路径、`APP_SECRET_KEY`、data 目录、stacks 根目录、Caddy Admin endpoint、Caddy 容器名、`DOCKER_HOST`、管理员初始账号/密码。这些**不参与后台覆盖**，后台表里不得出现同名键。管理面系统路由（`DOCOMPOSE_PANEL_HOST` / `caddy.panel_host`）以环境变量/配置为启动默认值，允许 admin 在系统设置中覆盖；仍只允许一个 host，不进入 `sites` 表。

站点、Token、部署记录是领域数据，不要塞进 `config.yaml`；站点定义与 Caddy 期望状态以 SQLite 为准。

### 4.2 配置优先级

同一业务配置键从高到低：

1. 后台管理的业务配置（含加密凭证；仅对显式 allowlist 键生效）
2. 进程环境变量
3. 根 `.env`（只补充未设置的进程环境变量）
4. 根 `config.yaml`（可选）
5. `internal/config/config.default.yaml`（唯一版本管理默认值）
6. 代码默认值

规则：

- 后台可改键必须显式声明 allowlist；禁止把整张配置表反射成配置项。
- `.env` **不覆盖**已存在的进程环境变量；容器内以 Compose `environment` 注入为准，`.env` 主要服务本机二进制和 Compose 插值，不得让同一键在两处取值不同。
- 配置严格解析：未知键、非法值、缺失必填项启动即失败，不做静默忽略。
- `APP_SECRET_KEY` 只从环境变量、secret file 或显式 `DOCOMPOSE_AUTO_SECRET=true` 自动生成；长度 ≥32 字节；禁止写入 `config.yaml`、SQLite、日志、前端或错误响应。管理员初始密码从环境变量/secret file 读取；缺失时首次初始化随机生成并仅打印一次。
- 敏感字段：Webhook headers/HMAC 用 `APP_SECRET_KEY` 派生的 AES-256-GCM 加密；**MVP 阶段 Stack `.env` 不加密**，明文落盘 `0600`、目录 `0700`，API/UI 默认脱敏。加密密钥只能来自启动基础设施（`APP_SECRET_KEY` 或 secret file），不得由后台配置、不得入库、不得入日志。
- 开发期直接删除旧键、旧别名和旧默认值，不写迁移兼容代码。

## 5. 单端口、静态资源与 SPA

### 5.1 单端口同源

- Docompose 自身**只监听一个 HTTP 端口**，同一端口提供：SPA 页面、`/api/v1`、SSE、终端 WebSocket、健康检查。
- Caddy 对外监听 80/443 是独立进程/入口，不改变本服务单端口约束；禁止为 UI、API、SSE、WS 拆不同端口。
- 生产不依赖 Nginx/Vite/Node 运行时；容器内只跑 Go 二进制和嵌入资源。
- 管理面通过 Caddy **面板系统路由**（`caddy.panel_host` / `DOCOMPOSE_PANEL_HOST`，单个 host）远程 HTTPS 访问；面板路由不进 `sites` 表，每次全量推送都必须保留。同时保留 `127.0.0.1:8080` 作为 SSH 隧道/VPN 的 break-glass。

### 5.2 静态资源优先级

从高到低：

1. `--web-dev[=URL]`：仅开发；不带值用项目约定的默认 Vite 地址（`http://127.0.0.1:5173`），带值用指定地址。
2. `--web-dir=DIR`：显式静态目录；目录或 `index.html` 不存在时启动失败，不静默回退。
3. 运行目录下的 `web/`。
4. 服务端内置资源（`internal/web/dist` 构建时 embed）。

要求：

- `--web-dev` 与 `--web-dir` 用支持可选值的自定义 flag/pflag 实现，禁止用标准 bool flag 伪装。
- 生产构建不传 `--web-dev`；启动参数出现 `--web-dev` 必须报错退出，不能依赖 Vite。
- 显式 `--web-dir` 只用于排障/特殊部署；默认生产使用嵌入资源。

### 5.3 SPA fallback

- 只接管**前端路由**：`GET`/`HEAD`、无文件扩展名或 `Accept: text/html` 的请求。
- 以下前缀永远不进入 fallback，必须由后端处理或返回 JSON 404：`/api`、`/api/`、`/ws`、`/webhooks`、`/healthz`、`/readyz`、`/.well-known`。
- 未知 API 返回统一 JSON 错误，不得返回 `index.html`；不存在的静态文件返回 404，不得回 index。
- 当前 Docompose 只有出站 Webhook；`/webhooks` 作为未来入站保留前缀，同样不得被 SPA 接管。
- 终端 WebSocket 固定为 `/api/v1/stacks/{id}/services/{service}/terminal`，不得进入 fallback。

### 5.4 开发与构建

```bash
pnpm --dir web install
pnpm --dir web dev                 # Vite
go run ./cmd/docompose --web-dev   # Go 代理到默认 Vite 地址
go run ./cmd/docompose --web-dev=http://127.0.0.1:5174
```

- 前端使用 **Vue 3 + Vite + TypeScript + Tailwind CSS**，SPA、`vue-router` history 模式；不做 SSR 运行时。
- 前端 API 调用一律同源相对路径，不硬编码 host/port；WebSocket URL 从 `location` 推导；状态变更带 `X-CSRF-Token`。
- 生产构建：`pnpm --dir web build` 输出 `internal/web/dist`，再 `go build` 嵌入；CI 必须校验前端构建通过。

### 5.5 管理端信息架构（方案 B）

- **顶层 4 个入口**：概览（首页 Dashboard）、应用、站点、系统；应用/站点/系统是 3 个业务大功能，概览是首页。
- 布局：64px 图标栏 + 280px 上下文面板 + 内容区。上下文面板：概览不显示；Stacks 显示 Stack 列表；站点显示站点列表（第一行名称、第二行主域名小字 + 别名数、右侧状态点）；系统显示二级菜单。
- 概览 Dashboard：全局状态条（Stack/站点/部署队列/Caddy/容器引擎）+ 需要关注（含证书临期/过期）+ 最近部署 + 快捷操作；只读、15s 刷新、不做图表。
- **Stacks/站点列表支持拖拽排序**：顺序落库（`sort_order`），跨会话保持；仅搜索为空时启用；提供 `Alt+↑/↓` 键盘排序；排序冲突 `409` 后刷新列表。
- 系统二级菜单：API Token、自动化、告警、证书、备份、审计、设置、关于；预留用户与权限。命名用“系统”，避免把 Token/告警强行归为“设置”。
- 自动化：Runner 定义参数 schema；Webhook 只保存通用触发配置、Runner 参数值和允许 HTTP 覆盖的参数列表；`REF_FILTER` 等来源相关约束属于 Runner 参数；执行日志独立 tab。
- Stack 详情用顶部操作栏 + 页签（概览、编排、历史、日志、终端）；编排页左侧文件列表（compose.yaml/.env/config.yaml 等），右侧切换编辑；概览列出每个 service 的镜像/状态/health/副本/端口/容器；历史按 deployment 展示镜像变更/修订差异并可回滚；日志可筛 service，终端 service 用下拉。容器部署引擎状态属于全局，只在 Dashboard 展示。
- 站点详情：标题为名称 + 主域名；支持精确域名和单 label wildcard；维护主域名与别名（wildcard 可选包含根域，不接受其他别名）；操作启用/停用、编辑、删除、打开站点；上游/TLS/最近推送/证书事件/覆盖证书（手动/自动、到期）在详情展示；面板路由在站点页只读，系统设置可改。
- 系统 > 证书：全局池，上传/轮换/删除 cert+key；证书名称可改；列表显示 SAN、签发者、到期、覆盖站点数；公钥证书可查看；私钥 `0600`，只能通过当前密码 + TOTP + ZIP 口令导出 AES-256 ZIP；admin 会话或 admin Token；不按站点绑定；上传前提示会覆盖匹配域名的自动证书。另提供自动泛域名证书任务（官方 lego + 加密 DNS 凭据），详见 `docs/API.md`。
- 应用详情顶部只放部署/删除，运行状态用 switch 放在标题状态后；service 行提供重启、启停、扩缩容，日志/终端只保留顶部页签；概览右栏“应用设置”保存 auto_rollback、部署超时（默认 600 秒）等应用级配置；编排页编辑器单独“保存文件”；部署备注在部署弹窗填写。部署/回滚必须用超时 context，结束后用脱离取消的短 context 写状态，避免客户端断连留下 running/deploying。
- 一级菜单中文统一为“概览 / 应用 / 站点 / 系统”；英文小标题仅作上下文装饰：OVERVIEW / STACKS / SITES / SYSTEM。API 与技术文档仍用 Stack。
- 设置：入口与 Caddy（可绑定/切换管理域名）、安全（密码 + TOTP）；不再承载升级和备份。关于：实例摘要、运行路径和软件升级（宿主机命令、systemd 按钮、最近状态）。升级不在面板内自替换。UI 不展示产品名，统一用中性文案；`DOCOMPOSE_*`、DB 文件名和 Webhook 签名头等协议/部署标识暂不重命名。
- 管理域名切换：新域名先解析检查，切换后 Caddy 重推；失败自动恢复旧域名；始终保留 `127.0.0.1:8080` 兜底。
- TOTP：admin 可扫码绑定；登录密码后追加 6 位验证码；无恢复码；`DOCOMPOSE_ADMIN_RESET=1` 启动一次可清除 TOTP/撤销会话，若同时提供 `DOCOMPOSE_ADMIN_PASSWORD` 则更新密码。
- 零配置：`compose.standalone.yaml` 使用发布镜像和相对目录；`DOCOMPOSE_AUTO_SECRET=true` 自动生成持久 secret；首次无管理员密码时随机生成并仅打印一次。
- 吸收 Dockge：状态点、列表顶部新建/扫描、上下文操作、实时输出、空状态引导。
- 主题跟随系统；状态色统一；危险操作二次确认；未保存离开提示。
- 移动端：底部四项导航；上下文面板为抽屉；Stack 操作栏吸顶；日志/终端全屏并提供关闭。

## 6. 运行时与架构硬约束

### 6.1 文件与 Compose

- `stacks/<name>/compose.yaml` 与 `.env` 是真实来源；SQLite 只存元数据、修订引用/快照索引，不存第二份全文文件源。
- Stack 名 = 目录名 = Compose project name，三者必须一致；MVP 不支持改名；后续若改名必须走显式迁移方案，不做隐式兼容。
- Adopt 只注册已有目录并建立初始修订；已有容器 project 名不一致时拒绝接管；外部修改 compose/env 用 checksum 标记“有未部署修改”，不自动部署。
- 站点域名：精确站点为一个主域名 + 多个别名，全部精确 host、全局唯一；wildcard site 只允许一个单 label 根域 `*.example.com`，根域全局唯一；可选包含根域 `example.com`，不接受其他别名；精确 host 优先于 wildcard；不得直接等于面板 host。
- MVP 只拉取镜像，含 `build:` 的 compose 部署前拒绝并提示用 CI 构建；私有镜像通过只读挂载 Docker config 提供。
- 部署/回滚前后快照落盘（compose + env），写入用 tmp + rename 原子替换；**MVP 阶段快照中的 `.env` 明文 `0600`**，API/UI 脱敏；每 Stack 保留最近 50 个修订。
- 不得在用户不知情时改写 compose/env；所有修改经显式 UI/API 操作并留修订记录。
- 同一 Stack 任何时刻只允许一个部署/回滚；全局并发默认 1；回滚失败不递归。
- 自动回滚只对 API/CI 触发且开关启用时生效；UI 手动部署默认不自动回滚。开关必须落库，不能只靠环境变量。
- 部署记录每个 service 的 registry RepoDigest；回滚只针对选中的历史成功 deployment，使用其 revision 快照，并用 RepoDigest 生成临时 Compose override；不能只依赖可变 image tag。部署 API 可接受 `tags` 覆盖，只生成临时 override、不改 compose；未指定的 service 保持原文件。
- `Idempotency-Key` 必须落库去重（含作用域与 TTL），进程重启后仍有效。
- Stacks/Sites 自定义顺序落库 `sort_order`；新建项排在末尾；排序 API 仅 admin，要求全量 ID、事务更新，集合不一致返回 `409`；过滤态不排序。

### 6.2 容器路径与网络

- Docompose 容器通过 `/var/run/docker.sock` 访问宿主机 Docker；socket 权限（root 或 docker 组 GID）在 Dockerfile/部署文档中写死，不能靠“碰巧能连”。
- **业务 Stack 目录必须与宿主机使用完全相同的绝对路径挂载**（例如 `/opt/docompose/stacks:/opt/docompose/stacks`，设置 `DOCOMPOSE_ROOT=/opt/docompose`、`DOCOMPOSE_STACKS_ROOT=/opt/docompose/stacks`）。Compose 文件里的相对 bind mount 和 build context 由 Docker daemon 按宿主机路径解析；`env_file` 由 Compose 客户端读取，但也要求路径一致。`./stacks:/stacks` 会导致静默挂错目录或构建失败。
- Caddy 使用 bridge `docompose-edge`，发布 80/443；Docompose 在 Stack `Up` 后通过 Docker API 把 Caddy 接入该 Stack 的实际网络，删除前先断开。`service:port` 上游使用**容器名**（宿主机唯一）解析；宿主机上游把 UI 的 `127.0.0.1:port` 映射为 `host.docker.internal:port`，并要求服务监听 Docker 网关可达地址。部署/重启/扩缩容后强制重推 Caddy 配置。
- Caddy 的 `/data` 存证书，`/config` 存 autosave（`/config/caddy/autosave.json`）；两者都必须持久化并可备份。
- Caddy Admin API 走共享 Unix socket：Caddy 侧设置 `CADDY_ADMIN=unix//caddy-admin/admin.sock`，Docompose 侧用 `CADDY_ADMIN_SOCKET` 指向同一路径；socket 默认权限 `0200`，非 root 运行时必须显式放宽并统一组。
- 首次启动没有 autosave 时 `--resume` 会回退到空白配置；此时 Admin endpoint 由 `CADDY_ADMIN` 决定。不能依赖“先有 autosave 才有 socket”。

### 6.3 Caddy

- SQLite 中的站点是期望状态；每次站点 CRUD 后构建**全量 JSON**，通过 `POST /load` 原子推送；失败保留旧配置并告警。
- Caddy 与 Docompose 在 bridge `docompose-edge`；面板系统路由来自 `caddy.panel_host`（或 `DOCOMPOSE_PANEL_HOST`），只允许一个，上游 `docompose:8080`，**不进 `sites` 表**，每次全量推送都保留；首次启动由 Docompose 首次推送建立，不依赖 Caddyfile bootstrap。面板 host 不得与任何站点主域名/别名重复。未匹配 HTTP 404；HTTPS 未配置域名无证书会 TLS 失败。
- 生成的配置必须保留 **Admin endpoint** 和**系统路由**（管理面、健康检查等）；站点全量推送不得把这些一起覆盖掉。
- Docompose 启动时必须等待 Caddy Admin 可达，并从 SQLite **重推一次全量配置**收敛；`--resume` 只作崩溃恢复，不作为事实源。
- 站点推送加互斥锁；并发 CRUD 不得交叉覆盖。Caddy 镜像固定到明确版本/ digest，不用浮动 `2-alpine`。
- Caddy 的证书状态、上游健康等只做只读查询或事件展示；不要把 Caddy 日志当唯一数据源做业务判断。
- 手动证书：全量配置写入 `tls.certificates.load_files`；覆盖域名默认不再自动签发/续期；不设置 `auto_https ignore_loaded_certs`；私钥文件 `0600`、目录 `0700`，Caddy 只读；仅 admin 会话/admin Token 上传/轮换/删除/改名/查看公钥 PEM；不按站点绑定；证书操作与 Caddy 推送共用配置互斥锁。改名只更新显示名，不改变证书内容和 Caddy 配置。上传/轮换/删除成功后异步重启 Caddy 清理进程内证书缓存，失败只记日志。
- 自动泛域名证书：Docompose 内建调度，通过 Docker SDK 运行官方 `goacme/lego` 一次性容器；DNS 凭据由 `APP_SECRET_KEY` 派生 AES-GCM 加密存 SQLite，仅 admin 可写，不记日志/不回显；首次 `run`、后续 `renew`；成功后走现有证书池和 Caddy `load_files`。任务名称/启用状态可编辑；改名保留 next_run_at，暂停清空，重新启用重新排期。Caddy 保持官方镜像。
- 站点 options：TLS auto/internal/off、HTTP 跳转、HSTS、www 跳转、streaming、连接/响应头超时、请求体上限、gzip/zstd、安全头；`internal` 用 internal issuer，`off` 只走 HTTP。站点 Config 只读展示全量 Caddy JSON。
- Caddy Enable/Stop 通过 Docker API 启停容器；Stop 后管理面走 `127.0.0.1:8080` break-glass；仅容器停止时清理残留 Admin socket。

### 6.4 日志、SSE、终端

- 多容器日志为每容器独立 goroutine + 行级合并，通过 SSE 推送；禁止 `io.MultiReader` 串行 Follow。
- SSE 事件带单调递增序号；断线重连按 `Last-Event-ID` 从内存环形缓冲回放；缓冲溢出发 gap 标记，慢消费者丢弃或断开，不阻塞生产者。
- 全量日志不落库；只保留内存环形缓冲用于回看，并限制单 Stack 并发日志流数。
- 终端仅 admin；xterm.js 通过 WebSocket 桥接 Docker exec；service 从 Stack service 列表下拉选择；15 分钟超时；支持 resize；只记录开始/结束/用户/容器，不做文件传输和完整审计。
- wildcard site 路由显式排序：面板 > 精确 > 更具体 wildcard > 较宽 wildcard > 404；只匹配一个 DNS label。

### 6.5 健康与告警

- 容器 unhealthy 事件需要独立 watcher（Docker events/受控轮询）触发 Webhook；不能假设 Compose `Up()` 会等待 healthy。
- Webhook 单 URL、HMAC 签名、`event_id` 幂等、指数退避最多 3 次；冷却/去重键为 `(target,event_type,dedupe_key)`，发送失败只写日志，不阻塞部署主流程。
- 8 类事件必须在 TAD 枚举并与告警代码一一对应；`certificate.expiring` 针对证书池中的证书（手动/API/lego），30/7/1 天/过期触发，轮换重置；新增/删除事件同步改文档和测试。

### 6.6 备份与恢复

- 备份 `data/`、`stacks/`、`caddy/`（自动证书、手动证书、autosave；admin socket 目录不必备份）、`config.yaml`、`.env`/`APP_SECRET_KEY`。
- SQLite 用 `.backup` 或停写后复制，不裸拷贝 WAL；恢复前先停 Docompose/Caddy。
- Stack `.env` 与快照是明文 `0600`，备份介质必须加密或访问受控；`APP_SECRET_KEY` 与数据分开安全备份。

## 7. 安全

- API Token 只在创建时显示一次，服务端存哈希；角色 admin/deployer/viewer，支持 Stack 范围和过期；支持暂停/恢复/永久删除；暂停或删除后 Bearer 立即 401；比较用常量时间。
- 管理端所有非健康检查接口必须鉴权；管理员账号/密码首次由 `DOCOMPOSE_ADMIN_USERNAME`/`DOCOMPOSE_ADMIN_PASSWORD` 初始化，Argon2id 哈希；浏览器用 HttpOnly/Secure/SameSite=Strict 会话 Cookie，状态变更校验 CSRF/Origin；登录限流，改密使其他会话失效。禁止把长期 Token 写入 URL、日志或错误响应。
- Stack `.env` 在 MVP 明文 `0600`，API/UI 默认脱敏；Webhook headers/HMAC 用 `APP_SECRET_KEY` 派生密钥加密；错误响应不回显 secret。
- 容器终端仅 admin；Docker Socket 是显式信任边界，MVP 直接挂载，二期 Socket Proxy 白名单；不得把 Docker Socket 或 Caddy Admin 暴露到公网。
- API 限流按 Token/IP，默认 60 req/min，部署类单独限制；仅信任受控代理的 `X-Forwarded-For`。
- 只读/健康接口之外，不允许无鉴权访问；CSP、CSRF、Cookie 属性按 TAD 的会话方案执行。
- 系统备份导出必须要求当前密码 + TOTP；归档包含 SQLite、stacks、Caddy 证书/配置、根 `.env`，必须用口令加密为 `.tar.gz.age`；还原只通过宿主机 `docompose restore`，面板只显示命令。
- `/api/v1` JSON 成功统一 `{data,error:null}`，失败 `{data:null,error:{code,message,details}}`；`request_id` 只在 `X-Request-ID` header，所有应用层响应（含 204/SSE/WS 握手）都带。OpenAPI 3.1 `/api/v1/openapi.json`，Swagger UI `/api/docs`。

## 8. 开发命令与测试

```bash
go build ./cmd/docompose
go run ./cmd/docompose --web-dev
go test ./...
go test -race ./...
go vet ./...
docker compose up -d --build
```

测试要求：

- 单元测试必须覆盖：配置优先级与 allowlist、静态资源优先级、SPA 排除前缀、Compose service catalog、Caddy JSON 生成（Admin + 面板路由 + 精确/wildcard 顺序 + 站点 options + 手动证书 load_files）、回滚目标选择 + RepoDigest override、镜像 tag override、修订 diff、Dashboard 聚合、Stacks/Sites 排序 API（含 409）、站点结构化上游/端口校验、wildcard 根域唯一/单 label、lego 任务加密/CRUD/凭据保留/改名保留 next_run_at、证书上传/轮换/删除/改名/公钥导出校验、证书到期阈值/去重、Webhook 重试/冷却/签名、脱敏、Token 权限、管理员会话/CSRF、幂等键。
- 集成测试（Docker 可用时）覆盖：Compose SDK `Up/Down/Ps`、容器路径一致性（bind mount/build context）、Caddy 动态接入 Stack 网络 + Unix socket `/load` 与失败回滚、站点 CRUD 后面板路由仍可访问、管理员登录/改密/会话失效、概览 API 与默认路由、Stacks/Sites 排序持久化、站点主域名/别名列表与域名唯一性、未匹配 HTTP 404、手动证书上传/覆盖域名/删除后回退自动 HTTPS、SSE 日志合并重连、终端 exec、Stack `.env` 权限 `0600`。
- 集成测试使用临时目录和唯一 project 前缀，结束后清理容器/网络/卷；不得连接生产 Docker，不得写真实 `stacks/`、`data/`。
- 前端构建 `pnpm --dir web build` 与 `vue-tsc --noEmit`（若配置）必须通过；CI 在 Linux 上跑 Go test + 前端 build。
- GitHub Actions 见 `.github/workflows/ci.yml`：PR/主线只跑测试；`v*` tag 构建 macOS arm64/Linux amd64 二进制并创建/更新 Release 二进制资产；生产镜像由 Runner 构建 ACR；Runner 使用 Deploy Key 更新 `release-meta` 分支的 `latest.json`（含 digest）。

## 9. 代码规范

- Go 1.26+（以 `go.mod` 为准）；锁定 `docker/compose v5.0.0` 与配套 `docker/cli v28.5.2+incompatible`、`docker/docker v28.5.2+incompatible`，不混用不兼容组合。
- 配置只在 `internal/config` 读取和校验，业务代码不散落 `os.Getenv`；配置结构体注入，加载后只读。
- 所有外部调用（Docker、Caddy、HTTP、Webhook）带 `context` 和超时；错误用 `%w` 包装；结构化日志（slog），不打印 secret。
- 接口定义在消费方；避免全局可变状态；goroutine 必须有退出路径，禁止泄漏。
- SQLite 开启 WAL、busy timeout；迁移嵌入二进制并带版本号；升级前备份，开发期不写兼容分支。
- 前端 Vue 3 + TypeScript + Vite + Tailwind CSS；组件不直接拼后端 URL；错误统一走 API client；不提交构建产物和 `node_modules`。

## 10. 禁区

- 禁止用 `docker compose` / `docker` CLI 管理业务 Stack。
- 禁止为前端单独起静态服务器，或让生产依赖 Vite/Node。
- 禁止 SPA fallback 吞掉 `/api`、`/ws`、`/webhooks`、`/healthz`、`/readyz`。
- 禁止在 `config.yaml`、SQLite、日志、前端存放 `APP_SECRET_KEY` 或明文敏感凭证。
- 证书页面只显示公钥；私钥不直接回显。私钥导出必须要求当前密码 + TOTP，并生成 AES-256 加密 ZIP（含 cert.pem/key.pem），口令不落库；私钥文件仍必须 `0600`、目录 `0700`。
- 禁止把 `.env`、`config.yaml`、`data/`、`stacks/`、`dist/`、证书提交到仓库。
- 禁止在开发期写旧键/旧路径/旧接口/双写兼容。
- 禁止 `./stacks:/stacks` 这类容器内外路径不一致的挂载。
- 禁止把 Caddy 配置为 host 网络（已定为 bridge `docompose-edge` + 动态接入）；禁止假设仅监听 `127.0.0.1` 的宿主服务能被桥接 Caddy 访问。
- 禁止无鉴权暴露管理端、Docker Socket、Caddy Admin。
- 禁止管理端出现三级菜单；顶层固定 4 项（概览/应用/站点/系统），详情用页签/抽屉。
- 禁止创建未受控的 wildcard；wildcard site 只允许单 label `*.example.com`、根域全局唯一，可选包含根域 `example.com`、不接受其他别名，并明确上游；精确站点优先。
- 禁止 Dashboard 复制完整列表或做重图表；只做摘要、需要关注和跳转。
- 禁止全量日志落库、无界 goroutine、无超时外部调用。
- 禁止静默改写用户 compose/env 文件。

## 11. 文档更新决策

| 变更类型 | PRD | TAD | CHANGELOG | AGENTS.md |
|---|---|---|---|---|
| 用户可见功能变化 | 必须 | 影响接口/数据则更新 | 必须 | 通常不需要 |
| 技术架构变化 | 影响需求则更新 | 必须 | 必须 | 命令/规范变化则更新 |
| Bug 修复 | 通常不需要 | 暴露架构问题则更新 | 用户可见则更新 | 通常不需要 |
| 内部重构 | 不需要 | 结构变化则更新 | 通常不需要 | 通常不需要 |
| 命令/规范变化 | 不需要 | 通常不需要 | 不需要 | 必须 |

提交前检查：文档无矛盾、验收标准可测试、CHANGELOG 置顶、命令可复现、没有引入旧兼容分支。

## 12. 已确认的关键决策

以下决策已写入 PRD/TAD，不再作为开放问题：

1. Caddy 使用 bridge `docompose-edge`，动态接入业务 Stack 网络；`service:port` 用容器名解析，宿主上游映射 `host.docker.internal`。
2. 管理面通过配置中的 Caddy 系统路由远程 HTTPS 访问；系统路由不进 `sites` 表，每次全量推送保留；保留 `127.0.0.1:8080` break-glass。
3. 业务 Stack 目录在宿主机与容器内使用相同绝对路径；Docker Socket 以 root/固定 GID 访问。
4. 管理员使用账号/密码 + Argon2id + 服务端会话 + CSRF；首次由环境变量初始化。
5. Stack `.env` 在 MVP 明文 `0600` 不加密；Webhook 凭证用 `APP_SECRET_KEY` 派生密钥加密。
6. 管理前端使用 Vue 3 + Vite + TypeScript + Tailwind CSS；界面采用方案 B：顶层概览/应用/站点/系统，应用与站点列表可拖拽排序，系统下放 API Token、告警、系统设置、证书二级菜单。
7. 手动证书使用全局池，私钥 `0600`，仅 admin 会话/admin Token 上传/轮换/删除/改名/查看公钥 PEM；UI 显示到期提示；30/7/1 天/过期触发 `certificate.expiring` Webhook，轮换后重置。
8. 未匹配 HTTPS 域名接受 TLS 握手失败，不引入泛证书/on-demand；HTTP 未匹配返回 404。

仍需在发布前确认：Docker 最低版本、证书失败检测边界、宿主上游监听地址约束（见 TAD 第 7 节、2.11）。Caddy 镜像已固定到 `caddy:2.10.0-alpine@sha256:ae4458638da8e1a91aafffb231c5f8778e964bca650c8a8cb23a7e8ac557aa3c`。
