# 构建与发布

GitHub Actions workflow：[`.github/workflows/ci.yml`](../.github/workflows/ci.yml)。

## 触发

| 事件 | 行为 |
|---|---|
| Pull Request | 测试、vet、前端构建；构建二进制和镜像但不推送 |
| push `main` | 同上；推送 GHCR `latest`、`main`、`sha-*` 镜像 |
| push `v*` tag | 同上；推送版本镜像，创建/更新 GitHub Release 并上传二进制 |
| `workflow_dispatch` | 手动执行完整构建 |

## 构建产物

- `docompose-linux-amd64`
- `docompose-linux-arm64`
- 每个二进制附 `.sha256`
- 容器镜像：`ghcr.io/<owner>/<repo>`

镜像支持：

```text
linux/amd64
linux/arm64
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
docker build --build-arg VERSION=dev-local -t docompose:dev .
```

## 发布流程

```bash
git tag v0.1.0
git push origin v0.1.0
```

workflow 会生成双架构二进制、双架构镜像和 GitHub Release。
