# 零配置启动（测试/体验）

用于快速体验：只需要一个 compose 文件，不准备 `.env`、不准备源码或 Dockerfile。

```bash
mkdir docompose-test
cd docompose-test
curl -fsSLO https://raw.githubusercontent.com/jenvan/docompose/main/compose.standalone.yaml
docker compose -f compose.standalone.yaml up
```

`compose.standalone.yaml` 使用发布镜像：

```text
crpi-mvl2ekt92j8iofou.cn-shenzhen.personal.cr.aliyuncs.com/jenvan/docompose:latest
```

数据目录默认是 compose 文件所在目录：

```text
data/
stacks/
caddy/
```

## 首次启动

- 自动生成并持久化 `data/.app_secret`；
- 首次启动随机生成管理员密码；
- 密码只打印一次到启动输出：

```text
========================================
首次启动，管理员已创建
username: admin
password: xxxxxxxx
请登录后立即修改密码
========================================
```

前台运行 `docker compose up` 可在日志中看到；后台运行：

```bash
docker compose -f compose.standalone.yaml logs docompose
```

后续重启不会重置密码。

访问：

```text
http://127.0.0.1:8080
```

首次没有管理域名，可登录后在“系统设置 → 入口与 Caddy”绑定。

## 注意

- `latest` 只建议用于测试；生产请固定 tag/digest。
- 必须在 compose 文件所在目录执行，`PWD` 用于让宿主机 Stack 路径在容器内外一致。
- 无 `.env` 时 Caddy 默认使用 `caddy:2.10.0-alpine` pinned digest。
- 绑定管理域名后，Caddy 自动为该域名申请 HTTPS 证书；失败时仍可用 `127.0.0.1:8080`。

## TOTP 重置

丢失 TOTP 设备且无法停用时，在 `.env` 增加：

```env
DOCOMPOSE_ADMIN_RESET=1
DOCOMPOSE_ADMIN_PASSWORD=NewPassword
```

重启一次即可清除 TOTP、撤销会话，并可选更新密码；启动后删除变量，避免下次重启再次重置。
