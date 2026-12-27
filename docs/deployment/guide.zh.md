# 部署与使用指南

[返回首页](../../README.zh.md) · [English](guide.md)

## 快速开始

准备一台安装了 Git、Docker Engine 和 **Docker Compose 插件 2.24.0 或更高版本**的 Linux 主机。主机需要能访问镜像仓库，并能连接 Android 设备或 ADB 服务。

> [!NOTE]
> 网页创建管理员和 ReDawn 原生管理需要从 `ReDawnGate` 源码构建。`./deploy.sh --install` 默认拉取已发布的 `ghcr.io/ange-katrina/scrcpygate:dev` 镜像。旧版镜像的首次登录方式见 [Docker Compose](#docker-compose)。

```sh
git clone --branch ReDawnGate --single-branch https://github.com/ReDawn2020/ScrcpyGate.git
cd ScrcpyGate
docker compose version
./deploy.sh --build-from-source
```

脚本会准备数据目录、启动服务并等待 `/healthz` 健康检查通过。新部署使用空库且未设置 `INITIAL_ADMIN_PASSWORD` 或 `INITIAL_ADMIN_PASSWORD_FILE` 时，脚本不预建账号，由你在登录页创建管理员。

1. 在部署主机打开[登录页](http://127.0.0.1:5000/login)，自设管理员用户名，输入并确认密码（默认至少 12 个字符）。
2. 本机通过回环地址直连服务无需设置码。使用 Docker 桥接、远程访问或代理时，如页面提示，请在服务器执行 `sudo cat ./data/admin_setup_code.txt`（默认路径，权限 `0600`），填入一次性设置码。它不是登录密码，请勿外传；创建成功后服务会删除该文件。
3. 提交后自动登录，然后[连接第一台设备](#连接设备)。

已有账号或迁移后的账号照常登录。新部署若显式配置了初始密码，请用 `admin` 和该密码登录。启动服务不会重置已有账号。

**部署在远程服务器上？** 默认桥接模式只监听服务器本机地址。在自己的电脑上运行以下命令，将 `user@server` 换成实际的 SSH 用户名和服务器地址。保持连接，再用本机浏览器打开上面的网址。

```sh
ssh -N -L 5000:127.0.0.1:5000 user@server
```

请先在本机或 SSH 隧道内完成管理员建号，再通过 [HTTPS 反向代理](#安全与反向代理)开放给其他人。

## 连接设备

1. 在你管理的 Android 设备上开启调试。使用网络 ADB 时，确保部署环境可以连接设备的 ADB 端口。需要配对的设备请先完成配对。
2. 管理员进入**设备管理**（`/devices`），点击**新建设备**，填写 ADB 地址，例如 `192.0.2.10:5555`。无线调试请填写设备显示的连接端口，注意与配对端口区分。若设备弹出调试授权请求，请核对后允许。
3. 在**用户与权限**（`/users`）中为其他账号分配设备。只需观看的用户可以仅授予观看权限。
4. 打开**投屏工作台**（`/mirror`），选择设备并开始观看。需要触控、键盘输入或导航操作时，点击**获取控制**。

通过 USB 连接时，如果在宿主机执行 `adb devices` 已能看到手机，请参考 [Host 网络与 USB](#host-网络与-usb)，并使用设备序列号添加设备。

### 工作台操作

| 操作 | 使用方法 |
| --- | --- |
| 返回与主页 | 在画面上单击鼠标右键可返回或唤醒设备，中键可回到主页。触屏设备可使用工具栏。 |
| 多指触控 | 获取控制后，可在画面上双指缩放，也可用两指按住不同位置，同时用第三指拖动。抬起任意一指，其余触点仍可操作。最多支持 10 个同时触点，实际数量取决于触屏和浏览器。切换标签页或旋转画面会结束当前手势。 |
| 输入文字 | 在「更多 → 文本输入」中选择输入方式。本地输入法通过剪贴板粘贴中文和表情，需要当前输入框支持粘贴。设备输入法会将实体键盘按键发送给 Android。 |
| 调整方向 | 旋转本地画面，或选择「更多 → 恢复自动方向」。这不会改变 Android 的旋转设置。 |
| 切换画质 | 在「画面设置」中选择预设。多人共享视频流时，新设置可能延至下次启动投屏时生效。 |

画质预设中的帧率上限和目标码率是编码参数。实际帧率和码率会随画面变化及设备能力波动，静止画面下帧率可能很低。选择 720p 等画质档位时，画面仍保持设备原有的宽高比。

多台设备的控制方式见[多窗口投屏](multiview.zh.md)。

## 连接 ALAS

本分支只连接已运行的 **ALAS++ 原生 WebUI（ReDawnUI）**。不使用 ALAS 时可跳过，不影响投屏。安装、更新和启动 ALAS++ 仍由原启动器或容器负责。

### 旧站点升级

1. **替换旧版前**，如曾由旧版托管 ALAS，先用原管理工具停掉托管实例并取消其自启。新版不能管理旧进程。停写后[备份 Gate 数据](#备份与恢复)、原版本、`.env`、匹配密钥和 ALAS 自身的配置。
2. 已验证的原生连接继续使用原地址和密码。旧库若缺少 `alas_mode` 或值不是 `redawn`，即使保留了旧的启用和验证标记，也按**未验证、已禁用**处理，不自动连接。旧令牌不能用作 WebUI 密码。
3. 绑定按实例名保留。重新连接前，逐一核对同名实例对应的账号、设备授权、共享用户、退出后按需启动和 OnePush 模板及收件人。先在「用户与归属」解除不匹配的关联，再[验证并连接](#验证并连接)。
4. 如需回退，停止新 Gate，用**旧版程序、升级前数据快照和对应密钥**一起恢复。Gate 备份不含远端 ALAS 数据。详见[原生面板、迁移与回退](redawngate.zh.md)。

### 填写 WebUI 地址

启动 ALAS++ 后，从 **Gate 所在网络**选择可达地址。只填协议、主机和实际端口，不加路径或密码。

| 部署方式 | WebUI URL 示例 |
| --- | --- |
| 同机直连，或 Gate 使用 Host 网络且 WebUI 在同一宿主机上 | `http://127.0.0.1:22267` |
| 两个容器在同一个 Docker 网络中，ALAS 服务名为 `alas` | `http://alas:22267`，使用容器内的监听端口 |
| ALAS 在另一台局域网主机上，或桥接容器访问宿主机 | `http://192.168.1.20:22267`，WebUI 需监听可达的内网接口 |

桥接模式下，`127.0.0.1` 指向 Gate 容器自身。**只有回环连接允许免密**，其他连接必须在 WebUI 启用密码认证。限制端口来源，不要把 WebUI 暴露到公网。跨不可信网络时使用受信任的 HTTPS 或安全隧道。

### 验证并连接

1. 管理员打开 **ALAS 管理**（`/alas`），在初始化向导中填写 **WebUI URL** 和 **WebUI 密码**，点击「验证并连接」。成功后才会保存并启用。选择「暂时跳过」后可在「连接设置 → 初始化向导」重开。
2. 也可直接在「连接设置」填写地址和密码，打开「启用 ALAS 服务」，按需开启「在工作台显示 ALAS」。**检查连接**只测试、不保存；确认后点**保存连接设置**。
3. 刷新「配置目录」，核对实例名称、状态和当前任务。连接或刷新不会自动创建实例。

已保存的密码不会回显。留空只沿用同一已验证地址的 WebUI 密码；更换协议、主机或端口后请重填。「清除连接凭据」会禁用连接并清除密码和验证状态，回环免密连接也须重新验证。

### 给普通用户关联设备

在「用户与归属」中选择用户，点击「新增关联」，选择设备和 ALAS 实例。确认用户有该设备的观看权限，按需设置「运行与编辑」和「设为默认」，然后点击「创建关联」。一个配置只能绑定一台设备，多个用户可共享同一配置和设备。权限和默认配置按用户保存，修改共享配置会影响所有使用者。管理员无需为自己创建关联。

共享时不会自动覆盖 OnePush 收件人。请检查已有的个人推送目标。账户到期或停用只撤销访问，不会停止 ALAS。定时巡检只报告异常，与用户的[退出后按需启动](configuration.zh.md#alas-访问与自动行为)相互独立。

用普通账号进入投屏工作台，选择关联设备并打开 ALAS 面板，核对只能访问当前选中的授权实例。若只有管理员能看到配置，请检查用户归属、设备观看权限及工作台入口开关。

### 连接故障排查

| 现象 | 检查项 |
| --- | --- |
| 超时或无法连接 | 从 Gate 所在网络检查 WebUI 的监听地址、端口和防火墙。若提示目标不允许，核对 `ALAS_ALLOWED_HOSTS` 和 `ALAS_ALLOWED_CIDRS`。固定内网地址可用 `ALAS_ALLOWED_CIDRS=192.168.1.20/32` 限定范围，修改 `.env` 后重新创建容器。 |
| 密码无效或无法解密 | 使用 WebUI 访问密码，不是 Gate 登录密码。若解密失败，请恢复与数据库配套的[加密密钥](configuration.zh.md#alas-与-onepush-密钥)。 |
| 能打开网页但读取目录失败 | 检查 WebUI 的 `/healthz` 是否返回 `ok: true` 和 `ui: ReDawnUI`，反向代理是否支持 `/api/v1/ws` 的 WebSocket 升级。 |

## 其他部署方式

同一实例请选用一种部署方式。以下示例假设你已克隆仓库，正在项目根目录首次部署，并使用默认数据目录 `./data`。

### Docker Compose

手动管理桥接模式时，先准备数据目录，再从 `ReDawnGate` 源码构建：

```sh
sudo install -d -m 700 -o 100 -g 101 ./data
docker compose -f compose.build.yaml up -d --build --wait
```

按[快速开始](#快速开始)在网页创建管理员。后续管理该构建时继续指定 `-f compose.build.yaml`。

**仅限旧版 `dev` 镜像**：`docker compose up -d --pull always --wait` 默认拉取已发布的镜像。空库首次登录时，使用旧安装器显示的初始密码，或执行 `sudo cat ./data/initial_admin_password.txt` 读取密码，以 `admin` 登录并改密。该旧文件会在改密、重置或满 24 小时后的清理中删除。

直接使用 Compose 可以省略 `.env`。自定义参数见[配置说明](configuration.zh.md)。不使用 Compose 时，请参考 [Docker 独立部署指南](docker-run.zh.md)。

### WebRTC 和现有反向代理

新版 Compose 默认发布 TCP 5000（网页）和 UDP 5001（WebRTC）。旧部署需同步更新 Compose 映射。保留原有 WAF 的 HTTPS 和 WebSocket 转发。公网观看还需将单个 UDP 端口转发到网关，并在后台设置内网与公网地址。详见 [WebRTC 部署说明](../../rtc/README.md)。

### Host 网络与 USB

在 Linux 上，[compose.host.yaml](../../compose.host.yaml) 可以让容器复用宿主机的 ADB 服务。先在宿主机执行 `adb devices`，确认设备状态为 `device`。按上节第一条命令准备数据目录，**启动前**在 `.env` 中设置以下参数。

```dotenv
SCRCPYGATE_IMAGE=scrcpygate:redawngate
WEB_SCRCPY_BIND=127.0.0.1
WEB_SCRCPY_PORT=5000
ADB_SERVER_SOCKET=tcp:127.0.0.1:5037
```

然后构建并启动本分支的镜像。

```sh
docker build -t scrcpygate:redawngate .
docker compose -f compose.host.yaml up -d --pull never --wait
```

> [!WARNING]
> Host 模式的 HTTP 默认绑定 `127.0.0.1`。异机反代需要显式指定可达的监听地址并限制来源。请限制 ADB 的访问范围，并在后续管理该实例的 Compose 命令中继续指定 `-f compose.host.yaml`。

### 端口覆盖和纯 WebSocket 部署

持久设置请写入项目 `.env`。如需叠加临时文件，使用 `sh ./deploy.sh --compose --env-file ports.env config --quiet` 检查，脚本会先读项目 `.env`。直接调用 Compose 时使用 `docker compose --env-file .env --env-file ports.env -f compose.yaml config --quiet`。只传第二个文件会让镜像、数据目录、端口和部分运行配置回到默认值。不要公开完整 config 输出。临时覆盖只用于这次命令，后续更新不会自动加载。

预构建镜像支持在 `.env` 设置 `SCRCPYGATE_NETWORK_MODE=ws`，只发布 `WEB_SCRCPY_PORT` 对应的 TCP 端口，禁止 WebRTC 并保留网页偏好。需使用新版镜像、脚本、`compose.yaml`、`compose.unpublished.yaml` 和 `compose.ws.yaml`。手动管理时使用 `-f compose.ws.yaml`。恢复双协议时设为 `bridge`。切换需在维护窗口执行 `sh ./deploy.sh --restart`，会断开观看。普通模式仅关闭网页 WebRTC 开关会保留 UDP 发布，便于重新启用。

## 配置

| 配置位置 | 适用范围 |
| --- | --- |
| [`.env.example`](../../.env.example) → `.env` | 监听地址、端口、数据目录、镜像、对外访问地址及环境变量。 |
| [`config.example.yaml`](../../config.example.yaml) → `data/config.yaml` | 可选的分组配置。在 `.env` 中设置 `SCRCPYGATE_CONFIG_FILE=/app/data/config.yaml` 启用。 |
| 管理后台（`/admin`） | 账号、设备授权、登录保护、画质预设、通知推送和各角色的工作台设置。 |

同一参数支持多种配置方式时，优先级从高到低为**后台保存的设置 → 非空环境变量 → YAML 配置 → 内置默认值**。修改 `.env` 后需通过 Compose 重新创建容器，新环境变量才会生效。

### 安全与反向代理

浏览器通过 HTTP 和 WebSocket 访问 ScrcpyGate。服务端负责校验设备权限和控制权。隐藏工具栏按钮只会改变界面显示。请将 ADB 端口限制在可信网络内。

- 反向代理需支持 HTTPS 和 WebSocket 升级。根据实际对外网址设置 `PUBLIC_BASE_URL`、`ALLOWED_HOSTS` 和 `ALLOWED_ORIGINS`。
- 使用 HTTPS 时设置 `SESSION_COOKIE_SECURE=true`。启用 `TRUST_PROXY` 时，`TRUSTED_PROXY_IPS` 仅填写应用实际看到的可信代理地址。
- 参考[反向代理最小配置](configuration.zh.md#反向代理最小配置)，在部署目录执行 `./deploy.sh --check-production` 检查 `.env`。
- 地域限制建议先用观察模式验证。强制执行时，地域数据库不可用或过期可能导致访问被拒绝。

## 日常维护

在交互式终端运行 `./deploy.sh` 打开菜单，或用 `./deploy.sh --help` 查看完整命令。以下操作适用于安装脚本管理的桥接模式。

| 操作 | 命令 |
| --- | --- |
| 检查环境和服务 | `./deploy.sh --check` |
| 查看状态或最近 100 行日志 | `./deploy.sh --status` · `./deploy.sh --logs 100` |
| 启动、停止或重启 | `./deploy.sh --start` · `./deploy.sh --stop` · `./deploy.sh --restart` |
| 创建或列出备份 | `./deploy.sh --backup` · `./deploy.sh --list-backups` |
| 重置 `admin` 或唯一管理员的密码 | [从标准输入设置新密码](configuration.zh.md#重置管理员密码)；旧版随机临时密码：`./deploy.sh --reset-admin` |
| 卸载服务并保留数据 | `./deploy.sh --uninstall` |

### 备份与恢复

> [!IMPORTANT]
> **请单独保存 `.env`、外部密钥和自定义路径的配置文件。** 恢复会替换整个数据目录。旧归档可能缺少 YAML 配置、ADB 身份或投屏历史，恢复前请核对 `MANIFEST`。

归档包含主库 `webscrcpy.db`，并在文件存在时保存投屏历史库 `mirror-history.sqlite3`、`config.yaml`、`.alas-token-encryption-key`、地域库下载配置，以及容器内的 `.android/adbkey` 和 `.android/adbkey.pub`。备份含有敏感信息，请限制访问并在其他主机上保留副本。使用宿主机 ADB 服务时，需单独备份宿主机的身份文件。

在线备份会逐库创建快照。任一快照或传输失败时，命令都会中止，保留旧备份。如果需要两个数据库对应同一时刻，请先停止所有写入进程再备份。

恢复前先核对归档和校验和，并另外保存当前数据与配置。执行 `./deploy.sh --restore /path/to/backup.tar.gz` 时，将示例路径替换为实际归档路径。如需先放回 YAML 配置，请加上 `--no-restart`，恢复配置后再启动服务。`--data-only` 只用于服务已停止时；它会检查 Docker 中是否还有写入进程，即使复制失败也不会启停服务。确认配置及设备访问正常后再清理旧副本。

### 更新版本

从 `ReDawnGate` 源码部署的站点，请先阅读[旧站点升级](#旧站点升级)，按原部署方式重建本分支镜像。默认的远端 `dev` 镜像不一定包含本分支。

更新前请查看[已发布的镜像](https://github.com/Ange-Katrina/ScrcpyGate/pkgs/container/scrcpygate)和[备份注意事项](#备份与恢复)。服务运行时，可用以下命令从已配置的镜像来源更新。

```sh
./deploy.sh --update
```

指定镜像时，执行 `./deploy.sh --update --image IMAGE_REFERENCE`，将 `IMAGE_REFERENCE` 换成实际镜像引用。如需固定版本，建议使用已发布的镜像摘要（digest）。脚本会检查服务健康状态，新镜像启动失败时会尝试恢复旧镜像。

旧部署请先替换一次 `deploy.sh`，仅拉取镜像不会升级宿主机上的脚本。更新时会显示版本、端口和重建计划。对于可识别的官方旧版 bridge 模板，若目标镜像声明 UDP 5001，脚本会备份并补齐 WebRTC 映射，沿用自定义 UDP 地址和端口。自定义模板需手动核对。镜像相同但缺少标准映射时也会重建，投屏会短暂中断。端口已发布仅代表 Docker 映射已生效，公网连通性需另行验证。

**回滚镜像会保留数据库变更。** 如果新旧版本的数据库结构不兼容，可能需要恢复配套的数据备份。更新镜像也不会覆盖宿主机上的部署脚本和 Compose 文件，跨版本升级时请单独核对这些文件。

## 常见问题

| 现象 | 优先检查 |
| --- | --- |
| 只有服务器本机能打开登录页 | 使用[快速开始](#快速开始)中的 SSH 隧道，或配置反向代理。 |
| 管理员能看到设备，普通用户看不到 | 在「用户与权限」中检查设备授权和账号有效期。 |
| 手机一直离线 | 检查 ADB 地址、设备授权和容器网络连通性。USB 模式还需检查宿主机 ADB 服务和设备序列号。 |
| 通过代理能打开页面，但无法投屏 | 检查 WebSocket 升级配置，并核对访问来源的协议、域名和端口。 |
| 容器提示 `.init-db.lock` 权限不足 | 确认挂载的数据目录允许 UID 100、GID 101 的容器用户写入。 |
| 地域规则阻止管理员访问 | 在宿主机执行 `./deploy.sh --geo-off`，再检查访问规则和地域数据库状态。 |

## 本地开发

准备 Python 3.12，在宿主机安装 ADB，然后从仓库根目录启动。开发环境使用独立数据目录，避免影响已有部署。

```sh
python3.12 -m venv .venv
. .venv/bin/activate
python -m pip install -r requirements-dev.txt
export WEB_SCRCPY_DATA_DIR="$HOME/.local/share/scrcpygate-dev"
export PUBLIC_BASE_URL=http://127.0.0.1:5000
export ALLOWED_HOSTS=127.0.0.1,localhost
export SESSION_COOKIE_SECURE=false
python -m uvicorn app.main:app --host 127.0.0.1 --port 5000
```

直接运行 Uvicorn 时，应用从进程环境读取变量，不会自动加载 `.env`。需要覆盖默认值时，请参照[配置说明](configuration.zh.md)导出对应变量。静态前端无需构建。

[贡献指南](../../CONTRIBUTING.md) · [界面布局](../contributing/ui-layout.zh.md) · [持续集成与发布](ci-cd.zh.md) · [报告安全问题](../../SECURITY.md)

本项目采用 [Apache 2.0 许可证](../../LICENSE)。随附软件及其许可证见[第三方组件说明](../../THIRD_PARTY.md)。
