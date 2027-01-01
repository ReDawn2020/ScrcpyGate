> 这里保留旧版客户端源码。新版 Android、Windows 客户端和构建说明已迁至 [SGRC](https://github.com/ReDawn2020/SGRC)。

# ReDawn Gate 客户端

手机端使用 Android WebView，Windows 端使用 WinForms 和 Edge WebView2。两端随安装包携带工作台、后台和 ALAS++ 前端。手机用右侧工具栏打开设备、ALAS、后台、线路和全屏。Windows 顶栏提供同样的操作。后台按钮只在服务端确认账号为有效管理员且无需改密时出现。

## 数据流

- 原生设置页独立运行。工作台沿用所选 Gate 的源地址。资源表只匹配本次构建中列出的 GET 路径，脚本、样式、图片和字体均在本地打开。统计图标按 ALAS 展示素材清单映射，用户图库、截图和控制命令仍由服务端处理。
- `GET /api/access-status?client=probe` 用于不带凭据的线路检测。旧网关再用 `/api/auth/challenge?status=1` 验证登录策略。带 `client=1` 的同源请求读取站点配置和本地面板能力。用户身份和 CSRF 仍由 `/api/me` 确定。
- 同源面板用 `GET /alas/embed/proxy/?config=…&device_id=…` 并指定 `Accept: application/json` 获取本次实例的授权范围。普通用户的任务清单、运行和编辑权限由 Gate 投影。WebSocket 沿用原有会话、绑定、撤权、控制锁和 RPC 过滤。旧网关或隔离域名保留原来的授权外壳与单次票据。
- 单画面沿用 Gate 的 WebRTC 协商。收到播放确认后，Gate 不再向这个观看者重复推送 WS 视频帧。直连失败时恢复 WS。多设备预览遵循原有传输策略。仅远程模式固定走远程入口和 WS。切换至独占 ALAS、隐藏工作台或进入后台会释放本客户端的投屏。联动分屏保留视频。
- 自动模式优先检测已配置的私网 IP 或 .local 地址。活跃管理员可读取 `client=route` 返回的内网提示，普通用户可从已授权的 WebRTC 协商学习私网地址。仅在同网段探测学习到的地址，保留本地配置的协议和端口，成功后才替换。已配置的地址可跨子网尝试。只探测选定入口，不扫描地址段。DHCP 后 Gate 主机白名单也需跟随实际地址更新。
- 登录 Cookie 随域名隔离，客户端不保存密码。跨主机切换后可能需要再次登录，原来的单设备选择会在可用时带到新工作台。编辑中延迟跳转，可通过顶部提示手动切换。使用 HTTPS 或可信网络，HTTP 无法保障内容、登录或会话安全。

## 构建

从本仓库的 mobile 目录执行。需要 Node 和 frontend 依赖、Python 3.10 及以上、JDK、Android SDK 平台 36 和 Build Tools 36.0.0，以及 Windows 的 .NET 桌面 SDK。Windows 运行需要 x64 的 .NET 桌面运行时与 Edge WebView2。

1. 在仓库的 frontend 目录运行 `npm ci` 和 `npm run build`。这会生成 server/internal/web/dist。可用 GATE_UI_DIST 指向独立输出目录。
2. 将版本匹配的 Alas 项目置于本仓库同级。ALAS_UI_DIST 可指向其 frontend/dist，构建器还会读取同一仓库 assets 下的统计图标清单。发布前应核对 ALAS 版本。客户端携带静态界面，服务端协议发生不兼容变更时需要更新客户端。
3. 在 PowerShell 设置 JAVA_HOME、ANDROID_HOME 和下列构建参数，按实际 Gate 修改地址。签名目录应设在仓库外，保留已有签名才能覆盖更新。

```powershell
$env:GATE_DEFAULT_RELAY='https://gate.example.org'
$env:GATE_DEFAULT_LAN='http://192.168.1.100:15000'
$env:GATE_BUILD=Join-Path (Get-Location) 'build'
$env:GATE_SIGN_DIR=Join-Path $env:LOCALAPPDATA 'ReDawnGateSigning'
New-Item -ItemType Directory -Force -Path $env:GATE_BUILD | Out-Null
$env:GATE_UI_PACK=Join-Path $env:GATE_BUILD 'ui.zip'
python bundle.py $env:GATE_UI_PACK
python build.py
dotnet publish desktop/Gate.csproj -c Release -o build/windows
```

安卓版包名为 `io.redawn.gate`，最低 Android 9。build.py 首次运行在指定签名目录生成本机密钥和本地口令文件。Windows 单文件为框架依赖版。请勿把签名材料、部署数据、连接票据或账号配置打包。

## 验证

在 mobile 目录运行以下命令。其余测试分别在 frontend 执行 `npm test`、`npm run check`，在 server 执行 `go test ./...`。联调使用独立网关和测试数据。

```powershell
$env:NODE_PATH=(Resolve-Path '../frontend/node_modules').Path
javac -encoding UTF-8 -d build/unit app/src/Routes.java tests/RoutesTest.java
java -cp build/unit io.redawn.gate.RoutesTest
Get-ChildItem tests/*.cjs | ForEach-Object { node $_.FullName }
dotnet run --project tests/DesktopTests.csproj -c Release
python tests/local_ui.py
```

联调时允许 JSON 接口、WebSocket 和被授权的实时流，在测试服务禁用网页与静态资源。验证两种角色登录和退出、普通用户后台拒绝、管理员仪表盘、绑定实例与任务、直连出图、WS 回退、隐藏时停止观看和断网恢复。
