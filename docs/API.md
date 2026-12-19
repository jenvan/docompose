# Docompose API（CI 自动化）

Base URL：`https://<面板域名>/api/v1`。所有响应为 JSON；错误格式：

```json
{"error":{"code":"...","message":"..."}}
```

## 0. 统一响应与 request_id

所有 `/api/v1` JSON 响应使用：

```json
{"data": {"...": "..."}, "error": null}
```

失败：

```json
{"data": null, "error": {"code": "stack_not_found", "message": "stack not found", "details": {}}}
```

`request_id` 只在响应头返回：

```http
X-Request-ID: req_...
```

成功、失败、204、SSE、WebSocket 握手均有该 header；204 无 body，只能从 header 获取。请求日志带同一个 request_id。`/healthz`、`/readyz` 保持扁平 JSON，仅带 header。

下文接口示例中的 JSON 均为 `data` 内内容；实际响应外层为 `{"data":...,"error":null}`。

OpenAPI 3.1：`/api/v1/openapi.json`（admin）；Swagger UI：`/api/docs`（admin）。

## 1. 认证

两种方式二选一：

```http
Authorization: Bearer <API_TOKEN>
```

或浏览器会话 Cookie。CI 应使用 API Token，不要使用管理员密码。

Token 角色：

| 角色 | 权限 |
|---|---|
| `admin` | 全部管理接口，含 Token、证书、站点、系统、部署 |
| `deployer` | 部署/停止/启动/回滚、读取资源 |
| `viewer` | 只读 |

Token 创建时只返回一次明文；服务端只保存 SHA-256 哈希。Token 支持 `expires_at` 和 `stack_scope`（Stack 名数组，空数组表示不限制）。

### TOTP 二次验证

```bash
curl -fsS "$BASE/auth/totp" -H "Authorization: Bearer $TOKEN"
curl -fsS -X POST "$BASE/auth/totp/setup" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{"password":"current"}'
curl -fsS -X POST "$BASE/auth/totp/enable" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{"code":"123456"}'
curl -fsS -X POST "$BASE/auth/totp/disable" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{"password":"current","code":"123456"}'
```

`setup` 返回 `otpauth_uri`、`secret` 和 `qr_png_base64`。登录时如果已启用 TOTP，密码正确但缺少验证码会返回 `{"totp_required":true}`；再次提交同一登录请求并带 `totp_code`。没有恢复码；丢失设备时在 `.env` 设置 `DOCOMPOSE_ADMIN_RESET=1` 后重启，可用 `DOCOMPOSE_ADMIN_PASSWORD` 同时重置密码。

## 2. Token 生命周期

### 创建

```bash
curl -fsS -X POST "$BASE/tokens" \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{
    "name": "github-actions",
    "role": "deployer",
    "stack_scope": ["demo"],
    "expires_at": "2027-01-01T00:00:00Z"
  }'
```

响应 `201`：

```json
{
  "token": "只显示一次",
  "api_token": {
    "id": 7,
    "name": "github-actions",
    "role": "deployer",
    "stack_scope": "[\"demo\"]",
    "token_prefix": "abcd1234",
    "expires_at": "2027-01-01T00:00:00Z",
    "created_at": "..."
  }
}
```

### 列表

```bash
curl -fsS "$BASE/tokens" -H "Authorization: Bearer $ADMIN_TOKEN"
```

返回 `{"tokens":[...]}`。每个 Token 含 `paused_at`（有值表示已暂停）、`last_used_at`、`expires_at`。

### 暂停

```bash
curl -fsS -X POST "$BASE/tokens/7/pause" \
  -H "Authorization: Bearer $ADMIN_TOKEN"
```

`204`。暂停后使用该 Token 的请求返回 `401 unauthorized`；Token 仍然保留，可恢复。

### 恢复

```bash
curl -fsS -X POST "$BASE/tokens/7/resume" \
  -H "Authorization: Bearer $ADMIN_TOKEN"
```

`204`。恢复后立即重新生效。

### 永久删除

```bash
curl -fsS -X DELETE "$BASE/tokens/7" \
  -H "Authorization: Bearer $ADMIN_TOKEN"
```

`204`。不可恢复；使用该 Token 的 CI 会立即返回 401。

> 暂停与删除的区别：暂停用于临时停用 CI/外部系统，保留 Token 记录和配置；删除是永久移除。

## 3. CI 部署

### 3.1 认证与查找 Stack

CI 使用 `admin` 或 `deployer` Token：

```bash
curl -fsS "$BASE/stacks" -H "Authorization: Bearer $TOKEN"
```

Token 的 `stack_scope` 只允许指定 Stack 名；例如只允许 `demo` 时，调用其他 Stack 返回 `403`。

查看 service 名和当前镜像：

```bash
curl -fsS "$BASE/stacks/1/services" -H "Authorization: Bearer $TOKEN"
```

返回：

```json
{
  "services": [
    {"name": "web", "image": "ghcr.io/acme/web:old", "state": "running"},
    {"name": "worker", "image": "ghcr.io/acme/worker:old", "state": "running"}
  ]
}
```

### 3.2 Stack 文件（编排页）

```bash
curl -fsS "$BASE/stacks/1/files" -H "Authorization: Bearer $TOKEN"
curl -fsS "$BASE/stacks/1/files/compose.yaml" -H "Authorization: Bearer $TOKEN"
curl -fsS -X PUT "$BASE/stacks/1/files/config.yaml" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"content":"key: value\n"}'
```

- `GET /files` 返回 Stack 目录下普通文件（compose.yaml、.env、config.yaml 等）。
- `.env` 只有 admin 读取到原值；非 admin 返回脱敏内容。
- compose.yaml/.env 保存走修订快照；其他文本文件直接写入，限制 1 MiB。
- 文件名必须是单层普通文件，不允许路径穿越。

### 3.3 推荐：只覆盖 service 的 tag

部署接口接受可选的 `tags` 对象：

```bash
curl -fsS -X POST "$BASE/stacks/1/deploy" \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: deploy-demo-${GITHUB_SHA}" \
  -d '{"tags":{"web":"'"${GITHUB_SHA}"'"}}'
```

行为：

- 只覆盖 `tags` 中明确列出的 service；没有列出的 service 继续使用 compose.yaml 里的镜像。
- **不会改写** `compose.yaml` / `.env`；只生成本次部署的临时 Compose override。
- 一次可以只改一个 service，也可以同时改多个 service。
- 部署成功后 `deployments.image_digests` 记录实际 RepoDigest。
- 回滚使用历史 deployment 的 digest override，不依赖可变 tag。
- 这是“一次性部署”的镜像选择；下一次普通部署仍以 compose.yaml 为准。如果希望永久改 tag，请用 `PUT /stacks/{id}` 更新 compose。

多 service 只改一个：

```json
{"tags":{"web":"sha-abc123"}}
```

同时改两个：

```json
{"tags":{
  "web":"sha-abc123",
  "worker":"sha-def456"
}}
```

`tags` 的 key 必须是 `GET /stacks/{id}/services` 返回的 service 名。生产建议使用不可变 tag；如果 compose 中的 image 带 digest，也可以传 `sha256:...`（服务端会生成 `repo@sha256:...`）。

### 3.4 如果要修改 compose.yaml

`POST /deploy` 不接收 compose 文本。需要改文件时，先走 Stack 更新接口：

```bash
curl -fsS -X PUT "$BASE/stacks/1" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"compose":"services:\n  web:\n    image: ghcr.io/acme/web:sha-abc123\n    ports:\n      - \"3000:3000\"\n"}'

curl -fsS -X POST "$BASE/stacks/1/deploy" \
  -H "Authorization: Bearer $TOKEN" \
  -H "Idempotency-Key: deploy-demo-${GITHUB_SHA}"
```

`PUT /stacks/{id}` 会生成 `manual_edit` 修订；`POST /deploy` 会生成 `pre_deploy` 修订。推荐 CI 只改镜像 tag，复杂 compose 变更走 Git/配置管理或后台编辑。

### 3.5 GitHub Actions 示例

```yaml
name: deploy
on:
  push:
    branches: [main]

jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - name: Build and push
        run: |
          docker build -t ghcr.io/acme/web:${GITHUB_SHA} .
          echo "${{ secrets.GITHUB_TOKEN }}" | docker login ghcr.io -u "${{ github.actor }}" --password-stdin
          docker push ghcr.io/acme/web:${GITHUB_SHA}
      - name: Deploy only this service
        env:
          DOCO_BASE: https://ops.example.com/api/v1
          DOCO_TOKEN: ${{ secrets.DOCO_TOKEN }}
        run: |
          curl -fsS -X POST "$DOCO_BASE/stacks/1/deploy" \
            -H "Authorization: Bearer $DOCO_TOKEN" \
            -H 'Content-Type: application/json' \
            -H "Idempotency-Key: deploy-web-${GITHUB_SHA}" \
            -d "{\"tags\":{\"web\":\"${GITHUB_SHA}\"}}"
```

- `DOCO_TOKEN` 存 GitHub Actions Secret，不要写入 workflow。
- `Idempotency-Key` 建议包含 Stack、service 和 commit SHA；同一 key 重试不会重复部署。
- 如果 Stack 有多个 service，只把需要更新的 service 放进 `tags`。

### 3.6 响应与失败

```json
{
  "deployment": {
    "id": 12,
    "status": "succeeded",
    "image_digests": "{\"web\":\"ghcr.io/acme/web@sha256:...\"}",
    "started_at": "...",
    "finished_at": "..."
  }
}
```

- `202` 表示已受理并执行完成；失败时 `status=failed`，`error` 有原因。
- API/CI 触发且 Stack 开启自动回滚时，失败会尝试回滚到最近成功 deployment。
- `Idempotency-Key` 会落库 24 小时；相同 key 重试会返回原 deployment，不会重复创建容器。

### 3.7 回滚

```bash
curl -fsS -X POST "$BASE/stacks/1/rollback" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"deployment_id": 9}'
```

- 目标必须是该 Stack 的 `succeeded` 或 `rolled_back` deployment。
- 使用目标修订快照和该次 RepoDigest 还原；不会递归回滚。
- 响应 `202`，新 deployment 带 `rollback_of=9`。
- 回滚前会保存当前 `pre_rollback` 修订快照。

### 3.8 查看历史与修订差异

```bash
curl -fsS "$BASE/stacks/1/revisions?limit=20" -H "Authorization: Bearer $TOKEN"
curl -fsS "$BASE/stacks/1/deployments?limit=30" -H "Authorization: Bearer $TOKEN"
curl -fsS "$BASE/stacks/1/revisions/12/diff" -H "Authorization: Bearer $TOKEN"
```

更新应用设置支持 `auto_rollback` 和 `deploy_timeout_seconds`（10–86400，默认 600）。部署超时后历史记录为失败，不再永久停留在 running。

`revisions/{revision}/diff` 返回该修订快照与**当前** compose/.env 的 unified diff；`.env` 值脱敏。

历史页 deployment 的“查看变更”使用：

```bash
curl -fsS "$BASE/stacks/1/deployments/9/diff" -H "Authorization: Bearer $TOKEN"
```

普通部署比较“上一个成功部署的 revision”与“本次部署的 revision”；回滚比较“回滚前 `pre_*` 快照”与“回滚目标 revision”。这样回滚记录会显示回滚前后差异，而不是拿回滚后的文件和当前文件比较。

### 3.7 部署取消

```bash
curl -fsS -X POST "$BASE/stacks/1/deployments/14/cancel" \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "X-CSRF-Token: $CSRF"
```

部署记录新增 `stage`（准备、拉取/启动、等待健康、完成）和 `cancel_requested`。

### 3.8 service 级操作

```bash
curl -fsS -X POST "$BASE/stacks/1/services/web/restart" -H "Authorization: Bearer $ADMIN_TOKEN"
curl -fsS -X POST "$BASE/stacks/1/services/web/stop" -H "Authorization: Bearer $ADMIN_TOKEN"
curl -fsS -X POST "$BASE/stacks/1/services/web/scale" -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H 'Content-Type: application/json' -d '{"replicas":2}'
```

### 3.9 备份与证书私钥

```bash
curl -fsS -X POST "$BASE/system/backup/export" \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"password":"current","totp_code":"123456","passphrase":"at-least-12-chars"}' \
  -o docompose-backup.tar.gz.age

curl -fsS -X POST "$BASE/certificates/1/export" \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"password":"current","totp_code":"123456","passphrase":"zip-pass"}' \
  -o certificate-1-private.zip
```

备份必须启用 TOTP；归档使用口令加密。证书私钥仅生成 AES-256 ZIP，不通过普通查看接口返回。还原命令：

```bash
docompose restore --archive /path/backup.tar.gz.age --root /opt/docompose
```

### 3.9 停止/启动

```bash
curl -fsS -X POST "$BASE/stacks/1/stop"  -H "Authorization: Bearer $TOKEN"
curl -fsS -X POST "$BASE/stacks/1/start" -H "Authorization: Bearer $TOKEN"
```

## 4. 站点

```bash
curl -fsS "$BASE/sites" -H "Authorization: Bearer $TOKEN"
```

站点上游已结构化为 `upstream_type=service` + `stack_id/service_name/service_port`，或 `upstream_type=host` + `upstream=host:port`。站点选项包含 `tls_mode`、`http_redirect`、`hsts`、`www_redirect`、`streaming`、超时、请求体、压缩和安全头。

### 泛域名站点

```json
{
  "name": "wild-example",
  "kind": "wildcard",
  "primary_domain": "*.example.com",
  "aliases": [],
  "upstream_type": "service",
  "stack_id": 1,
  "service_name": "web",
  "service_port": 80
}
```

规则：

- wildcard 默认只匹配一个 DNS label：`*.test.zhuli.net` 匹配 `foo.test.zhuli.net`，不匹配 `test.zhuli.net` 或 `a.b.test.zhuli.net`；可在 aliases 中传根域 `test.zhuli.net` 以同时包含根域。
- 一个根域只能有一个 wildcard site；同一 Stack/service 可以被多个 site 复用。
- 精确域名 site 优先于 wildcard；精确 `www.example.com` 可以覆盖 `*.example.com`。
- wildcard site 的 aliases 只能为空或只包含该根域；其他别名会被拒绝。
- wildcard 证书由 `certificate-jobs` 自动签发，或手动上传到证书池。

### 手动证书

```bash
curl -fsS "$BASE/certificates" -H "Authorization: Bearer $ADMIN_TOKEN"
curl -fsS -X PATCH "$BASE/certificates/1" \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"new-name"}'
curl -fsS "$BASE/certificates/1/pem" -H "Authorization: Bearer $ADMIN_TOKEN"
curl -fsS "$BASE/certificates/1/pem?download=1" -H "Authorization: Bearer $ADMIN_TOKEN" -o cert.pem
```

- `PATCH` 只改显示名称，不改变指纹、SAN 或 Caddy 配置。
- `/pem` 只返回公钥证书链；私钥永不通过 API/UI 返回。
- 页面只列出 Docompose 管理的证书（手动上传、API 上传、自动 lego）；Caddy 自己申请和缓存的自签证书不在该列表。

## 5. 自动泛域名证书任务

Docompose 内建调度器，通过 Docker SDK 运行官方 `goacme/lego` 镜像。DNS 凭据使用 `APP_SECRET_KEY` 派生的 AES-256-GCM 加密存 SQLite；API/UI 不回显。

```bash
curl -fsS -X POST "$BASE/certificate-jobs" \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{
    "name": "wild-example",
    "root_domain": "example.com",
    "provider": "alidns",
    "email": "ops@your-domain.com",
    "enabled": true,
    "renew_before_days": 30,
    "credentials": {
      "access_key_id": "...",
      "access_key_secret": "..."
    }
  }'
```

Provider 凭据字段：

| provider | credentials |
|---|---|
| `alidns` | `access_key_id`, `access_key_secret`, 可选 `security_token` |
| `tencentcloud` | `secret_id`, `secret_key`；子用户需 `QcloudDNSPodFullAccess` 或该域名的 DNSPod CAM 读写权限 |
| `cloudflare` | `api_token` |
| `godaddy` | `api_key`, `api_secret` |

### 任务列表 / 编辑 / 手动触发 / 删除

```bash
curl -fsS "$BASE/certificate-jobs" -H "Authorization: Bearer $ADMIN_TOKEN"
curl -fsS -X PUT "$BASE/certificate-jobs/1" \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"new-name","root_domain":"example.com","provider":"alidns","email":"ops@example.com","enabled":true,"renew_before_days":30}'
```

curl -fsS -X POST "$BASE/certificate-jobs/1/run" -H "Authorization: Bearer $ADMIN_TOKEN"
curl -fsS -X DELETE "$BASE/certificate-jobs/1" -H "Authorization: Bearer $ADMIN_TOKEN"
```

列表里的 `credentials_configured=true` 只表示已保存凭据，不会返回凭据内容。`last_status` 为 `pending` / `succeeded` / `failed`；`next_run_at` 是下一次调度时间。

首次任务执行 `lego run`，已存在本地输出时执行 `lego renew --days N`。成功后写入证书池并更新 Caddy 配置；Caddy 仍是官方镜像，不需要 DNS 插件。

> wildcard 证书只覆盖一个 DNS label；如果要多级子域，必须使用 on-demand 或多张 wildcard，当前不在本接口范围内。
>
> Docompose 为 lego 设置 provider 的 propagation timeout 为 300 秒（默认 60 秒），减少 DNSPod 等 provider 传播延迟造成的 NXDOMAIN。
>
> 腾讯云常见失败 `AuthFailure.UnauthorizedOperation / dnspod:DescribeDomainList` 表示 SecretId 所属子用户没有 DNSPod 权限；请按 [腾讯云 DNSPod CAM 文档](https://www.tencentcloud.com/document/product/1295/76991) 授权，或直接在 DNSPod 域名权限管理中给该子账号授予读写权限。

## 6. Webhook 事件

Webhook 设置：`GET/PUT /api/v1/alerts`；测试：`POST /api/v1/alerts/test`。

| 事件 | 说明 |
|---|---|
| `deploy.succeeded` | 部署成功 |
| `deploy.failed` | 部署失败 |
| `rollback.succeeded` | 回滚成功 |
| `rollback.failed` | 回滚失败 |
| `container.unhealthy` | 容器 unhealthy |
| `caddy.cert_failed` | Caddy 证书失败（尽力检测） |
| `caddy.push_failed` | Caddy 配置推送失败 |
| `certificate.expiring` | 证书池中的证书（手动/API/lego）：30/7/1 天和过期各触发一次 |

HMAC 签名头：`X-Docompose-Signature`。去重键包含 `target/event_type/dedupe_key`。

## 7. 错误码

| HTTP | code | 说明 |
|---|---|---|
| 401 | `unauthorized` | 未登录、Token 无效/过期/已暂停 |
| 403 | `forbidden` | 角色不足或 Token scope 不覆盖该 Stack |
| 404 | `stack_not_found` / `token_not_found` | 资源不存在 |
| 409 | `conflict` / `no_rollback` | 冲突或目标 deployment 不可回滚 |
| 501 | `engine_unavailable` | Docker 部署引擎不可用；编辑文件/快照仍可用 |
| 429 | `rate_limited` | 触发限流 |
