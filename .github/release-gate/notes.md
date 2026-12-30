## 本版更新

- 点击画质旁的实时数据可查看网关、接收、解码和呈现帧率。显示设置新增 WebRTC 直解选项，默认关闭，下一次单设备连接时生效。
- 同步控制支持选择设备。发送文本前可以核对接收列表，也可按账号保存快捷文本。请勿保存密码等敏感信息。
- 保留 ALAS++ 原生面板、任务可见性、错峰运行、离线联动和设备电源控制。投屏同步组不会批量操作 ALAS 或设备电源。
- 修复按设备启用 WebRTC 时可能误报禁用的问题，调整窄屏联动工具栏。同名账号重建或账号过期后，工作台会关闭旧面板。

## 下载与启动

| 平台 | 附件后缀 | 解压后启动 |
| --- | --- | --- |
| Windows x64 | windows-amd64.zip | 双击 `start-preview.bat` |
| Windows ARM64 | windows-arm64.zip | 双击 `start-preview.bat` |
| Linux x86_64 | linux-amd64.tar.gz | 运行 `./start.sh` |
| Linux ARM64 | linux-arm64.tar.gz | 运行 `./start.sh` |

默认访问 `http://127.0.0.1:15000/login`。连接安卓设备前请确保 ADB 服务可用。仅使用 OnePush 时需要安装对应的 Python 依赖。

## 升级

先停服，备份 `preview-data`、密钥和自定义配置。解压到新目录后沿用原数据，使用 `SHA256SUMS.txt` 核对下载文件。原有 ReDawnUI 连接无需重新配置。

本版对应 `ReDawnGate` 分支的 `bcab0cf`，已合入上游 `1c4e1c5`。
