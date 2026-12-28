# 高级部署：`docker run`

[English](docker-run.md) · 简体中文 · [返回 README](../../README.zh.md)

建议优先使用 [Docker Compose](guide.zh.md#docker-compose)。以下 `docker run` 示例使用同一个 Go 镜像，入口是 `/app/bin/scrcpygate`，默认命令是 `serve`。启动服务时不需要覆盖这两项。Python 供独立的 OnePush 通知进程使用，不再运行网关。

> [!NOTE]
> 走这条路意味着升级、开机自启与回滚都要你自己负责。Compose 只是一份小文件，却免费给你
> `up -d`、`pull`、`logs -f` 和 `restart: unless-stopped` —— 除非有硬性限制，否则建议用 Compose。

## 1. 选择镜像

请从 `ReDawnGate` 分支源码构建，不要用上游镜像代替。原生 ARM64 环境仍待验证。已有站点请先看[升级已有网关](guide.zh.md#升级已有网关)和[生命周期与升级](#5-生命周期与升级)。

```sh
git clone --branch ReDawnGate --single-branch https://github.com/ReDawn2020/ScrcpyGate.git
cd ScrcpyGate
IMAGE=scrcpygate:local
docker build -t "$IMAGE" .
docker run --rm "$IMAGE" version
```

请在同一个 Shell 中执行后续命令，以保留 `IMAGE` 的选择。

## 2. 准备数据目录

**全新安装**时，按镜像实际的运行用户和组创建可写的数据目录：

```sh
app_uid=$(docker run --rm --entrypoint id "$IMAGE" -u)
app_gid=$(docker run --rm --entrypoint id "$IMAGE" -g)
sudo install -d -m 700 -o "$app_uid" -g "$app_gid" ./data
```

按下方**任一**网络模式启动后，打开[登录页](http://127.0.0.1:5000/login)。`ReDawnGate` 空库首次使用时，自设管理员用户名，输入并确认密码（默认至少 12 个字符），提交后自动登录。已有或迁移的账号照常登录。

本机回环直连无需设置码。桥接、远程或代理访问时，如页面提示，请在宿主机执行 `sudo cat ./data/admin_setup_code.txt` 读取一次性设置码（权限 `0600`）。它不是登录密码，请勿外传；创建成功后服务会删除该文件。

如需预建 `admin`，可挂载密钥文件并将 `INITIAL_ADMIN_PASSWORD_FILE` 设为容器内路径，或在 Bash 中执行 `read -rs INITIAL_ADMIN_PASSWORD && export INITIAL_ADMIN_PASSWORD`，再给 `docker run` 加上 `-e INITIAL_ADMIN_PASSWORD`。两种方式只选一种。

## 3. bridge 网络 + 端口映射

此桥接示例只发布 HTTP 端口。使用 WebRTC 时还需核对 [`compose.yaml`](../../compose.yaml) 中的 UDP 映射和 [WebRTC 部署说明](../../rtc/README.md)。

```sh
docker run -d --name scrcpygate --restart unless-stopped \
  -p 127.0.0.1:5000:5000 \
  -e PUBLIC_BASE_URL=http://127.0.0.1:5000 \
  -e ALLOWED_HOSTS=127.0.0.1,localhost \
  --cap-drop ALL --security-opt no-new-privileges \
  --log-driver local --log-opt max-size=20m --log-opt max-file=5 \
  -v "$PWD/data:/app/data" \
  "$IMAGE"
```

然后打开 `http://127.0.0.1:5000`。对外提供服务前，`-p` 与 `PUBLIC_BASE_URL` 要一起改；在反向代理 /
WAF 终止 TLS 之前，绑定地址请保持在 `127.0.0.1`。

## 4. 宿主网络

这就是 [`compose.host.yaml`](../../compose.host.yaml) 的做法。没有端口映射 —— 容器通过
`WEB_SCRCPY_BIND` / `WEB_SCRCPY_PORT` 自己绑宿主端口，此时容器里的 `127.0.0.1` **就是宿主**：

```sh
docker run -d --name scrcpygate --restart unless-stopped --net=host \
  -e WEB_SCRCPY_BIND=127.0.0.1 -e WEB_SCRCPY_PORT=5000 \
  -e PUBLIC_BASE_URL=http://127.0.0.1:5000 \
  -e ALLOWED_HOSTS=127.0.0.1,localhost \
  -e ADB_SERVER_SOCKET=tcp:127.0.0.1:5037 \
  --cap-drop ALL --security-opt no-new-privileges \
  --log-driver local --log-opt max-size=20m --log-opt max-file=5 \
  -v "$PWD/data:/app/data" \
  "$IMAGE"
```

`WEB_SCRCPY_BIND` / `WEB_SCRCPY_PORT` 必须与 `PUBLIC_BASE_URL` 保持一致：这个模式下应用是真的绑在那里。

**复用宿主的 adb server。** 配上 `--net=host` 后，`ADB_SERVER_SOCKET=tcp:127.0.0.1:5037` 会把容器的
adb 客户端指到你已经在宿主上跑着的那个 server —— 也就是 `adb devices` 里能看到 USB 设备的那个。
不设这个变量时，容器会自己起一个 adb server，这正是纯网络 ADB（`adb connect`）需要的。

**把 USB 直接给容器。** 想去掉 `ADB_SERVER_SOCKET`、直接把 USB 设备交给容器，就加上
`--device /dev/bus/usb --privileged`（或等价的 udev/cgroup 规则）。复用宿主的 adb server 通常更省事，
也省掉这些额外权限。

## 5. 生命周期与升级

容器内 ADB 的授权密钥保存在 `/app/data/.android`，复用同一数据卷重建后仍保留。
旧镜像使用 `/tmp/.android`。删除旧容器前，先停止投屏并执行一次迁移（不输出密钥内容）：

```sh
docker exec scrcpygate sh -c 'if [ -d /tmp/.android ]; then test ! -e /app/data/.android || exit 1; cp -a /tmp/.android /app/data/.android; fi'
```

目标目录已存在时命令会拒绝覆盖，请先确认它是否已有所需身份。旧容器已删除时，需要从备份恢复密钥，
或在设备上重新授权。复用宿主 ADB server 时不需要此迁移。
全新安装时 Go 服务会在启动时配置本地加密密钥；已有加密数据应恢复原 [ALAS 和 OnePush 密钥](configuration.zh.md#alas-与-onepush-密钥)。`PUBLIC_BASE_URL` 使用 HTTPS 时自动启用 Secure Cookie。

替换旧容器前，请先按[迁移清单](guide.zh.md#升级已有网关)停写并保留原镜像、整个数据目录的快照、加密密钥、ADB 身份和环境配置。如需导入旧版 `users.json` 或将更早的非空库升级到 v3，请先用旧部署完成。原来使用 GeoIP 限制访问的站点，先在反向代理配置并验证等效规则，再用旧版关闭原策略，从 `docker run` 和环境文件移除 `GEO_MODE`。新镜像首次以可写方式打开 `webscrcpy.db` 时，会在一个事务中将主库从 v3 升至 v4。

```sh
docker logs -f scrcpygate            # 跟踪日志
docker restart scrcpygate            # 重启
docker stop scrcpygate && docker rm scrcpygate   # 移除容器（数据仍在 ./data）
```

用新源码构建镜像后，按原 `docker run` 命令启动，沿用原数据挂载、密钥和网络配置。如需回退，先停新网关，恢复**旧镜像和配套的原始快照**。不要让旧镜像直接打开升级后的在线数据库。

## 6. 不用 Compose 的管理

容器内的 CLI 与 Compose 说明里的是同一套，只是命令前缀不同：

```sh
docker exec scrcpygate /app/bin/scrcpygate version
docker exec scrcpygate /app/bin/scrcpygate healthcheck
docker exec scrcpygate /app/bin/scrcpygate alas-token-status --check
```

重置 `admin` 或唯一管理员时，按[重置管理员密码](configuration.zh.md#重置管理员密码)在 Bash 中读取新密码，将示例中的 `docker compose exec -T scrcpygate` 换为 `docker exec -i scrcpygate`，保留 `reset-admin --stdin`。不要用 `-t` 分配终端。

仅在需要旧版随机临时密码时，逐次显式授权输出：

```sh
docker exec -e SCRCPYGATE_SHOW_GENERATED_PASSWORD=true scrcpygate /app/bin/scrcpygate reset-admin
```

健康检查：`GET /healthz`。

## 与 Compose 的对应关系

| 本页 | Compose 等价物 |
| --- | --- |
| `docker run -p …`（第 3 节） | 用 `compose.yaml` 的 `docker compose up -d` |
| `docker run --net=host …`（第 4 节） | `docker compose -f compose.host.yaml up -d` |
| 手工重建重跑（第 5 节，桥接模式） | `docker compose -f compose.build.yaml up -d --build --wait` |
| `docker exec …`（第 6 节） | `docker compose exec scrcpygate /app/bin/scrcpygate <command>` |

环境变量、卷与安全姿态（`cap_drop`、`no-new-privileges`、日志上限）都定义在 compose 文件里 ——
如果上面这些 flag 不够用，直接读那两份文件并翻译对应条目。
