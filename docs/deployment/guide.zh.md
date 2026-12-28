# 部署与使用指南

[返回首页](../../README.zh.md) · [English](guide.md)

## 快速开始

准备一台安装了 Git、Docker Engine 和 **Docker Compose 插件 2.24.0 或更高版本**的 Linux 主机。主机需要能访问镜像仓库，并能连接 Android 设备或 ADB 服务。

> [!NOTE]
> 请从 `ReDawnGate` 源码构建，不要用上游镜像代替。原生 ARM64 环境仍待验证。已有站点请先看[升级已有网关](#升级已有网关)。

```sh
git clone --branch ReDawnGate --single-branch https://github.com/ReDawn2020/ScrcpyGate.git
cd ScrcpyGate
docker compose version
./deploy.sh --build-from-source
```

脚本会准备数据目录、启动服务并等待 `/healthz` 健康检查通过。网关由 Go 运行（入口 `/app/bin/scrcpygate`，默认命令 `serve`）。镜像保留 Python，用于独立的 OnePush 通知、SQLite 维护和旧命令转接，不再提供第二套网关服务。

新部署使用空库且未设置 `INITIAL_ADMIN_PASSWORD` 或 `INITIAL_ADMIN_PASSWORD_FILE` 时，脚本不预建账号，由你在登录页创建管理员。

1. 在部署主机打开[登录页](http://127.0.0.1:5000/login)，自设管理员用户名，输入并确认密码（默认至少 12 个字符）。
2. 本机通过回环地址直连服务无需设置码。使用 Docker 桥接、远程访问或代理时，如页面提示，请在服务器执行 `sudo cat ./data/admin_setup_code.txt`（默认路径，权限 `0600`），填入一次性设置码。它不是登录密码，请勿外传；创建成功后服务会删除该文件。
3. 提交后自动登录，然后[连接第一台设备](#连接设备)。

已有账号或迁移后的账号照常登录。新部署若显式配置了初始密码，请用 `admin` 和该密码登录。启动服务不会重置已有账号。

**部署在远程服务器上？** 默认桥接模式只监听服务器本机地址。在自己的电脑上运行以下命令，将 `user@server` 换成实际的 SSH 用户名和服务器地址。保持连接，再用本机浏览器打开上面的网址。

```sh
ssh -N -L 5000:127.0.0.1:5000 user@server
```

请先在本机或 SSH 隧道内完成管理员建号，再通过 [HTTPS 反向代理](#安全与反向代理)开放给其他人。

## 升级已有网关

> [!IMPORTANT]
> 新版首次以可写方式打开 `webscrcpy.db` 时，会将主库从 **v3 升至 v4**。除了启动 Gate，运行 `ban-list`、`reset-admin` 等管理命令也可能触发升级。**先备份，再运行新版**。请用[隔离副本演练](../../server/PREVIEW.md#迁移演练与回退)，不要直接用在线数据试跑。

1. **停写并保存完整快照。** 保留旧版本，[备份整个数据目录](#备份与恢复)（包括存在的 SQLite `-wal`、`-shm` 文件）、`.env`、外部配置、加密密钥和 ADB 身份。另存 ALAS 自身的配置，并在替换旧版前核对[旧站点升级](#旧站点升级)步骤。
2. **检查快照。** 在离线副本上执行 `sqlite3 -readonly /path/to/snapshot/webscrcpy.db 'PRAGMA user_version;'`。结构正常的 v3 库会自动升级，v4 库可直接打开。若有待导入的 `users.json` 或非空库早于 v3，先用兼容的旧版本完成导入并升至 v3。高于 v4 的库须使用匹配版本。不要手改 `user_version`，也不要换空目录重新建号。
3. **核对旧版 GeoIP 策略。** 检查旧库中的 `geo_mode`、运行参数覆盖和环境变量 `GEO_MODE`。仅接受未设置、`off` 或 `observe`。`enforce` 或无效值会阻止启动，临时设置 `GEO_ENFORCE_DISABLED` 也不例外。
   - 如原来启用了地区限制或模式无效，先在反向代理或防火墙配置并验证等效规则和例外，确保不能绕过代理直连。**验证通过后**，再用**旧版**网关的 `geo-off` 命令关闭 v3 库中的地区限制，清除旧覆盖。
   - 从 `.env` 和服务环境移除 `GEO_MODE`。新版不再提供 GeoIP 功能。[IP 封禁与来源白名单](configuration.zh.md#网络访问)仍生效，但不会按国家或地区判断。
4. **准备新配置。** 从待部署的 YAML 副本中移除[已停用的运行参数](configuration.zh.md#旧版运行参数)。若改动过旧数据，停写后另存一份快照，不要覆盖原始备份。沿用原数据挂载（默认 `./data` → `/app/data`）、密钥、端口和网络，移除旧网关的启动命令或入口覆盖，按[更新版本](#更新版本)从本分支源码重建。同一数据目录只能运行一个网关。
5. **验收后再恢复访问。** 检查 `/healthz`、原账号登录、允许和拒绝的来源、设备授权、ADB、投屏、原生 ALAS 绑定及通知。刷新已打开的工作台。首次探测编码能力时会重新填充主库的 `codec_cache` 表。兼容接口 `device_metrics` 仍返回指标不可用。

主库迁移在一个 SQLite 事务中完成。迁移出错时事务回滚；若迁移已提交，后续启动失败**不会**撤销升级。全新安装直接使用 v4。

| 升级结果 | 主库数据 |
| --- | --- |
| 保留 | 账号、会话、设备授权、网络策略、IP 封禁、ALAS 绑定和凭据、OnePush 配置、审计链、访问明细及仍在使用的登录工作量证明状态 |
| 移除 | 个人观看历史、已停用的登录挑战、按 IP 汇总的访问统计、地区字段、审计告警及废弃设置 |

升级不会导入、改写或删除旧的 `codec-cache.db`、`mirror-history.sqlite3` 或 MMDB 文件。请连同原始备份保留，以备回退。

**Vue 前端已内嵌到网关，升级时不需要单独覆盖静态目录。** 旧程序可能依赖新版已删除的脚本。回退时先停新网关并另存当前数据，再同时恢复**旧程序及静态资源、升级前完整快照、配置和匹配的密钥**。不要让旧版直接打开 v4 库。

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

停止自己的观看不会中断其他人。只有管理员可以停止整台设备的共享投屏，即使普通用户已取得控制权也不例外。多台设备的控制方式见[多窗口投屏](multiview.zh.md)。

排查画面问题时，管理员可在单画面工作台打开「投屏记录」，在当前浏览器记录事件并导出 JSON。网关不会收集其他观看端的诊断记录或保存诊断历史。服务端事件请查看「日志审计 → 运行日志」。分享前先隐去敏感信息，字段含义见[触控取样与链路导出](touch-and-media-diagnostics.zh.md)。

## 连接 ALAS

本分支只连接已运行的 **ALAS++ 原生 WebUI（ReDawnUI）**。不使用 ALAS 时可跳过，不影响投屏。安装、更新和启动 ALAS++ 仍由原启动器或容器负责。

### 旧站点升级

1. **替换旧版前**，如曾由旧版托管 ALAS，先用原管理工具停掉托管实例并取消其自启。新版不能管理旧进程。另存 ALAS 自身的配置，并按[升级已有网关](#升级已有网关)处理 Gate 数据。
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

手动管理桥接模式时，先从 `ReDawnGate` 源码构建，再为镜像的运行用户准备**新**数据目录：

```sh
docker compose -f compose.build.yaml build
app_uid=$(docker run --rm --entrypoint id scrcpygate:local -u)
app_gid=$(docker run --rm --entrypoint id scrcpygate:local -g)
sudo install -d -m 700 -o "$app_uid" -g "$app_gid" ./data
docker compose -f compose.build.yaml up -d --pull never --wait
```

按[快速开始](#快速开始)在网页创建管理员。后续管理该构建时继续指定 `-f compose.build.yaml`。

单独使用 `compose.yaml` 时，默认需已有 `scrcpygate:local` 镜像。按上例构建后可用 `docker compose -f compose.build.yaml exec scrcpygate /app/bin/scrcpygate version` 核对运行版本。

直接使用 Compose 可以省略 `.env`。自定义参数见[配置说明](configuration.zh.md)。不使用 Compose 时，请参考 [Docker 独立部署指南](docker-run.zh.md)。

### WebRTC 和现有反向代理

新版 Compose 默认发布 TCP 5000（网页）和 UDP 5001（WebRTC）。旧部署需同步更新 Compose 映射。保留原有 WAF 的 HTTPS 和 WebSocket 转发。公网观看还需将单个 UDP 端口转发到网关，并在后台设置内网与公网地址。详见 [WebRTC 部署说明](../../rtc/README.md)。

### Host 网络与 USB

在 Linux 上，[compose.host.yaml](../../compose.host.yaml) 可以让容器复用宿主机的 ADB 服务。先在宿主机执行 `adb devices`，确认设备状态为 `device`。按上节构建镜像、准备数据目录，跳过桥接模式的 `up` 命令。**启动前**在 `.env` 中设置以下参数。

```dotenv
SCRCPYGATE_IMAGE=scrcpygate:local
WEB_SCRCPY_BIND=127.0.0.1
WEB_SCRCPY_PORT=5000
ADB_SERVER_SOCKET=tcp:127.0.0.1:5037
```

然后启动本分支的镜像。

```sh
docker compose -f compose.host.yaml up -d --pull never --wait
```

> [!WARNING]
> Host 模式的 HTTP 默认绑定 `127.0.0.1`。异机反代需要显式指定可达的监听地址并限制来源。请限制 ADB 的访问范围，并在后续管理该实例的 Compose 命令中继续指定 `-f compose.host.yaml`。

### 端口覆盖和纯 WebSocket 部署

持久设置请写入项目 `.env`。如需叠加临时文件，使用 `sh ./deploy.sh --compose --env-file ports.env config --quiet` 检查，脚本会先读项目 `.env`。直接调用 Compose 时使用 `docker compose --env-file .env --env-file ports.env -f compose.yaml config --quiet`。只传第二个文件会让镜像、数据目录、端口和部分运行配置回到默认值。不要公开完整 config 输出。临时覆盖只用于这次命令，后续更新不会自动加载。

在 `.env` 设置 `SCRCPYGATE_NETWORK_MODE=ws`，只发布 `WEB_SCRCPY_PORT` 对应的 TCP 端口，禁止 WebRTC 并保留网页偏好。需使用新版镜像、脚本、`compose.yaml`、`compose.unpublished.yaml` 和 `compose.ws.yaml`。手动管理时使用 `-f compose.ws.yaml`。恢复双协议时设为 `bridge`。切换需在维护窗口执行 `sh ./deploy.sh --restart`，会断开观看。普通模式仅关闭网页 WebRTC 开关会保留 UDP 发布，便于重新启用。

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
- 在[网络访问](configuration.zh.md#网络访问)核对来源 IP、HTTP 范围和生效的白名单，通过[访问明细与 IP 封禁](configuration.zh.md#访问明细与-ip-封禁)排查被拒请求。登录验证使用内置工作量证明（PoW）。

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
> **请单独保存 `.env`、外部密钥和自定义路径的配置文件。** 恢复会替换整个数据目录。旧归档可能缺少 YAML 配置、加密密钥或 ADB 身份，恢复前请核对 `MANIFEST`。

新版网关只使用 `webscrcpy.db`。脚本归档还会保存已有的 `config.yaml`、`.alas-token-encryption-key` 及容器内的 `.android/adbkey`、`.android/adbkey.pub`。若目录中有旧版 `mirror-history.sqlite3` 和 GeoIP 私有配置，脚本也会打包以备回退。归档**不等同于完整目录快照**。请限制访问并在其他主机上保留副本。使用宿主机 ADB 服务时，需单独备份宿主机的身份文件。

在线备份使用 SQLite 快照。快照或传输失败时，命令中止并保留旧备份。升级数据库结构前，请停止所有写入进程，另存整个数据目录，包含归档清单以外的文件。

**手动备份需另存。** `--backup` 创建的归档即使是 v3 库也计入保留份数。除非显式跳过备份，`--update` 会将 v3 库自动备份为 `scrcpygate-pre-update-*.tar.gz`，不参与常规清理，可用 `./deploy.sh --list-backups` 查找。v4 库的自动备份仍按常规规则清理。

恢复前先核对归档和校验和，并另外保存当前数据与配置。执行 `./deploy.sh --restore /path/to/backup.tar.gz` 时，将示例路径替换为实际归档路径。如需先放回 YAML 配置，请加上 `--no-restart`，恢复配置后再启动服务。`--data-only` 只用于服务已停止时；它会检查 Docker 中是否还有写入进程，即使复制失败也不会启停服务。脚本会把原目录保留为 `<data>.pre-restore-<stamp>-<pid>`，使用 `--data-only` 也一样。请像保护备份一样限制该目录的访问，确认配置及设备访问正常后再处理旧副本。

### 更新版本

源码部署请先按[升级已有网关](#升级已有网关)完成准备，再更新 `ReDawnGate` 源码。从固定远端镜像切到本地构建时，请先备份 `.env`，再从 `.env` 和当前 Shell 中移除旧的 `SCRCPYGATE_IMAGE` 和 `SCRCPYGATE_UPDATE_IMAGE` 覆盖。随后在原项目中执行 `./deploy.sh --build-from-source`。手动使用 Compose 时重新构建，沿用原网络和挂载执行 `up`。

`./deploy.sh --update --image IMAGE_REFERENCE` 仅用于已确认兼容的预构建镜像，不会重建本地源码。请使用当前的[更新脚本](ci-cd.zh.md#更新现有-bridge-部署)。脚本会在切换镜像前读取主库版本，若启动失败，**只有能确认库版本未变时才尝试恢复旧镜像**。切换后库版本已变或无法确认时，需人工恢复（退出码 3）。

旧部署请先替换一次 `deploy.sh`，仅拉取镜像不会升级宿主机上的脚本。更新时会显示版本、端口和重建计划。对于可识别的官方旧版 bridge 模板，若目标镜像声明 UDP 5001，脚本会备份并补齐 WebRTC 映射，沿用自定义 UDP 地址和端口。自定义模板需手动核对。镜像相同但缺少标准映射时也会重建，投屏会短暂中断。端口已发布仅代表 Docker 映射已生效，公网连通性需另行验证。

**回滚镜像会保留数据库变更。** 切回旧版前必须恢复配套的数据快照。更新镜像也不会覆盖宿主机上的部署脚本和 Compose 文件，跨版本升级时请单独核对这些文件。

## 常见问题

| 现象 | 优先检查 |
| --- | --- |
| 只有服务器本机能打开登录页 | 使用[快速开始](#快速开始)中的 SSH 隧道，或配置反向代理。 |
| 管理员能看到设备，普通用户看不到 | 在「用户与权限」中检查设备授权和账号有效期。 |
| 手机一直离线 | 检查 ADB 地址、设备授权和容器网络连通性。USB 模式还需检查宿主机 ADB 服务和设备序列号。 |
| 通过代理能打开页面，但无法投屏 | 检查 WebSocket 升级配置，并核对访问来源的协议、域名和端口。 |
| 容器无法写入 `/app/data` | 按[镜像实际的运行用户和组](#docker-compose)核对挂载目录的写入权限。 |
| 升级提示旧版 GeoIP 策略未关闭 | 按[升级清单](#升级已有网关)验证替代规则，用旧版关闭地区限制，移除 `GEO_MODE` 后重试。 |

## 本地开发

在 Linux 或 macOS 上安装 Go 1.27 和 Node.js 24，在仓库根目录先构建 Vue，再用临时目录运行。网关需要读取 `VERSION`。修改前端后需重新构建前端和 Go 程序。

```sh
devdir=$(mktemp -d) || exit 1
npm --prefix frontend ci && npm --prefix frontend run build &&
go -C server build -mod=readonly -o "$devdir/scrcpygate" ./cmd/scrcpygate &&
env -i PATH="$PATH" HOME="$devdir" WEB_SCRCPY_DATA_DIR="$devdir/data" \
  WEB_SCRCPY_INTERNAL_BIND=127.0.0.1 WEB_SCRCPY_INTERNAL_PORT=15000 \
  ADB_AUTOCONNECT=false SG_RTC_ENABLED=false \
  "$devdir/scrcpygate" serve
```

打开[本机登录页](http://127.0.0.1:15000/login)创建测试账号，按 Ctrl+C 停止。以上命令不加载生产环境变量，适用于登录和界面开发。不使用通知时，直接运行 Go 网关无需 Python；如需测试通知，先在虚拟环境安装 `workers/onepush/requirements.txt`，确保 `python` 指向该环境。

Windows 下，在仓库根目录构建隔离运行包：

```powershell
powershell -NoProfile -ExecutionPolicy RemoteSigned -File tools/build-preview.ps1
```

将完整 ZIP 解压到独立可写目录，运行 `start-preview.bat`。ADB 和 OnePush 依赖见[隔离运行说明](../../server/PREVIEW.md)。演练只用测试数据和隔离服务，不要挂载在线数据目录，也不要连接生产设备、ALAS 或推送队列。

[贡献指南](../../CONTRIBUTING.md) · [界面布局](../contributing/ui-layout.zh.md) · [持续集成与发布](ci-cd.zh.md) · [报告安全问题](../../SECURITY.md)

本项目采用 [Apache 2.0 许可证](../../LICENSE)。随附软件及其许可证见[第三方组件说明](../../THIRD_PARTY.md)。
