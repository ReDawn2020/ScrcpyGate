# ReDawnGate：连接 ALAS++ 原生 WebUI

适用于 `ReDawnGate` 分支的 Python 服务和 Go 预览服务。**先启动 ALAS++，再在 Gate 中连接它。** 启动器或 ALAS 容器仍负责安装、更新和启动 WebUI；Gate 管理员可直接操作原生面板。无需下载 Gyre 配套包、修改 Python 环境或挂载 ALAS 配置目录。

## 首次接入

首次启动全新 Gate 且未预设管理员时，在 `/login` 自行设置管理员用户名并输入两次密码。直接从本机回环地址访问时无需初始化码；跨主机、反向代理或容器桥接时，按页面提示从 Gate 数据目录的 `admin_setup_code.txt` 读取一次性码。建号后自动登录，初始化入口关闭。已有用户和预设管理员继续正常登录，升级不会要求重新建号。

1. 用原启动器或容器启动 ALAS++，确认浏览器能打开 ReDawnUI。记下 **WebUI 地址和访问密码**，不要使用 Gate 管理员密码、启动器的内部登录信息或 Gyre Token。
2. 管理员在 Gate 打开 **ALAS 管理**（`/alas`）。新站点向导默认选择 **ReDawn · ALAS++ 原生 WebUI**。填入下表对应的地址和密码，点击 **验证并连接**。旧站点或已跳过向导的站点，从 **连接设置** 进入，选择 ReDawn，打开「启用 ALAS 服务」和所需的工作台开关，检查后保存。
3. 在 **配置目录** 核对实例名、状态和当前任务。已连接但目录为空时，用 **新建实例**；从已有配置派生时，选中源实例再点 **复制实例**。复制后在原生面板核对模拟器、游戏包及推送目标，再决定是否启动。连接和刷新不会自动创建实例。
4. 在 **用户与归属 → 新增关联** 选用户、设备和实例，确认观看权限，按需分配运行、编辑及默认配置。登录普通账号，在工作台选择设备，打开 ALAS 浮窗，确认仅能访问所选实例。
5. 同一设备关联多个实例时，在工作台 **ALAS → 选择配置** 切换，核对当前任务再启停。切换只改变本页的操作目标，不会启停实例或改写默认绑定；已打开的旧浮窗会关闭。

地址以 **Gate 服务所在的网络** 为准。只填协议、主机和实际端口，不带页面路径、`#/`、密码、`/healthz` 或 `/api/v1/ws`。

| 部署方式 | 地址示例 | 注意事项 |
| --- | --- | --- |
| Windows 同机、Linux 同机或同宿主机的 host 网络 | `http://127.0.0.1:22267` | 仅当实际连接为回环且 WebUI 未设密码时可留空。启动器能自动登录不代表 WebUI 免密。 |
| 同一 Docker 网络的两个容器 | `http://alas:22267` | 把 `alas` 换成实际服务名，使用容器内部端口。桥接容器的 `127.0.0.1` 不是宿主机。 |
| 不同主机，或桥接容器访问宿主机 | `http://192.168.1.20:22267` | WebUI 须监听可达的受保护接口，限制来源，并启用 WebUI 密码。 |

非回环连接必须由上游要求密码认证。启动器配套的 ALAS 容器可用 `ALAS_WEBUI_PASSWORD` 或 `ALAS_WEBUI_PASSWORD_FILE` 设置密码，这两个变量属于 **ALAS 容器**。只连接自己信任的 WebUI，不要把它直接暴露到公网；跨不可信网络应使用受信任的 HTTPS 或安全隧道。Gate 浏览器入口也应使用 HTTPS。

## 从本分支运行 Gate

仓库默认的远端 `:dev` 镜像不一定包含本分支。下列方式选一种即可。不要让两个 Gate 进程共用正在写入的数据目录、控制同一设备或同时消费推送队列。

- **Windows Go 预览**：在本分支仓库根目录执行 `powershell -NoProfile -File tools/build-preview.ps1`，将生成的 ZIP 解压到独立可写目录，运行 `start-preview.bat`。打开 `http://127.0.0.1:15000/login`。首次登录、ADB 与 OnePush 依赖见 [Go 预览说明](../../server/PREVIEW.md)。不要只复制可执行文件，需保留配套的 `static/` 等目录。
- **Python 本地开发**：按[本地开发](guide.zh.md#本地开发)安装 Gate 依赖并使用独立的 `WEB_SCRCPY_DATA_DIR`。新目录若未配置密钥，在相同环境和数据目录下先运行 `python -m app.cli generate-alas-key`。已有加密数据须恢复原密钥，不能用新密钥替代。
- **Linux Docker 默认 Python 服务**：在本分支源码根目录构建本地镜像。以下示例用于没有同名容器、端口未占用的新部署；已有站点先按下节备份并沿用原数据目录、权限和网络配置。

```sh
docker build -t scrcpygate:redawngate .
sudo install -d -m 700 -o 100 -g 101 ./data
SCRCPYGATE_IMAGE=scrcpygate:redawngate docker compose -f compose.yaml up -d --no-build --pull never --wait
```

默认 Gate 登录地址是 `http://127.0.0.1:5000/login`。首次登录方式见 [Docker Compose](guide.zh.md#docker-compose)。后续重建也要指定本地镜像名，或在站点的 `.env` 中固定 `SCRCPYGATE_IMAGE=scrcpygate:redawngate`。使用桥接网络时，确认两个服务在同一网络或 WebUI 另有可达地址。

## 管理员与任务可见性

- 工作台把本设备关联的配置放在前面，再补齐上游其余实例。管理员可在浮窗或独立窗口切换实例、新建、复制、导入、导出、删除配置，以及修改自动启动和运行记忆。切换原生标签不改变投屏设备或工作台当前选项。删除实例前核对 Gate 中的同名绑定，避免日后同名配置继承旧授权。
- 进入 **ALAS 管理 → 任务可见性**，选择全局默认或普通用户。可按分组、中文名、任务 ID 搜索；筛选时组操作仅修改匹配项。全局「默认」使用内置基线，用户「跟随」使用全局值，单独选择「显示」或「隐藏」优先。恢复默认只重置当前范围的草稿，需点保存。发生版本冲突时先记下草稿，再刷新合并。
- 打开管理页的任务目录或点击「刷新目录」时，Gate 从 `schema.get` 读取菜单、参数中的任务和中文名称。规则按任务 ID 保存，改显示名、移动分组无需重设；新增或改 ID 的未知任务会列出，默认不向普通用户开放。暂时移除的任务保留历史覆盖。若上游增加新的专用接口或改变协议，仍需适配代理；目录刷新不会自动授予新接口权限。
- 可见性不授予设备、编辑、运行权限，也不会停止后台任务。普通用户的菜单、搜索、配置、执行、状态与事件由服务端过滤。已有面板在权限变化后需重新鉴权。Gyre 保留原有固定策略。

### 原生设置与隐藏范围

管理员不套用普通用户的导航、任务和配置过滤。在线更新（状态、检查、确认、执行）、ALAS 重启、远程访问与 SSH 设置、独立 OCR 设置与服务重启、其他设置、原生偏好和共享背景图库按上游能力使用。更新、重启和远程访问会影响整个 ALAS 服务；只给可信人员管理员账号，使用 HTTPS 或可信隧道。Gate 不改变启动器和容器的更新能力，不回传用于连接上游的登录口令。

普通用户不能操作上述全局服务、管理实例或读写共享图库；原有本地偏好和按绑定查看、编辑、运行的权限不变。任务默认隐藏 `Alas`、`Benchmark`、`GameManager`、`Hook`、`HookOp`、`PowerLimit`，实际以全局及个人覆盖为准。修改任务可见性不会授予管理员功能。

原生图库依赖当前 WebSocket 签发的短期媒体票据。反代需保留 `Authorization`、`Range`、查询参数和同源请求头，上传限制至少 200 MiB；避免在访问日志记录含票据的查询串。若原生更新后暂时断开，等待 ALAS WebUI 恢复再重新打开。

## 升级、切换和回退

本轮从 `a4619e1` 合并 NEANC/ScrcpyGate `master` 至 `b6ea695`，保留双方历史，以本分支为底逐项移植。保留 ReDawnUI 原生面板与权限隔离、Gyre、Go/Python 两种后端和原部署入口。上游整套部署的固定设备绑定、首次克隆等待、镜像替换及移除代理不适用于此分支。后续同步从 `b6ea695` 往后比对；历史中包含上游提交不代表启用了所有上游功能。

- `3ba7587`、`2207226`：管理页把 WebUI 连接与单个实例状态分开。原生概览用一次 `instances.list`，目录失败不按绑定重复登录，也不把未检查的实例显示成断开。目录成功但指定实例不存在时仍报断开；旧 Runtime 的批量查询超时保留已查结果。只根据原生登录交互判定凭据问题，不解析 PyWebIO 表单。
- `9f29c0b`：上游改密或启用认证后，已授权的原生面板收到 `4502` 会暂停重连。管理员在「ALAS → 连接设置」检查并保存凭据，再点击「刷新面板」。网络断开仍走原生重试，`4403` 仍用于权限变化。`dd302c3` 的旧弹窗误关问题在本分支由浮窗的打开状态和动画代次检查处理，独立页不共用弹窗。
- `ba3783d`：首次网页建号要求合法的 `Origin`，反代须保留浏览器来源；旧账号登录方式不变。新站点的预设管理员密码遵守 `MIN_PASSWORD_LENGTH`；已建号站点启动不再要求保留初始化密码挂载。无需迁移账号或绑定，回退至 `a4619e1` 前须恢复旧版本依赖的挂载或移除旧挂载配置。

`44bf673` 到 `a4619e1` 已选择性同步上游至 `807e9a0`：

- `b16eb64`：定时巡检改为默认关闭。已有显式值继续生效；需要沿用原行为的站点，在常规 Compose 项目的 `.env` 中设置 `ALAS_HEALTH_CHECK_ENABLED=true` 并重建 Gate 服务。普通用户撤权时面板连接关闭；日志快照和实时事件中的私有链接、认证信息会被隐藏，管理员日志不变。
- `ef6e480`、`7cf7663`：原生管理概览未指定目标时，优先显示目录中存在的默认实例，否则显示首个真实实例。显式查询不改目标，不会改写旧绑定。手动按地址匹配时，无新增及读取失败也会显示提示。
- `c7d8986`：OnePush 写入前复核模板来源、绑定与收件人。同步期间切换模板或更改绑定时，先重新核对目标，再发起同步。
- `ba3783d`、`807e9a0`：保留首次网页自选用户名。忘记密码时可[通过标准输入重置已有管理员](configuration.zh.md#重置管理员密码)，兼容旧版临时密码命令。不要用重置命令创建新站点的第一个账号。

此前已同步 `fdc22b1`、`e8a6899`、`a693bb6`、`2988859`、`1b14506`、`1deaf81`，以下行为继续保留：

- 添加设备可填裸 IPv4 或 IPv6，默认补端口 5555；显式端口和 USB 序列号保留。保存、测试或重连网络设备会主动连接，后台心跳仍服从 `ADB_AUTOCONNECT`。不要重复登记同一地址。
- 日常访问明细新装默认关闭，不覆盖已有显式设置。关闭 ALAS 服务后，工作台隐藏入口并停止相应轮询，禁用不等于删除账号、绑定或停止上游游戏任务。后台守护重新启用可能需要约一分钟。
- 自动识别宿主机反代只适用于启用 Compose 默认配置、以 `127.0.0.1` 发布的桥接部署，且需配置非本地公网 URL 及可识别的私网默认网关。仅信任该网关单个地址。显式 `TRUST_PROXY=false` 或已有 `TRUSTED_PROXY_IPS` 不会被自动覆盖；主机网络和旧部署不强制迁移。确保反代重写转发头。

本地固定标签的镜像不会随 Git 推送自动更新。先备份，再用新提交构建目标架构镜像，同时更新程序和静态资源；在生效的 Compose 项目中仅替换 Gate 的镜像并重建该服务，保留原卷、密钥、网络和端口。核对健康检查、原账号、设备、任务目录及原生面板后再清理旧镜像。回退时保留新数据快照，不要直接覆盖升级后产生的数据。

- **已有 Gyre 站点**：旧库未写入 `alas_mode` 时按 Gyre 读取；已有令牌、非默认连接、绑定或跳过记录不会被首次向导自动覆盖。两种模式各自保存地址与凭据，一个站点同一时刻只启用一个上游。切换模式不复制 ALAS 实例或迁移其文件。
- **切换前先核对绑定**：Gate 继续按配置名使用原有授权。两个上游的同名实例若不是同一账号，先暂停相关用户访问、解除或调整旧关联，再切换并复核设备、共享权限、退出守护和 OnePush 模板。切换后关闭旧浮窗并重新打开。找不到的实例不会由状态查询补建。
- **检查不等于保存**：「检查连接」测试表单中的目标及凭据，不改当前服务。留空只沿用同模式、同地址保存的凭据。变更协议、主机或端口后须重填密码。清除连接凭据只影响当前模式，原生免密连接也要重新验证。站点设置导入不用于切换模式或导入密码。
- **备份**：升级前保存原版本、[Gate 数据和配置](guide.zh.md#备份与恢复)、`.env`、随库的 `.alas-token-encryption-key` 或外部密钥，以及 ALAS 自身的实例配置。Gate 的数据库备份不含远端 ALAS 数据。保管好密钥与备份，不要发到日志或工单。
- **回退**：仅回到旧连接时，在本分支切回 **Gyre · 旧版 Runtime API**，确认原 Runtime 可用后检查并保存。若要回退整个程序，先停止新 Gate，使用升级前的程序、数据快照及匹配密钥一起恢复。恢复 Gate 不会撤销向 ALAS 提交的配置变更或启停动作。

## 使用边界

| 操作 | ReDawn 模式的行为 |
| --- | --- |
| 绑定设备 | 按原生 `serial`（来自 `Alas.Emulator.Serial`）与 Gate 已有设备的网络 `host:port` 唯一匹配。只补管理员缺失的关联，不覆盖手动绑定。`auto`、回环、USB、本地模拟器或多个候选请手动选择。普通用户始终需要授权。 |
| 浮窗与独立窗口 | 普通用户每个面板只访问选定的授权实例。新窗口经 `standalone=1` 鉴权后直接进入代理页，无外层工具栏。管理员可操作全部实例及原生设置。 |
| 运行与停止 | 手动停止调用 `scheduler.stop`，会执行 ALAS 自己设置的收尾动作，**可能关闭游戏或模拟器**。运行中不做强制重启；更新中或断开时等待状态恢复。 |
| 自动行为 | 定时巡检默认关闭；即使开启，ReDawn 也只报告，不拉起手动停止或异常的实例。账号到期或停用撤销访问，不代替用户停止任务。Gyre 的到期停止策略不变。 |
| 退出后按需启动 | 按用户选择，默认关闭。开启后，最后一个页面离开约 60 秒，仍有运行权限且状态为 `stopped` / `error` 的关联实例才会尝试启动。若希望手动停止后一直保持停止，请关闭此项，并核对共享用户和 ALAS 本身的恢复设置。 |
| 保存与推送 | 原生配置使用 `config.patch`，按版本或字段旧值校验。冲突时先刷新再合并，不整份覆盖。OnePush 模板只更新 `Alas.Error.OnePushConfig`，不覆盖人工修改或替共享实例换收件人；目标运行或状态不明时不写入。 |

## 常见问题

- **启动器能打开，但 Gate 连接失败**：从 Gate 所在网络核对端口。`GET /healthz` 应返回 `ok: true` 和 `ui: ReDawnUI`；反向代理还须允许 `/api/v1/ws` 的 WebSocket 升级。仅能访问首页并不代表登录和 `instances.list` 成功。检查 `ALAS_ALLOWED_HOSTS`、`ALAS_ALLOWED_CIDRS`、证书和密码，不要改用启动器私有认证。
- **提示缺少密钥或解密失败**：先检查是否指向了正确的数据目录。Python 用 `python -m app.cli alas-token-status --check`，Go 用 `scrcpygate alas-token-status --check` 查看脱敏状态。恢复匹配的 `ALAS_TOKEN_ENCRYPTION_KEY` 或密钥文件。轮换时保留 `ALAS_TOKEN_ENCRYPTION_KEY_PREVIOUS`，按部署方式执行 `migrate-alas-token`，确认检查通过后才移除旧密钥。旧的 `clear-alas-token` 只清 Gyre Token。
- **管理员能看，普通用户不能看**：检查账号有效期、设备可见性、配置绑定、工作台开关和运行/编辑授权。若面板空白，检查 Gate 反代是否保留 `/alas/embed/` 下的请求路径、查询参数、Cookie 和 WebSocket；升级时同时更新服务端与静态资源。

## 开发维护

对照版本：Gate 基线 `alasgate`（`c789a53`），ALAS `ReDawnUI`（`a3bc40254`），启动器 `Alas-Launcher`（`7124838`）。本分支不改后两者。协议变化时先核对 ALAS 的 `module/api/router.py`、`protocol.py` 和 `socket.py`。

- **上游连接**：[Python 客户端](../../app/redawn.py) / [Go 客户端](../../server/internal/alas/redawn.go)。先识别健康端点，再建立 v1 WebSocket；需要认证时由服务端调用 `auth.login`。目录与状态共用短期 `instances.list` 快照，直接使用 `currentTask`。写入后使快照失效。
- **管理接口**：[Python 路由](../../app/routers/admin_alas.py) / [Go 路由](../../server/internal/api/alas.go)。`POST /api/admin/alas/instances` 接收 `{name, source?}`，只允许管理员显式新建或复制。原生 `PUT /api/admin/alas/config` 仅接受同名配置和读取时的 `revision`，目标须停止或异常；检查返回体 `ok`，版本冲突时 `status_code` 为 `409`。
- **浮窗**：[共享权限表](../../static/shared/redawn-policy.json) 和 [页面适配脚本](../../static/shared/redawn-embed.js) 必须随包发布。权限由 [Python 面板](../../app/redawn_panel.py) 和 [Go 面板](../../server/internal/api/redawn_panel_rpc.go) 执行，不能只隐藏按钮。增加 RPC 时同时核对请求实例、响应结构、事件过滤及读写权限；`schema.get` 须保留原任务顺序。
- **可见性**：`GET/PUT /api/admin/alas/redawn-visibility` 使用全局和用户两层版本；数据库 `settings` 的 `redawn_task_rules:` 前缀键保存显式覆盖。维护 [Python 规则](../../app/redawn_visibility.py) 和 [Go 规则](../../server/internal/api/redawn_visibility.go) 时同步验证两端。不要把继承值写成用户覆盖。
- **验证**：以下检查使用隔离环境和模拟上游，不要求运行实际 ALAS。按改动范围选用，Go 集成命令的最后一个参数为本地构建的 Gate 可执行文件路径。

```sh
python -m unittest tools.check_redawn_client tools.check_redawn_panel tools.check_runtime_setup
python -m unittest tools.check_redawn_visibility tools.check_redawn_workbench
node --test tools/check_redawn_embed.js
python tools/check_initial_setup.py --python
python tools/check_initial_setup.py --go /path/to/scrcpygate
go -C server test -mod=readonly ./cmd/scrcpygate ./internal/alas ./internal/api -run 'Redawn|OverviewTimeout|InitialAdminPreset'
python tools/check_redawn_integration.py --python
python tools/check_redawn_integration.py --go /path/to/scrcpygate
```
