# 宿主机升级

Docompose 自升级采用**宿主机 Shell 脚本**，不维护 Go helper 镜像。脚本在 Docompose 容器之外执行，因此可以停止并替换自身容器。

## 适用前提

- 生产部署使用 release 镜像，而不是本地源码 `build:`；
- 生产目录为 `/data/docompose`，其中包含 `compose.yaml`、`.env`、`data/`、`stacks/`、`caddy/`；
- `compose.yaml` 由仓库根 `compose.release.yaml` 复制而来，`docompose` 服务使用：

```yaml
image: ${DOCOMPOSE_IMAGE:?set DOCOMPOSE_IMAGE}
```

- 目标镜像位于允许的阿里云 ACR 仓库，并已完成宿主机 `docker login`；
- 最新版本记录在 GitHub 的 `release-meta` 分支；Runner 使用 Deploy Key 写入 `latest.json`，包含 image_digest；
- ACR 中存在 `jenvan/alpine:3.22`，Go Builder 以它作为运行时基础镜像（Docompose 需要 root 与 wget）；
- 只使用不可变发布 tag，不使用 `latest`；
- 宿主机可执行 `docker compose`、`curl`、`flock`、`python3`。

`DOCOMPOSE_IMAGE` 可在 `.env` 中配置；升级脚本执行时会显式覆盖目标镜像。

## 安装

在仓库根目录执行：

```bash
sudo scripts/install-docompose-upgrade.sh
```

安装内容：

```text
/usr/local/sbin/docompose-upgrade
/etc/systemd/system/docompose-upgrade.path
/etc/systemd/system/docompose-upgrade.service
/etc/default/docompose-upgrade
```

默认路径：

```text
DOCOMPOSE_ROOT=/data/docompose
DOCOMPOSE_SRC=/data/docompose
DOCOMPOSE_IMAGE_REPO=crpi-mvl2ekt92j8iofou.cn-shenzhen.personal.cr.aliyuncs.com/jenvan/docompose
```

可通过 `/etc/default/docompose-upgrade` 覆盖。

其他服务器可查询：

```text
https://raw.githubusercontent.com/jenvan/docompose/release-meta/latest.json

Docompose 后端优先通过 GitHub Contents API 读取该分支文件，再回退 raw、旧 Release asset 和 GitHub Release API（部分网络访问 raw 可能被重置）。
```

## 手动升级

```bash
sudo /usr/local/sbin/docompose-upgrade apply v0.2.60
# 或
sudo /usr/local/sbin/docompose-upgrade apply crpi-mvl2ekt92j8iofou.cn-shenzhen.personal.cr.aliyuncs.com/jenvan/docompose:v0.2.60
```

处理流程：

```text
检查升级锁和运行中的部署
保存旧镜像到本地 rollback tag
拉取目标镜像
停止旧 Docompose
复制 data/ 备份
用目标镜像启动 Docompose
等待 /healthz
成功：记录 succeeded
失败：恢复 data/，启动旧镜像，恢复健康
```

升级期间管理后台会短暂不可用；旧容器停止后不再有写操作。升级成功后会更新 `DOCOMPOSE_IMAGE`，回滚成功后恢复旧镜像，后续手动执行 `docker compose` 时不会退回旧版本。

## 回滚与恢复

```bash
sudo /usr/local/sbin/docompose-upgrade rollback
sudo /usr/local/sbin/docompose-upgrade recover
sudo /usr/local/sbin/docompose-upgrade status
```

- `rollback` 默认使用最近一次升级记录；
- `recover` 是明确的宿主机恢复入口，不依赖 Docompose 或 Caddy；
- 备份位于 `/data/docompose/upgrade/<upgrade-id>/data`；
- 旧镜像保留在本地 `docompose-rollback-<upgrade-id>`。

如果自动回滚也失败，脚本会把 manifest 状态标记为 `recovery_required`，保留旧镜像、旧数据和 manifest；此时直接在宿主机执行 `recover` 或手工恢复。

## 管理端按钮

系统设置 → 软件升级同时展示：

- 常规 Compose 升级命令（手动、无自动备份/回滚）；
- systemd 服务升级表单：填写目标 `v*` 版本、当前密码和 TOTP，提交后写入同一 request 文件；
- `release-meta` 分支的 `latest.json` 最新版本链接。

按钮只写 request 文件，不在浏览器或 Docompose 容器内执行升级；实际替换仍由宿主机 systemd + shell 脚本完成。安装脚本会写入 `upgrade/capabilities` 标记；管理端在其不存在时禁用按钮并提示先安装 systemd 单元。

## systemd 请求方式

systemd path 监听：

```text
/data/docompose/data/.upgrade-request
```

请求文件中只写一行目标镜像或版本，例如：

```bash
echo v0.2.60 | sudo tee /data/docompose/data/.upgrade-request
```

systemd 会执行同一套宿主机升级脚本。后续 Docompose 管理端可以只负责写 request，不需要把 Docker Socket 或 shell 暴露给浏览器。

该文件当前只应由 root 或受控管理端写入；脚本会再次校验目标是否属于允许的镜像仓库。

## 约束

- 不做无人值守自动升级；
- 不启动两个 Docompose 共用同一个 `data/`；
- 不通过两个域名做共享 SQLite 的蓝绿切换；
- 升级只替换 Docompose 镜像，不重建 Caddy、业务 Stack 或 Runner Stack；
- helper 不挂 Docker Socket；Docker Socket 仍由宿主机脚本使用。
