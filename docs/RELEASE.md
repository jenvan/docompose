# 构建与发布

GitHub Actions workflow：[`.github/workflows/ci.yml`](../.github/workflows/ci.yml)。

## 触发

| 事件 | 行为 |
|---|---|
| Pull Request | 测试、vet、前端构建；不构建二进制和镜像 |
| push `main` | 测试、vet、前端构建；不构建二进制和镜像 |
| push `v*` tag | 测试后构建二进制和镜像，推送版本镜像，创建/更新 GitHub Release |
| `workflow_dispatch` | 手动执行测试；非 tag 不构建二进制和镜像 |

## 构建产物

- `docompose-darwin-arm64`（macOS Apple Silicon，macOS runner 原生/CGO 构建）
- `docompose-linux-amd64`（Linux x86_64，CGO-free）
- 每个二进制附 `.sha256`
- 容器镜像：`ghcr.io/<owner>/<repo>`

Tag 构建会推送版本 tag、`sha-*` 和 `latest` 镜像；分支提交不推送镜像。

镜像支持：

```text
linux/amd64   # Linux x86_64 服务器
linux/arm64   # macOS Apple Silicon 上的 Docker Desktop
```

版本通过 Go ldflags 写入 `main.version`；tag 为 tag 名，分支为 `dev-<sha7>`。

## 权限与设置

workflow 使用 `GITHUB_TOKEN`：

- `packages: write`：推送 GHCR。
- `contents: write`：tag 时创建 Release。

GHCR 包默认跟随仓库可见性；如需要公开镜像，在 GitHub Package 设置中调整可见性。Fork PR 的 token 无写权限，workflow 会在 PR 上只构建不推送。

## 本地等价命令

```bash
pnpm --dir web install --frozen-lockfile
pnpm --dir web build
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.version=dev-local" -o /tmp/docompose-linux-amd64 ./cmd/docompose
# macOS arm64 需要在 macOS 上构建（Compose 依赖包含 fsevents CGO 包）
CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w -X main.version=dev-local" -o /tmp/docompose-darwin-arm64 ./cmd/docompose
docker build --build-arg VERSION=dev-local -t docompose:dev .
```

## 零配置体验

新增 `compose.standalone.yaml`，使用发布镜像 `latest` 和相对目录，首次启动自动生成 secret/管理员密码。详见 [零配置启动](STANDALONE.md)。

## 系统自身升级

当前使用外部 Compose 升级（A 方案），不在面板内替换自身容器：

```bash
cd /path/to/docompose   # 包含 compose.yaml 的目录
DOCOMPOSE_VERSION=v0.1.0 docker compose build --pull docompose
docker compose up -d --no-deps docompose
```

如果部署改为拉取 GHCR 镜像，可把前两行替换为：

```bash
docker compose pull docompose
docker compose up -d --no-deps docompose
```

面板的“系统设置 → 软件升级”提供宿主机升级脚本命令和复制按钮；脚本与回滚流程见 [宿主机升级](UPGRADE.md)。

面板内自升级（helper 容器、目标 tag、SQLite 备份、健康检查和失败回滚）列为二期 **P2-23 / B-lite**；当前不做，避免自身容器替换和数据库迁移失败风险。

## 发布流程

```bash
git tag v0.1.0
git push origin v0.1.0
```

workflow 会生成 macOS arm64/Linux amd64 两个二进制、Linux amd64/arm64 双架构镜像和 GitHub Release；Release 附带 `latest.json`，记录版本号、ACR 镜像 tag、source commit 和 Release URL。ACR 镜像需由 Build Runner 以同一版本 tag 构建。
