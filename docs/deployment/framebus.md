# 用 FrameBus 接入 Gate 和 ALAS

Gate 可从同机 TinyDroid 的 Windows 命名管道或 Linux 本地套接字读取截图并发送触控和按键。远程浏览器只需访问 Gate。ADB 端口不会转发 FrameBus 共享内存。

## 文本输入

在 FrameBus 直连模式下，浏览器取得设备控制权后，Gate 通过 INP1 查询文本写入能力。只有设备确认支持 `TXT1`，工作台的「文本输入」和键盘功能才会启用。把光标放在设备内的输入框中再发送。同步控制时，每台目标设备须分别获得控制权并支持相应输入方式。

Gate 只转发用户主动输入的文本，不读取设备剪贴板。每条写入消息包含 1 至 4096 字节的 UTF-8 文本，不允许空字符。浏览器按完整字符拆分长文本。连接中断或回执丢失时，Gate 不重发已提交的消息。未支持此扩展的设备保留原有触控和按键功能，scrcpy 模式沿用自己的文本通道。

## Windows 上的 TinyDroid

让 Windows 版 Gate 和 TinyDroid 在同一登录会话中运行。确认 TinyDroid 已在专用目录生成 `framebus.win`。启动 Gate 前，在同一个 PowerShell 窗口设置设备地址与该目录的对应关系。以下地址和路径需要改为本机的实际值。

```powershell
$env:FRAMEBUS_DEVICES = '{"127.0.0.1:5555":"C:\\TinyDroid\\demo\\framebus"}'
```

地址必须与 Gate 的设备地址完全相同。每台设备使用独立的本地绝对路径，不要使用网络共享、链接或联接。限制目录写入权限，以免其他用户替换标记。Gate 只接受同一登录会话的本地管道和只读的 1280×720 RGB888 共享画面。

Gate 默认仍使用 scrcpy 视频。仅设置目录映射即可在工作台预览或截图，触控和按键优先使用 INP1。在 scrcpy 模式下，建立原生输入连接前如果 INP1 不可用，可沿用 scrcpy。已发出的操作若缺少回执不会重发。

### 可选的 Windows 原生视频

TinyDroid 无法运行 scrcpy 服务时，可用本机 FFmpeg 将 FB02 画面编码为 H.264。使用带 `libx264` 的可信 `ffmpeg.exe`，将其放在仅管理员或部署账号可写的本地目录。Gate 只使用配置的绝对路径，不搜索 PATH，也不下载编码器。启动 Gate 前，接着上面的目录映射设置以下变量。

```powershell
$env:FRAMEBUS_FFMPEG = 'C:\Tools\FFmpeg\bin\ffmpeg.exe'
$env:FRAMEBUS_VIDEO_DEVICES = '["127.0.0.1:5555"]'
```

也可只设置编码器路径，由管理员在画质页选择对应设备，将「投屏来源」改为「FrameBus 直连」。设备设置优先于环境变量。所有观看端退出后再开始投屏，切换才会生效。

首次观看时 Gate 打开一条持久的截图管道并启动编码器，同一设备的观看端共享一路视频。另一条管道仍可截图。直连上限为 1280×720、30 fps，浏览器通过 WebSocket 接收视频，输入使用 INP1。编码器定期发送含 SPS、PPS 的关键帧，解码器恢复时等待下个关键帧。直连异常不会自动启动 scrcpy。停止投屏后 Gate 关闭管道并回收编码器进程。

在仓库的 `server` 目录中，设置上述 `FRAMEBUS_FFMPEG` 后可运行以下检查。第一条使用合成画面。后两行使用一个已经运行的 TinyDroid 实例，通过临时 Gate 数据库和已鉴权的本机 WebSocket 验证视频及同时截图，不注入输入。

```powershell
go test -mod=readonly -v -count=1 ./internal/framebus -run '^TestWindowsEncodedVideo$'
$env:FRAMEBUS_TEST_DIR = 'C:\TinyDroid\demo\framebus'
go test -mod=readonly -v -count=1 ./internal/api -run '^TestLiveVideoSources$/^framebus$'
```

## Linux 部署

Linux 版 Gate 仍要求套接字对端的 UID 为 0，并检查共享内存封印。TinyDroid 可由 root 创建监听套接字后通过套接字激活交给普通用户进程。直接连接普通用户创建的监听套接字会被拒绝。

以下板端部署示例适用于 Minimal R16b 的横屏 1280×720 实例。Android、使用 FrameBus 的 ALAS 进程和板端编码服务需要共用同一个 Linux 内核。

## 选择投屏来源

| 来源 | 取帧与播放 | 输入 | 适用情况 |
| --- | --- | --- | --- |
| scrcpy | 通过 ADB 启动 Android 端 scrcpy，保留原有传输设置 | 未映射设备沿用 scrcpy，已映射设备优先用原生触控和按键 | 普通安卓设备，或需要文本、剪贴板等操作 |
| FrameBus 直连 | 通过 FB02 读取 RGB888，RK3588 MPP 硬编码 H.264，Gate 通过 WebSocket 的 raw-v2 流交给浏览器解码 | INP1 触控、多指、长按、按键和右键返回，纵向滚轮转成滑动 | 支持原生 FrameBus 的本地容器 |

直连模式不会上传 scrcpy 服务端或编码器探测包。视频故障时应检查宿主服务，或手动切回 scrcpy。直连模式暂不支持 WebRTC、剪贴板同步和部分系统面板命令。该版本的最大输出为 1280×720、30 fps，画质档位可降低尺寸、帧率和码率。同一设备的观看端共享流，最后一个观看端退出并触发 Gate 的空闲回收后才停止编码。

## 板端服务

本仓库的 [MPP 编码器](../../tools/framebus-mpp/framebus-mpp.c)和[视频服务](../../tools/framebus-video/video.py)对应下文的板端组件。完整的独立安装目录在 [ad12 仓库](https://github.com/ReDawn2020/ad12/tree/main/gate)，下文涉及 `gate/` 的安装命令均在该仓库根目录执行。

确认主机有 Python 3.11、C 编译器、Rockchip MPP 头文件与运行库、`libswscale.so.6`、`/dev/mpp_service` 及 DRM 或 DMA 分配设备。按本机实际情况核对 `gate/install.sh` 的编译路径和 `gate/framebus-video.service` 的设备允许列表。脚本按 Gate 的宿主 UID 100 配置。使用其他 UID 或启用用户命名空间映射时，先核对真实的宿主 UID，并调整两个服务的参数。

```bash
sudo test -S /srv/redroid/ad12/framebus/capture.sock
sudo test -S /srv/redroid/ad12/framebus/input.sock
sudo sh gate/install.sh
sudo systemctl is-active ad12-framebus framebus-video
sudo ls -ln /srv/redroid/ad12/gate-framebus
```

安装脚本会替换同名服务文件、桥接脚本和编码程序并重启这两个服务。升级前先备份原文件，等投屏结束后再执行。两个本机服务用 root 与原生端点通信。Gate 网页进程继续以普通用户运行，只能连接指定的三个套接字。原生目录保持 0700，代理目录为 root 所有、0711，套接字为指定 UID 所有、0600。不要将该目录转给其他不受信任的容器。只读挂载仍然允许发送按键和触控。

## 配置 Gate

需要带 FrameBus 支持的 ReDawnGate 版本。把下面的字段合并到已有的 Gate 服务，保留原数据卷、网络、认证、其他环境变量和安全限制。示例假设 Gate 能解析 Android 的容器名，设备登记地址为 `ad12:5555`。使用其他地址时，映射和默认列表需要与登记值完全相同。

```yaml
services:
  gate:
    environment:
      FRAMEBUS_DEVICES: '{"ad12:5555":"/run/framebus/ad12"}'
      FRAMEBUS_VIDEO_DEVICES: '["ad12:5555"]'
    volumes:
      - /srv/redroid/ad12/gate-framebus:/run/framebus/ad12:ro
```

如需从其他 Compose 项目访问 Android 内部 ADB，可将受信任的客户端接入 Android 的私有 Docker 网络。先核实网络名和公钥授权。请勿把 5555 端口发布到所有网卡。

更新 Gate 服务后，在管理员的「运行设置」里将「应用范围」切换到设备，打开「视频编码」中的「投屏来源」。只有存在精确映射的设备才会出现这个选择。选择 scrcpy 或 FrameBus 直连并保存，再让该设备的观看端全部退出并重新开始投屏。恢复默认会重新使用 `FRAMEBUS_VIDEO_DEVICES`。已有会话仍可继续观看原来的源。

在工作台查看投屏诊断。直连应显示 FrameBus、raw-v2、分辨率与帧率。播放时可以取得原生 PNG，管理员多开页面可按需请求单帧预览。使用以下命令检查本机服务。

```bash
sudo journalctl -u framebus-video -u ad12-framebus -n 40 --no-pager
sudo docker exec ad12 getprop init.svc.framebus
sudo docker exec ad12 ls -la /data/local/tmp
```

## 配置 ALAS

使用含有 FrameBus 截图与控制选项的 ReDawnUI。ALAS 直接读取 Android 的原生目录，使用与 Android 对应的 UID 0。下方示例与 Gate 的挂载来源不同。

```yaml
services:
  alas:
    environment:
      FRAMEBUS_DEVICES: '{"ad12:5555":"/run/framebus/ad12"}'
      FRAMEBUS_AUTO: "1"
    volumes:
      - /srv/redroid/ad12/framebus:/run/framebus/ad12:ro
```

在模拟器设置中将「截图方式」和「控制方式」设为 FrameBus。启用自动选择时，映射内的自动截图、DroidCast_raw 截图和 MaaTouch 控制优先尝试原生通道。系统 ADB 继续负责应用管理等功能。映射正确且启用 FrameBus 时，通道不可用会尝试系统 ADB，不会自动安装 DroidCast、MaaTouch、atx-agent 或 scrcpy。已经发出的手势在应答丢失后不会重放。

## 停用和回退

先将目标设备投屏来源切回 scrcpy，切换 ALAS 截图和控制配置并停止对应工作进程。移除两个服务里新增的映射、默认设备列表和只读挂载，再按原 Compose 配置重建相关服务。确认无人使用代理后，可执行 `sudo systemctl disable --now framebus-video ad12-framebus`。这些操作保留 Android 数据目录、游戏资源和桌面。若要回退 Gate 本身，恢复升级前的镜像标签和部署配置，并沿用已备份的应用数据。

## 开发验证

```sh
cd server
go test ./...
FRAMEBUS_TEST_DIR=/run/framebus/ad12 go test -count=1 -v ./internal/mirror ./internal/api -run 'TestLiveFrameVideo|TestLiveVideoSources'
```

后两项实测需使用映射的 Gate UID。设置 `SCRCPY_TEST_SERIAL` 才会启动普通设备的临时 scrcpy 服务端，建议选择空闲的测试设备。实测用独立临时数据库，不向设备发送触控。

视频服务只接收本机的 `FBV1 <宽度上限> <帧率> <码率>\n`，返回三个大端 32 位整数（0x80000000、宽、高）。后续每个访问单元都有 12 字节包头，前 8 字节为带标志位的微秒时间戳，后 4 字节为字节数。第 62 位表示 SPS/PPS 配置，第 61 位表示关键帧。数据使用 Annex B 格式，发送单字节 `K` 请求新的关键帧。
