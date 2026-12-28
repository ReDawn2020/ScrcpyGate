# ScrcpyGate Go 本地预览

Go 已是默认服务。这里的「预览」指用于隔离验证的 Windows ZIP 和 Linux Compose 项目，工作流沿用 `Go-preview.yml` 文件名。请将 ZIP 解压到新的可写目录，不要连接生产数据目录、生产设备或正在运行的 ALAS 任务。

1. 双击 `start-preview.bat`，打开 [本机登录页](http://127.0.0.1:15000/login)。
2. 全新安装时，在登录页自设管理员用户名，输入并确认密码（默认至少 12 个字符），提交后自动登录。本机回环直连无需设置码。`start-preview.bat` 会清空进程继承的初始密码设置，不会重置已有账号；已建号的测试目录仍用原账号登录。
3. 如需验证 ALAS，在「ALAS 管理」填写已启动的 ALAS++ 测试 WebUI（ReDawnUI）地址（同机通常是 `http://127.0.0.1:22267`）和 WebUI 密码，点击「验证并连接」。只支持原生 WebUI，只有回环连接可免密。
4. 结束试用时按 Ctrl+C。保留 `preview-data` 可继续使用试用账号。该目录含私密数据，请勿分享。

Windows 启动器使用本机 TCP 15000 和 UDP 15001。解压包包含 Pion 网关及两种设备助手。复用旧版试用目录前，请先[停服备份并检查数据库版本](#迁移演练与回退)。

## 设备与运行依赖

- Go 直接连接已有的 ADB 服务，默认地址为 `localhost:5037`。可用 `ADB_SERVER_SOCKET=tcp:127.0.0.1:5037` 指定服务。此端口属于 ADB 服务，添加设备时仍填写设备序列号或 Android 调试地址。请勿将 ADB 暴露到公网。
- 如需自动启动本机 ADB 服务，请把 Android Platform Tools 加入 PATH 或指定 `ADB_PATH`。使用本地 Unix 套接字时保留 ADB 命令行转发。Docker 镜像已安装 Android 工具。
- 普通投屏与 WebRTC 均使用随包提供的 Android scrcpy 5.1。Go 通过 ADB 直连视频和控制套接字，转发 H.264 并传递多指触控。Raw 模式使用定制包，可在断帧后请求新关键帧。使用官方包时，仅在独占观看时重置编码器，多人观看时等待下一个自然关键帧。
- 登录验证使用 Go 内置 PoW。Windows 运行网关无需安装 Python；如需发送 OnePush 通知，请在启动前安装 Python 3.12，并在解压目录运行 `python -m pip install -r workers/onepush/requirements.txt`。

## 从源码构建

Windows 使用 Go 1.27、Node.js 24（含 npm）和 Git，在仓库根目录运行 `powershell -NoProfile -ExecutionPolicy RemoteSigned -File tools/build-preview.ps1`。脚本先构建 Vue，再打包内嵌前端的程序、推送文件、投屏资源和许可证；使用预览包不需要 Node.js。重新构建会替换 `build/ScrcpyGate-Go-Windows-amd64.zip`。

Linux 预览使用独立的 Compose 项目。运行 `docker compose --env-file /dev/null -f compose.go.yaml up --build -d bridge`，打开[本机登录页](http://127.0.0.1:15000/login)创建管理员。如提示需要一次性设置码，请从容器内 `/app/data/admin_setup_code.txt`（权限 `0600`）读取。它不是登录密码，请勿外传；创建成功后服务会删除该文件。试用结束后执行 `docker compose --env-file /dev/null -f compose.go.yaml --profile bridge stop`，保留试用数据。

一次只启动一种模式。将上面命令中的 `bridge` 换成 `ws` 可只用 WebSocket，换成 `host` 可试用 Linux 主机网络。每种模式有独立的数据卷。桥接模式只在回环地址发布 TCP 15000 和 UDP 15001。主机网络共享宿主网络栈，请在隔离主机上使用。三种模式均默认关闭 ADB 自动连接。

## 迁移演练与回退

Docker 默认构建 `go-runtime`，`go-preview` 仅为兼容旧构建命令保留。以下演练在隔离的测试主机和独立部署目录中使用标准 Compose 配置。

1. **运行新版或其数据库命令前先备份。** 若旧版曾托管 ALAS，用原工具停掉托管实例并取消自启。停写后保存整个数据目录（含 SQLite 的 `-wal`、`-shm` 文件）、外部配置、密钥和 ADB 身份，另存 ALAS 配置。演练只使用隔离副本。阻断对生产设备、WebUI 和推送目标的访问，不要共用数据库或推送队列。
2. 按[升级清单](../docs/deployment/guide.zh.md#升级已有网关)检查主库和旧策略。`webscrcpy.db` 从 v3 升到 v4 只用一个事务，已有 v4 可直接打开。更早的非空库或待导入的 `users.json` 须先用兼容旧版导入并升级至 v3，停服后再存快照。高于 v4 的库须用匹配版本，不要手改 `user_version`。已有库不会因用户表为空而重新开放建号。
3. 若旧版 GeoIP 模式为 `enforce` 或无效，升级会中止。先在反向代理或防火墙验证等效规则，再用旧版对演练副本执行 `geo-off`，清除旧覆盖，并移除 `GEO_MODE`。未设置、`off` 或 `observe` 可通过检查。将测试项目的 `WEB_SCRCPY_DATA_HOST` 明确设为**副本**的绝对路径，确认没有宿主环境变量覆盖，且容器内的 `app` 用户可写该副本。构建独立镜像并启动：

   ```sh
   docker build -t scrcpygate:go-local .
   SCRCPYGATE_IMAGE=scrcpygate:go-local docker compose -f compose.yaml up -d --no-build --pull never --wait
   ```

4. 已验证的原生连接沿用原地址和密码。缺少 `alas_mode` 或其值不是 `redawn` 时，即使保留旧验证标记也按未验证、已禁用处理。重新连接前，核对同名实例、设备授权、共享权限、退出后按需启动和 OnePush 收件人，再显式验证测试 WebUI。
5. 在容器中运行 `/app/bin/scrcpygate alas-token-status --check`，只读查看脱敏状态。轮换密钥时，`/app/bin/scrcpygate migrate-alas-token` 在同一事务中更新 ReDawnUI 密码（`v1:`）与 OnePush 配置（`p1:`）的密文。确认 `ok` 为 `true` 且 `needs_rotation` 为 `false` 后再撤掉旧密钥。
6. 检查原账号登录、访问规则、设备授权、多窗口控制、推送与 ALAS。原生面板允许管理员跨实例管理，普通用户只能访问当前选中的单个已授权实例。新版只使用主库，不导入或删除旧的 `codec-cache.db`、`mirror-history.sqlite3` 或 MMDB 文件。
7. 一旦迁移已提交，后续启动失败不会回退库版本。请先停止新服务并另存当前数据，再用原镜像、升级前完整快照、配置和对应密钥启动旧服务，不要用旧程序打开 v4 库。使用独立数据卷的预览仅需停止预览服务。

旧版 Go 服务曾在 Linux AMD64 的 ReDroid 和 ALAS 上验证投屏与状态联动。当前版本的实际手机、跨网 WebRTC 直连和原生 ARM64 部署仍需在目标环境验收。

## English

Go is the default gateway. “Preview” refers to the isolated Windows ZIP and Linux Compose project. The workflow keeps the `Go-preview.yml` filename for compatibility. To build `build/ScrcpyGate-Go-Windows-amd64.zip` on Windows, install Go 1.27 and Git and run `powershell -NoProfile -ExecutionPolicy RemoteSigned -File tools/build-preview.ps1` from the repository root.

Extract the Windows archive into a new writable directory. Run `start-preview.bat` and open [the local login page](http://127.0.0.1:15000/login). On a fresh install, choose an administrator username and enter the password twice (at least 12 characters by default) to sign in automatically. Direct loopback access needs no code. The launcher clears inherited initial password settings without resetting existing accounts. Stop with Ctrl+C. Keep the data directory private and separate from production.

The Windows launcher uses TCP 15000 and UDP 15001. [Back up and check the schema](#migration-rehearsal-and-rollback) before reusing an old `preview-data` directory. Go connects to an existing ADB server at `localhost:5037` or the TCP endpoint in `ADB_SERVER_SOCKET`. Install Android Platform Tools on PATH or set `ADB_PATH` to start a local daemon automatically. Unix sockets use the CLI fallback. Keep ADB private. The package includes the official and modified scrcpy 5.1 Android servers and the Pion helpers. Go handles login PoW. For OnePush delivery on Windows, install Python 3.12 and run `python -m pip install -r workers/onepush/requirements.txt` from the extracted directory.

Only the native ALAS++ WebUI (ReDawnUI) is supported. In **ALAS management**, enter the running test WebUI's URL (typically `http://127.0.0.1:22267` on the same host) and password, then click **Verify and connect**. Only loopback connections may skip authentication. In the native panel, administrators can manage multiple instances. Regular users can access only the selected authorized instance.

On Linux run `docker compose --env-file /dev/null -f compose.go.yaml up --build -d bridge` and open [the local login page](http://127.0.0.1:15000/login) to create the administrator. If prompted, read the one-time setup code from `/app/data/admin_setup_code.txt` (`0600`) inside the container. It is not a password. Never share it; the service deletes the file after setup. Stop with `docker compose --env-file /dev/null -f compose.go.yaml --profile bridge stop`. Choose one service at a time. Replace `bridge` with `ws` for WebSocket only, or `host` for host networking on a dedicated Linux machine. Each service has its own volume.

### Migration rehearsal and rollback

Docker builds `go-runtime` by default; `go-preview` remains a compatibility alias. Before replacing an older release, use its own tools to stop any ALAS instance it managed and disable automatic startup. **Before starting this build or running database commands**, stop all writers and back up the entire data directory (including any SQLite `-wal` and `-shm` files), configuration, keys and ADB identity. Back up ALAS separately. Use an isolated writable copy with no access to production devices, WebUI or notification endpoints. Never share live databases or notification queues.

Follow the [migration checklist](../docs/deployment/guide.md#upgrading-an-existing-gate). Gate upgrades `webscrcpy.db` from v3 to v4 in a single transaction or reopens an existing v4 database. Only a fresh database initializes first-time setup. An empty user table does not reopen setup on an existing database. Use a compatible old release for older populated databases or a pending `users.json` import, bring the copy to v3, stop it and take another snapshot. For schemas beyond v4 use the matching release. Never edit `user_version`.

An enforcing or invalid GeoIP mode blocks the upgrade. Verify replacement filtering at the proxy or firewall first, then run the old release's `geo-off` on the test copy, clear any legacy overrides and remove `GEO_MODE`. Unset, `off` and `observe` pass the check. Set `WEB_SCRCPY_DATA_HOST` in a separate test project to the absolute path of **the copy**. Check for shell overrides and make sure the container's `app` user can write to that directory. Run the `scrcpygate:go-local` commands above on the isolated test host. Only the main database is used. Legacy `codec-cache.db`, `mirror-history.sqlite3` and MMDB files are neither imported nor deleted.

Verified native connections retain their URL and password. A missing `alas_mode` or any value other than `redawn` leaves ALAS disabled and unverified, even with an old ready flag. Review same-name bindings, device grants, shared access, start-on-exit preferences and OnePush recipients before explicitly verifying the test WebUI. In the container, `/app/bin/scrcpygate migrate-alas-token` rotates ReDawnUI (`v1:`) and OnePush (`p1:`) together. Check `/app/bin/scrcpygate alas-token-status --check` before retiring the previous key.

Verify existing accounts, network restrictions, device grants, multi-window controls, notifications and ALAS on the test system. A later startup failure does not undo a committed migration. To roll back, stop Go and set its data aside. Restore the original image, full pre-upgrade snapshot, configuration and matching keys. Never open a v4 database with an older release.

Previous Linux AMD64 tests covered ReDroid and ALAS. Physical devices, cross-network WebRTC and native ARM64 still require validation on the current build.
