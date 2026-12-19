# 构建与发布

GitHub Actions workflow：[`.github/workflows/ci.yml`](../.github/workflows/ci.yml)。

## 触发

| 事件 | 行为 |
|---|---|
| Pull Request | 测试、vet、前端构建；不构建二进制和镜像 |
| push `main` | 测试、vet、前端构建；不构建二进制和镜像 |
| push `v*` tag | 测试后构建二进制，创建/更新 GitHub Release 二进制资产；Runner 构建 ACR 镜像并发布 latest.json |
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
- Runner 使用 `GITHUB_RELEASE_TOKEN` 创建/更新 Release 并写入 `latest.json`。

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
2. Build Runner 从 tag 构建 ACR 镜像，推送 `:<tag>`；如果配置了 `GITHUB_RELEASE_TOKEN`，创建/更新 GitHub Release 并写入包含 image_digest 的 `latest.json`；未配置时跳过 metadata，最后由 GitHub Actions 写入不含 digest 的 fallback `latest.json`；
3. GitHub Actions 不构建 GHCR 镜像；Runner 配置 token 后由 Runner 写 `latest.json`，否则 Actions 写 fallback metadata。

Runner 的 `GITHUB_RELEASE_TOKEN` 使用 fine-grained PAT，至少 Repository contents: Read and write；优先只给它当前仓库的 Contents 权限。未配置 token 时 tag 构建仍会成功并更新 ACR `latest`，但 Release 中没有 digest 字段。
