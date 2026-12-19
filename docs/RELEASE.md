# 构建与发布

GitHub Actions workflow：[`.github/workflows/ci.yml`](../.github/workflows/ci.yml)。

## 触发

| 事件 | 行为 |
|---|---|
| Pull Request | 测试、vet、前端构建；不构建二进制和镜像 |
| push `main` | 测试、vet、前端构建；不构建二进制和镜像 |
| push `v*` tag | 测试后构建二进制，创建/更新 GitHub Release 二进制资产；Runner 构建 ACR 镜像并更新 `release-meta` 分支 |
| `workflow_dispatch` | 手动执行测试；非 tag 不构建二进制和镜像 |

## 构建产物

- `docompose-darwin-arm64`（macOS Apple Silicon，macOS runner 原生/CGO 构建）
- `docompose-linux-amd64`（Linux x86_64，CGO-free）
- 每个二进制附 `.sha256`
容器镜像只由 Runner 构建并推送到阿里云 ACR；GitHub Actions 不再构建 GHCR 镜像。

```text
crpi-mvl2ekt92j8iofou.cn-shenzhen.personal.cr.aliyuncs.com/jenvan/docompose:<tag>
```

版本通过 Go ldflags 写入 `main.version`；tag 为 tag 名，分支为 `dev-<sha7>`。

## 权限与设置

workflow 使用 `GITHUB_TOKEN`：

- `contents: write`：tag 时创建/更新 Release 的二进制资产。

Fork PR 的 token 无写权限。GitHub Actions 不作为生产镜像或版本元数据的权威来源。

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

生产使用宿主机 Shell 脚本 + systemd path，不依赖 GitHub Actions 构建生产镜像。脚本、回滚和管理端按钮说明见 [宿主机升级](UPGRADE.md)。

## 发布流程

```bash
git tag v0.1.0
git push origin v0.1.0
```

tag 推送会触发：

1. GitHub Actions 尝试构建 macOS arm64/Linux amd64 二进制并创建/更新 GitHub Release 的二进制资产；
2. Build Runner 从 tag 构建 ACR 镜像，推送 `:<tag>`，然后使用仓库 Deploy Key 将 `latest.json` 提交到 `release-meta` 分支，最后更新 `latest` tag；
3. GitHub Actions 不构建 GHCR 镜像，也不写 `latest.json`。

公网版本记录：

```text
https://raw.githubusercontent.com/jenvan/docompose/release-meta/latest.json
```

内容包含 version、ACR image、image_digest、source_commit、release_url。该方案不需要 GitHub API token；Runner 使用已有的读写 Deploy Key 推送元数据分支。Docompose 后端读取时优先使用 GitHub Contents API（raw 访问在某些网络会重置），再回退 raw 和旧 Release 数据。

`release-meta` 分支更新会产生 push webhook，`build-docompose` 的触发过滤应设置为 `v*`，避免再次构建。
