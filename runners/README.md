# Docompose Runners

两个独立 Runner，供 Docompose 自动化 Webhook 使用：

- `go-builder`：用 `ko` 构建 Go 镜像并推送阿里云 ACR，不执行 `docker build`，不挂 Docker Socket。
- `deploy-runner`：拉取代码，按项目自动执行 Composer / pnpm / npm / uv 构建，代码更新后由 Docompose 重启目标 service。

## 运行时基础镜像

Go 构建使用 ACR 中的 Alpine 作为运行时基础镜像：

```text
<ALIYUN_REGISTRY>/<ALIYUN_NAMESPACE>/alpine:3.22
```

原因：Docompose 运行需要 root 访问 Docker Socket，并且 compose healthcheck 需要 `wget`；ko 默认的 distroless 基础镜像不能满足。需要提前把该基础镜像推送到 ACR。

## 构建镜像

`compose.build.yaml` 只使用 Dockerfile 构建，生成镜像：

```text
docompose-runners-go-builder:latest
docompose-runners-deploy-runner:latest
```

```bash
cd runners
docker compose -f compose.build.yaml build
```

服务端 Stack 目录只保留运行用的 `compose.yaml` 和 `runner.env`，不再包含 Dockerfile 和构建文件。

## 准备

运行 Stack 使用 `compose.yaml` 中的已构建镜像，不再带 `build:`：

```bash
cp runner.env.example runner.env
chmod 600 runner.env
```

部署到 Docompose 时，把整个 `runners/` 目录放到 `${DOCOMPOSE_ROOT}/stacks/docompose-runners`。

`runner.env` 支持：

- `GIT_SSH_KEY_B64`：base64 编码的 SSH 私钥，可访问该账号下仓库；
- 或 `REPO_URL` + `GIT_USERNAME` + `GIT_TOKEN`；
- `ALIYUN_REGISTRY`、`ALIYUN_NAMESPACE`、`ALIYUN_USERNAME`、`ALIYUN_PASSWORD`。

代码根目录默认 `/data/code`，容器内为 `/workspace`：

```bash
CODE_ROOT=/data/code docker compose up -d
```

## Runner 配置

### go-builder

固定脚本：

```text
/usr/local/bin/build.sh
```

Webhook 配置参数：

| 参数 | 说明 | 示例 |
|---|---|---|
| `APP_NAME` | 代码目录名，自动拼接 `/workspace` | `docompose` |
| `REPO` | GitHub/GitLab 仓库全名 | `jenvan/docompose` |
| `BRANCH` | 分支 | `main` |
| `IMAGE_NAME` | ACR 仓库名 | `docompose` |
| `TAG` | 镜像 tag，可选 | `main-abc1234` |
| `BUILD_PACKAGE` | Go 包路径，可选 | `./cmd/docompose` |

`REPO_URL` 也可通过 Webhook 参数覆盖。

### deploy-runner

固定脚本：

```text
/usr/local/bin/deploy.sh
```

Webhook 配置参数：

| 参数 | 说明 | 示例 |
|---|---|---|
| `APP_NAME` | 代码目录名，自动拼接 `/workspace` | `docompose` |
| `REPO` | 仓库全名 | `jenvan/docompose` |
| `BRANCH` | 分支 | `main` |
| `BUILD_CMD` | 自定义构建命令，可选 | `pnpm install && pnpm build` |

未提供 `BUILD_CMD` 时按 `composer.json`、`pnpm-lock.yaml`、`package.json`、`pyproject.toml`、`requirements.txt` 自动检测。

## Git 凭证

账号级 SSH key 可以放进 `runner.env`，但风险是该 key 能访问账号下所有仓库。生产更推荐：

- 每个仓库使用只读 Deploy Key；
- 把 Deploy Key 作为 Webhook 的配置参数 `GIT_SSH_KEY_B64`；
- 或使用只读、单仓库范围的 HTTPS token。

Webhook 参数同样会进入执行进程环境，仍应限制 admin 权限。

## 缓存

`go-builder` 使用两个 named volume：

- `/root/.cache/go-build`：Go 编译缓存；
- `/go/pkg/mod`：Go module 缓存。

`ko` 没有 Docker layer cache，但会复用 Go 缓存。缓存通常不需要每次清理；建议按磁盘阈值或每月执行：

```bash
docker run --rm -v docompose-runners_go-build-cache:/cache alpine sh -c 'rm -rf /cache/*'
```

不要在每次构建后清空，否则构建会明显变慢。


## 发布 Docompose GitHub Release

当 push 事件为 `v*` tag、仓库为 `jenvan/docompose` 时，Go Builder 会：

1. 构建并推送 ACR 的版本 tag 镜像；
2. 创建或更新 GitHub Release；
3. 上传 `latest.json`（含 version、image、image_digest、source_commit、release_url）；
4. 最后更新 ACR 的 `latest` tag。

Runner 环境配置 `GITHUB_RELEASE_TOKEN` 后发布 metadata；这是 fine-grained PAT，至少授予当前仓库 Repository contents: Read and write。未配置时跳过 metadata，由 GitHub Actions 生成不带 digest 的 fallback latest.json。该 token 不写入日志，也不放在仓库中。

其他仓库保持“只构建镜像”，不会发布 GitHub Release。
