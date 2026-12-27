# ScrcpyGate Go 本地预览

Go 已是默认服务。这里的「预览」指用于隔离验证的 Windows ZIP 和 Linux Compose 项目，工作流沿用 `Go-preview.yml` 文件名。请将 ZIP 解压到新的可写目录，不要连接生产数据目录、生产设备或正在运行的 ALAS 任务。

1. 双击 `start-preview.bat`，打开 [本机登录页](http://127.0.0.1:15000/login)。
2. 全新安装时，在登录页自设管理员用户名，输入并确认密码（默认至少 12 个字符），提交后自动登录。本机回环直连无需设置码。`start-preview.bat` 会清空进程继承的初始密码设置，不会重置已有账号；已建号的测试目录仍用原账号登录。
3. 如需验证 ALAS，在「ALAS 管理」填写已启动的 ALAS++ 测试 WebUI（ReDawnUI）地址（同机通常是 `http://127.0.0.1:22267`）和 WebUI 密码，点击「验证并连接」。只支持原生 WebUI，只有回环连接可免密。
4. 结束试用时按 Ctrl+C。保留 `preview-data` 可继续使用试用账号。该目录含私密数据，请勿分享。

Windows 启动器使用本机 TCP 15000 和 UDP 15001，默认关闭地域库联网更新。需要时，可先设置 `GEO_UPDATE_ENABLED=true` 再运行启动器，或从后台上传本地 MMDB。解压包包含 Pion 网关及两种设备助手。

## 设备与运行依赖

- Go 直接连接已有的 ADB 服务，默认地址为 `localhost:5037`。可用 `ADB_SERVER_SOCKET=tcp:127.0.0.1:5037` 指定服务。此端口属于 ADB 服务，添加设备时仍填写设备序列号或 Android 调试地址。请勿将 ADB 暴露到公网。
- 如需自动启动本机 ADB 服务，请把 Android Platform Tools 加入 PATH 或指定 `ADB_PATH`。使用本地 Unix 套接字时保留 ADB 命令行转发。Docker 镜像已安装 Android 工具。
- 普通投屏与 WebRTC 均使用随包提供的 Android scrcpy 5.1。Go 通过 ADB 直连视频和控制套接字，转发 H.264 并传递多指触控。Raw 模式使用定制包，可在断帧后请求新关键帧。使用官方包时，仅在独占观看时重置编码器，多人观看时等待下一个自然关键帧。
- 登录验证使用 Go 内置 PoW。Windows 运行网关无需安装 Python；如需发送 OnePush 通知，请在启动前安装 Python 3.12，并在解压目录运行 `python -m pip install -r workers/onepush/requirements.txt`。

## 从源码构建

Windows 使用 Go 1.27 和 Git，在仓库根目录运行 `powershell -NoProfile -ExecutionPolicy RemoteSigned -File tools/build-preview.ps1`。只打包程序、受版本控制的前端与推送文件、投屏资源和许可证。重新构建会替换 `build/ScrcpyGate-Go-Windows-amd64.zip`。

Linux 预览使用独立的 Compose 项目。运行 `docker compose --env-file /dev/null -f compose.go.yaml up --build -d bridge`，打开[本机登录页](http://127.0.0.1:15000/login)创建管理员。如提示需要一次性设置码，请从容器内 `/app/data/admin_setup_code.txt`（权限 `0600`）读取。它不是登录密码，请勿外传；创建成功后服务会删除该文件。试用结束后执行 `docker compose --env-file /dev/null -f compose.go.yaml --profile bridge stop`，保留试用数据。

一次只启动一种模式。将上面命令中的 `bridge` 换成 `ws` 可只用 WebSocket，换成 `host` 可试用 Linux 主机网络。每种模式有独立的数据卷。桥接模式只在回环地址发布 TCP 15000 和 UDP 15001。主机网络共享宿主网络栈，请在隔离主机上使用。三种模式均默认关闭地域库自动下载与 ADB 自动连接。

## 迁移演练与回退

Docker 默认构建 `go-runtime`，`go-preview` 仅为兼容旧构建命令保留。以下演练在隔离的测试主机和独立部署目录中使用标准 Compose 配置。

1. 替换旧版前，用原工具停止旧版托管的 ALAS 并取消自启。停服后备份两份 SQLite 数据库、配置、密钥和 ADB 身份文件，另存 ALAS 配置。仅使用隔离的数据副本，阻断对生产 WebUI 和推送目标的访问。不要让两个版本共用数据库、控制同台设备或消费同一推送队列。
2. 已有 `webscrcpy.db` 必须是 SQLite `user_version=3`。首次建号只在全新空库中初始化，已有 v3 库不会因用户表为空而重新开放建号。旧库或有待导入的 `users.json` 需先用支持该格式的旧版本在离线副本上导入、升级至 v3，停服后再做一份快照。Go 不直接导入 `users.json`。版本高于 v3 的库请使用匹配版本，不要手改 `user_version`。
3. 确保容器内的 `app` 用户可写测试目录，构建独立的测试镜像并启动：

   ```sh
   docker build -t scrcpygate:go-local .
   SCRCPYGATE_IMAGE=scrcpygate:go-local docker compose -f compose.yaml up -d --no-build --pull never --wait
   ```

4. 已验证的原生连接沿用原地址和密码。缺少 `alas_mode` 或其值不是 `redawn` 时，即使保留旧验证标记也按未验证、已禁用处理。重新连接前，核对同名实例、设备授权、共享权限、退出后按需启动和 OnePush 收件人，再显式验证测试 WebUI。
5. 在容器中运行 `/app/bin/scrcpygate alas-token-status --check`，只读查看脱敏状态。轮换密钥时，`/app/bin/scrcpygate migrate-alas-token` 在同一事务中更新 ReDawnUI 密码（`v1:`）与 OnePush 配置（`p1:`）的密文。确认 `ok` 为 `true` 且 `needs_rotation` 为 `false` 后再撤掉旧密钥。
6. 检查登录、设备、多人观看、控制权、推送与 ALAS。原生面板允许管理员跨实例管理，普通用户只能访问当前选中的单个已授权实例。
7. 回退时先停止 Go 服务并另存当前数据，再用原镜像、升级前完整快照和对应密钥启动旧服务，不要用旧程序打开升级后的库。`e29f44f` 是本轮迁移前的双后端代码基线，不能代替原版本和快照。使用独立数据卷的预览仅需停止预览服务。

旧版 Go 服务曾在 Linux AMD64 的 ReDroid 和 ALAS 上验证投屏与状态联动。当前版本的实际手机、跨网 WebRTC 直连和原生 ARM64 部署仍需在目标环境验收。

## English

Go is the default gateway. “Preview” refers to the isolated Windows ZIP and Linux Compose project. The workflow keeps the `Go-preview.yml` filename for compatibility. To build `build/ScrcpyGate-Go-Windows-amd64.zip` on Windows, install Go 1.27 and Git and run `powershell -NoProfile -ExecutionPolicy RemoteSigned -File tools/build-preview.ps1` from the repository root.

Extract the Windows archive into a new writable directory. Run `start-preview.bat` and open [the local login page](http://127.0.0.1:15000/login). On a fresh install, choose an administrator username and enter the password twice (at least 12 characters by default) to sign in automatically. Direct loopback access needs no code. The launcher clears inherited initial password settings without resetting existing accounts. Stop with Ctrl+C. Keep the data directory private and separate from production.

Windows keeps GeoIP downloads off by default. Set `GEO_UPDATE_ENABLED=true` before launching to enable them, or upload a local database. Go connects to an existing ADB server at `localhost:5037` or the TCP endpoint in `ADB_SERVER_SOCKET`. Install Android Platform Tools on PATH or set `ADB_PATH` to start a local daemon automatically. Unix sockets use the CLI fallback. Keep ADB private. The package includes the official and modified scrcpy 5.1 Android servers and the Pion helpers. Go handles login PoW. For OnePush delivery on Windows, install Python 3.12 and run `python -m pip install -r workers/onepush/requirements.txt` from the extracted directory.

Only the native ALAS++ WebUI (ReDawnUI) is supported. In **ALAS management**, enter the running test WebUI's URL (typically `http://127.0.0.1:22267` on the same host) and password, then click **Verify and connect**. Only loopback connections may skip authentication. In the native panel, administrators can manage multiple instances. Regular users can access only the selected authorized instance.

On Linux run `docker compose --env-file /dev/null -f compose.go.yaml up --build -d bridge` and open [the local login page](http://127.0.0.1:15000/login) to create the administrator. If prompted, read the one-time setup code from `/app/data/admin_setup_code.txt` (`0600`) inside the container. It is not a password. Never share it; the service deletes the file after setup. Stop with `docker compose --env-file /dev/null -f compose.go.yaml --profile bridge stop`. Choose one service at a time. Replace `bridge` with `ws` for WebSocket only, or `host` for host networking on a dedicated Linux machine. Each service has its own volume.

### Migration rehearsal and rollback

Docker builds `go-runtime` by default; `go-preview` remains a compatibility alias. Before replacing an older release, use its own tools to stop any ALAS instance it managed and disable automatic startup. Stop the service and back up both databases, configuration, keys and ADB identity. Back up ALAS separately. Use an isolated writable data copy with no access to production WebUI or notification endpoints. Never share live databases, notification queues or controlled devices.

An existing `webscrcpy.db` must have SQLite `user_version=3`. Only a fresh database initializes first-time setup. An empty user table in an existing v3 database does not reopen setup. For older databases or a pending `users.json` import, use a release that supports that format to import and upgrade an offline copy to v3, stop it and take another snapshot. Go does not import `users.json`. Use a matching release for newer databases; do not edit `user_version`. Then run the `scrcpygate:go-local` commands above on an isolated test host with a separate deployment directory writable by the container's `app` user.

Verified native connections retain their URL and password. A missing `alas_mode` or any value other than `redawn` leaves ALAS disabled and unverified, even with an old ready flag. Review same-name bindings, device grants, shared access, start-on-exit preferences and OnePush recipients before explicitly verifying the test WebUI. In the container, `/app/bin/scrcpygate migrate-alas-token` rotates ReDawnUI (`v1:`) and OnePush (`p1:`) together. Check `/app/bin/scrcpygate alas-token-status --check` before retiring the previous key.

To roll back, stop Go and set its data aside. Restore the original image, full pre-upgrade snapshot and matching keys. Never open an upgraded database with an older release. Commit `e29f44f` is the dual-backend baseline before this migration, not a substitute for your original release or snapshot.

Previous Linux AMD64 tests covered ReDroid and ALAS. Physical devices, cross-network WebRTC and native ARM64 still require validation on the current build.
