# Docompose TAD（v1.3）

| 项目 | 内容 |
|---|---|
| 文档版本 | v1.1 |
| 对应 PRD | Docompose PRD v1.2 |
| 架构风格 | 单 Go 二进制 + Vue 3 SPA；Docompose 与 Caddy 同 Compose；Caddy bridge + 动态接入业务网络；业务 Stack 通过 Compose SDK 编程式管理 |

---

## 1. 架构总览

### 1.1 部署拓扑

```text
┌─────────────────────────────────────────────────────────────┐
│                      Docker Host (2c4g)                      │
│                                                              │
│  ┌────────────────────────────────────────────────────────┐ │
│  │  docompose-compose（根 compose.yaml）                   │ │
│  │                                                        │ │
│  │  ┌──────────────────┐        ┌──────────────────────┐  │ │
│  │  │ docompose        │        │ caddy                │  │ │
│  │  │ Go + Vue SPA     │◀──────▶│ bridge: docompose-   │  │ │
│  │  │ :8080            │ socket │ edge；80/443         │  │ │
│  │  └────────┬─────────┘        └──────────┬───────────┘  │ │
│  │           │                             │              │ │
│  │           │ /var/run/docker.sock        │ 动态接入      │ │
│  │           │ + stacks/ + data/           │ 业务网络      │ │
│  └───────────┼─────────────────────────────┼──────────────┘ │
│              ▼                             ▼                │
│  ┌────────────────────────────────────────────────────────┐ │
│  │  业务 Stacks（Compose SDK 管理）                        │ │
│  │  app1 (PHP) / app2 (Go) / app3 (Python) / mysql / redis │ │
│  │  各自 bridge 网络；Caddy 按需 NetworkConnect             │ │
│  └────────────────────────────────────────────────────────┘ │
└─────────────────────────────────────────────────────────────┘
```

### 1.2 关键设计决策

| 决策 | 选择 | 理由 |
|---|---|---|
| Docompose 运行形态 | 容器内运行，与 Caddy 同 Compose 启动 | 统一部署，避免宿主机二进制安装 |
| Docker 交互 | `/var/run/docker.sock`（MVP 直接挂载，二期 Socket Proxy） | 管理宿主机业务容器与网络 |
| 编排引擎 | `docker/compose v5.0.0` + `compose-go` | 官方库，编程式 `Up`/`Down`/`LoadProject`，不依赖 CLI |
| 前端 | **Vue 3 + Vite + TypeScript + Tailwind CSS** | 管理后台组件生态成熟，CRUD/表格/弹窗开发快；构建产物可 `go:embed` |
| 管理界面 | **方案 B：64px 图标栏（概览/Stacks/站点/系统）+ 上下文面板（Stacks/Sites 列表 + 系统二级菜单）+ 内容区** | 3 个业务大功能 + 首页；列表可拖拽排序；保留 Dockge 式一屏操作 |
| 前端嵌入 | `//go:embed` 打包 `internal/web/dist` | 单二进制分发；生产不依赖 Node/Vite |
| Caddy 网络 | **bridge `docompose-edge`**，发布 80/443，动态接入业务 Stack 网络 | 可使用 Docker DNS 解析业务服务；不要求业务 Stack 改网络定义 |
| Caddy 配置 | Admin API `POST /load` 全量 JSON；保留系统路由和 Admin endpoint | 原子推送，失败回滚旧配置 |
| Caddy Admin 通信 | 共享 Unix socket volume；`CADDY_ADMIN=unix//caddy-admin/admin.sock` | 不暴露 TCP 2019；首次启动即可建立 |
| 手动证书 | 全局证书池 + Caddy `tls.certificates.load_files`；私钥 `0600`；admin Token API | 外部/泛 SAN 证书可直接用；不绑定站点；不自动续期 |
| 管理面入口 | 配置中的系统路由 `panel host -> docompose:8080` | 远程 HTTPS 访问；系统路由不进站点表，不会被全量推送覆盖 |
| 容器路径 | stacks 宿主机与容器内**同绝对路径** | Compose SDK 相对 bind mount/build context 由宿主 daemon 解析 |
| 状态存储 | SQLite（WAL） | 单文件、零外部依赖，适合 2c4g |
| 日志流 | 每容器 goroutine + 行级合并 → SSE | Follow 场景不能用 `io.MultiReader` 串行 |
| 管理端认证 | 单管理员账号/密码 + 服务端会话 + CSRF | 浏览器管理面需要比 API Token 更合适的会话模型 |

### 1.3 关键数据流

1. 浏览器 → Caddy（系统路由）→ Docompose `:8080`：SPA、`/api/v1`、SSE、终端 WebSocket。
2. Docompose → Docker Socket → Compose SDK：创建/更新/删除业务 Stack，查询容器与网络。
3. Docompose → Caddy Admin Unix socket：全量推送 `admin + panel route + sites`。
4. Docompose → Webhook URL：部署/回滚/不健康/证书/推送事件。
5. Docompose → SQLite：元数据、部署历史、站点期望状态、Token、管理员会话。

---

## 2. 核心模块设计

### 2.1 模块划分

```text
docompose/
├── cmd/docompose/          # 入口：配置加载、DB 迁移、HTTP 启动
├── internal/
│   ├── api/                # REST + SSE + WebSocket + SPA 托管
│   ├── auth/               # 管理员会话、Token 哈希、RBAC
│   ├── config/             # 配置加载、优先级、校验
│   │   └── config.default.yaml
│   ├── stack/              # Stack CRUD、修订、部署、回滚
│   ├── compose/            # Compose SDK 封装、compose-go 解析、网络接入
│   ├── caddy/              # Admin API 客户端、配置构建器、面板路由
│   ├── cert/               # 手动证书池、解析/轮换、到期扫描
│   ├── logs/               # 多容器日志并发合并、环形缓冲
│   ├── health/             # Docker 事件 watcher、unhealthy 检测
│   ├── alerts/             # Webhook 发送器、事件钩子、冷却去重
│   ├── terminal/           # WebSocket exec 会话
│   ├── store/              # SQLite 访问层、迁移
│   └── web/                # 静态资源解析、SPA fallback、embed 产物
├── web/                    # Vue 3 + Vite 源码（不提交 dist）
├── data/                   # 运行时：SQLite、修订快照（忽略）
├── stacks/                 # 业务 Stack 文件（忽略）
├── caddy/                  # Caddy data/config/admin（忽略）
├── docs/
├── Dockerfile
└── compose.yaml
```

### 2.2 Stack 管理：Compose SDK 编程式编排

- 部署 API 支持可选 `tags`（service → tag）：从 compose 当前 image 推导 repository，只生成临时 override；不改 compose。Stack 文件接口 `/stacks/{id}/files` 支持列出/读取/保存 compose、.env、config.yaml 等普通文件。

- wildcard site：`sites.kind=wildcard`，primary 为 `*.root`；根域全局唯一；精确 site 可与 wildcard 共存并优先。Caddy 路由显式按 面板 > 精确 > 更具体 wildcard > 较宽 wildcard > 404 排序，不依赖 sort_order。

- `compose.Catalog` 在不连接 Docker 的情况下解析 compose services/ports/expose；`stack.Service.Catalog` 将声明与 `Compose Ps` 容器状态合并，供 Stack 概览、Stacks 列表 service 数量和站点上游选择器复用。
- 部署成功后按 service 记录 registry `RepoDigests`（优先 `repo@sha256:...`，无 RepoDigest 时回退 image ID）。历史页以 deployment 为单位。

**版本锁定**：

- `github.com/docker/compose/v5 v5.0.0`
- `github.com/docker/cli v28.5.2+incompatible`
- `github.com/docker/docker v28.5.2+incompatible`
- `github.com/compose-spec/compose-go/v2 v2.10.0`
- Go 1.26.0+（以 `go.mod` 为准）

**部署流程**：

1. 校验 Stack 目录名 = project 名；解析 `stacks/<name>/compose.yaml`，校验 compose、禁止 `build:`（MVP）。
2. 创建修订快照（compose + `.env` + meta），写入 `data/revisions/<stack>/<revision>/`，文件 `0600`。
3. 通过 Compose SDK `Up`；记录容器实际镜像 digest。
4. 将 Caddy 接入该 Stack 容器使用的网络，必要时重推 Caddy 配置。
5. 启动健康 watcher；写部署记录与结构化日志。

**容器路径一致性**：

- Docompose 容器内 `DOCOMPOSE_STACKS_ROOT` 必须与宿主机 stacks 目录完全一致，例如 `/opt/docompose/stacks:/opt/docompose/stacks`。
- Compose 文件中的相对 bind mount、build context 由宿主 Docker daemon 按宿主路径解析；路径不一致会导致空目录挂载或构建失败。
- `env_file` 由 Compose 客户端读取，但同样要求路径一致，避免“容器内能读、宿主 daemon 看不到”的歧义。

**Stack 生命周期**：

- Stack 名、目录名、project 名三者一致；MVP 不支持改名。
- Adopt 只注册已有目录并建立初始修订；若已有容器 project 名不一致，拒绝接管。
- 删除时先断开 Caddy 与 Stack 网络的连接，再 `Down`；默认保留命名卷和文件。
- 外部修改 compose/.env 后，通过 checksum 标记“有未部署修改”；部署以当前文件生成新修订。
- MVP 只拉取镜像；含 `build:` 的 compose 在部署前拒绝并提示用 CI 构建推送。
- `Redeploy` = 按 compose 中的 tag 拉取镜像后 `Up`；`Start`/`Stop` 调用 Compose SDK 启停服务；三者共用 Stack 互斥锁与全局并发限制。

### 2.3 Caddy：bridge + 动态网络接入 + 系统路由

**网络**：

- Caddy 与 Docompose 在 `docompose-edge` bridge 网络。
- Caddy 发布 `80/443/443udp`；不再使用 host 网络。
- Docompose 在 Stack `Up` 后，通过 Docker API `NetworkConnect` 把 Caddy 接入该 Stack 容器使用的每个网络；Stack 删除前先 `NetworkDisconnect`，避免 `Down` 时网络存在活跃 endpoint。
- Caddy 容器重建后网络接入丢失，Docompose 启动或检测到 Caddy 重启时重新接入并重推配置。

**上游解析**：

- `service:port`：Docompose 按 project + service 标签列出运行容器，使用**容器名**（如 `app1-web-1`）作为 Caddy upstream；容器名在宿主机唯一，Caddy 接入对应网络后通过 Docker DNS 解析。多副本时列出全部容器名。
- `127.0.0.1:port`（UI 语义）：构建配置时映射为 `host.docker.internal:port`；Caddy 配置 `extra_hosts: ["host.docker.internal:host-gateway"]`。
- 宿主服务必须监听 Docker 网关可达地址（通常 `0.0.0.0`）；仅监听 `127.0.0.1` 的服务不可达，需改监听或用二期 host-network 转发 sidecar。
- 部署/重启/扩缩容事件后强制重推（`Cache-Control: must-revalidate`），避免容器名变化或 DNS 缓存导致上游陈旧。

**配置构建**：

```json
{
  "admin": { "listen": "unix//caddy-admin/admin.sock" },
  "apps": {
    "http": {
      "servers": {
        "docompose": {
          "listen": [":443"],
          "routes": [
            { "match": [{ "host": ["admin.example.com"] }],
              "handle": [{ "handler": "reverse_proxy",
                           "upstreams": [{ "dial": "docompose:8080" }],
                           "flush_interval": -1 }] },
            { "match": [{ "host": ["app1.example.com", "www.app1.example.com"] }],
              "handle": [{ "handler": "reverse_proxy",
                           "upstreams": [{ "dial": "app1-web-1:8080" }] }] },
            { "handle": [{ "handler": "static_response", "status_code": 404 }] }
          ]
        }
      }
    }
  }
}
```

- 全量配置 = `admin` + `caddy.panel_host` + `sites`；**面板路由与 Admin endpoint 每次都必须保留**。
- 示例省略 `:80 → :443` 重定向与 TLS 自动化细节；构建器生成。面板路由的 `reverse_proxy` 设置 `flush_interval: -1` 以支持 SSE，WebSocket 由 Caddy 自动处理。
- 面板 host 不得与任何站点主域名/别名重复；站点 CRUD 时校验，避免面板路由被站点遮蔽。
- 面板系统路由来自 `caddy.panel_host`（或 `DOCOMPOSE_PANEL_HOST`），只允许一个；启动值可被系统设置覆盖；不写 `sites` 表，不提供站点 API 修改。
- 站点推送加互斥锁；`POST /load` 失败时旧配置保留，发送 `caddy.push_failed`。
- Caddy 首次启动无 autosave 时使用空白配置，Admin endpoint 由 `CADDY_ADMIN` 决定；Docompose 等待 socket 后首次推送面板路由与站点，不依赖 Caddyfile bootstrap。
- Caddy `/data` 存证书，`/config` 存 autosave（`/config/caddy/autosave.json`）；两者绑定到 `${DOCOMPOSE_ROOT}/caddy/`，便于备份。
- 证书状态为尽力展示：读取 Caddy 事件/结构化日志中的证书失败信息；完整证书状态放二期。
- Caddy 的 Enable/Stop 通过 Docker API 启停容器：Enable 启动后等待 Admin socket 并重推配置；Stop 释放 80/443，管理面改用 `127.0.0.1:8080` break-glass。仅当容器已停止时清理残留 socket 文件。不调用 CLI。
- 站点 options（落库 JSON）映射到 Caddy：`tls_mode=auto/internal/off`、HTTP 跳转、HSTS、www 跳转、streaming（`flush_interval:-1`）、连接/响应头超时、请求体上限、gzip/zstd、安全响应头；`internal` 使用 Caddy internal issuer automation policy，`off` 只加入 :80 HTTP 路由。
- 站点 Config 页签通过 `GET /api/v1/system/caddy/config` 返回全量只读 JSON；不改动 Caddy 运行态。
- **TLS 边界**：精确站点（主域名 + 别名）支持自动 HTTPS；wildcard site 仅匹配一个 DNS label（如 `*.test.zhuli.net` 匹配 `foo.test.zhuli.net`），通过 lego 任务或手动 wildcard 证书提供证书。多级子域不支持；未匹配 HTTPS 域名没有证书，TLS 握手失败。精确 host 路由优先于 wildcard。

### 2.4 日志：并发合并 → SSE

```text
container A logs ──▶ goroutine A ──┐
container B logs ──▶ goroutine B ──┼──▶ ring buffer ──▶ SSE handler ──▶ browser
container C logs ──▶ goroutine C ──┘
```

- 每容器独立 goroutine，`bufio.Scanner` 按行读取；结果带服务名、时间戳、序号进入该 Stack 的环形缓冲（默认 2000 行）。
- SSE `id` 为单调序号；客户端重连带 `Last-Event-ID`，服务端从缓冲回放；缓冲溢出发 `gap` 事件并带丢弃行数。
- 慢消费者队列满后断开（默认 5 秒），不阻塞生产者；单 Stack 最多 4 个并发日志流；SSE 断开时 cancel 所有相关 context。
- 全量日志不落库；内存缓冲只用于回看。

### 2.5 回滚状态机

- 回滚目标是**用户选中的历史成功 deployment**，不是“最新上一条成功记录”；后端读取该 deployment 的 revision 快照，而不是重新选择 revision。
- 目标 deployment 必须属于该 Stack，状态为 `succeeded` 或 `rolled_back`，且 revision 快照存在；否则 `409 no_rollback`。
- 回滚前保存当前 compose/.env 为 `pre_rollback` 快照；然后写入目标快照，创建新的 deployment（`rollback_of=目标ID`）。
- 如果目标 deployment 记录了 registry digest，生成临时 Compose override（`services.<name>.image: repo@sha256:...`），通过 Compose SDK 的 base + override 加载；不修改用户 compose 文件。缺失 digest 时回退 tag，并在记录中保留实际 digest 映射。
- 成功状态 `rolled_back`，失败 `rollback_failed`；失败不回滚文件、不递归，UI 可显示失败原因并再次选择部署。
- API/CI 部署失败自动回滚时，选择失败 deployment 之前最近的成功 deployment，然后走同一流程；UI 手动部署不自动回滚。
### 2.6 容器终端

WebSocket → Docker SDK `ContainerExecCreate` + `ContainerExecAttach`，桥接浏览器 WebSocket 与容器 stdin/stdout。仅 admin（会话或 admin Token）；15 分钟总超时；记录 `terminal_sessions` 开始/结束/用户/容器；MVP 不做文件传输和完整审计。

### 2.7 健康与 Webhook

- `internal/health` 监听 Docker events（`health_status`），并以 30s 轮询兜底；同一容器 5 分钟冷却，避免重复告警。unhealthy 时把 Stack 标为 `degraded`，全部恢复后回到 `healthy`。
- 事件钩子 → 内存 channel → 发送器 goroutine；不阻塞部署主流程。
- 8 类事件：`deploy.succeeded`、`deploy.failed`、`rollback.succeeded`、`rollback.failed`、`container.unhealthy`、`caddy.cert_failed`、`caddy.push_failed`、`certificate.expiring`。
- 单 URL；HMAC `X-Docompose-Signature`；`event_id` UUID；指数退避最多 3 次；冷却/去重键为 `(target,event_type,dedupe_key)`；失败只写日志。
- `dedupe_key`：部署/回滚=`stack_id:deployment_id`；unhealthy=`container_id`；caddy.cert_failed=`site_id:domain`；caddy.push_failed=`global`；certificate.expiring=`certificate_id:threshold`。
- `certificate.expiring`：仅手动证书；阈值 30/7/1/0 天；`dedupe_key=certificate_id:threshold`；轮换后重置；自动证书由 Caddy 续期，不触发。
- 到期扫描由 `cert` 模块每小时执行；payload 含 `certificate_id`、`name`、`sans`、`not_after`、`days_remaining`、`threshold`、`covered_sites`；自动证书不进入该扫描。
- Webhook headers/HMAC secret 加密存储（`APP_SECRET_KEY` 派生 AES-256-GCM）；API/UI 脱敏；不持久化发送记录。
- `caddy.cert_failed` 从 Caddy 事件/结构化日志尽力检测；检测不到完整证书生命周期，二期补证书视图。
- 自动化 Runner/Webhook：`hook_executors.params_schema` 定义参数；`hook_webhooks` 保存通用配置、参数值和 `override_params` 白名单；`REF_FILTER` 是 go-builder 参数，由脚本过滤并以 exit 78 记录 skipped；HTTP 只能覆盖白名单中的非敏感参数；执行记录在 `hook_webhook_runs`，执行日志 API `GET /api/v1/hook-runs`，UI 独立“执行日志”tab。

### 2.8 配置管理

**文件**：

- `internal/config/config.default.yaml`：唯一纳入版本管理的默认值，编译时 `go:embed`。
- 根 `config.yaml`：可选部署覆盖，忽略，不提交。
- 根 `.env.example` / `.env`：环境变量样例/本地变量；`.env` 忽略。
- 容器部署通过 Compose `environment` 注入；`.env` 主要服务本机二进制和 Compose 插值。

**优先级**：

1. 后台业务配置（allowlist；MVP 为 Webhook 设置，含加密凭证）
2. 进程环境变量
3. 根 `.env`（只补充未设置的进程变量）
4. 根 `config.yaml`
5. `internal/config/config.default.yaml`
6. 代码默认值

**规则**：

- 启动基础设施不参与后台覆盖：HTTP 地址、SQLite 路径、`APP_SECRET_KEY`、data 目录、stacks 根目录、Caddy Admin endpoint、`DOCKER_HOST`、管理员初始账号/密码、`DOCOMPOSE_PANEL_HOST`/`caddy.panel_host`。
- 严格解析（未知键/非法值/缺失必填即失败），不使用旧键别名；开发期不写兼容分支。
- `APP_SECRET_KEY` 仅来自环境/secret file，≥32 字节；用于 Webhook 凭证加密；会话使用随机 token + 服务端哈希。
- Stack `.env` 在 MVP **明文 `0600`**，不加密；API/UI 默认脱敏，仅 admin 可显式查看；快照同样 `0600`。
- 后台可改键必须显式 allowlist；禁止整表反射。
- 系统路由只来自配置，不属于站点数据。

**默认配置示意**：

```yaml
http:
  addr: ":8080"
  secure_cookie: true
data:
  dir: "/data"
  db_path: "/data/docompose.db"
stacks:
  root: "/stacks"
caddy:
  admin_socket: "/caddy-admin/admin.sock"
  panel_host: ""           # 例如 "admin.example.com"
  panel_upstream: "docompose:8080"
  certs_dir: "/certs"
  container_name: "docompose-caddy"
docker:
  host: "unix:///var/run/docker.sock"
deploy:
  global_concurrency: 1
  auto_rollback_default: true
alerts:
  timeout: "10s"
  cooldown: "5m"
```

### 2.9 管理端认证与会话

- 管理员密码只保存 Argon2id 哈希在 SQLite `admin_users.password_hash`；`DOCOMPOSE_ADMIN_PASSWORD` 只在首次初始化时使用，之后被忽略。首次无密码时随机生成并只打印一次。TOTP secret 用 `APP_SECRET_KEY` 派生密钥加密存 `admin_users.totp_secret_enc`。
- 修改密码直接更新该行并立即生效，不需要重启进程；当前浏览器会话保留，其他会话失效。修改密码不会改写 `.env`。

**初始化**：

- 首次启动且 `admin_users` 为空时，`DOCOMPOSE_ADMIN_USERNAME` 默认 `admin`；`DOCOMPOSE_ADMIN_PASSWORD` 缺失时随机生成并只打印一次。
- 用 Argon2id 生成 `password_hash`；密码不写日志、不入库明文。
- 已存在管理员时忽略环境变量密码，改密只走 UI/API，避免环境变量意外重置。

**会话**：

- `POST /api/v1/auth/login` 校验用户名/密码；成功后创建 `admin_sessions` 行：随机 32 字节 token、SHA-256 哈希入库、CSRF secret、过期时间。
- Cookie `docompose_session`：`HttpOnly`、`Secure`（生产/HTTPS）、`SameSite=Strict`、`Path=/`；TTL 12 小时。仅回环 HTTP break-glass 可通过 `http.secure_cookie=false` 临时关闭 Secure。
- Cookie 会话的状态变更要求 `X-CSRF-Token`，并校验 `Origin`；Bearer Token 请求不需要 CSRF。登录响应与 `GET /api/v1/auth/session` 返回当前会话的 CSRF token；退出登录删除会话；改密使其他会话失效。
- 登录失败按 IP 限流：5 次/分钟；10 次失败锁定 15 分钟；记录结构化日志但不记录密码。
- API 同时接受会话 Cookie 与 `Authorization: Bearer <token>`；终端仅 admin。
- MVP 单管理员，不做用户管理/RBAC；API Token 仍保留 admin/deployer/viewer 角色。

### 2.10 API 约定

- 前缀 `/api/v1`；OpenAPI 3.1 规范；Swagger UI `/api/docs`（需 admin 会话或 admin Token）；OpenAPI JSON `/api/v1/openapi.json`。
- 所有 `/api/v1` JSON 成功响应：`{"data":{...},"error":null}`；失败响应：`{"data":null,"error":{"code":"...","message":"...","details":{}}}`。
- `request_id` 只放 `X-Request-ID` 响应头，不放 body；成功、失败、204、SSE、WebSocket 握手均带该 header。
- 限流：默认 60 req/min/Token 或 IP；部署 10 req/min；登录单独限制。
- 同源部署，不启用 CORS；所有响应带 `X-Request-ID`。
- SSE：`text/event-stream`，`Cache-Control: no-cache`，`X-Accel-Buffering: no`。
- 概览：`GET /api/v1/dashboard` 聚合 stacks/sites/deployments/queue/caddy/certificates 摘要；只读，不新增数据表；前端 15s 轮询 + 手动刷新。证书摘要含 total/expiring/expired。
- 站点 CRUD：`POST/PATCH /api/v1/sites` 使用 `{name, primary_domain, aliases, upstream_type, stack_id, service_name, service_port, upstream, options, enabled}`；Stack 上游结构化校验 service/port，宿主机上游为 `host:port`；冲突返回 `409`；响应包含 `domains` 和 `options`。`GET /api/v1/sites` 按 `sort_order, name` 返回。
- 站点 Config：`GET /api/v1/system/caddy/config`（admin）返回当前全量 Caddy JSON。
- Token：`POST /api/v1/tokens` 创建；`GET /api/v1/tokens` 列表；`POST /api/v1/tokens/{id}/pause` 暂停；`POST /api/v1/tokens/{id}/resume` 恢复；`DELETE /api/v1/tokens/{id}` 永久删除。暂停/删除后 Bearer 请求返回 401。
- 手动证书：`GET/POST /api/v1/certificates`、`PATCH /api/v1/certificates/{id}`（仅改名）、`PUT /api/v1/certificates/{id}`（轮换）、`DELETE /api/v1/certificates/{id}`、`GET /api/v1/certificates/{id}/pem`（公钥链，可导出，不含私钥）。
- 自动证书任务：`GET/POST /api/v1/certificate-jobs`、`PUT/DELETE /api/v1/certificate-jobs/{id}`、`POST /api/v1/certificate-jobs/{id}/run`；仅 admin；凭据只写不读；改名保留 `next_run_at`，暂停清空，重新启用重新排期。
- 证书：`POST /api/v1/certificates`（multipart：name + cert + key）、`PUT /api/v1/certificates/{id}` 轮换、`DELETE /api/v1/certificates/{id}`、`GET /api/v1/certificates` 元数据；仅 admin 会话或 admin Token；响应/日志不回显私钥；重复指纹幂等，重复 SAN 返回 `409`。
- 系统：`POST /api/v1/system/caddy/start`、`POST /api/v1/system/caddy/stop`、`POST /api/v1/system/caddy/push`；仅 admin；Docker 不可用时返回 `docker_unavailable`。
- Stack：`GET /stacks/{id}/services`（声明 + 容器状态归一化）；`POST /stacks/{id}/deploy|down|start|stop|rollback`（rollback body `{deployment_id}`，定向回滚）；`GET /stacks/{id}/logs`（SSE，`Last-Event-ID` 续传）；`GET /stacks/{id}/services/{service}/terminal`（WebSocket，仅 admin，15 分钟超时）。
- 列表排序：`PUT /api/v1/stacks/order`、`PUT /api/v1/sites/order`，body `{"ids":[...]}`；admin 权限；校验 ID 集合与当前完全一致、事务更新；过滤态不调用；集合不一致返回 `409` 并让前端刷新。
- WebSocket：终端路径 `/api/v1/stacks/{id}/services/{service}/terminal`，不进入 SPA fallback。

### 2.11 域名与 TLS（当前边界）

- Caddy 没有全局 `server_name`；域名来自两类 host matcher：
  1. **面板系统路由**：`caddy.panel_host` / `DOCOMPOSE_PANEL_HOST`，只允许一个。
  2. **业务站点**：`site_domains` 中的主域名 + 别名，全部是精确 host。
- Caddy 只服务已配置的 host；额外 DNS 解析不会自动生成路由；未匹配 host 的 HTTP 请求返回 404。
- **精确域名**：DNS A/AAAA（或 CNAME）指向服务器，80/443 可达；Caddy 通过 HTTP-01/TLS-ALPN 自动申请/续期；Docompose 全量推送配置，无需手动 Caddyfile。
- **一个站点多个域名**：`sites` 通过 `site_domains` 维护一个主域名和多个别名；所有域名指向同一上游；Caddy host matcher 包含全部域名，证书按每个 host 单独签发。
- **限制**：不支持 `*.example.com` 泛域名站点；泛 DNS 可以解析到服务器，但站点必须填写精确子域。
- **手动证书**：全局证书池可加载含 wildcard SAN 的证书（如 `*.example.com`），精确站点/别名按 SNI 使用；不需要 DNS-01。详见 2.12。
- **未匹配 404**：HTTP 请求由 catch-all `static_response 404` 处理；HTTPS 未配置域名没有证书，TLS 握手中断。若要求 HTTPS 也返回 404，需要泛域名证书或 on-demand TLS；当前选择是接受 TLS 失败，不引入泛证书/on-demand。
- **HTTP-01 前提**：80/443 必须能从公网直达；CDN/反代若中断 ACME 挑战，需要外部证书或调整网络。

### 2.12 手动证书池（新增）

**目标**：允许在“系统 > 证书”上传/轮换/删除外部签发的证书，或由外部系统通过 admin API 更新；不按站点绑定，Caddy 按 SNI 自动匹配。

**存储**：

- 全局池：`certificates` 表存元数据（名称、SAN、指纹、签发者、有效期、来源、当前版本），不存私钥。
- 文件：`${DOCOMPOSE_ROOT}/caddy/certs/<id>/<version>/cert.pem`、`key.pem`；Docompose 可写、Caddy 只读；私钥 `0600`、目录 `0700`；私钥不通过普通查看接口返回；导出需当前密码 + TOTP + ZIP 口令，生成 AES-256 ZIP。
- 轮换写新版本目录；推送成功后再切换 DB current_version；失败保留旧版本、清理新文件；成功后清理更早版本；不提供证书回滚 UI/API。

**Caddy 配置**：

```json
{
  "apps": {
    "tls": {
      "certificates": {
        "load_files": [
          { "certificate": "/certs/1/1/cert.pem", "key": "/certs/1/1/key.pem" }
        ]
      }
    },
    "http": { "servers": { "docompose": { "listen": [":443"] } } }
  }
}
```

- 全量配置加载所有 active 手动证书；Caddy 按 SNI 选择；手动证书覆盖的域名默认不再自动签发/续期。
- 上传/轮换/删除成功后异步重启 Caddy 容器，清空 Caddy 进程内证书缓存；否则同域名已有自动证书时会继续使用旧缓存。重启由 Docker API 执行，失败只记日志，不回滚证书元数据。
- **不要设置** `auto_https ignore_loaded_certs`；否则 Caddy 会忽略手动证书继续自动管理。
- 不设置 `auto_https` 其他特殊项；未覆盖域名继续自动 HTTPS。
- 支持 wildcard SAN（如 `*.example.com`）覆盖精确站点/别名；站点本身仍只允许精确 host。
- 不引入 DNS-01、自定义 Caddy 镜像或 Caddyfile。

**上传与轮换校验**：

- PEM cert + key（完整链，leaf 在前）；cert/key 匹配；SAN/CN 解析；未过期；拒绝加密私钥；单文件大小限制（如 1 MiB）。
- 同名唯一；指纹唯一；重复指纹幂等；同一精确域名已被其他手动证书覆盖时返回 `409`；wildcard 与 exact 重叠允许，但需集成测试确认 Caddy 选择优先级（必要时用 tags/certificate_selection 固定）。
- 上传/轮换前 UI 明示会覆盖匹配域名的自动证书；轮换后若覆盖范围变化，站点详情提示手动/自动切换。
- 删除后 Caddy 对覆盖域名恢复自动 HTTPS（默认行为），UI 必须二次确认并提示。

**生命周期与 UI**：

- 证书列表：名称、SAN、签发者、到期时间、覆盖站点数、来源、当前版本。
- 上传/轮换/删除；不提供私钥下载或回显。
- 到期提示：30 天内黄色、7 天内/已过期红色；Dashboard“需要关注”展示；剩余 30/7/1 天和已过期时发送 `certificate.expiring` Webhook；轮换后重置阈值。
- 手动证书不自动续期；外部系统需在到期前调用轮换 API。

**API**：

- `POST /api/v1/certificates`（multipart）、`PUT /{id}` 轮换、`DELETE /{id}`、`GET` 元数据。
- 仅 admin 会话或 admin Token；外部系统用 admin Token；不新增细粒度 scope。
- 轮换/删除均先重推 Caddy，成功后才提交 DB/清理文件；失败保留旧配置与旧版本。

**并发与清理**：

- 证书上传/轮换/删除与站点/面板配置推送共用配置互斥锁；单实例串行，避免两套 full config 交叉覆盖。
- 删除成功后清理证书文件与更早版本；失败保留旧文件和旧 DB 记录。

**风险**：

- 已有自动证书与手动证书共存时的选择优先级需集成测试；Caddy 默认不再自动管理覆盖域名，但不保证旧自动证书不会残留。
- 过期手动证书不会自动恢复自动签发；必须依赖 UI 到期提示/外部轮换。
- 私钥 `0600` 落盘，依赖宿主机权限与加密备份；不做应用层加密。

---

### 2.13 自动泛域名证书任务

- `certificate_jobs` 表：name、root_domain、pattern、provider、credentials_enc、email、enabled、renew_before_days、last_run_at/status/error、next_run_at、certificate_id。
- DNS 凭据用 `APP_SECRET_KEY` 派生 AES-256-GCM 加密；API/UI 只返回 `credentials_configured`。
- Docompose 内建 ticker + 数据库锁；启动补偿、每小时检查 due job；首次 `lego run`，已有输出时 `lego renew --days N`。
- 通过 Docker SDK 创建一次性官方 `goacme/lego` 容器；凭据通过环境变量注入；临时证书目录 `0600`；容器结束后删除。
- 成功后走现有 `cert.Service.Upload/Rotate`，证书进入全局池，Caddy 用 `load_files` 加载并重启清缓存。
- Caddy 保持官方镜像，不需要自定义 DNS 插件；wildcard 默认只匹配一个 DNS label，可选包含根域。

## 3. 安全设计

### 3.1 Docker Socket 挂载（MVP）

- Socket 权限等同宿主机 root 等价物；Docompose 的信任边界 = 宿主机信任边界。
- 容器以 root 运行以访问 socket（或显式 docker 组 GID）；Dockerfile/部署文档写死 UID/GID，不依赖“碰巧能连”。
- 管理面经 Caddy 系统路由 HTTPS；不直接暴露公网；保留 `127.0.0.1:8080` 作为 break-glass。
- 二期用 Tecnativa `docker-socket-proxy` 白名单收敛；原始 Socket 只挂到 proxy。

### 3.2 安全措施

| 层面 | 措施 |
|---|---|
| 管理员登录 | 单管理员；Argon2id；HttpOnly/Secure/SameSite=Strict 会话；CSRF；登录限流；改密失效其他会话 |
| Token | 仅创建时显示一次；服务端存 SHA-256 哈希 + 前缀；角色 admin/deployer/viewer；Stack 范围；过期/撤销 |
| Stack `.env` | MVP 明文 `0600`，目录 `0700`；API/UI 默认脱敏；快照 `0600`；加密二期 |
| Webhook 凭证 | headers/HMAC 用 `APP_SECRET_KEY` 派生 AES-256-GCM 加密；AAD 绑定字段/行；API/UI 脱敏 |
| Caddy Admin | 仅 Unix socket；socket 默认 `0200`，非 root 放宽并统一组；不暴露 TCP 2019 |
| 手动证书 | 私钥 `0600`、目录 `0700`；Caddy 只读挂载；API/UI/日志不回显；仅 admin 会话/admin Token |
| API 限流 | Token/IP 60 req/min；部署 10 req/min；登录 5 次/分钟；仅信任受控代理的 `X-Forwarded-For` |
| 终端 | 仅 admin；15 分钟超时；基础会话记录 |
| 宿主上游 | 仅允许配置的宿主端口；服务需监听 Docker 网关可达地址；不默认开放任意宿主端口 |
| 安全头 | Caddy 自动 HTTPS/HSTS；SPA 设置 CSP、X-Content-Type-Options、Referrer-Policy |

---

## 4. 数据模型

| 表 | 关键字段 | 说明 |
|---|---|---|
| `stacks` | id, name unique, path, status, source(created/adopted), auto_rollback, sort_order, timestamps | Stack 元数据；名称/目录/project 一致；sort_order 为拖拽顺序 |
| `stack_revisions` | id, stack_id, compose_checksum, env_checksum, snapshot_ref, reason, created_at | 修订快照引用；文件落盘，不存全文 |
| `deployments` | id, stack_id, revision_id, rollback_of, trigger_type, triggered_by, status, image_digests JSON, started_at, finished_at, error, note | 部署历史与回滚依据 |
| `sites` | id, name unique, kind(exact/wildcard), upstream_type(service/host), upstream, stack_id, service_name, service_port, options JSON, enabled, sort_order, last_push_at, last_push_error, last_cert_event | Caddy 站点期望状态；Stack 上游结构化，options 存 P1 反代选项；列表显示 name + 主域名 + 别名数；sort_order 为拖拽顺序 |
| `site_domains` | id, site_id, domain unique, is_primary, created_at | 一个站点一个主域名 + 多个精确别名；每个站点唯一一个 primary；domain 全局唯一 |
| `certificates` | id, name unique, fingerprint unique, sans JSON, issuer, not_before, not_after, source(ui/api/lego), current_version, last_notified_threshold, last_notified_at, created_at, updated_at | 全局手动证书池；不存私钥；按 SAN 覆盖站点域名 |
| `certificate_jobs` | id, name unique, root_domain, pattern, provider, credentials_enc, email, enabled, renew_before_days, last_run_at, last_status, last_error, next_run_at, certificate_id | lego wildcard 任务；凭据 AES-GCM 加密 |
| `api_tokens` | id, name, role, stack_scope JSON, token_hash, token_prefix, expires_at, last_used_at, paused_at | API Token；暂停可恢复，删除硬删除；旧 revoked 记录迁移为 paused |
| `app_settings` | key, value, updated_at | 运行时可变设置，目前用于管理域名 |
| `alert_webhook_config` | id=1, url, headers_enc, hmac_secret_enc, timeout_ms, cooldown_seconds, enabled | 单行配置；敏感字段加密 |
| `terminal_sessions` | id, admin_user_id, stack_id, service, started_at, ended_at | 终端基础会话 |
| `admin_users` | id, username unique, password_hash, totp_secret_enc, totp_enabled, created_at, updated_at, last_login_at | 单管理员；TOTP secret 加密；首次无密码随机生成 |
| `admin_sessions` | id, user_id, token_hash unique, csrf_secret, ip, user_agent, created_at, last_seen_at, expires_at, revoked_at | 服务端会话 |
| `idempotency_keys` | id, token_id, endpoint, key, request_hash, response_status, deployment_id, created_at, expires_at | 唯一 (token_id, endpoint, key)；TTL 24h |

**文件系统**：

- `stacks/<name>/compose.yaml`、`.env` 是真实来源；`.env` 明文 `0600`。
- `data/revisions/<stack>/<revision>/{compose.yaml,.env,meta.json}` 快照；`0600`；每 Stack 保留最近 50 个。
- `data/docompose.db` SQLite WAL；`caddy/data` 自动证书；`caddy/config` autosave；`caddy/admin` Admin socket；`caddy/certs` 手动证书（私钥 `0600`）。
- SQLite 只存元数据、期望状态、Token 哈希、部署历史；不存 compose/env 全文。
- 列表顺序：`stacks.sort_order` / `sites.sort_order`；新建取 `MAX(sort_order)+1`；列表按 `sort_order, name` 排序；排序 API 全量重写并做事务。
- 域名：`site_domains.domain` 全局唯一，`is_primary` 每站点仅一个（部分唯一索引 `UNIQUE(site_id) WHERE is_primary=1`）；别名与主域名都必须是精确 DNS 名（拒绝 `*`、scheme、path、port），且不得等于面板 host。

**状态枚举**：

- `stacks.status`：`idle` / `deploying` / `healthy` / `degraded` / `failed` / `stopped`。
- `deployments.status`：`running` / `succeeded` / `failed` / `rolled_back` / `rollback_failed`；`trigger_type` 区分 `manual` / `api` / `auto_rollback` / `manual_rollback`。

---

## 5. 部署设计

### 5.1 Docompose 自身 Stack（根 `compose.yaml`）

```yaml
name: docompose

services:
  docompose:
    image: ${DOCOMPOSE_IMAGE:-docompose-docompose}
    build: .
    restart: unless-stopped
    ports:
      - "127.0.0.1:${DOCOMPOSE_PORT:-8080}:8080"   # break-glass，可选
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - ${DOCOMPOSE_ROOT:?set DOCOMPOSE_ROOT}/stacks:${DOCOMPOSE_ROOT:?set DOCOMPOSE_ROOT}/stacks
      - ${DOCOMPOSE_ROOT:?set DOCOMPOSE_ROOT}/data:/data
      - ${DOCOMPOSE_ROOT:?set DOCOMPOSE_ROOT}/caddy/admin:/caddy-admin
      - ${DOCOMPOSE_ROOT:?set DOCOMPOSE_ROOT}/caddy/certs:/certs
      # 私有镜像可选：只读挂载宿主机 Docker config
      # - ${DOCOMPOSE_DOCKER_CONFIG:?set DOCOMPOSE_DOCKER_CONFIG}:/docker-config:ro
    environment:
      DOCOMPOSE_HTTP_ADDR: ":8080"
      DOCOMPOSE_DATA_DIR: /data
      DOCOMPOSE_STACKS_ROOT: ${DOCOMPOSE_ROOT:?set DOCOMPOSE_ROOT}/stacks
      CADDY_ADMIN_SOCKET: /caddy-admin/admin.sock
      APP_SECRET_KEY: ${APP_SECRET_KEY:?set APP_SECRET_KEY}
      DOCOMPOSE_ADMIN_USERNAME: ${DOCOMPOSE_ADMIN_USERNAME:-admin}
      DOCOMPOSE_ADMIN_PASSWORD: ${DOCOMPOSE_ADMIN_PASSWORD:-}
      DOCOMPOSE_PANEL_HOST: ${DOCOMPOSE_PANEL_HOST:-}
      DOCOMPOSE_PANEL_UPSTREAM: ${DOCOMPOSE_PANEL_UPSTREAM:-docompose:8080}
      DOCOMPOSE_CERTS_DIR: /certs
      DOCOMPOSE_CADDY_CONTAINER: docompose-caddy
      DOCOMPOSE_SECURE_COOKIE: "true"
      DOCOMPOSE_GLOBAL_CONCURRENCY: ${DOCOMPOSE_GLOBAL_CONCURRENCY:-1}
      DOCKER_HOST: unix:///var/run/docker.sock
    networks: [docompose-edge]

  caddy:
    image: ${CADDY_IMAGE:?set CADDY_IMAGE}
    container_name: docompose-caddy
    restart: unless-stopped
    command: ["caddy", "run", "--resume"]
    ports:
      - "80:80"
      - "443:443"
      - "443:443/udp"
    volumes:
      - ${DOCOMPOSE_ROOT:?set DOCOMPOSE_ROOT}/caddy/data:/data
      - ${DOCOMPOSE_ROOT:?set DOCOMPOSE_ROOT}/caddy/config:/config
      - ${DOCOMPOSE_ROOT:?set DOCOMPOSE_ROOT}/caddy/admin:/caddy-admin
      - ${DOCOMPOSE_ROOT:?set DOCOMPOSE_ROOT}/caddy/certs:/certs:ro
    environment:
      CADDY_ADMIN: unix//caddy-admin/admin.sock
    extra_hosts:
      - "host.docker.internal:host-gateway"
    networks: [docompose-edge]

networks:
  docompose-edge:
    driver: bridge
```

**要点**：

- `DOCOMPOSE_ROOT` 必填，stacks 在宿主和容器内使用同一绝对路径；这是 Compose 相对 bind mount/build context 正确工作的前提。基线按 Docker 24+ 验证 Compose SDK v5.0.0，必要时上调最低版本。
- Caddy bridge + `docompose-edge`；业务 Stack 网络由 Docompose 运行时接入，不在本文件声明。
- `CADDY_ADMIN` 让 Caddy 首次启动（无 autosave）就把 Admin API 建在 Unix socket；Docompose 首次推送建立系统路由。
- Caddy 的 `/data`、`/config`、`/caddy-admin` 使用宿主 bind mount，便于备份；`caddy/certs` 以只读挂载给 Caddy，Docompose 可写。
- 管理面路径：浏览器 → Caddy 面板路由（`admin.example.com`）→ `docompose:8080`；`127.0.0.1:8080` 仅作 SSH 隧道/VPN break-glass。生产必须配置一个面板域名（`DOCOMPOSE_PANEL_HOST` 或 `caddy.panel_host`），否则管理面只能走 break-glass。
- 宿主上游：UI 的 `127.0.0.1:port` 映射为 `host.docker.internal:port`；服务必须监听 Docker 网关可达地址。
- 私有镜像：取消注释 volume，设置 `DOCOMPOSE_DOCKER_CONFIG`，并在 docompose 的 environment 增加 `DOCKER_CONFIG=/docker-config`；不把 registry 密码写进 compose/DB。
- 管理员密码仅首次初始化需要：`DOCOMPOSE_ADMIN_PASSWORD` 允许为空，缺失时随机生成并只打印一次；已有管理员时忽略该变量。`DOCOMPOSE_ADMIN_RESET=1` 时清 TOTP/撤销会话，若同时提供新密码则更新密码。
- MVP 不构建镜像；含 `build:` 的业务 compose 被拒绝。

### 5.2 业务 Stack 部署

- 文件落在 `${DOCOMPOSE_ROOT}/stacks/<name>/`；project 名 = 目录名。
- Compose SDK `Up` 后，Docompose 列出容器实际使用的网络，把 Caddy `NetworkConnect` 到这些网络；删除前 `NetworkDisconnect`。
- 上游 `service:port` 使用容器名；部署/重启/扩缩容后强制重推 Caddy 配置。
- 用户可在宿主机用 `docker compose -p <name>` 管理同一批文件；由于路径和 project 名一致，不会创建第二套容器。
- 外部手改文件通过 checksum 检测；UI 提示未部署修改，不自动部署。

### 5.3 系统升级（宿主机 Shell）

- 生产 `docompose` 服务使用 `${DOCOMPOSE_IMAGE}` 指向阿里云 ACR 的发布镜像；本地开发仍可使用 `build:`。
- 自升级由宿主机脚本执行，不在容器内自替换，不维护 Go helper 镜像。脚本使用 Docker/Compose CLI 管理 Docompose 自身服务，不用于管理业务 Stack。
- 升级流程：校验锁和运行中的部署 → 保存旧镜像 rollback tag → 拉取目标镜像 → 停止旧容器 → 复制 `data/` → 启动新镜像 → `/healthz`；失败恢复 data 并启动旧镜像。
- 升级脚本在 manifest 写入 `step`、`updated_at`、`error`、`finished_at`；`${DOCOMPOSE_ROOT}/upgrade` 只读挂载到容器 `/upgrade`，API 展示最近一次升级状态和备份路径。
- 脚本、systemd path 请求和回滚说明见 `docs/UPGRADE.md`；升级只替换 Docompose 镜像，不重建 Caddy、业务 Stack 或 Runner Stack。
- 第一版不运行两个 Docompose 共用同一 `data/`，不做双域名蓝绿，不做无人值守自动升级。
- 生产镜像由 ACR + Runner 发布；GitHub Actions 只负责测试和二进制资产，不再构建 GHCR 镜像。

### 5.4 首次启动与自举顺序

1. Caddy 启动：无 autosave → 空白配置 + `CADDY_ADMIN` Unix socket。
2. Docompose 启动：加载配置；初始化 SQLite；若 `admin_users` 为空，用环境变量或随机密码创建管理员；加载可覆盖的管理域名；按需处理 TOTP 重置。
3. Docompose 启动 HTTP 监听（`127.0.0.1:8080` break-glass 可用），并等待 `/caddy-admin/admin.sock` 可达（重试 + 超时）；超时后仍以 break-glass 启动，后台继续重试并发送 `caddy.push_failed`。
4. Docompose 构建全量 Caddy 配置：Admin + 面板路由（`DOCOMPOSE_PANEL_HOST` / `caddy.panel_host`）+ 站点。
5. 首次 `POST /load`：建立管理面 HTTPS 路由；此后浏览器经 `admin.example.com` 访问。
6. 若推送失败：保留旧配置（首次则无面板路由），发送 `caddy.push_failed`，Docompose 继续用 `127.0.0.1:8080` 提供 break-glass，并退避重试。
7. 后续 Caddy 重启：`--resume` 恢复旧配置；Docompose 检测到后重新接入业务网络并重推当前期望配置。

### 5.5 备份与恢复

- 备份对象：`data/`（SQLite、修订快照）、`stacks/`、`caddy/`（自动证书、手动证书、autosave；`admin` socket 目录不必备份）、`config.yaml`、`.env`/`APP_SECRET_KEY`。
- SQLite：使用 `sqlite3 data/docompose.db ".backup 'backup.db'"` 或停写后复制；不要只拷贝 `.db` 而遗漏 WAL。
- `stacks/` 与 `data/revisions/` 中的 `.env` 是明文 `0600`；备份介质必须加密或访问受控。
- 恢复顺序：停 Docompose/Caddy → 恢复目录与配置 → 恢复 SQLite → 启动 → 检查 Caddy system route 与站点推送。
- `APP_SECRET_KEY` 丢失会导致 Webhook 凭证无法解密；必须与数据分开安全备份。

### 5.6 前端构建与嵌入

- 前端：Vue 3 + Vite + TypeScript + Tailwind CSS；SPA，`vue-router` history 模式；无 SSR。
- 开发：`pnpm --dir web dev`（默认 `http://127.0.0.1:5173`），Go 用 `--web-dev` 代理；`--web-dev=URL` 指定其他地址。
- 构建：`pnpm --dir web build` 输出 `internal/web/dist`，Go `//go:embed` 打包；不提交 dist。
- Dockerfile 多阶段：Node 构建前端 → Go 构建嵌入 → 运行镜像；生产镜像不含 Node/Vite。
- 静态资源优先级：`--web-dev`（仅开发）> `--web-dir` > 运行目录 `web/` > 内嵌资源。
- SPA fallback 只接管前端路由；`/api`、`/ws`、`/webhooks`、`/healthz`、`/readyz`、`/.well-known` 永远由后端处理。
- API 客户端同源相对路径；会话 Cookie 自动携带；状态变更带 `X-CSRF-Token`；SSE 用 `EventSource` 并处理 `Last-Event-ID`；终端用 xterm.js + WebSocket。

### 5.7 管理端界面信息架构（方案 B）

- Stack 详情概览展示 service 卡片；历史页按 deployment 展示镜像 digest 和“回滚到此版本”；日志/终端共享 service 列表，终端使用下拉。
- 站点详情分概览/选项/Config；概览维护结构化上游，选项覆盖 TLS 与代理行为，Config 只读展示 Caddy JSON。

**顶层结构**：

- **3 个业务大功能**：Stacks、站点、系统；首页为**概览 Dashboard**。顶层 4 个入口：概览、Stacks、站点、系统。
- 64px `IconRail`（图标 + 短标签 + tooltip）+ 280px `ContextPanel`（Stacks/Sites 列表、系统二级菜单；概览不显示）+ `Content`；`TopBar` 显示面包屑、Caddy 状态、部署队列、管理员菜单。
- 路由：`/overview`（默认，`/` 重定向）、`/stacks`、`/stacks/:name`、`/sites`、`/sites/:id`、`/system/tokens`、`/system/alerts`、`/system/settings`；`/login` 公开。
- 路由元数据 `context`：`none`（概览）、`stacks`（Stack 列表）、`sites`（站点列表）、`system`（系统二级菜单）；不做三级菜单。

**系统二级菜单（280px）**：

- API Token
- 告警
- 设置
- 关于
- 证书
- 预留：审计日志、备份与恢复、用户与权限
- 命名理由：API Token/告警/系统设置不属于单一“设置”；用“系统”承载访问、通知、运行配置，后续扩展不需要新增顶层大功能。

**概览 Dashboard**：

- KPI 区：Stack 运行/总数（含异常容器）、站点启用/总数（含证书异常）、部署队列/今日部署、Caddy 状态/最近推送。
- “需要关注”：unhealthy Stack、失败部署、证书异常、Caddy 不可达；点击进入对应页面。
- 最近部署（5 条）：Stack、触发方式、结果、时间、digest 摘要。
- 快捷操作：新建 Stack、扫描 Adopt、新增站点、测试告警。
- 数据来自 `GET /api/v1/dashboard`；15s 轮询 + 手动刷新；只读，不做图表；新装空状态显示初始化清单。

**Stacks**：

- 280px 列表：状态点（healthy/stopped/deploying/degraded/failed）、最近部署、未部署修改；顶部固定搜索 + “新建 Stack / 扫描 Adopt”；选中项高亮并记住最近访问；左侧拖拽手柄。
- 详情：顶部操作栏 = 部署/重新部署、启动/停止、日志、终端、更多（删除/复制）；页签 = 概览、编排、历史；编排页左侧文件列表、右侧切换编辑 compose/.env/config 等文件；日志/终端/部署输出用可拉伸底部抽屉。
- 概览：全局状态条（Stack/站点/队列/Caddy/容器引擎）、需要关注、最近部署、快捷操作。
- Compose：编辑器 + 校验 + 保存（生成修订）；保存与部署分离，未保存离开提示。
- 环境变量：键值表格，默认脱敏，admin 可显式查看；保存写 `.env`（`0600`）。
- 历史：时间线 + 触发方式 + 结果 + digest；回滚展示 compose 差异并二次确认。

**站点**：

- 280px 列表：第一行站点名称，第二行主域名小字 + 别名数（如 `app1.example.com +2`），右侧状态点（启用/停用/证书异常）；顶部固定搜索 + “新增站点”；左侧拖拽手柄；选中项高亮并记住最近访问。
- `/sites` 默认选中最近站点或显示空状态；`/sites/:id` 为选中站点详情。
- 详情：标题 = 名称 + 主域名；操作 = 启用/停用、编辑、删除、打开站点；摘要 = 上游类型/值、TLS 状态、最近推送、最近证书事件、覆盖该站点的证书（手动/自动、到期）；维护主域名与别名 chips（添加/删除），编辑用右侧抽屉。
- 面板路由在站点页只读，由系统设置修改；新增站点必须填写唯一名称、唯一主域名、可选别名、上游类型和值；域名必须精确且全局唯一。
- 站点列表不使用全宽表格，避免域名/上游/证书多列挤压；列表负责切换，详情负责编辑。
- 不支持 `*.example.com` 泛域名站点；泛 DNS 只用于解析，站点仍填写精确子域。
- 未匹配 host：HTTP 由 catch-all 返回 404；HTTPS 未配置域名没有证书，TLS 握手失败（精确域名策略的已知限制）。

**列表排序（Stacks / Sites）**：

- 拖拽使用 SortableJS（`vuedraggable` 或等价封装），只作用于 280px 列表；拖拽结束调用排序 API，乐观更新、失败回滚、`409` 时重新拉取。
- 仅当搜索为空时启用拖拽；过滤态隐藏/禁用拖拽手柄并提示“清除搜索后排序”。
- 键盘替代：聚焦列表项后 `Alt+↑/↓` 上移/下移，调用同一排序 API；拖拽手柄有 `aria-label`。
- 顺序持久化到 `stacks.sort_order` / `sites.sort_order`；新建项排到末尾；列表按 `sort_order, name` 返回。
- 排序 API 仅 admin；请求必须包含当前全部 ID；集合不一致返回 `409`，避免并发/新增项被覆盖。

**系统页面**：

- API Token：表格（名称、角色、Stack 范围、过期、最近使用、撤销）；创建弹窗只显示一次 Token。
- 告警：单页表单（URL、HMAC、headers、超时、冷却、启用、测试发送）+ 最近发送结果。
- 证书：全局证书池列表（名称、SAN、签发者、到期、覆盖站点数、来源）、上传/轮换/删除；到期 30/7 天提示；不显示私钥。
- 设置：入口与 Caddy、密码、TOTP；关于：实例摘要、运行路径、软件升级；低频高级项全部收在这里。

**Dockge 优点映射**：

- Stack/站点列表常驻 + 状态点 = 打开即知道谁在跑。
- 新建/扫描入口固定在列表顶部 = 一步创建或 Adopt。
- 编辑器、日志、终端都在当前 Stack 上下文 = 不跳页、不丢状态。
- 部署/推送实时输出 = 不用“无反馈转圈”。
- 顶层入口少、层级浅 = 简单易用；系统类功能收进“系统”二级菜单。

**可用性规则**：

- 状态色全局一致：绿=healthy/enabled，灰=stopped/disabled，琥珀=deploying/degraded/cert 警告，红=failed。
- 所有异步操作有进行中/成功/失败反馈；失败显示可复制的错误详情。
- 空状态提供“新建 Stack”“扫描目录”“新增站点”入口；新装概览显示初始化清单。
- 危险操作二次确认；表单未保存离开提示；记住最近 Stack/站点。
- 键盘焦点可见；图标按钮有 `aria-label`；主题默认跟随系统。
- 移动端：图标栏变底部导航/抽屉；Stacks/Sites/System 上下文面板变抽屉；详情操作栏吸顶；日志/终端全屏。

---

## 6. 与 PRD 的对应关系

| PRD 功能 | TAD 章节 |
|---|---|
| FR-01~06 Stack 管理 | 2.2、2.5、5.2 |
| FR-10~12 Caddy | 2.3、5.1、5.3 |
| FR-16~18 API/Token/Actions | 2.1、2.10、3.2 |
| FR-20 Webhook 告警 | 2.7 |
| FR-24 容器终端 | 2.6 |
| FR-25 管理员登录 | 2.9、3.2 |
| FR-26 概览 Dashboard | 2.10、5.6 |
| FR-27 手动证书池 | 2.12、4、5.1、5.6 |
| 管理端界面（方案 B） | 5.6 |
| 配置分层 | 2.8 |
| 部署形态（容器化） | 1、5.1 |
| 二期 Socket Proxy | 3.1 |

---

## 7. 风险与缓解

| 风险 | 缓解 |
|---|---|
| Compose SDK/Docker 版本兼容性 | 锁定 `docker/compose v5.0.0` 等精确版本；CI 固定 Docker 版本；集成测试覆盖 Up/Down/Ps；按测试结果确定最低 Docker 版本 |
| Caddy 动态接入业务网络失败 | `NetworkConnect` 失败即阻止站点推送并告警；Stack 删除前先断开；启动时全量重建接入；集成测试覆盖多 Stack 网络 |
| 容器名变化/DNS 缓存导致上游陈旧 | 部署/重启/扩缩容事件后强制重推（`must-revalidate`）；集成测试覆盖容器重建 |
| 列表排序并发/新增项覆盖 | 排序 API 要求全量 ID 集合一致，否则 `409`；事务写入；前端 409 后刷新列表 |
| 宿主服务仅监听 127.0.0.1 | 桥接 Caddy 无法访问；部署文档要求监听 `0.0.0.0` 或 Docker 网关地址；二期评估 host-network sidecar |
| Caddy Admin socket 权限 | 两容器统一 UID/GID；socket 默认 `0200`，必要时改为 `0660`；启动失败明确报错 |
| Caddy autosave 路径错误 | 固定 `/config/caddy/autosave.json` 到 `${DOCOMPOSE_ROOT}/caddy/config`；启动重推，不依赖 autosave |
| 全量推送覆盖面板路由 | 构建器强制合并 `admin` + `panel_host` + `sites`；集成测试验证站点 CRUD 后管理面仍可访问 |
| 容器路径不一致 | 强制 `DOCOMPOSE_ROOT` 同路径挂载；集成测试用 bind mount + build 场景验证 |
| 管理员密码初始化/轮换 | 仅首次从环境变量初始化；不打印密码；改密使会话失效；`APP_SECRET_KEY` 与 `.env` 安全备份 |
| Stack `.env` 明文 | MVP 接受；文件 `0600`、目录 `0700`、API/UI 脱敏；二期加密；备份介质加密 |
| 证书失败检测不完整 | 尽力从 Caddy 事件/日志检测；完整证书视图放二期；站点推送失败单独告警 |
| SQLite/WAL 备份不完整 | 文档强制 `.backup` 或停写；备份后校验；保留修订快照 |
| 私有镜像凭据 | 只读挂载 Docker config；不在 compose/DB 存 registry 密码；按 Stack 隔离凭据放二期 |
| 别名域名冲突/证书 | `site_domains.domain` 全局唯一；面板 host 保留；别名删除/新增后重推 Caddy；集成测试覆盖多域名证书 |
| 手动证书与自动证书共存 | Caddy 默认不自动管理手动证书覆盖域名；集成测试验证上传/删除/重启后选择与回退；必要时用 tags/certificate_selection |
| 手动证书私钥安全 | 文件 `0600`、目录 `0700`、Caddy 只读挂载；API/UI/日志不回显；备份介质加密 |
| 手动证书到期/轮换 | 外部系统负责轮换；UI 30/7 天提示；30/7/1 天/过期触发 `certificate.expiring`，`(target,event_type,dedupe_key)` 去重；轮换重置；过期不会自动恢复自动签发 |
| 手动证书重复 SAN | 同一精确域名重复覆盖返回 `409`；wildcard/exact 重叠需集成测试确认选择优先级 |
| 未匹配 HTTPS 404 | 精确域名策略下未配置域名无证书，HTTPS 握手失败；HTTP 已 catch-all 404；已确认接受，不引入泛证书/on-demand |
| HTTP-01/CDN | HTTP-01 需 80/443 公网直达；CDN/反代中断时改外部证书或调整网络 |
