# Windows 版 Gate

此 ZIP 是 Windows AMD64 的 Gate 程序。保持 Windows 系统即可使用，不需要安装 Linux。

1. 解压到一个新的可写目录。
2. 双击 start-preview.bat。
3. 打开 http://127.0.0.1:15000/login，首次访问按页面提示创建管理员。
4. Gate 连接你已有的 Android 设备或容器。通过原有方式配置 ADB、设备地址和 FrameBus；VP8 / VP9 在设备运行设置中选择，默认仍是 H.264。

启动器使用单独的 preview-data 保存本次试用数据。退出时在窗口按 Ctrl+C。程序及 VERSION 文件需要放在同一解压目录，使用启动器会自动设置工作目录。

Windows 的 FrameBus 软件编码需要把 FRAMEBUS_FFMPEG 设置为可信 ffmpeg.exe 的绝对路径，且该构建包含 libx264、libvpx、libvpx-vp9。已有远程 FrameBus 视频服务也可继续使用对应宿主部署方式。实验包未附带 FFmpeg 或 ADB 安装程序。

ad12 的 tar.xz 是 Android 容器根文件系统镜像，供运行 Android 容器的宿主导入。它不是 Windows 安装包，不能通过双击或解压在原生 Windows 启动。Gate 的 Windows 版本与 Android 容器镜像是两类产物。

已在当前 Windows 本机验证 Gate EXE 版本命令、VP8 / VP9 经配套 sg-bridge 到 Edge 的真实 WebRTC 播放。两种格式均解码 94 帧，测试画面为 64×36 合成样本；这不代表 720p 游戏性能，也不代表其他机器已实测。详细协议和 Linux 宿主说明见 VP8-VP9实验投屏.md。
