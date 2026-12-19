# Docompose PRD（v1.4 修订版）

> **修订说明 v1.2**：按评审结论收敛部署与安全方案——Caddy 改为 `docompose-edge` 桥接网络并动态接入业务 Stack 网络；管理面通过配置中的**系统路由**经 Caddy 远程访问，系统路由不进入站点表且在每次全量推送时保留；Docompose 与 Caddy 的 Admin API 统一走 Unix socket；业务 Stack 目录在容器内外使用相同绝对路径；新增管理员账号/密码/会话登录；MVP 阶段 Stack 的 `.env` **不加密**，仅明文 `0600` + UI/API 脱敏，加密留二期；管理端采用**方案 B：64px 图标栏 + 上下文面板 + 内容区**，顶层为**概览（首页 Dashboard）、应用、站点、系统**四个入口，系统作为第三大功能承载 API Token、告警、系统设置、证书等二级菜单；吸收 Dockge 的状态点、上下文操作和实时反馈；补充镜像 digest、幂等、健康事件、SSE 重连、备份、前端选型与全局手动证书池。MVP 范围为 1–6、10–12、16–18、20、24–27；二期为 7、13–15、21、22、Socket Proxy、Stack env 加密。
>
> **v1.4**：新增 wildcard site（单 label、根域全局唯一、精确域名优先）；新增 Docompose 内建 lego 定时任务，官方 lego 镜像 + DNS 凭据加密入库；Caddy 保持官方镜像。
>
> **v1.3**：补多 service 展示、按选中 deployment 回滚并固定 RepoDigest、Stack 服务结构化上游、站点 P1 反代选项（TLS 模式/HTTP 跳转/HSTS/www/流式/超时/请求体/压缩/安全头）、xterm 终端下拉。二期规划见 `docs/ROADMAP.md`。
>

---

## 1. 产品概述

Docompose 是一个**单机 Compose 管理面板**，以单一 Go 二进制 + 嵌入式 Web UI 的形式分发，自身与 Caddy 通过根目录 `compose.yaml` 容器化启动。它帮助用户在 2 核 4G 云服务器上管理多语言业务 Stack（PHP/Go/Python）、公共 MySQL/Redis，并以图形化方式完成 Compose 部署、回滚、日志查看和入口配置。

**核心设计原则**：

- **Compose 文件为真实来源**：业务 Stack 的 `compose.yaml` 和 `.env` 以普通文件落盘，SQLite 只存元数据和部署历史。
- **编程式编排**：通过 Docker Compose SDK 管理业务 Stack，不依赖 `docker compose` CLI；用户仍可随时用 CLI 管理同一批文件。
- **Caddy Admin API 管理入口**：原子推送配置，自动 HTTPS，支持容器端口和宿主机端口反代。
- **轻量告警**：关键事件 Webhook 推送，不做告警生命周期管理。
- **单端口同源**：Docompose 自身只监听一个 HTTP 端口，页面、API、SSE、WebSocket 和健康检查同源；对外 80/443 由 Caddy 提供。

---

## 2. 部署形态

### 2.1 Docompose 与 Caddy 同 Compose 容器化

Docompose 自身以容器方式运行，与 Caddy 在根目录 `compose.yaml` 中定义：

| 组件 | 形态 | 说明 |
|---|---|---|
| **Docompose** | 容器（Go 二进制 + 内嵌 Vue 3 SPA） | 挂载 `/var/run/docker.sock`、`stacks/`（宿主同路径）、`data/`、Caddy Admin socket；加入 `docompose-edge` |
| **Caddy** | 容器（固定版本镜像） | **bridge 网络 `docompose-edge`**，发布 80/443；`CADDY_ADMIN` 使用 Unix socket；`caddy run --resume`；动态接入业务 Stack 网络 |
| **业务 Stack** | Docker Compose 容器 | 由 Docompose 通过 Compose SDK 管理，文件落盘在 `stacks/`；其网络由 Docompose 按需接入 Caddy |

**为什么这样部署**：

- 业务 Stack 的 `compose.yaml` 与宿主 Docker daemon 交互，Docompose 只负责解析和调用 Compose SDK；容器化不改变管理逻辑。
- Caddy 使用 bridge 网络，才能通过 Docker DNS 解析业务服务；Caddy 由 Docompose 动态接入各 Stack 网络，不要求业务 Stack 修改网络定义。
- 宿主端口服务（如 frps）在 UI 仍填写 `127.0.0.1:port`，配置构建器映射为 `host.docker.internal:port`；Caddy 通过 `host-gateway` 访问宿主。**该服务必须监听 Docker 网关可达的地址（通常 `0.0.0.0`），仅监听 `127.0.0.1` 的服务无法从桥接 Caddy 访问。**
- Caddy 配置通过 Admin API 原子推送；`--resume` + 持久化目录保证重启恢复。
- 管理面通过配置中的**系统路由**（例如 `admin.example.com -> docompose:8080`）经 Caddy 暴露，系统路由不写入站点表，每次全量推送都保留。

### 2.2 安全边界

- Docker Socket 挂载意味着 Docompose 容器拥有管理宿主机容器的能力。MVP 接受这一信任边界；**二期引入 Socket Proxy**（白名单 API 端点）收敛权限。
- Docompose 管理端口默认不直接暴露公网；管理面经 Caddy 系统路由 + HTTPS 访问。保留 `127.0.0.1:8080` 作为 SSH 隧道/VPN 的 break-glass 入口。
- Caddy Admin API 只通过共享 Unix socket 暴露，不监听 TCP 2019。
- Docompose 首次启动创建管理员账号；密码可由环境变量指定，缺失时随机生成并只打印一次；服务端只存 Argon2id 哈希。

### 2.3 二期：Socket Proxy

二期在 Docompose 与 Docker Socket 之间插入 `docker-socket-proxy`，原始 Socket 只挂载到 proxy，Docompose 通过 proxy 的 TCP 端点访问，仅放行容器/镜像/网络/卷/exec 等必要 API，拒绝 Swarm 和特权容器创建。

---

## 3. 用户与场景

| 角色 | 场景 |
|---|---|
| 管理员（Web 登录） | 使用账号/密码登录，管理 Stack、Token、站点、告警和终端 |
| 单机运维者 | Web UI 创建 Stack、部署、看合并日志、改配置、一键回滚 |
| CI 系统（GitHub Actions） | API Token 触发部署；失败自动回滚并收到 Webhook |
| 入口管理员 | 新增站点 `app1.example.com -> app1:8080`、`frps.example.com -> 127.0.0.1:7000`，自动 HTTPS |
| 排障者 | 收到 Webhook；进入 Web 终端执行命令（仅 admin） |

---

## 4. 功能范围

### 4.1 MVP

| 编号 | 功能 | 说明 |
|---|---|---|
| 1 | Stack CRUD | 创建/编辑/删除/Adopt；Compose 编辑器；文件落盘；Stack 名=目录名=project 名；280px 列表支持拖拽排序；MVP 不支持改名 |
| 2 | 部署与生命周期 | Deploy/Redeploy/Start/Stop；通过 Docker Engine/Compose SDK 执行实际容器操作；同 Stack 互斥，全局并发默认 1；记录每个 service 的 RepoDigest；MVP 只拉取镜像，不在面板内构建 |
| 3 | 回滚 | 回滚到选中的历史成功 deployment；还原 compose/.env 快照并用该次 RepoDigest 生成 override；API/CI 失败自动回滚；回滚失败不递归 |
| 4 | 部署历史 | 每 Stack 独立记录：版本、触发方式、每个 service 的 RepoDigest、结果、备注；历史页可按选中 deployment 回滚 |
| 5 | 日志 | 多服务合并为单一流，行标记服务名；可按 service 筛选；SSE 实时；序号/`Last-Event-ID` 断线重连；背压与 gap 标记 |
| 6 | 环境变量 | 每 Stack 独立 `.env`；**MVP 明文 `0600` 存储，不加密**；UI/API 脱敏；加密留二期 |
| 10 | Caddy 生命周期 | UI 一键 Enable/Stop；Admin API 全量推送；bridge `docompose-edge`；Unix socket；`--resume`；系统路由 |
| 11 | 站点管理 | 精确站点 + wildcard site（单 label `*.example.com`，根域全局唯一，精确优先）；上游为 Stack/Service/Port 或 host:port；P1 反代选项；原子推送；失败保留旧配置 |
| 12 | 自动 HTTPS | 自动申请/续期；状态展示为启用状态、最近推送结果、最近证书事件；失败 Webhook（尽力检测）；完整证书视图二期 |
| 16 | REST API | `/api/v1` 覆盖核心操作；OpenAPI 3.1 + Swagger；统一错误；限流；会话/Token 鉴权 |
| 17 | API Token | admin/deployer/viewer；Stack 范围；过期；哈希存储；仅创建时显示；暂停/恢复/永久删除；CI 文档 `docs/API.md` |
| 18 | GitHub Actions | 示例 workflow；API 触发部署；失败自动回滚；`Idempotency-Key` 落库去重 |
| 20 | Webhook 轻量告警 | 单 URL；8 类事件；重试；按事件去重；测试发送；HMAC；不落库告警记录 |
| 24 | 容器终端 | xterm.js WebSocket exec；service 下拉选择；仅 admin；15 分钟超时；基础会话日志 |
| 25 | 管理员登录 | 单管理员账号/密码；Argon2id；HttpOnly 会话 Cookie；CSRF；登录限流；改密 |
| 26 | 概览 Dashboard | 首页；KPI、需要关注（含证书临期/过期）、最近部署、快捷入口；只读；15s 刷新；不做图表 |
| 27 | 手动证书池 | 系统 > 证书；上传/轮换/删除 cert+key；全局按 SAN 匹配；私钥 0600；UI/Webhook 到期提醒；admin Token API |
| 28 | 自动泛域名证书 | 内建调度官方 `goacme/lego` 容器；阿里云/腾讯云必选，Cloudflare/GoDaddy 可选；DNS 凭据 AES-GCM 加密存 SQLite；首次 run、后续 renew；证书进全局池 |
| 30 | 编排表单/源码双模式 | 常用 Compose 字段表单编辑，未知字段保留，新建应用同样支持 |
| 31 | 加密备份导出 / CLI 还原 | TOTP + 当前密码 + 备份口令导出 `.tar.gz.age`；宿主机 CLI 还原；对象存储二期 |
| 29 | 零配置测试启动 / TOTP / 管理域名切换 | 支持单 compose 文件体验、首次随机管理员、自动持久 secret、TOTP 登录二次验证、设置页切换管理域名；TOTP 重置通过 `.env` 一次性变量 |

### 4.2 二期

| 编号 | 功能 |
|---|---|
| 7 | Git 源与自动部署 |
| 13 | Caddyfile 导入 |
| 14 | Caddy 配置一致性自愈（30s 对比重推） |
| 15 | 证书与 Activity 视图（完整证书状态、续期历史） |
| 21 | 审计日志（哈希链、分类过滤） |
| 22 | 资源监控（容器 CPU/内存） |
| — | **Socket Proxy**（安全加固） |
| — | **Stack `.env` 加密存储**（MVP 明文 `0600`） |
| — | 站点多 upstream/负载均衡、Basic Auth、IP 过滤、Forward Auth、自定义 headers、access log |
| — | Stack 依赖编排、健康检查编排、环境变量表格 |
| — | service 级 restart/scale/rolling update（P2-11 暂缓，不纳入二期承诺） |
| 23 | 系统自身升级（宿主机 Shell：ACR 镜像替换、data 备份、健康检查与回滚；面板请求、systemd path 与最近状态展示） |

> wildcard 默认只匹配一个 DNS label：`*.test.zhuli.net` 匹配 `foo.test.zhuli.net`，不匹配 `test.zhuli.net` 或 `a.b.test.zhuli.net`；可选同时包含根域 `test.zhuli.net`；精确站点优先于 wildcard。
>
> 二期候选的完整清单、优先级建议和暂缓原因见 `docs/ROADMAP.md`；本表与 ROADMAP 保持同步。

### 4.3 明确不做

Stack 迁移、模板、dmctl、镜像漏洞扫描、多主机/Agent、备份系统、镜像更新检测、RBAC/SSO、Docker Swarm、告警生命周期管理、**MVP 内镜像构建**、**用户自助注册/密码找回**。

---

## 5. 关键功能需求

### 5.1 配置分层（新增）

- 配置按以下优先级生效：**后台业务配置 > 进程环境变量 > 根 `.env`（只补充未设置的进程变量） > 根 `config.yaml` > `config.default.yaml` > 代码默认值**。
- 后台业务配置只允许显式 allowlist 键（MVP 为告警 Webhook 设置）；站点、Token、部署记录是领域数据，不按配置优先级合并。
- HTTP 监听地址、SQLite 路径、`APP_SECRET_KEY`、data 目录、stacks 根目录、Caddy Admin endpoint、`DOCKER_HOST`、管理员初始账号/密码等启动基础设施**不参与后台覆盖**；管理面系统路由以 `DOCOMPOSE_PANEL_HOST` / `caddy.panel_host` 为启动默认值，允许 admin 在系统设置中覆盖。
- `APP_SECRET_KEY` 从环境变量、secret file 或显式 `DOCOMPOSE_AUTO_SECRET=true` 自动生成，用于 Webhook 凭证、TOTP 等加密；会话使用随机 token + 服务端哈希；不得写入配置文件、数据库、日志或前端。
- 领域数据使用 SQLite；Compose/`.env` 文件仍为 Stack 的真实来源。

### 5.2 FR-01 Stack 与 Adopt

- 创建/编辑时用 compose-go 解析校验；文件写入 `stacks/<name>/`，目录名、Stack 名和 Compose project 名必须一致。
- 容器部署时 stacks 目录在宿主机与容器内使用相同绝对路径（`DOCOMPOSE_ROOT` 同值）；否则 compose 的相对 bind mount/build context 会被宿主 Docker daemon 解析到错误位置。
- Adopt 只注册已有目录并建立初始修订；若目录对应的 project 已有容器但 project 名不一致，拒绝接管并提示。
- MVP 不支持改名；删除需二次确认，先 `Down` 容器/网络，默认保留命名卷和文件。
- 外部手改 compose/.env 后，读取时对比最新修订 checksum，UI 标记“有未部署修改”；部署始终以当前文件生成新修订。

### 5.3 FR-05 日志与 SSE

- 每容器独立 goroutine 读取 `ContainerLogs(Follow=true)`，按行合并，行内带服务名和时间戳；禁止 `io.MultiReader` 串行读取。
- 每个 Stack 维护内存环形缓冲（默认 2000 行）和单调递增序号；SSE `id` 为序号，断线重连带 `Last-Event-ID`，从缓冲回放。
- 缓冲溢出时发送 `gap` 事件并给出丢弃行数；慢消费者队列满后断开，不阻塞生产者；单 Stack 最多 4 个并发日志流。
- 全量日志不落库。

### 5.4 FR-10 Caddy 生命周期

- Caddy 使用固定版本镜像（`CADDY_IMAGE` 锁定 tag/digest），bridge 网络 `docompose-edge`，发布 80/443。
- Caddy 以 `caddy run --resume` 启动；`CADDY_ADMIN=unix//caddy-admin/admin.sock`；`/data` 存证书，`/config` 存 autosave（`/config/caddy/autosave.json`），两者均持久化。
- Docompose 启动时等待 Admin socket 可用，从 SQLite 站点 + 配置面板路由重推一次全量配置；`--resume` 只作崩溃恢复，不作为事实源。
- Caddy 动态接入每个业务 Stack 的运行网络；Stack 删除前先断开 Caddy 网络，避免网络存在活跃 endpoint。
- 面板系统路由来自 `caddy.panel_host`（或 `DOCOMPOSE_PANEL_HOST`），只允许一个，不属于 `sites` 表；每次全量推送都保留。
- 首次启动无 autosave 时使用空白配置 + `CADDY_ADMIN` 建立 Admin socket，由 Docompose 首次推送面板路由和站点，不依赖 Caddyfile bootstrap。
- 证书状态为尽力展示：读取 Caddy 事件/结构化日志中的证书失败信息；不承诺从 Admin API 获取完整证书生命周期。
- Caddy 的 Enable/Stop 通过 Docker API 启停容器；Stop 后管理面改用 `127.0.0.1:8080` break-glass。

### 5.5 FR-11 站点管理

- 站点名称必填且唯一；主域名必填且唯一；别名可选、可多个，但必须是精确域名且全局唯一；一个站点必须有且只有一个主域名。
- 280px 列表项显示名称（第一行）+ 主域名（第二行小字）+ 别名数（如 `+2`）+ 状态点；列表拖拽排序落库，搜索过滤时禁用。
- 精确站点继续只接受精确 host；wildcard site 只允许单 label `*.example.com`（根域全局唯一），可选通过“同时包含根域名”把 `example.com` 作为同一站点的根域入口；不匹配多级子域。精确 host 优先于 wildcard。
- 上游支持两类：
  - `service:port`：按 Stack 的容器名解析到运行中的容器（同一服务多副本时列出多个上游）；Caddy 已接入该 Stack 网络。
  - `127.0.0.1:port`（UI 语义）：构建配置时映射为 `host.docker.internal:port`；Caddy 配置 `extra_hosts: host-gateway`。宿主服务必须监听 Docker 网关可达地址。
- 站点详情维护主域名与别名列表；增删别名后重推 Caddy 配置，新域名由 Caddy 单独签发证书。别名不能与面板域名、其他站点主域名或别名重复。
- 未配置 host：HTTP 返回 404；HTTPS 未配置域名没有证书，TLS 握手失败（精确域名策略的已知限制，已确认接受）。
- 每次站点 CRUD 后构建全量 JSON（Admin + 面板路由 + 站点），通过 `POST /load` 原子推送；失败保留旧配置并发送 `caddy.push_failed`。
- 推送加互斥锁；部署/重启/扩缩容事件后强制重推，避免容器名或 DNS 变化导致上游陈旧。
- Caddy 重建后由 Docompose 重新接入网络并重推。

### 5.6 FR-02/03 部署与回滚

- 业务 Stack 通过 Compose SDK 管理，不调用 CLI；Compose SDK/CLI/docker 版本在 TAD 锁定。
- 同一 Stack 互斥；全局并发默认 1。部署前创建修订快照（compose + `.env` + meta），记录实际镜像 digest。
- API/CI 触发失败且 `stacks.auto_rollback=true` 时自动回滚；UI 手动部署默认不自动回滚；回滚失败不递归，保留现场并告警。
- 回滚恢复快照文件、`.env` 和 digest；不能只依赖可变 tag。

### 5.7 FR-16/17/18 API、Token、Actions

- REST API 版本前缀 `/api/v1`；OpenAPI 3.1 规范 + Swagger UI（`/api/docs`）；成功 `{data,error:null}`、失败 `{data:null,error:{code,message,details}}`；`request_id` 只在 `X-Request-ID` header。
- 鉴权支持管理员会话 Cookie 或 `Authorization: Bearer <token>`；状态变更要求 CSRF Token 或 Token 鉴权。
- Token 角色 admin/deployer/viewer，支持 Stack 范围、过期、撤销；服务端只存哈希和前缀。
- `Idempotency-Key` 落库，作用域为 Token + 端点 + key；同 key 同请求返回原结果，不同请求体返回 `409`；TTL 24 小时。
- 限流默认 60 req/min，部署接口单独限制，登录接口单独限制。

### 5.8 FR-20 Webhook 轻量告警

- 8 类事件：`deploy.succeeded`、`deploy.failed`、`rollback.succeeded`、`rollback.failed`、`container.unhealthy`、`caddy.cert_failed`、`caddy.push_failed`、`certificate.expiring`。
- 单 URL；HMAC 签名 `X-Docompose-Signature`；`event_id` 幂等；指数退避最多 3 次；冷却/去重键为 `(target,event_type,dedupe_key)`；失败只写日志，不影响主流程。
- `certificate.expiring` 仅针对手动证书池，在剩余 30/7/1 天和已过期时各触发一次；`dedupe_key=certificate_id:threshold`；轮换后重置。自动证书由 Caddy 续期，不触发该事件。
- Webhook headers 和 HMAC secret 加密存储（`APP_SECRET_KEY` 派生 AEAD 密钥）；UI/API 脱敏。
- 不持久化告警发送记录；UI 只展示最近发送结果的内存环形缓冲。

### 5.9 FR-24 容器终端

- WebSocket 桥接 Docker `ContainerExecCreate` + `ContainerExecAttach`；仅 admin（会话或 admin Token）可用。
- 15 分钟总超时；会话开始/结束/用户/容器写入 `terminal_sessions`；不做文件传输和完整审计。

### 5.10 FR-25 管理员登录

- MVP 单管理员账号。首次启动在 `admin_users` 为空时，用 `DOCOMPOSE_ADMIN_USERNAME`（默认 `admin`）创建管理员；`DOCOMPOSE_ADMIN_PASSWORD` 缺失则随机生成并只打印一次。
- 密码只用于首次初始化，服务端存 Argon2id 哈希；之后改密只通过 UI/API，环境变量不会重置已有密码。
- 登录成功创建服务端会话，Cookie 名为 `docompose_session`，`HttpOnly`、`Secure`（生产）、`SameSite=Strict`、`Path=/`；会话 TTL 12 小时。
- Cookie 会话的状态变更接口要求会话绑定的 CSRF Token，并校验 `Origin`；Bearer Token 请求不需要 CSRF；退出登录删除会话；改密使其他会话失效。
- 登录失败按 IP 限流（5 次/分钟，10 次失败锁定 15 分钟）；不记录明文密码。

### 5.11 管理端界面结构（方案 B）

- **顶层入口 4 个**：概览（首页 Dashboard）、应用、站点、系统。应用、站点、系统是 3 个业务大功能；概览是首页，不新增业务域。
- **布局**：64px 图标栏（图标 + 短标签 + tooltip）→ 280px 上下文面板（仅部分入口显示）→ 内容区。
  - 概览：不显示上下文面板，内容全宽。
  - Stacks：显示 Stack 列表（搜索、新建/扫描、状态点、最近部署、未部署修改）。
  - 应用详情顶部：部署、启动、停止、删除；“保存应用设置”位于概览，仅保存自动回滚等应用级配置，不保存编辑器文件。
  - 站点：显示站点列表（第一行名称、第二行主域名小字 + 别名数、右侧状态点）；内容区为选中站点详情；新增/编辑用右侧抽屉。
  - 系统：显示二级菜单：API Token、自动化、告警、证书、备份、审计、设置、关于；预留用户与权限等后续入口。
- **概览 Dashboard**：KPI 卡片（运行/总 Stack、异常容器、启用/总站点、证书异常、部署队列、Caddy 状态）+ “需要关注”列表 + 最近部署 + 快捷操作（新建 Stack、扫描 Adopt、新增站点、测试告警）；只读，15s 自动刷新 + 手动刷新；MVP 不做图表。
- **站点详情**：标题为名称 + 主域名；维护主域名与别名列表（添加/删除别名），操作为启用/停用、编辑、删除、打开站点；上游、TLS、最近推送、证书事件在详情展示。
- **Stacks 与站点列表**：280px 列表支持拖拽排序，顺序落库、跨会话保持；搜索过滤时禁用拖拽；提供 `Alt+↑/↓` 键盘排序替代。
- **应用详情**：顶部操作栏（部署、启动、停止、删除）+ 页签（概览、编排、历史、日志、终端）；概览右栏为“应用设置”；编排页左侧文件列表、右侧切换编辑；保存当前文件与保存应用设置分开；部署备注在部署弹窗填写；日志、终端用页签。
- **系统**：API Token 表格、告警单页表单、证书池、设置（入口与 Caddy、密码、TOTP）、关于（实例摘要、运行路径、软件升级）；低频高级项收进设置/关于。
- **交互**：状态色一致、操作实时输出、空状态给“新建/扫描”、危险操作二次确认、记住最近 Stack；主题默认跟随系统。
- **移动端**：图标栏变底部四项导航；Stacks/站点/系统上下文面板变抽屉；详情操作栏吸顶；日志/终端全屏并可关闭。

### 5.12 FR-27 手动证书池

- **全局池，不按站点绑定**：证书按 SAN 自动匹配站点主域名/别名；一张泛域名证书可覆盖多个精确域名；wildcard site 使用单 label `*.example.com`，精确 host 优先。
- **上传**：系统 > 证书上传 PEM cert + key；解析 SAN、签发者、有效期；校验 cert/key 匹配、未过期、非加密私钥；拒绝同名/完全重复 SAN。
- **存储**：`caddy/certs/<id>/<version>/cert.pem` + `key.pem`；支持完整链（leaf 在前）；文件 `0600`、目录 `0700`；Docompose 可写，Caddy 只读；API/UI 不直接回显私钥；私钥需当前密码 + TOTP + ZIP 口令导出 AES-256 ZIP；上传前提示“会覆盖匹配域名的自动证书”。
- **Caddy 加载**：全量配置写入 `tls.certificates.load_files`；手动证书覆盖的域名默认不再自动签发/续期（不设置 `auto_https ignore_loaded_certs`）；删除证书后恢复自动 HTTPS，需二次确认提示。
- **界面与提醒**：证书列表显示名称、SAN、签发者、到期时间、覆盖站点数、来源；30 天内黄色、7 天内/已过期红色；Dashboard“需要关注”展示；剩余 30/7/1 天和已过期时发送 `certificate.expiring` Webhook；轮换后重置提醒阈值。证书页只保留“查看”，查看公钥；私钥通过 TOTP + 当前密码 + ZIP 口令导出。证书页独立展示 Caddy 自动证书（只读）。
- **API**：`POST/PUT/DELETE/GET /api/v1/certificates`；仅 admin 会话或 admin Token；外部系统用 admin Token；不做细粒度 scope；重复指纹幂等，轮换按 id。
- **轮换**：新版本目录原子写入 → 更新 DB → 重推 Caddy；推送失败保留旧版本和旧配置，清理新文件；成功后保留上一版本用于回滚。

### 5.6 多 service、回滚与站点 P1 选项

- Stack 详情概览按 service 展示镜像、状态、health、副本、端口和容器；Stacks 列表显示 service 数量；日志支持按 service 过滤；终端使用 service 下拉。
- 回滚只允许目标为历史 `succeeded` / `rolled_back` deployment；使用目标 revision 的 compose/.env 快照，并以目标每个 service 的 RepoDigest 生成临时 Compose override。回滚前保存 `pre_rollback` 快照；失败不递归。自动回滚选择失败 deployment 之前最近的成功 deployment。
- 站点上游必须结构化：Stack 模式选择 stack/service/port，服务端校验 service 存在且端口在 `ports`/`expose` 中；宿主机模式才接受 `host:port`。
- 站点 P1 选项落库并进入 Caddy JSON：TLS auto/internal/off、HTTP→HTTPS 跳转、HSTS、www 跳转、流式 `flush_interval:-1`、连接/响应头超时、请求体上限、gzip/zstd、基础安全响应头。
- 站点 Config 页签只读展示当前全量 Caddy JSON。
- wildcard site：`kind=wildcard`、`primary_domain=*.example.com`，可选包含根域 `example.com`；Caddy route 顺序为面板 > 精确站点 > 更具体 wildcard > 较宽 wildcard > 404。
- 自动证书任务：Docompose 定时通过 Docker SDK 运行官方 lego；DNS 凭据加密存 SQLite；wildcard 证书进入手动证书池；Caddy 官方镜像通过 `load_files` 加载。

---

## 6. 非功能需求

| 类别 | 要求 |
|---|---|
| 资源 | Docompose 容器常驻 ≤150MB；Caddy ≤128MB；SQLite WAL；日志轮转 10MB×3 |
| 部署形态 | 根目录 `compose.yaml` 启动 Docompose + Caddy；业务 Stack 由 Docompose 管理；不依赖 Kubernetes |
| 网络 | Caddy bridge `docompose-edge`，发布 80/443；动态接入业务 Stack 网络；Admin API 走 Unix socket；管理面经系统路由 HTTPS，保留回环 break-glass |
| 并发 | 同 Stack 互斥；全局部署并发 1；API 限流；日志流限流 |
| 可靠性 | 回滚状态机明确；Caddy `POST /load` 原子性 + 启动重推；镜像 digest；幂等键；Webhook 有上限重试 |
| 安全 | 管理员 Argon2id + 会话/CSRF；Token 哈希；终端仅 admin；Stack `.env` 明文 `0600` 且脱敏；Webhook 凭证加密；手动证书私钥 `0600`；Socket 挂载为显式信任边界；二期 Socket Proxy |
| 可维护性 | 配置分层严格解析；Compose 文件普通文件落盘；迁移带版本；结构化日志；`docs/CHANGELOG.md` |
| 易用性 | 顶层 4 个入口（概览 + 3 个业务大功能）、最多两级；Dockge 式状态点、上下文操作、实时输出；默认概览；空状态提供新建/扫描 |
| 兼容性 | Docker 24+（以 Compose SDK 集成测试为准，必要时上调）；`docker/compose v5.0.0`、`docker/cli v28.5.2+incompatible`、`docker/docker v28.5.2+incompatible`；Caddy 固定 tag/digest；Linux x86_64/arm64；Vue 3 + Vite |
| 备份前提 | 备份 `data/`、`stacks/`、`caddy/`（含证书私钥）、`config.yaml`、`.env`/`APP_SECRET_KEY`；SQLite 用 `.backup` 或停写，不裸拷贝 WAL |

---

## 7. 验收要点（MVP）

1. 在根目录 `docker compose up -d` 启动 Docompose + Caddy；Caddy 80/443 就绪；管理面通过系统路由 HTTPS 可访问；Caddy 重建后管理面仍可访问。
2. 从 UI 创建含 MySQL/Redis 和业务服务的 Stack，部署成功；日志合并可看，断线重连可续传。
3. 修改 compose 后重新部署，再一键回滚，compose、`.env` 和镜像 digest 均还原。
4. GitHub Actions 调用 API 部署；模拟失败自动回滚并收到 Webhook；重放同一 `Idempotency-Key` 不重复部署。
5. 新增 `app1.example.com -> app1:8080` 和 `frps.example.com -> 127.0.0.1:7000`（宿主服务监听可达地址），自动 HTTPS 可访问。
6. **重建 Caddy 容器后**，站点和证书不丢失；站点 CRUD 后系统路由不被覆盖。
7. 管理员用账号/密码登录；错误密码被限流；会话 Cookie 为 HttpOnly/Secure/SameSite；状态变更缺 CSRF 被拒绝；改密后旧会话失效。
8. API Token 权限边界正确；deployer 不能进终端、不能管理 Token；viewer 只读。
9. 容器 unhealthy 触发 Webhook；重试生效；发送失败不影响部署。
10. admin 可进 Web 终端；非 admin 拒绝；15 分钟超时断开。
11. 并发部署被阻止；`.env` 值为 `0600` 且在 API/UI 中脱敏；stacks 文件可直接用 `docker compose` 管理（同路径、同 project 名）。
12. 私有镜像通过挂载的 Docker config 拉取成功；含 `build:` 的 compose 在 MVP 中给出明确拒绝提示。
13. `Stack .env` 文件权限为 `0600`，快照同样为 `0600`；删除 Stack 默认保留命名卷和文件。
14. 管理端采用方案 B：顶层为概览、应用、站点、系统；概览展示 KPI/需要关注/最近部署；系统下 API Token、告警、系统设置可用；Stack 详情页签与日志/终端抽屉可用；窄屏上下文面板变抽屉。
15. Stacks 与站点列表可拖拽排序并持久化；站点项显示名称 + 主域名小字 + 别名数；一个站点可维护多个精确域名别名；别名与主域名全局唯一；搜索过滤时拖拽禁用；并发排序冲突返回 `409` 并刷新列表。
16. 未匹配 host 的 HTTP 请求返回 404；未配置的 HTTPS 域名没有证书，TLS 握手失败；若要求 HTTPS 也返回 404，按第 8 节另行决策。
17. 系统 > 证书可上传/轮换/删除 cert+key；私钥文件 `0600`、API/UI 不回显；手动证书按 SAN 覆盖站点；Caddy 对覆盖域名不再自动签发；证书列表与 Dashboard 显示临期/过期；30/7/1 天/过期触发 `certificate.expiring` Webhook，轮换后重置。

---

## 8. 待确认

| 项 | 建议 |
|---|---|
| Docker 最低版本 | 先按 Docker 24+ 验证 Compose SDK v5.0.0；若其使用新 API，则上调最低版本并写入 TAD |
| Caddy 版本固定方式 | 已用 `caddy:2.10.0-alpine@sha256:ae4458638da8e1a91aafffb231c5f8778e964bca650c8a8cb23a7e8ac557aa3c` 完成 Caddy 配置/路由联调；`.env.example` 固定到该 digest |
| 证书失败检测 | MVP 从 Caddy 事件/结构化日志尽力检测；完整证书状态与续期历史放二期 |
| 宿主上游监听地址 | 桥接 Caddy 只能访问 Docker 网关可达地址；仅监听 `127.0.0.1` 的宿主服务需改监听，或二期评估 host-network sidecar |
| 私有镜像凭据 | 通过只读挂载宿主机 Docker config 提供；是否需要按 Stack 隔离凭据放二期 |
| HTTP-01 可达性 | 精确域名需要 80/443 公网可达；CDN/反代中断 ACME 挑战时需外部证书或调整网络 |
