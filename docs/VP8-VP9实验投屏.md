# FrameBus VP8 / VP9 实验投屏

H.264 仍是默认格式。设备运行设置增加 framebus_video_codec，可选 h264、vp8、vp9；VP8、VP9 仅用于 FrameBus。全部观看端退出后重新投屏生效，切换格式会使原视频连接失效并重新握手。

RK3588 原 MPP 路径继续使用 H.264 硬编码。VP8、VP9 通过宿主 FFmpeg 的 libvpx / libvpx-vp9 软件编码；Android 镜像中的 MediaCodec 软件编码器与此宿主编码路径是两套独立能力。保留这些编码器不代表正在使用硬编码。

Linux AMD64、ARM64 均可使用 software 服务样例；修改目录、UID 和设备映射后部署。FFmpeg 必须是可信的绝对路径，包含 libx264、libvpx、libvpx-vp9。服务示例不安装或下载 FFmpeg。

RK3588 使用原 framebus-video.service 时，在 ExecStart 中保留 --encoder /原路径/framebus-mpp，并增加 --ffmpeg /usr/bin/ffmpeg，即可让 H.264 继续使用 MPP，VP8 / VP9 使用软件编码。精简镜像部署时，还需把示例中的 /srv/redroid/ad12 改为实际实例目录，例如 /srv/redroid/ad12-arm64-slim64。服务内存限制可按实机观察调整；软件编码建议至少 512 MiB。

AMD64 可使用 tools/framebus-video/framebus-video-software.service，采用 --ffmpeg、不指定 --encoder，H.264 由 libx264 编码。保持现有受保护的 gate-framebus/video.sock 映射，不能把 capture.sock 和 input.sock 暴露到未授权账户。--uid 必须与 Gate 进程的实际 UID 一致；100 只是原部署默认值。

Windows 使用 FRAMEBUS_FFMPEG 指定可信 ffmpeg.exe 的绝对路径，原生 FrameBus Windows 映射及现有权限检查继续适用。

WebSocket 投屏通过 hello.video_codec 声明实际格式。H.264 保留原 WebCodecs / JMuxer 路径；VP8 / VP9 使用 WebCodecs，不会传给 H.264 的 JMuxer。不支持时界面提示切回 H.264。WebCodecs 需要浏览器安全上下文，远程访问请使用 HTTPS；普通 HTTP 下如 WebRTC 也不可用，应切回 H.264。

WebRTC 可用于 FrameBus，需部署本包 bin/sg-bridge，并打开全局及设备 WebRTC 开关。它接收本机已编码帧，按实际格式使用 H.264 / VP8 / VP9 RTP payloader，不额外转码。保留原观看者鉴权、UDP 端口和网络设置。VP9 使用 profile 0、8 位 4:2:0。

FBV1 协议保持 H.264；FBV2 请求为 FBV2 vp8|vp9 宽 FPS 码率，后跟换行。响应以 VP80 / VP90、BE32 宽、BE32 高起始，后续是 BE64 PTS/标志、BE32 长度、完整访问单元。位 61 为关键帧；单帧最大 8 MiB。客户端验证关键帧和尺寸，掉帧后丢弃整条依赖链并等待新关键帧。软件编码采用约半秒 GOP、零延后、禁用 alternate reference frames。

## 检查其他机器

在目标宿主运行 python3 tools/framebus-video/check_codecs.py --ffmpeg /usr/bin/ffmpeg --output codec-check.json。脚本仅生成 720p 合成画面，逐种编码并完整解码 300 帧，记录系统、编码速度和体积；不连接 Android，不操作游戏。Windows 可使用 py -3 并传入 ffmpeg.exe 路径。

在实际观看端打开 browser-check.html，核对 WebCodecs、WebRTC 和 VP9 profile。能力枚举不能代替真实播放。Android MediaCodec 可使用 ad12 源码内的 media-codecs/CodecCheck.java 独立检查；交付测试工具中附带对应 DEX JAR，使用 adb push 后以 CLASSPATH 指定它，再运行 app_process / CodecCheck。Android 的 System.out 可能进入 logcat，需同时收集 CODEC_OK / CODEC_FAIL / CODEC_FAILURES。

## 已有验证与边界

Windows 本机：Go 后端与 RTC 模块、前端测试、类型检查、生产构建；真实 libvpx IVF 协议和尺寸校验；VP8、VP9 经真实 ICE / DTLS / SRTP 往返后逐帧字节一致；Edge 159 中两种格式均绘制两轮各 12 帧并成功重建解码链。

本机 FFmpeg 720p 初测是合成画面单次吞吐，使用 2 个编码线程、目标 2 Mbps。它不代表 Gate 实际帧率、等画质比较、RK3588 MPP 性能或其他机器结果。物理 RK3588、其他 AMD64 宿主、真实碧蓝航线 / ALAS 长时间运行尚需相应设备验证。
