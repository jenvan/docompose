# Docompose

单机 Compose 管理面板：单个 Go 二进制 + 内嵌 Vue SPA，与 Caddy 在同一个 Compose 中启动。业务 Stack 的 `compose.yaml` / `.env` 落盘为真实来源，SQLite 只保存元数据、站点、Token、证书和部署历史。

## 文档

- [项目规则](AGENTS.md)
- [需求 PRD](docs/PRD.md)
- [架构 TAD](docs/TAD.md)
- [变更记录](docs/CHANGELOG.md)
- [API 文档（CI）](docs/API.md)
- [自动泛域名证书](docs/API.md#5-自动泛域名证书任务)
- [二期规划](docs/ROADMAP.md)
- [构建与发布](docs/RELEASE.md)
- [零配置启动](docs/STANDALONE.md)

## 快速启动

```bash
cp .env.example .env
# 编辑 .env：DOCOMPOSE_ROOT、APP_SECRET_KEY、DOCOMPOSE_ADMIN_PASSWORD、DOCOMPOSE_PANEL_HOST、CADDY_IMAGE
set -a; . ./.env; set +a
mkdir -p "$DOCOMPOSE_ROOT"/{stacks,data,caddy/{data,config,admin,certs}}
docker compose up -d --build
```

管理面通过 `https://$DOCOMPOSE_PANEL_HOST` 访问；本机 `127.0.0.1:8080` 仅作为 SSH 隧道/VPN break-glass。首次启动使用 `.env` 中的管理员密码，之后该变量被忽略。

自动泛域名证书使用官方 `goacme/lego` 镜像（`DOCOMPOSE_LEGO_IMAGE`，默认固定 digest `goacme/lego@sha256:01d6d764dec61ca9d39f43320657c5652106e9d9f326bde6d402c4853451a40b`），不需要自定义 Caddy 镜像。运行数据都在 `$DOCOMPOSE_ROOT` 子目录：`data/`（SQLite/快照）、`stacks/`（业务文件）、`caddy/`（data/config/admin/certs）。`.env` / `config.yaml` 是部署配置，与 `compose.yaml` 同目录，不属于运行数据目录，也不会打包进镜像。

## 本地开发

```bash
pnpm --dir web install
pnpm --dir web dev
# 另一个终端
export APP_SECRET_KEY="$(openssl rand -base64 48)"
export DOCOMPOSE_DATA_DIR=/tmp/docompose/data
export DOCOMPOSE_STACKS_ROOT=/tmp/docompose/stacks
export DOCOMPOSE_CERTS_DIR=/tmp/docompose/certs
export CADDY_ADMIN_SOCKET=/tmp/docompose/caddy.sock
export DOCOMPOSE_ADMIN_PASSWORD=admin-pass-123
go run ./cmd/docompose --web-dev
```

前端构建产物嵌入 Go：

```bash
pnpm --dir web build
go build ./cmd/docompose
```

### 本地容器运行时（Kiri）

Kiri 提供兼容 Docker Engine API 的本地 socket；设置 `DOCKER_HOST` 即可：

```bash
export DOCKER_HOST="unix://$HOME/.kiri/run/docker.sock"
go run ./cmd/docompose
```

Kiri 的镜像拉取需要网络；如果 Docker Hub 不可达，可在 Kiri Settings → Network 配置代理。

## 零配置体验

只有一个 compose 文件、不需要 `.env` 的测试方式见 [零配置启动](docs/STANDALONE.md)。

## CI 与发布

GitHub Actions 构建 macOS arm64、Linux amd64 两个二进制、`.sha256` 和 Linux amd64/arm64 多架构 GHCR 镜像；`v*` tag 自动创建 GitHub Release。

- workflow：[`.github/workflows/ci.yml`](.github/workflows/ci.yml)
- 详细说明：[构建与发布](docs/RELEASE.md)

## 测试

```bash
go test ./...
go test -race ./...
go vet ./...
pnpm --dir web build
```

Docker 不可用时，Stack 部署接口返回 `engine_unavailable`；其余配置、站点、证书解析、Caddy 配置、Webhook 和 API 可以本地测试。
