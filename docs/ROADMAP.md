# 二期候选清单（待选择优先级）

本文件是二期的完整候选清单；已确认第一批为 P2-12a、P2-21、P2-26、P2-11a，第二批为 P2-15、P2-14、P2-10a/b；P2-11b/P2-10c 暂缓。当前 P2-12a/P2-21/P2-11a/P2-14/P2-15 基础视图/P2-26/P2-10a/P2-10b 已落地；P2-11b/P2-10c 暂缓。PRD 的 4.2 与本文件保持同一组功能。

## A. 建议优先（尚未排期）

| 编号 | 能力 | 价值 | 说明 |
|---|---|---|---|
| P2-15 | 证书与 Activity 视图 | 高 | 完整证书状态、续期历史、Caddy 证书事件；当前只有手动证书池和基础状态 |
| P2-14 | Caddy 配置一致性自愈 | 高 | 定期对比运行配置与 SQLite 期望状态，偏差自动重推，降低 Caddy 被外部改动后的风险 |
| P2-7 | Git 源与自动部署 | 中高 | clone/更新 compose，支持 commit 自动部署；工作量大，需要凭据与构建流程设计 |
| P2-21 | 审计日志 | 中高 | 哈希链、分类过滤、操作者/对象/结果；对多人运维和合规有价值 |
| P2-22 | 资源监控 | 中 | 容器 CPU/内存/网络/磁盘；当前 Dashboard 只有状态摘要 |
| P2-10 | 站点反代增强 | 中高 | 多 upstream/负载均衡、Basic Auth、IP 过滤、Forward Auth、自定义 headers、站点级 access log |
| P2-12 | Stack 依赖与健康编排 | 中高 | Needs/Needed by、部署前按依赖顺序启动、等待关键 service healthy |
| P2-12a | 环境变量表格编辑 | 中 | 当前 `.env` 文本编辑；表格化、Used by、按 key 脱敏 |
| P2-27a | 应用独立部署 Webhook | 中 | 每应用独立 hook token、HMAC、分支过滤、幂等；外部 builder 调用，不在面板内构建 |
| P2-27c | 应用 Hook 脚本执行 | 已完成基础版 | 系统执行器 + 应用概览绑定 + 固定脚本 Docker exec + `.hook.env` + HMAC + 选择性重启 service |
| P2-27b | Git 源码构建 | 大 | 外部 builder/BuildKit 拉代码、构建、推送 registry 后回调部署；Docompose 不内建构建 |
| P2-23 | 系统自身升级 B-lite | 中高 | helper 容器替换自身镜像；只换镜像不改 compose，升级前备份 SQLite，健康检查失败回滚，限制可信镜像仓库；A 方案为外部 compose 升级保底 |

## B. 安全/部署加固

| 编号 | 能力 | 说明 |
|---|---|---|
| P2-SocketProxy | Socket Proxy | 在 Docompose 与 Docker Socket 之间加白名单代理，收敛 Docker 权限 |
| P2-EnvEncrypt | Stack `.env` 加密存储 | MVP 为明文 `0600` + API/UI 脱敏；二期做密钥管理与加密落盘 |

## C. 暂缓（不纳入当前二期承诺）

| 编号 | 能力 | 原因 |
|---|---|---|
| P2-11 | service 级 restart、scale、rolling update、单 service 镜像更新 | 用户明确暂不着急；先保持 Stack 级部署/回滚 |
| P2-13 | Caddyfile 导入 | 当前站点模型不完全覆盖 Caddyfile 语义，导入容易产生“看起来成功但行为不一致” |
| 其他 | 多主机/Agent、Swarm/Kubernetes、多租户 RBAC/SSO/2FA、镜像漏洞扫描、模板 | 超出单机 MVP 范围 |

## D. 明确不做（MVP）

Stack 迁移、dmctl、镜像构建、用户自助注册/密码找回、告警生命周期管理。

## 选型建议

如果只选 2–3 项，建议顺序：

1. **P2-15 证书/Activity**：当前证书状态仍是用户最直接的运维盲区。
2. **P2-14 配置自愈**：Caddy 被外部改动时，站点可能静默失效。
3. **P2-Site-Advanced**：多 upstream、Basic Auth、IP 过滤是站点管理最常见的下一批需求。

最终按你挑选的优先级再拆 P0/P1 并更新 PRD/TAD。
