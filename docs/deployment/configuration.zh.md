# 配置说明

ScrcpyGate 的部署参数分成三层。

1. Compose 部署层负责镜像、宿主端口、数据目录和网络模式。
2. 应用环境层通过环境变量和可选的运行参数 YAML 管理安全、ADB、投屏、日志和 ALAS 限制。
3. 数据库设置层由管理后台和 SQLite 负责。

普通部署可以不创建 `.env`。应用环境层使用代码默认值，只有需要覆盖默认行为时才把变量写入 `.env`。
Compose 通过可选的 `env_file` 加载该文件，文件不存在时继续使用默认值。此能力需要 Docker Compose 2.24.0 或更新版本。

## 推荐配置

| 场景 | 变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| 宿主端口 | `WEB_SCRCPY_BIND` | `127.0.0.1` | bridge 模式只控制宿主发布地址，容器内部仍监听 `0.0.0.0:5000` |
| 宿主端口 | `WEB_SCRCPY_PORT` | `5000` | bridge 映射的宿主端口 |
| 数据目录 | `WEB_SCRCPY_DATA_HOST` | `./data` | Compose bind mount 的宿主路径 |
| 公网地址 | `PUBLIC_BASE_URL` | `http://127.0.0.1:5000`（Compose） | 反向代理后的完整 HTTP/HTTPS 地址 |
| 镜像 | `SCRCPYGATE_IMAGE` | `scrcpygate:local` | [从本分支构建](guide.zh.md#快速开始)，或指定已确认兼容的镜像 |
| ADB | `ADB_AUTOCONNECT` | `true` | 是否允许网路 ADB 自动执行 `adb connect` |
| ADB | `ADB_SERVER_SOCKET` | 空 | 只在宿主网络模式下复用宿主 ADB server |
| ADB | `ADB_PATH` | 空 | 留空时按 PATH 查找 `adb` |
| 投屏 | `SCRCPY_STREAM_MODE` | `raw` | 保持 Raw v2 默认传输 |
| ALAS 巡检 | `ALAS_HEALTH_CHECK_ENABLED` | `false` | 开启后只读检查、报告异常，不启动或重启实例。用户的退出检查独立生效 |
| ALAS 巡检 | `ALAS_HEALTH_CHECK_INTERVAL_SECONDS` | `86400` | 检查间隔，限制在 5 分钟到 7 天 |
| ALAS 巡检 | `ALAS_HEALTH_CHECK_STARTUP_DELAY_SECONDS` | `60` | 应用启动后首次检查前的等待时间 |
| 日志 | `LOG_LEVEL` | `INFO` | 应用日志级别 |

## 首个管理员

从 `ReDawnGate` 源码全新部署时，不设置 `INITIAL_ADMIN_PASSWORD` 和 `INITIAL_ADMIN_PASSWORD_FILE` 即可[在登录页创建管理员](guide.zh.md#快速开始)。`MIN_PASSWORD_LENGTH` 默认为 12。如页面提示，请使用数据目录下 `admin_setup_code.txt`（权限 `0600`）中的一次性设置码。它不是登录密码，请勿外传；创建成功后服务会删除该文件。

无人值守部署时，两项**只设一项**：初始密码或[挂载的密钥文件](#密钥文件)在容器内的可读路径。仅空库会据此创建 `admin`，不会重置已有或迁移的账号。`SCRCPYGATE_ADMIN_PASSWORD_FILE` 控制旧镜像和兼容命令是否保存自动生成的初始密码，不控制设置码。网页建号不会生成明文密码文件。

### 重置管理员密码

在部署主机的 Bash 中进入当前 Compose 项目，确认使用的是原数据目录和本分支的新镜像。以下命令从标准输入读取新密码，不回显密码，也不把它写进命令行参数：

```bash
(
  IFS= read -rs -p '新管理员密码：' new_pass || exit 1
  printf '\n'
  printf '%s\n' "$new_pass" | docker compose exec -T scrcpygate /app/bin/scrcpygate reset-admin --stdin
)
```

优先重置名为 `admin` 的管理员，否则只重置唯一的管理员。没有可确定的目标时不会建号或改密。成功后该账号的旧会话失效，直接用新密码登录。旧版 `./deploy.sh --reset-admin` 仍生成并显示临时密码，不要把输出保存到日志。

## OIDC 单点登录

默认关闭。先初始化本地管理员，设置 HTTPS 的 `PUBLIC_BASE_URL`，确保反向代理传递正确的主机名和协议。在身份服务登记完整回调地址 `https://gate.example.com/auth/oidc/callback`，将示例域名和端口换成实际值。签发方需支持 OIDC 发现、授权码流程、PKCE S256 和 `openid` 范围。

1. 在网关的 `.env` 中设置 `OIDC_ISSUER`、`OIDC_CLIENT_ID` 和 `OIDC_CLIENT_SECRET`。也可以用 `OIDC_CLIENT_SECRET_FILE` 指向容器内挂载的密钥文件，两种密钥来源只选一种。独立运行时请将变量传给进程。重建网关后生效。
2. 用原密码登录，在「账户设置」里输入当前密码并绑定单点登录。网关按签发方和用户标识匹配已绑定账户。角色、到期时间、停用状态和设备权限继续由本地管理，首次设置和强制改密仍使用本地密码。
3. 退出并验证单点登录后，可设置 `OIDC_AUTO_LOGIN=true` 自动跳转。访问 `/login?local=1` 可直接使用本地密码。退出网关后，共用设备还需单独退出身份服务。

解绑或由管理员重置密码会撤销绑定和相关会话。用户自行改密保留绑定。更换签发方前先解绑。移除 OIDC 配置并重建网关可停用单点登录，已绑定的账户和本地登录仍然可用。

## 运行参数

默认无需 YAML。管理员可在后台按用途调整运行参数。各页面独立保存，点击「继承」后再保存即可撤销该字段的覆盖。

| 后台入口 | 设置内容 |
| --- | --- |
| 画质与传输 → 运行设置 | 全局 WebRTC 开关、视频编码、传输与连接、ADB 与设备探测。选择单台设备可配置编码和 WebRTC |
| 安全机制 → 登录与会话 | 登录有效期、保持登录、会话上限和当前会话 |
| 安全机制 → 网络访问 | [来源 IP、HTTP 范围与生效中的白名单](#网络访问) |
| 安全机制 → 访问明细 | [按需采集、保留时长、筛选与导出](#访问明细与-ip-封禁) |
| 站点设置 | 站点名称、登录公告、版本号显示和只读部署诊断 |
| 日志审计 → 存储与维护 | 日志级别、文件轮转、审计记录和运行日志的保留时长 |

需要在多台主机上复用同一套初始值时，可按以下步骤部署。

1. 将 [示例](../../config.example.yaml) 复制为 `./data/config.yaml`。自定义挂载目录时用实际宿主数据目录。只保留需要的分组和字段。
2. 在项目 `.env` 中写入 `SCRCPYGATE_CONFIG_FILE=/app/data/config.yaml`，然后执行 `docker compose up -d`。路径以容器内为准。直接运行 Go 网关时请导出指向本地文件的同名环境变量。
3. 修改 YAML 后执行 `docker compose restart scrcpygate`。修改环境变量或移除配置路径后执行 `docker compose up -d` 以重建容器。
4. 在后台检查继承来源和数值。已有覆盖需要点击“继承”并保存后，才会采用下一级设置。

同一字段优先级从高到低为设备编码设置、全局后台设置、非空环境变量、YAML、Compose 默认值、应用默认值。设备码率仍受全局上限约束。
YAML 使用下表的分组名和原始键名，区分大小写。数值和布尔值不要加引号。小写字段仅支持 YAML 和后台。
仅允许以下运行参数。密钥、访问边界和端口请使用部署环境配置。显式指定的文件必须可读且不超过 64 KiB，未知键、重复键、别名和无效值会阻止启动。若保存的队列限制与新 YAML 冲突，请先恢复原文件，再通过后台调整限制。
下表默认值按 Compose 部署列出。队列软限制必须小于容量，启动等待不能超过流健康超时。

### `encoder`

设备或全局设置，下次启动投屏生效。

| 配置项 | 用途 | 默认值 | 可选值或范围 |
| --- | --- | --- | --- |
| `SCRCPY_BITRATE_MODE` | 码率模式 | `auto` | auto / cbr / vbr |
| `SG_AUTO_UPLINK_MBPS` | 自动档每台设备的上行预算 (Mbps) | `10.0` | 0.5 – 1000，预留 20% 余量 |
| `SG_AUTO_RATE_POLICY` | 自动档反馈策略 | `controller_first` | shared / controller_first |
| `max_mbps` | 码率上限 (Mbps) | `100.0` | 0.1 – 100 |
| `SCRCPY_I_FRAME_INTERVAL` | 关键帧间隔 (秒) | `1` | 1 – 60 |
| `SCRCPY_LOW_LATENCY_ENCODER_HINTS` | 低延迟提示 | `true` | true / false |

内置和自定义画质预设的目标码率均可设为 **0.1–100 Mbps**。升级不改原预设，也不覆盖已保存的限速。若仍卡在 10 Mbps，检查全局、单台设备和 YAML 的 `max_mbps`；设备不能突破全局上限。修改后重新起流。

新安装默认采用自动预算。升级时仅对旧版两个带宽字段都为空的记录启用一次自动档，已设置的固定档保持原样。可在「画质档位 → 网络带宽预设」选「自定义」关闭自动预算，保存后重启仍有效。「调整上行预算」可以跳转到全局或单设备的预算配置。

网络预设选「自定义」时不再额外限速，但仍受设备编码能力约束。使用「自动」时，单人观看若要达到 100 Mbps 的目标，扣除 20% 余量前的预算至少需 125 Mbps。目标码率不等于实际带宽。

`SG_AUTO_UPLINK_MBPS` 可从 Compose 使用的宿主环境或 `--env-file` 设置。没有传入该变量时，常规服务仍读取服务 `.env` 中的值。
显式传入空值则忽略环境预算，回落到 YAML 或应用默认值。后台已保存的全局或设备覆盖仍优先，新的预算在设备下次起流时应用。

默认采用控制者优先策略。在「画质与传输 → 运行设置 → 视频编码」设置全局或单台设备的 `SG_AUTO_RATE_POLICY`。
仅网络档为「自动」时生效，修改后从**该设备下次起流**开始使用；加入已有共享流不会切换配置。
`shared` 延用原策略。选择 `controller_first` 时，以当前控制者的 RTT、WebRTC 丢包或探测超时判断，而不以旁观者的网络反馈调低目标。
控制权交接后随新租约切换；找不到唯一匹配的非宫格观看端、控制者在最近 2.5 秒内没有有效反馈，或无法读取有效租约时，暂用共享策略。
所有观看端仍计入预算。网关观测到队列满、丢帧、实际输出按观看人数估算超预算，仍可触发全体降码率。
这不是每人的独立编码或硬限速；在控制者优先时，弱网旁观者可能更卡。

工作台会显示预留 20% 后的有效视频预算、在线观看端数和最低目标下可支撑的观看端数（通常按每端 0.1 Mbps 估算）。
例如配置 0.5 Mbps 后，视频预算为 0.4 Mbps，4 端刚好满足最低目标，第 5 端加入时会提示「上行预算不足」。
提示不会拒绝新观看者或断开现有连接；实际流量仍可能超过目标。修改预算后从该设备下次起流生效。

**回退：** 当前版本内切回 `shared` 并重新起流即可。若要回退至旧版本，请[恢复配套的数据库和配置](guide.zh.md#升级已有网关)。不支持 `SG_AUTO_RATE_POLICY` 的旧版本无法识别该字段，即使值为 `shared` 也一样。

### `adb`

全局设置，下次检测生效。

| 配置项 | 用途 | 默认值 | 可选值或范围 |
| --- | --- | --- | --- |
| `SCRCPY_CODEC_PROBE` | 自动检测编码能力 | `true` | true / false |
| `cache_seconds` | 能力缓存 (秒) | `86400` | 60 – 604800 |
| `retry_seconds` | 探测失败重试间隔 (秒) | `300` | 10 – 86400 |
| `probe_timeout` | 探测执行超时 (秒) | `4` | 1 – 30 |
| `ADB_AUTOCONNECT` | 自动连接 | `true` | true / false |
| `ADB_HEARTBEAT_INTERVAL` | 心跳间隔 (秒) | `15` | 3 – 3600 |
| `ADB_CONNECT_TIMEOUT` | 连接超时 (秒) | `8` | 2 – 60 |
| `ADB_RECONNECT_BACKOFF` | 重连退避 (秒) | `5` | 1 – 300 |
| `ADB_HEARTBEAT_CONCURRENCY` | 并发检测数 | `4` | 1 – 32 |

### `transport`

在「画质与传输 → 运行设置」的「应用范围」选择设备，打开「WebRTC 视频（5.1 · raw）」并保存。全局开关在「全局设置 → 传输与连接」。下次起流时，开启的设备在单设备模式优先使用 WebRTC，连接失败会回退到 WebSocket。关闭设备开关或使用宫格时，浏览器通过 WebSocket 播放视频。

单设备 WebSocket 的 H.264 raw-v2 视频在支持的 HTTPS 或本机安全页面上优先使用 WebCodecs。普通局域网 HTTP、宫格、旧协议或解码初始化失败时自动使用 JMuxer 和 MSE。可在当前标签页执行 `sessionStorage.setItem('sg.webcodecs', '0')` 并重新投屏来排查兼容性。执行 `sessionStorage.removeItem('sg.webcodecs')` 并重新投屏即可恢复。

RK3588 探测到 `c2.rk.avc.encoder` 时，开启低延迟提示的 raw 视频会把 1–60 fps 的帧率上限同步给硬件编码器，避免 20 fps 档按 60 帧计算一秒的关键帧间隔。WS 与 WebRTC 共用此规则。码率模式保持原设置。设备详情列出的是候选编码器，H.265 和 AV1 仅供查看。

全局开关关闭后，新投屏使用普通 scrcpy，新加入现有投屏的观看端使用 WebSocket。已有 WebRTC 连接继续播放。重新开启后沿用各设备的选择。WebRTC 仅支持 Raw v2。指定 `SG_RTC_TARGET` 时，仅允许完整地址匹配的设备使用 WebRTC，且默认对该设备开启。留空时由管理员逐台开启。

| 配置项 | 用途 | 默认值 | 可选值或范围 |
| --- | --- | --- | --- |
| `SG_RTC_ENABLED` | 允许按设备使用 WebRTC | `true` | true / false |
| `VIDEO_QUEUE_MAXSIZE` | 队列容量 (项) | `24` | 8 – 256 |
| `VIDEO_QUEUE_SOFT_LIMIT` | 软限制 (项，0 跟随容量) | `0` | 0 – 255 |
| `VIDEO_QUEUE_MAX_BYTES` | 队列字节上限 | `8388608` | 262144 – 67108864 |
| `MAX_VIDEO_CONNECTIONS_PER_USER` | 每用户视频连接上限 | `4` | 1 – 128 |
| `VIDEO_SEND_TIMEOUT_SECONDS` | 视频发送超时 (秒) | `3.0` | 1 – 60 |
| `VIDEO_RESET_COOLDOWN` | 重置冷却 (秒) | `0.75` | 0.1 – 60 |
| `SCRCPY_STREAM_START_RESPONSE_TIMEOUT` | 启动等待 (秒) | `0.5` | 0.25 – 30 |
| `MIRROR_VIEWER_DISCONNECT_GRACE` | 断线宽限 (秒) | `5.0` | 1 – 600 |

### `logs`

全局设置，应用日志即时生效，设备日志在下次起流生效。

| 配置项 | 用途 | 默认值 | 可选值或范围 |
| --- | --- | --- | --- |
| `LOG_LEVEL` | 应用日志级别 | `INFO` | DEBUG / INFO / WARNING / ERROR |
| `SCRCPY_SERVER_LOG_LEVEL` | 设备端日志级别（下次起流） | `VERBOSE` | VERBOSE / DEBUG / INFO / WARN / ERROR |
| `LOG_FILE_ENABLED` | 写入日志文件 | `true` | true / false |
| `LOG_MAX_BYTES` | 单文件字节上限 | `5242880` | 262144 – 1073741824 |
| `LOG_BACKUP_COUNT` | 日志备份份数 | `5` | 1 – 50 |

### `sessions`

管理员在 **安全机制 → 登录与会话** 中修改登录策略。普通登录以空闲期限和绝对期限中较早者为准，保持登录使用角色对应的固定期限。更改策略不会立即踢出已有会话。新登录按当前数量上限淘汰最旧会话，已有普通会话续期不能超过签发时的绝对期限。需要立即停止访问时请撤销会话。

| 配置项 | 用途 | 默认值 | 范围 |
| --- | --- | --- | --- |
| `REMEMBER_ENABLED` | 是否允许保持登录，关闭后隐藏复选框并在服务端忽略请求 | true | true / false |
| `SESSION_IDLE_HOURS` | 普通登录空闲小时数 | 12 | 1–168 |
| `SESSION_MAX_DAYS` | 普通登录最长天数 | 7 | 1–90 |
| `REMEMBER_ADMIN_DAYS` | 管理员保持登录天数 | 7 | 1–90 |
| `REMEMBER_USER_DAYS` | 用户保持登录天数 | 30 | 1–365 |
| `MAX_SESSIONS_PER_USER` | 每人会话数，0 不限 | 5 | 0–500 |

### `login`

| 配置项 | 用途 | 默认值 | 范围 |
| --- | --- | --- | --- |
| `site_title` | 登录页名称 | ScrcpyGate | 1–40 字符 |
| `login_notice` | 公开纯文本公告，禁止填写秘密 | 空 | 0–240 字符 |
| `show_version` | 登录页显示版本号 | true | true / false |

## 旧版运行参数

升级前，请[备份旧版并核对访问策略](guide.zh.md#升级已有网关)。原来启用 GeoIP 限制的站点须**先验证替代规则，再用旧版关闭限制**。强制执行或无效的模式会阻止升级。请从部署环境移除 `GEO_MODE` 和其他已停用的 `GEO_*` 变量。

如果挂载了旧版运行参数 YAML，建议从 `adb` 组移除 `ADB_ROTATION_RESTART_FALLBACK`、`ADB_ROTATION_POLL_INTERVAL`，从 `logs` 组移除 `VIEWER_WATCH_RETENTION_DAYS`。网关在原分组中会忽略这三个旧字段，其他未知键仍会报错。请对照[当前示例](../../config.example.yaml)检查其余字段。迁移至 v4 会清理库内的废弃设置，不会改写外部配置文件。语言和主题由浏览器保存，后台仍可设置登录页名称。

## 启动前检查

使用与部署时相同的 Compose 文件执行 `docker compose config --quiet`，核对 Compose 配置。脚本管理的站点可用 `./deploy.sh --check` 检查环境和服务，用 `./deploy.sh --check-production` 检查生产配置。

启动后用 `docker compose exec scrcpygate /app/bin/scrcpygate healthcheck` 探测 `/healthz`。这不会验证 ADB 或外部代理。`PUBLIC_BASE_URL` 为 HTTPS 时始终启用安全 Cookie。

升级前核对旧配置。布尔值使用 true/false、yes/no、on/off 或 1/0。无效的安全开关、运行参数越界、开启代理时使用无效网段或全网段都会阻止启动。旧配置中曾依靠自动截断的数值请改为表内允许范围。关闭代理信任时不会解析或使用代理列表进行鉴权。

## 密钥文件

可在 Compose 服务下挂载只读文件，使用容器内路径。请确保容器用户有读取权限。明文变量与对应文件路径不能同时非空。修改后请重启服务。

```yaml
services:
  scrcpygate:
    environment:
      INITIAL_ADMIN_PASSWORD_FILE: /run/secrets/admin_password
    secrets:
      - admin_password
secrets:
  admin_password:
    file: ./secrets/admin_password
```

如需在网页创建管理员，请省略示例中的 `INITIAL_ADMIN_PASSWORD_FILE` 和对应的密钥。

### ALAS++ 通知转发

转发默认关闭。现有的 ALAS++ 独立推送和 QQ 模板继续生效，升级不会修改实例。网关只读巡检和退出后按需启动的设置保持原样。

1. 管理员在「ALAS → 通知转发」启用转发，填写 ALAS++ 实际可达的网关地址，例如 `https://gate.example.com`。仅填写协议、主机和可选端口。独立容器的 `127.0.0.1` 指向自身。请确保反向代理和 Gate 的 Host、来源网络、HTTPS 规则允许 ALAS++ 向 `/api/alas/notifications` 发送 POST。
2. Gate 只处理已绑定的实例。运行中会等待停机，已手填的 OnePush 配置按实例确认后才切换。点击「刷新转发状态」核对手工修改。接口通过 ReDawnUI 的 `config.patch` 核对旧值，只写入 `Alas.Error.OnePushConfig`。转发与恢复期间暂停 QQ 模板同步。
3. 管理员和有相应设备查看权限的绑定用户可收到站内通知。需要外发时，在「通知推送」另外启用「ALAS 实例异常」。实例崩溃、调度卡住和重启次数超限按管理员当前账户状态和 QQ 收件配置投递。成功重启只记普通通知。
4. 关闭转发后旧凭据立即失效。保留 ALAS++ 连接直到完成恢复。手工改动的字段会保留，已失效的网关模板收件人不会恢复。要复制或删除托管实例，请先关闭转发并等待恢复。若实例已在外部删除，核对实例名后才可选择「放弃恢复」，此操作会删除该实例的通知备份。

### ALAS 与 OnePush 密钥

Gate 用同一把本地密钥分别加密 ReDawnUI 密码（`v1:`）、OnePush 配置（`p1:`）和逐实例通知备份（`r1:`）。这不是 WebUI 密码。Go 沿用原密文格式，无需转换。请随数据库安全备份原密钥，解密失败时应恢复原密钥，不要重新生成。

- 生产环境通过密钥管理服务注入 `ALAS_TOKEN_ENCRYPTION_KEY`（32 字节，十六进制或 URL 安全 Base64 编码）。未注入时使用 `ALAS_TOKEN_ENCRYPTION_KEY_FILE`，标准 Compose 路径为 `/app/data/.alas-token-encryption-key`。全新安装时 Go 服务会在启动时配置本地密钥。
- 只读检查：`docker compose exec scrcpygate /app/bin/scrcpygate alas-token-status --check`。命令只报告脱敏状态，不检查 WebUI 是否在线。
- 轮换前先备份。让服务和命令行使用同一数据目录、新的当前密钥和临时的 `ALAS_TOKEN_ENCRYPTION_KEY_PREVIOUS`（旧密钥）。重建容器使配置生效，再执行 `docker compose exec scrcpygate /app/bin/scrcpygate migrate-alas-token`。确认 `ok=true`、`needs_rotation=false`，复核连接和推送，再撤掉旧密钥并重建容器复查。对应的脚本命令是 `./deploy.sh --migrate-alas-token` 和 `./deploy.sh --token-status`。

## 网络访问

管理员打开 **安全机制 → 网络访问**（`/security#network`）。首次保存前沿用原部署规则，表单只显示建议值。请先[备份数据](guide.zh.md#备份与恢复)，设置导入和重置都不会改动网络访问策略。

1. 核对网关识别的来源 IP 和协议。如与实际不符，先检查[反向代理](#反向代理最小配置)。要限制为仅 HTTPS，请先通过 HTTPS 访问后台。
2. 选「访问范围」：`local` 仅允许回环地址；`lan` 包括回环地址、RFC 1918 私有 IPv4 和 IPv6 唯一本地地址（ULA）；`public` 包含所有来源。
3. 选「允许 HTTP 的范围」：`none`（仅 HTTPS）、`local`、`lan` 或 `public`，不能超过访问范围。例如访问范围选 `public`、HTTP 选 `local`，则回环以外的来源必须使用 HTTPS。启用安全 Cookie（`SESSION_COOKIE_SECURE=true` 或 `PUBLIC_BASE_URL` 使用 HTTPS）时，HTTP 强制为 `none`，不能在此页关闭这项保护。
4. 「来源 IP 白名单」可留空，表示不额外限制。最多填 256 个 IP 或 CIDR 网段，用逗号或换行分隔。填写时**务必包含自己的来源**：所有访问者须同时满足白名单和范围限制。加入白名单不会解除 IP 封禁。

例如，手机在可信局域网内使用 HTTP 访问时，两项范围都选 `lan`。如果还需要外网访问，可把访问范围改为 `public`，HTTP 仍选 `lan`，这样外网必须走 HTTPS。网关会拒绝保存把当前连接挡在外面的规则。

**对外访问建议使用 HTTPS。** 明文 HTTP 可能泄露密码和会话 Cookie。允许回环以外的来源使用 HTTP 时，每次保存都需确认风险。配置后，在允许的 HTTP 页面上，即使浏览器不提供 Web Crypto，也能计算登录验证所需的证明；这不会跳过登录验证或授予额外权限。

保存后立即生效，不再符合规则的 WebSocket 连接会断开。`/healthz` 不受这项策略限制。保存不会修改部署配置、发布端口或调整防火墙。若无法进入后台，请从仍被允许的地址和协议重新连接，必要时使用变更前的备份恢复。

只读区展示**实际生效的规则**，不额外放行 HTTP。`Host` 校验请求的目标主机名，`Origin` 校验浏览器来源；只有可信代理 IP 可提供转发信息。ALAS 主机名和网段限制网关的**出站连接**（主机名匹配，或解析出的所有 IP 均在允许网段内）。OnePush 通知目标白名单用于放行私网目标，公网目标仍须使用 HTTPS。

## 访问明细与 IP 封禁

1. 管理员打开 **安全机制 → 访问明细 → 采集与保留设置**。访问明细默认不采集，设置自动保存。默认保留 7 天，也可选 1、3、7、15、30 天或不按天清理。即使不按天清理，也有 20 万条的上限。
2. 按时间（默认最近 24 小时）、来源 IP、状态码或类别、处理结果、封禁状态、身份、请求类型筛选，按需包含后台轮询。遇到「网络访问限制」请核对[网络访问](#网络访问)中的规则，解除 IP 封禁不会改变这些规则。
3. 可刷新或加载更多明细。选择「导出 CSV」或「导出 JSON」，最多下载**最新 10,000 条符合筛选条件的记录**，不限于当前页。需要缩小导出范围时，请先收紧筛选条件。妥善保管含 IP 和账号信息的文件。
4. 可从明细封禁来源，或到 **安全机制 → IP 封禁** 设置临时或永久封禁、查询历史、解除封禁。关闭采集不会停用封禁或网络策略。

「日志审计 → 安全审计」独立记录登录、授权、设备操作和控制权变更。可筛选事件、查看详情、校验审计链或导出当前视图。导出完整日志时会打包保留的审计记录、完整性信息和运行日志，不受筛选和分页限制。

## 反向代理最小配置

反向代理部署至少设置公网地址和来源边界。例如：

```dotenv
PUBLIC_BASE_URL=https://scrcpy.example.com
ALLOWED_HOSTS=scrcpy.example.com
ALLOWED_ORIGINS=https://scrcpy.example.com
TRUST_PROXY=true
TRUSTED_PROXY_IPS=127.0.0.1,::1
SESSION_COOKIE_SECURE=true
```

不要仅凭私网地址信任代理。请显式开启 `TRUST_PROXY`，`TRUSTED_PROXY_IPS` 只填网关实际看到的可信代理地址。上例假定网关看到的是回环地址。保存网络访问策略后，可信代理必须**覆盖**客户端传入的转发头，同时发送 `X-Forwarded-For`（真实客户端 IP）和 `X-Forwarded-Proto`（客户端使用的 `http` 或 `https`），WebSocket 升级请求也不例外。不要为了绕过来源校验而打开 `ALLOW_NULL_ORIGIN` 或 `ALLOW_MISSING_WEBSOCKET_ORIGIN`。

## 高级变量

高级变量保留环境覆盖能力，适用于压测、异常设备和受控运维场景。

- `ADB_*` 控制设备探测、心跳和重连。
- `SCRCPY_*` 控制编码器提示、Raw v2 限制、连接超时和 socket keepalive。
- `VIDEO_*`、`MIRROR_*` 控制队列、观看预约和投屏清理。
- `ALAS_*` 控制 ALAS 代理大小、策略遍历预算、出口限制和每日健康检查。
- `LOGIN_*`、`MIN_PASSWORD_LENGTH`、`PASSWORD_PBKDF2_ITERATIONS` 控制登录保护和密码策略。
- `LOG_*`、`AUDIT_*` 控制日志输出、队列和审计保留边界。

未列出的变量仍可按 `.env.example` 覆盖。变量值只在进程启动或模块初始化时读取的，修改后需要重启容器。
数据库设置不会被环境默认值重置，现有数据库值继续优先于对应的默认设置。

## Compose 规则

Compose 的插值和容器环境是两个阶段。`${VAR:-default}` 在 Compose 解析阶段处理，`env_file` 将变量传入容器，
服务中的 `environment` 显式值优先级更高。宿主 shell 变量也不会自动进入容器，除非 Compose 显式声明。

使用 `--env-file` 时，请在指定文件中一并填写 `SCRCPYGATE_CONFIG_FILE` 等需要透传的变量。服务的同名空映射可能覆盖项目 `.env` 中的值。

官方参考：

- [Docker Compose 环境变量](https://docs.docker.com/compose/how-tos/environment-variables/)
- [Docker Compose 环境变量优先级](https://docs.docker.com/compose/how-tos/environment-variables/envvars-precedence/)
- [Compose `env_file` 规范](https://docs.docker.com/reference/compose-file/container-spec/#env_file)
- [Compose 插值](https://docs.docker.com/reference/compose-file/interpolation/)

## 登录验证与锁定

在 **安全机制 → 登录保护** 中调整。关闭人机验证后，失败计数与来源锁定仍可单独使用。启用时，`LOGIN_CAPTCHA_AFTER_FAILURES` 必须小于 `LOGIN_RATE_LIMIT_MAX`。升级前请检查旧配置。锁定时长由 `LOGIN_LOCKOUT_SECONDS` 或后台保存的值决定，登录页以分、秒显示倒计时，结束后再次查询服务端。

未配置[网络访问](#网络访问)时，内置验证仍需 Web Crypto。公网请使用 HTTPS，本地调试可用 localhost。登录页的“验证已就绪”表示浏览器已准备好提交结果。服务端会在登录时校验，客户端倒计时预留 1 秒用于提交。修改用户名或过期后需重新验证。后台试算使用当前浏览器估计耗时，建议使用低性能手机复核。计算限时 30 秒，有效期过短可能提前结束验证。

## 登录会话与升级

- 将 `PUBLIC_BASE_URL` 设置为实际对外 HTTPS 地址。HTTPS 部署使用 `__Host-wsid`，固定 Secure、HttpOnly、SameSite=Strict 和根路径，不设置 Domain。旧版 `wsid` 不再作为 HTTPS 登录凭据，升级后需要重新登录。HTTP 仅建议用于本机开发。
- 每次登录重新签发会话。改密同时替换当前会话和 CSRF 令牌、撤销其他会话并关闭已有实时连接。当前浏览器刷新工作台，不延长原到期时间，改密后需再次登录才能重新选择保持登录。其他标签页需要刷新。
- 工作台右上角打开账户，输入当前密码并点击“退出其他设备”。这会保留当前会话，包括共享同一 Cookie 的其他标签页。管理员重置已有账户密码或删除用户时需在请求体提供自己的 `current_password`。更新使用这些接口的自定义客户端后再升级。
- 上次登录 IP 改变或与最近一条会话的浏览器标识不同时，会向本人发送站内提醒。网络切换或使用无痕窗口也可能触发。标识仅用于提示，不作为身份凭据。

## 投屏自动停止策略

在 **后台管理 → 画质与传输 → 自动停止策略** 设置。策略存入 SQLite，无需修改 Compose。以下为新安装的默认值，升级后请刷新已打开的工作台。

- **按工作台焦点计时（默认开启）**：工作台可见且获得焦点时不限时。页面隐藏或窗口失去焦点时累计离开时间，先宽限 30 秒，再倒计时 300 秒。短暂返回只暂停计时，连续聚焦 10 秒才清零。
- **关闭焦点模式**：分别计时。工作台无操作 30 分钟或页面隐藏 5 分钟，先到期的规则会停止当前观看。多窗口可以单独豁免无操作计时。还可开启单独的失焦计时和连续投屏时限，两项默认关闭。连续投屏时限按观看端独立计算，可允许控制操作续期。到期不会停止其他人的观看。
- **两种模式均适用**：5 分钟内没有成功的设备控制操作会释放控制权，仍可观看。默认在最后 60 秒提醒，不额外延长时限，设为 0 可关闭提醒。后台冻结时可能看不到提醒，服务端仍按浏览器最后上报的状态检查。

点击、拖动、滚动和键盘输入会重置观看空闲时间。鼠标经过、视频刷新、心跳和自动重连不会延时。「继续观看」仅重置无操作计时。自动停止后需手动开始观看。

正常离开和网络断线共用传输设置中的断线宽限（`MIRROR_VIEWER_DISCONNECT_GRACE`，默认 5 秒）。最后一位观看者离开后，宽限期结束时仍无观看端或待连接的预约，网关才会停止编码。

## ALAS 访问与自动行为

账户到期或停用时，Gate 撤销访问、关闭相关连接并回收控制权，不会停止 ALAS 实例。需要停止任务时，请由有运行权限的用户手动操作；ALAS 的收尾设置可能会关闭游戏或模拟器。

定时巡检和「退出后按需启动 ALAS」彼此独立，默认都关闭。前者只报告异常。后者按用户启用：该用户最后一个页面断开约 60 秒后，Gate 复核账号、设备授权、绑定和运行权限，仅尝试启动状态为 `stopped` 或 `error` 的关联实例。等待期间重新连接会取消本次检查。

若要让手动停止的实例保持停止，请核对所有共享用户的退出设置以及 ALAS 自身的恢复设置。旧站点请先看[迁移与回退](guide.zh.md#旧站点升级)。
