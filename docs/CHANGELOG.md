# Changelog

## 2026-12-20

### Added

- Runner 参数支持由 Webhook 配置值，并新增每参数的“允许 HTTP 覆盖”白名单；HTTP 请求只能覆盖声明的非敏感参数。
- 自动化页面新增“执行日志”tab，支持按 Webhook 过滤并查看完整时间、耗时、错误和 Runner 输出；Webhook 列表不再内嵌执行记录。

### Changed

- `REF_FILTER` 从 Webhook 固定字段迁移为 Runner 参数，go-builder 在脚本内执行 glob 过滤并以 exit 78 记录 skipped；共享 go-builder 可通过不同 Webhook 参数使用不同过滤值。
- 优化 Runner 参数与 Webhook 参数表单布局：Runner 参数改为两行三列，Webhook 的“允许 HTTP 覆盖”右对齐，勾选后参数值与请求 JSON 路径均分两列。
- 优化 Webhook 列表操作区：URL 输入框与复制/重新生成图标按钮组合在同一边框内，启用和签名校验开关移到按钮后面。

### Fixed

- 修正“执行日志”tab 仍显示 Webhook 列表的问题；日志页现在只显示执行记录。
- 执行日志与“关于”页最近升级时间改用浏览器本地时间显示（不再直接显示 UTC ISO 字符串）；其他日志/部署/审计时间原本已使用 `formatDate`。
- 请求 JSON 路径从 Runner 参数定义移到 Webhook 的“允许 HTTP 覆盖”勾选项后，按参数保存 `{参数名: JSON路径}` 映射。

## 2026-12-19

### Fixed

- 删除 Stack 前检查关联 Webhook，避免删除目标 Stack 时级联删除 Webhook 和全部执行记录；当前 build-docompose / build-puretun 已从升级备份恢复并改挂到 runner Stack。

## 2026-12-19

### Added

- 泛域名站点支持“同时包含根域名”复选框：`*.niuren.cn` 可同时匹配根域 `niuren.cn`，根域仍参与全局唯一校验。

## 2026-12-19

### Fixed

- Stack Compose 加载时先读取该 Stack 的 `.env`，避免 Docompose 进程环境中的 `APP_SECRET_KEY` 等同名变量泄漏到其他 Stack 的 Compose 插值。
- puretun 容器需要显式 `command: ["serve"]` 和 `working_dir: /data`（ko 镜像不继承 Dockerfile 的 CMD/WORKDIR）；生产 Stack 的 HTTP 端口改为 `8081`，避开 Docompose 占用的 `8080`。

## 2026-12-19

### Changed

- 系统二级菜单新增“关于”，放在“设置”下方；软件升级、实例摘要和运行路径移入“关于”。
- 设置页移除升级、备份、实例摘要和运行路径，只保留入口与 Caddy、密码与 TOTP；压缩入口与 Caddy 卡片高度。

## 2026-12-19

### Fixed

- 新建应用界面重新提供“表单 / 粘贴 compose/.env”切换；可直接粘贴完整 compose.yaml 和 .env 创建 Stack。
- puretun 构建配置改为推送 `latest`，修复生产 compose 拉取 `puretun:latest` 时 manifest unknown 的问题。

## 2026-12-19

### Changed

- Runner 版本元数据改为通过 Deploy Key 推送到 `release-meta` 分支的 `latest.json`，不再需要 GitHub API token；GitHub Release 保留二进制资产。
- Webhook 增加可选的触发过滤（分支/tag，glob，逗号分隔）；未命中记录 skipped run，不调用 Runner；`build-docompose` 使用 `v*`，避免 `release-meta` 再次触发构建。
- `REPO` 合并原 `REPO_URL`，必填，支持 `owner/repo` 或完整 Git URL；Go Builder 和 Deploy Runner 同步清理。

## 2026-12-19

### Added

- Webhook 兼容 GitHub form 与 JSON 请求体；解析失败的投递也记录失败 run，便于后台查看原因。
- 升级脚本记录每一步状态（拉取、停止、备份、启动、健康检查、回滚），`/upgrade` 只读挂载供后台展示最近升级结果；管理端增加 systemd 可用性预检和最近状态。
- Build Runner 支持发布 Docompose GitHub Release 的 `latest.json`，包含 ACR 镜像 digest；配置 token 后使用 Runner metadata，未配置时保留 Actions 的无 digest fallback。

### Changed

- GitHub Actions 不再构建 GHCR 镜像或写 `latest.json`；只负责测试、二进制和 Release 二进制资产。
- Webhook 保存时校验 Stack service；puretun Webhook 清空 `restart_services`，改为只构建推送镜像。
- Go Builder 同时支持 `web/` 和 `frontend/` 前端目录。

## 2026-12-19

### Fixed

- Go Builder 同时识别 `web/` 和 `frontend/` 前端目录，使 puretun 的 webhook 构建能够先生成 `internal/web/dist` 再编译 Go 二进制。

## 2026-12-19

### Fixed

- 软件升级页的命令改为跟随线上最新版本/目标版本自动生成，不再固定写入旧版本号；长命令自动换行，避免横向截断。

## 2026-12-19

### Changed

- `compose.standalone.yaml` 默认使用 ACR 的 `latest` 镜像，仍可通过 `DOCOMPOSE_IMAGE` 覆盖。
- 升级接口优先读取 GitHub Release 的 `latest.json`，失败时回退到 GitHub Releases API；管理端展示线上最新版本并自动填入目标版本输入框。
- 生产目录迁移为 `/data/docompose`：`compose.yaml`、`.env`、`data/`、`stacks/`、`caddy/` 同目录，不再依赖 `/data/docompose-src`。

## 2026-12-19

### Added

- 系统设置新增升级入口：保留常规 Compose 升级命令，并提供 systemd 服务升级按钮；按钮要求管理员密码和 TOTP，提交后写入宿主机升级请求。
- GitHub Release 新增 `latest.json` 发布资产，记录版本号、ACR 镜像 tag、source commit 和 release URL；其他服务器可读取 latest release 的 manifest。

## 2026-12-19

### Fixed

- Go Runner 使用 ACR Alpine 基础镜像并用 `--ldflags` 写入版本号；生成的 Docompose 镜像保持 root 权限和 `wget` 健康检查能力。
- 宿主机升级脚本已在 niuren 实际验证：从 v0.2.48 升级到 ACR 镜像，再回滚，再通过 systemd path 升级到 v0.2.55；升级/回滚后同步更新 `.env` 的 `DOCOMPOSE_IMAGE`。

## 2026-12-17

### Added

- 新增宿主机 Shell 升级脚本 `scripts/docompose-upgrade.sh`：停止旧容器、备份 data、拉取 ACR 镜像、健康检查、失败自动回滚；支持 `rollback`、`recover`、`status`。
- 新增 systemd path/service 单元与安装脚本，后续可由管理端写升级请求文件触发。
- `compose.yaml` 支持 `DOCOMPOSE_IMAGE` 覆盖；生产升级只替换 Docompose 镜像。

本项目的重要变更记录在此文件；新条目置顶，格式参考 Keep a Changelog。

## 2026-12-14

### Added

- 新增 `runners/`：Go `ko` 镜像构建 Runner（推送阿里云 ACR）与 PHP/Python/Node 部署 Runner；支持代码目录挂载、Git SSH/Token、Go 构建缓存和自动构建脚本检测。
- Docompose 已注册 `go-builder`、`deploy-runner` 两个 Runner，并创建测试 Webhook `runners-go-build-test`；Webhook 可覆盖 `GIT_SSH_KEY_B64` 使用仓库级 Deploy Key。
## 2026-11-30

### Added

- Runner 参数支持 schema：配置参数/请求参数、类型、必填、默认值、枚举和 JSON path 提取；Webhook 表单按 schema 渲染。

### Added

- Webhook 可选择是否校验 HMAC；默认开启，关闭时仅依赖不可猜测 URL。
- Webhook 重启 service 改为下拉多选。

### Added

- 系统新增“执行器”：注册 Hook/Build Runner 容器、固定脚本和必填参数。
- 应用概览可绑定执行器、生成/重新生成 Webhook URL 和 HMAC secret，选择重启 service；`.hook.env` 作为参数文件可在编排页编辑。
- Webhook 支持固定脚本 Docker exec、分支过滤、GitHub HMAC/通用时间戳 HMAC、执行记录。

### Added

- 站点反代增强（P2-10a/b）：多 upstream/负载均衡、Basic Auth、IP allow/deny、请求/响应 headers、Forward Auth。

### Added

- 部署可观测性：记录部署阶段（准备、拉取/启动、等待健康、完成），历史页显示阶段和取消按钮；取消部署会中断 Compose Up 并标记失败。

### Added

- 证书页改为 tab：证书池 / Caddy 自动证书 / 自动任务 / 操作记录；操作记录从审计日志筛选证书相关动作。

### Added

- 二期第 1 批：`.env` 表格编辑、审计日志、service 重启/启停/扩缩容、Caddy 配置漂移自愈、证书页 Caddy 自动证书只读区域。
- 系统新增审计菜单；所有写请求自动记录操作者、路径、结果、IP 和 request_id，登录成功/失败单独记录。
- service 行移除日志/终端按钮，改为重启、启停、扩缩容；日志/终端仍在顶部页签。
- 证书页新增 Caddy 自动证书只读区域，扫描 Caddy data 目录中的证书。

### Added

- 新增 TOTP 二次验证：扫码绑定、登录追加 6 位验证码、设置页停用；无恢复码；`DOCOMPOSE_ADMIN_RESET=1` 重启可清除 TOTP/撤销会话，并可同时设置新密码。
- 系统设置可绑定/切换管理域名：DNS 与站点冲突校验、Caddy 重推、失败恢复旧值，`127.0.0.1:8080` 兜底。
- 新增 `compose.standalone.yaml` 零配置体验：发布镜像 `latest`、相对 data/stacks/caddy 目录、自动持久 secret、首次随机管理员密码仅打印一次。
- `.env.example` 增加 `DOCOMPOSE_AUTO_SECRET`、`DOCOMPOSE_ADMIN_RESET` 和 `DOCOMPOSE_VERSION` 说明。

### Added

- 系统新增“备份”二级菜单：TOTP + 当前密码 + 备份口令导出 `.tar.gz.age`，包含 SQLite、stacks、Caddy 证书/配置和根配置；宿主机 `docompose restore` 还原，对象存储二期。
- 证书查看只展示公钥；私钥通过当前密码 + TOTP + ZIP 口令导出 AES-256 ZIP。
- 编排页和新建应用支持表单/源码双模式，表单覆盖常用字段并保留未知 YAML 字段。
- 登录页恢复 Docompose D 标识和产品文案；副标题改为 Docker Compose 管理面板。

### Changed

- Runner 代码根目录默认改为 `/data/code`；Webhook 参数改为 `APP_NAME`，由 Runner 自动拼接 `/workspace/<APP_NAME>` 并校验目录名。清理 `/data/docompose-automation`。

### Changed

- Runner Stack 改为正常镜像部署（`compose.yaml` 仅使用 image，构建使用 `compose.build.yaml`）；Docompose 已通过部署流程启动 runner。
- 移除 Docompose 对 `/data/docompose-*` 外部目录的挂载；runner Stack 归入 `stacks/`。

### Changed

- Runner 镜像在 niuren 构建：使用阿里云 apt/pip 镜像与 goproxy，Docker Hub 通过镜像源拉取；go-builder 和 deploy-runner 容器已启动。

### Changed

- 证书查看弹窗改为左侧公钥 PEM、右侧证书信息（域名、签发者、指纹、到期、覆盖站点）。

### Changed

- 自动泛域名证书同时申请通配符根域和根域名本身，例如 `*.example.com` + `example.com`。

### Changed

- Runner 应用/服务合并为单个分组下拉；必填与删除同排。Webhook 移除独立目标应用字段，改为按应用分组的 service 树；保存按钮右对齐。

### Changed

- Webhook 标题行改为启用/签名双 switch；Runner 参数表单按需显示 JSON Path 和枚举值，并调整必填/说明顺序。

### Changed

- 自动化弹窗增加右上角关闭按钮；Webhook 取消按钮移除，HMAC/启用与保存同排；列表增加启停 switch，执行记录移到操作区并显示空状态。

### Changed

- 自动化页面改为完整列表 + 浮动新增/编辑弹窗；修复 Runner 编辑 service 丢失、模式下拉和保存按钮布局。

### Changed

- Runner 编辑移除类型字段和顶部取消按钮；启用复选框与保存按钮同排；修复编辑时 service 丢失。

### Changed

- 自动化 Webhook 表单移除顶部重复取消按钮；service 多选下拉分组显示应用并修复选中不收起；重新生成 URL 不再触发整页重载，复制按钮禁止换行。

### Changed

- 自动化触达逻辑移除全局分支过滤；代码库/分支等约束改由 Runner 必填参数定义，脚本不匹配时返回 skipped。

### Changed

- 自动化页面 Runner/Webhook 改为左表单、右列表布局，移动端自动堆叠。

### Changed

- 自动化改为系统级页面：Runner / Webhook 两个 Tab，Webhook 集中管理，独立 URL 和 Secret；应用概览移除 Webhook 卡片。
- Webhook 参数改为表单保存，不再创建/依赖 `.hook.env` 文件；Runner 必填参数在保存 Webhook 时校验。

### Changed

- 系统“执行器”菜单移到 API Token 下方；执行器改为“应用 + service”级联选择，不再手填容器名；同一执行器串行执行。
- 应用概览右侧卡片顺序调整为未部署提示、应用设置、Webhook；重启 service 改为下拉多选。

### Changed

- 移除应用标题栏的“有未部署修改”chip，仅保留概览右侧提示卡。

### Changed

- 站点选项：负载均衡选项增加中文说明；IP allow/deny 与 headers 调整顺序；Forward Auth 增加解释；upstream textarea 高度对齐。
- 应用 service 重启按钮移到运行 switch 后，副本 stepper 保持在标题行右侧。

### Changed

- 应用 service 标题行右侧合并副本 stepper，状态改中文并加入启停 switch/重启；tag 部署靠右放置。
- 应用/站点列表操作统一为“编辑/删除”；站点域名为可点击文本，不再单独“打开”。
- 自动证书页补回 API 拉取；扫描 Caddy 实际 `caddy/certificates` 路径。

### Changed

- 站点列表域名改为可点击文本，移除“打开”按钮；域名不再使用满屏边框 chip；泛域名同时显示“应用服务/宿主服务”标签。

### Changed

- 审计日志表格去掉重复的“对象”列；证书页精简为 3 个 Tab（证书池/自动证书/操作记录），自动任务并入证书池；日志页改为下拉 service 过滤。
- service tag 部署改为直接写回 compose.yaml；副本数写入 `deploy.replicas`，重启后保持；service 列表显示实际容器镜像和 compose 声明镜像。

### Changed

- 证书页精简为 3 个 Tab（证书池/自动证书/操作记录），自动任务并入证书池；应用日志改为与终端一致的下拉 service 过滤；系统二级菜单“系统设置”改名为“设置”；service 显示实际容器镜像和 compose 声明镜像。

### Changed

- API 统一为 B 方案：成功 `{data,error:null}`、失败 `{data:null,error:{code,message,details}}`；`X-Request-ID` 仅响应头，成功、失败、204、SSE/WS 握手均返回。
- 新增 OpenAPI 3.1（`/api/v1/openapi.json`）和 Swagger UI（`/api/docs`）。
- 应用顶部操作栏改为部署/启动/停止/删除；应用设置与文件保存分离。
- Stack 列表/详情增加“有未部署修改” checksum 标记；部署支持备注并显示在历史。
- 一级导航中文统一为“概览 / 应用 / 站点 / 系统”，保留 OVERVIEW / STACKS / SITES / SYSTEM 英文小标题；应用设置移到概览右栏，部署备注改为部署弹窗。
- 站点页面：仅保留顶部统一保存；站点全局 Caddy JSON 移至系统设置弹窗；列表以域名 chip 展示主域名/别名，主域名高亮，证书池/自动 HTTPS 作为状态；启停改为 switch，状态文本紧邻开关；泛域名“打开”生成未占用的一级子域名。
- 应用列表右侧状态与操作上下排列；应用详情用开关替换启动/停止按钮，开关位于标题状态后。
- 告警页“启用告警”与操作按钮同排，发送测试在左、保存在右。
- 应用列表增加启停 switch、自动回滚 chip、服务数/来源/镜像/路径摘要；站点详情增加启停 switch，移除重复的“启用站点”单选和“打开站点”，域名 chip 直接打开站点；服务行重新排列 tag 部署与日志/终端按钮。
- 应用设置增加部署超时（秒）；部署/回滚使用超时 context，状态写入使用脱离取消的短 context，避免请求断开后 Stack 永久停留在部署中；历史状态改为中文。
- 恢复登录页和侧栏的 Docompose D 字标识。
- 移动端完成适配：底部四项导航、Stacks/站点/系统上下文抽屉、Stack 操作栏吸顶、日志/终端全屏并可关闭。
- Stack 历史“查看变更”改为内联 unified diff：显示变更前/变更后双行号、`+/-` 标记、增删统计和红绿背景；compose.yaml 与 .env 分段展示。

## 2026-11-29

### Changed

- A 方案升级命令显式传入 `DOCOMPOSE_VERSION=<tag>`，避免本地 build 后版本回落为 `dev`；`.env.example` 增加该变量。
- 系统设置新增“软件升级”分区：显示当前版本和外部 Compose 升级命令，提供复制按钮；面板不执行自替换。
- 自身升级 B-lite（helper、备份/回滚、可信镜像仓库）移入二期 ROADMAP P2-23；A 方案为保底。
- 首页改为“全局状态条 + 工作台”：容器引擎与 Caddy 在首屏，异常/快捷操作、最近部署分区展示。
- 系统设置改为顶部实例摘要 + 入口/Caddy、安全、运行路径、备份四个分区；路径默认折叠，密码说明精简。
- 页面品牌文案改为中性名称，移除页面中的产品名；技术标识和接口协议暂不重命名。
- 精简首页、站点、Stack、Token、告警、证书等页面副标题和说明。

### Added
- 新增 GitHub Actions workflow：PR/主线测试与 vet、前端构建、macOS arm64/Linux amd64 二进制及 sha256、GHCR 多架构容器镜像；`v*` tag 自动创建 GitHub Release。
- 新增 [构建与发布](RELEASE.md) 文档；README 增加 CI/发布入口。
- 按 service 填 tag 部署：`tags` 只传 tag，后端从 compose 当前 image 推导 repository；每个 service 独立，支持同镜像不同 tag；按钮移到概览每个 service 行。
- Stack 编排页：合并 Compose/.env，左侧文件列表（含 config.yaml 等），右侧切换编辑；文件 API 支持列表/读取/保存，compose/env 保存仍生成修订。
- Stack 历史“查看变更”改为 deployment 级快照对比，回滚记录显示回滚前后差异；UI 使用内联行号 diff。
- 容器部署引擎状态移到首页 Dashboard，作为全局状态。
- Stack 概览的“容器部署引擎”状态移到首页 Dashboard，按全局 Docker Engine 展示，不再在每个 Stack 重复。
- `POST /stacks/{id}/deploy` 支持 `tags` 覆盖，只填 service 的 tag；后端从 compose 当前镜像推导仓库，不改 compose.yaml；多 service Stack 可只传一个 service。
- CI 文档补充 GitHub Actions 示例、仅改镜像 tag 的调用方式、compose 更新方式和回滚流程。
- Stack 历史页统一右侧操作区；新增镜像变更摘要、修订与当前 unified diff、回滚确认中的目标 revision/digest。
- 证书页：上传按钮移到证书池标题右侧；“证书池”只展示 Docompose 管理的非 Caddy 生成证书（手动/API 上传 + 自动 lego）；新增证书重命名、公钥 PEM 查看/导出；多域名证书显示 SAN 数量和全部域名；私钥仍不可查看/导出。
- 自动证书任务支持编辑任务名称和启用状态；修改名称不会重置已有下次执行时间，暂停后重新启用才会重新进入调度。
- 修正 wildcard 文案：描述为“只匹配一个 DNS label”，明确 `*.test.zhuli.net` 匹配 `foo.test.zhuli.net`，不匹配 `test.zhuli.net` 或 `a.b.test.zhuli.net`。
- 新增 `AGENTS.md`，固化部署根、配置优先级、单端口/静态资源/SPA、容器路径、Caddy、安全、测试和文档更新规则。
- 新增管理员登录：单管理员账号/密码、Argon2id、服务端会话、CSRF、登录限流、改密失效旧会话。
- 新增面板系统路由（单个面板域名，来自配置、不进入站点表），全量推送时保留，支持管理面远程 HTTPS 访问。
- 新增 `Idempotency-Key` 落库去重、镜像 digest 记录、健康事件 watcher、SSE 序号/断线续传/gap 标记。
- 新增数据表设计：`admin_users`、`admin_sessions`、`idempotency_keys`、`site_domains`、`certificates`，并补充 `stacks.auto_rollback`、`deployments.image_digests`、`stacks.sort_order`、`sites.name`、`sites.sort_order`。
- 新增配置分层与启动基础设施边界：后台 allowlist、环境变量、`.env`、`config.yaml`、`config.default.yaml`、代码默认值的优先级；面板路由只读、不进入站点表。
- 新增 Adopt/外部修改 checksum 检测、MVP 仅拉取镜像、SQLite `.backup` 与 `data/`/`stacks/`/`caddy/`/密钥备份流程。
- 新增前端选型：Vue 3 + Vite + TypeScript + Tailwind CSS。
- 新增概览 Dashboard：KPI、需要关注、最近部署、快捷操作，默认首页，15s 刷新。
- 站点二级菜单改为名称 + 主域名小字 + 别名数；一个站点支持主域名 + 多个精确别名；Stacks/Sites 列表支持拖拽排序并落库，过滤态禁用、`409` 冲突刷新。
- 补充域名/TLS 当前边界：仅精确域名（主域名 + 别名）自动 HTTPS；面板单 host；未匹配 HTTP 404、HTTPS 无证书 TLS 失败；泛域名站点不做。
- 新增全局手动证书池：系统 > 证书上传/轮换/删除 cert+key；私钥 `0600`；Caddy `load_files` 加载；覆盖域名不再自动签发；admin Token API；UI 到期提示与 `certificate.expiring` Webhook（30/7/1 天/过期，按证书+阈值去重）。
- 新增管理端方案 B：64px 图标栏（概览/Stacks/站点/系统）+ 上下文面板（Stacks/Sites 列表 + 系统二级菜单）+ 内容区；系统下放 API Token、告警、系统设置；吸收 Dockge 的状态点、新建/扫描、上下文日志/终端和实时反馈。
- 实现 Go 后端：配置分层、SQLite 迁移、Argon2id 管理员会话/CSRF/限流、Token、站点/别名/排序、手动证书池与到期扫描、Caddy 全量配置构建与 Admin Unix socket 推送、Dashboard、Webhook、Stack 文件/修订、Compose SDK 部署/停止/启动/回滚。
- 实现 Vue 3 + Vite + TypeScript + Tailwind 管理端：登录、概览、Stacks、站点、证书、Token、告警、系统设置，方案 B 布局与拖拽排序。
- 新增根 `Dockerfile`、`compose.yaml`、`.env.example`、`Makefile`、`.dockerignore`、`.gitignore`；Caddy 使用固定镜像变量与 `--resume` 自举。
- 新增后端单元/集成测试：配置、认证、Caddy JSON、证书解析/上传/轮换、站点校验、Stack 修订/部署、Webhook 签名/冷却、API 主链路、SPA fallback。
- 补 Caddy 启动/停止容器控制 API 与系统设置入口；Docker 不可用时部署接口返回 `engine_unavailable`。
- 实现 Stack 目录扫描/Adopt、仪表盘最近部署、SSE 多容器日志合并（环形缓冲/Last-Event-ID）与 Docker exec WebSocket 终端；前端补日志/终端页签。
- 实现 Docker health watcher（unhealthy → Stack degraded，恢复后 healthy）、部署 `Idempotency-Key` 落库去重、启动时恢复中断部署、Caddy 证书失败日志的尽力告警。
- 补 API Token 的 `stack_scope` 执行、受保护 API 限流、`APP_SECRET_KEY_FILE` / `DOCOMPOSE_ADMIN_PASSWORD_FILE` secret file 读取。
- 用 Kiri+Docker Engine API 完成真实联调：Compose 部署/停止、Caddy 容器、面板 HTTPS、站点 HTTPS、手动证书上传与 Caddy 实际签发证书指纹一致；Caddy 镜像固定到 `caddy:2.10.0-alpine@sha256:ae4458638da8e1a91aafffb231c5f8778e964bca650c8a8cb23a7e8ac557aa3c`。
- 公网 Debian 测试机完成真实 `docker compose up -d --build`：Docker 29.10.1、Let's Encrypt 签发 `ops/app/kb.zhuli.net`、Caddy 重启恢复、HTTP 404/未知 HTTPS TLS 失败、SSE 日志与 WebSocket 终端均已验证。
- 修复请求日志中间件未透传 `http.Flusher`/`http.Hijacker` 导致 SSE `stream_unsupported` 与 WebSocket 升级失败的问题。
- 修复 Stack 详情概览 `auto_rollback` 读取错误：API 的 stack 字段是扁平结构，前端不再按嵌套 stack 解引用。
- 修复 Token/证书等空列表返回 `null` 导致页面 `Cannot read properties of null (reading 'length')`；后端空列表统一返回 `[]`，前端兜底。
- 终端改用 xterm.js + FitAddon，支持 ANSI、窗口自适应和 Docker exec resize；后端识别 resize 控制消息。
- 系统设置路径区区分宿主机 `DOCOMPOSE_ROOT` 与容器内挂载路径，并说明 `.env`/`config.yaml` 与 compose 同目录。
- 手动证书上传/轮换/删除后异步重启 Caddy，清空同域名自动证书缓存；公网验证上传证书指纹生效、删除后自动证书恢复。
- 公网测试补充 `test1/test2/test3.zhuli.net` 多别名、Token API（admin/viewer 权限）、证书上传/轮换/删除、SSE、xterm 终端和路径展示回归。
- 新增 wildcard site：`kind=wildcard`、单 label `*.example.com`、根域全局唯一、无别名；Caddy 路由面板 > 精确 > 更具体 wildcard > 更宽 wildcard > 404，精确域名优先。
- 自动证书任务补充腾讯云 CAM/阿里云 RAM 权限错误的中文可操作提示；`AuthFailure.UnauthorizedOperation` 不再只显示原始 SDK 错误。
- 真实腾讯云 DNSPod 联调成功：`*.test.zhuli.net` 通过 Let's Encrypt DNS-01 签发；Caddy 使用证书路由 `foo.test.zhuli.net` 返回 200。补充 provider propagation timeout 300 秒和 NXDOMAIN 可操作提示。
- 新增自动泛域名证书任务：Docompose 内建调度器通过 Docker SDK 运行官方 `goacme/lego` 一次性容器；DNS 凭据 AES-GCM 加密存 SQLite；阿里云/腾讯云 + 可选 Cloudflare/GoDaddy；首次 run/后续 renew；成功后进证书池并推送 Caddy。
- Caddy 保持官方 `caddy:2.10.0-alpine`，不引入自定义 DNS 插件镜像；`DOCOMPOSE_LEGO_IMAGE` 固定官方 lego 镜像。
- wildcard 公网验证：自签 `*.wildtest.zhuli.net` 证书路由 200；精确 `www.wildtest.zhuli.net` 覆盖 wildcard（502 上游测试），确认优先级。
- 修复 Caddy 容器重建后未重新接入业务 Stack 网络导致站点 502；启动时自动对所有已存在 Stack 重连 Caddy。
- Stack 详情新增 service 列表（镜像/状态/health/副本/端口/容器）；Stacks 列表显示 service 数量；日志按 service 筛选；终端改为 service 下拉。
- 回滚改为按选中的历史成功 deployment 执行，修复 `deployment_id` 被忽略的问题；部署记录每个 service 的 RepoDigest，回滚生成临时 Compose override 固定镜像；回滚前保存 `pre_rollback` 快照。
- 站点上游改为 Stack/Service/Port 结构化选择，服务端校验 compose 声明和端口；宿主机上游仍为 host:port。
- 站点详情新增概览/选项/Config 页签；新增 TLS auto/internal/off、HTTP 跳转、HSTS、www、streaming、连接/响应头超时、请求体上限、gzip/zstd、安全响应头；新增 Caddy 全量配置只读预览。
- 新增 `docs/ROADMAP.md`：完整列出 PRD 二期候选（Git 源、Caddyfile 导入、配置自愈、证书 Activity、审计、资源监控、Socket Proxy、env 加密、站点反代增强、Stack 依赖/健康编排、env 表格等），待用户选择优先级；service 级操作暂缓。
- API Token 撤销语义调整为暂停/恢复/永久删除；暂停期间 Bearer 返回 401；新增 `docs/API.md` 供 CI 自动部署接入。
- 告警事件列表补充逐项说明，证书到期说明移动到 `certificate.expiring` 事件行内。
- 系统设置明确密码存放位置与修改后立即生效、无需重启；部署引擎文案补充 Docker 可用性和 engine_unavailable 的边界。

### Changed

- PRD 升级到 v1.2，TAD 升级到 v1.1。
- Caddy 由 host 网络改为 bridge `docompose-edge`，动态接入业务 Stack 网络；宿主上游映射为 `host.docker.internal`。
- Caddy Admin API 统一走 Unix socket，补充 `CADDY_ADMIN` 引导、autosave 路径、启动重推和首次推送自举。
- 业务 Stack 目录改为宿主机/容器同绝对路径挂载，修复 Compose SDK 相对 bind mount/build context 问题。
- 管理面入口改为 Caddy 系统路由 + `127.0.0.1:8080` break-glass。
- MVP 阶段 Stack `.env` 明确为明文 `0600` 存储并脱敏，不加密；Webhook headers/HMAC 仍用 `APP_SECRET_KEY` 派生密钥加密。
- 部署入口统一到根 `compose.yaml`；Caddy 版本通过 `CADDY_IMAGE` 固定；补充 Compose SDK 精确版本。
- Caddy 数据/配置/admin socket 改为 `${DOCOMPOSE_ROOT}/caddy/` 下的 bind mount，便于备份。
- 明确 MVP 只拉取镜像、不在面板内构建；私有镜像通过只读挂载 Docker config 提供。
- 证书状态改为尽力展示；完整证书/Activity 视图放二期。

### Removed

- 移除 Caddy host 网络方案。
- 移除 MVP 中 Stack `.env` 加密和 age 密钥方案。
- 移除 `deploy/docker-compose.yml` 作为部署入口的写法。
