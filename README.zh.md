<div align="center">

<img src="docs/assets/logo.svg" width="88" height="88" alt="ScrcpyGate logo">

# ScrcpyGate

**在浏览器里共享 Android 设备。多人同时观看，一人操作。**

[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

[English](README.md) · 简体中文

[快速开始](#快速开始) · [界面预览](#界面预览) · [连接 ALAS](#连接-alas) · [FrameBus 直连](docs/deployment/framebus.md) · [使用文档](#使用文档) · [问题反馈](https://github.com/Ange-Katrina/ScrcpyGate/issues)

</div>

[本地客户端、网页分发开关与可选 RDS 组网](deploy/sg-rdc/README.md)

ScrcpyGate 是基于 [scrcpy](https://github.com/Genymobile/scrcpy) 的自托管投屏平台。把手机或模拟器接入服务器后，团队成员登录网页就能查看获授权的设备，无需在自己的电脑上安装 ADB。

![投屏工作台，左侧切换设备，顶部查看连接和控制状态，底部操作当前设备](docs/assets/screenshots/zh-CN-mirror.webp)

*本页截图来自实际运行的 ScrcpyGate。设备和视频流均为模拟数据，画面中的性能数值仅供演示。*

`ReDawnGate` 的网关服务只使用 Go，独立的 OnePush 通知进程仍使用 Python。[Windows 隔离运行](server/PREVIEW.md)

> [!IMPORTANT]
> **已有站点升级前**，请先[停服备份并核对迁移步骤](docs/deployment/guide.zh.md#升级已有网关)。新版启动或运行数据库管理命令时会把主库从 v3 升至 v4。原来用 GeoIP 限制访问的站点，须先在反向代理验证等效规则，再用旧版关闭地区限制。

## 快速开始

准备好 Git、Docker Engine 和 Docker Compose 插件 2.24.0 或更高版本。在能连接 Android 设备的 Linux 主机上运行以下命令。

```sh
git clone --branch ReDawnGate --single-branch https://github.com/ReDawn2020/ScrcpyGate.git
cd ScrcpyGate
docker compose version
./deploy.sh --build-from-source
```

1. **创建管理员账号**。在部署主机打开[登录页](http://127.0.0.1:5000/login)。新安装时自设用户名和密码（默认至少 12 个字符），确认密码并提交后自动登录。如提示需要一次性设置码，请从 `./data/admin_setup_code.txt` 读取，勿外传。详见[首次登录与远程访问](docs/deployment/guide.zh.md#快速开始)。
2. **接入设备**。在「后台管理 → 设备管理 → 新建设备」中填写已启用调试的设备地址，例如 `192.0.2.10:5555`。请换成实际连接端口，并在设备上确认授权。使用 USB 时请先配置 [Host 网络](docs/deployment/guide.zh.md#host-网络与-usb)。
3. **开始投屏**。回到工作台，选择设备并开始观看。需要发送触控或键盘操作时，点击「获取控制」。

> [!NOTE]
> 请按上方命令从本分支源码构建，不要用上游镜像代替。原生 ARM64 环境仍待验证。对外开放前请配置 [HTTPS 和 WebSocket 代理](docs/deployment/guide.zh.md#安全与反向代理)，并将 ADB 限制在可信网络内。

默认使用本地密码登录。需要[单点登录](docs/deployment/configuration.zh.md#oidc-单点登录)时，可让现有账户绑定 OIDC 身份，沿用原来的设备和 ALAS 权限。

### 仅向客户端提供数据和视频

管理员可在「后台管理 → 站点设置 → 网页分发」关闭或恢复网页，默认开启。关闭前，请在 Android 或 Windows 上安装[星港中继](https://github.com/ReDawn2020/StarGrove/releases/latest)，用管理员账号和密码登录，确认能看到此开关。关闭后，在客户端进入同一位置即可恢复。设置立即生效，重启后保留。

关闭会停止分发 Gate 页面、静态文件、ALAS 网页和浏览器单点登录回调。已经打开的页面和既有会话可能继续使用。登录、授权、视频、设备控制、同源 ALAS 数据接口仍然经过原有权限检查。使用独立 ALAS 域名的部署依赖网页交接流程。需要在客户端使用 ALAS 时请先核实同源面板可用。

## 界面预览

| 宫格投屏 | 设备管理 |
| :---: | :---: |
| ![宫格中同时查看四路测试视频](docs/assets/screenshots/zh-CN-grid.webp) | ![查看设备连接状态和当前投屏参数](docs/assets/screenshots/zh-CN-devices.webp) |
| **画质与传输** | **投屏管理** |
| ![调整分辨率、帧率上限和目标码率](docs/assets/screenshots/zh-CN-quality.webp) | ![按角色配置工具栏和顶部状态栏](docs/assets/screenshots/zh-CN-mirror-admin.webp) |

- **一起看，轮流操作。** 在「用户与权限」中按设备分配观看和控制权限，设置账号有效期。其他人可以在操作期间继续观看。
- **同时查看多台设备。** 管理员可自定义[多窗口布局](docs/deployment/multiview.zh.md)，按设备申请控制。
- **按网络和用途选择画质。** 调整[目标码率（最高 100 Mbps）](docs/deployment/configuration.zh.md#encoder)和全屏偏好。静止画面下实际帧率可能远低于设定上限。
- **跟进自动化任务。** 接入 [ALAS++](#连接-alas) 后，可在工作台查看任务状态并打开原生面板。

## 连接 ALAS

`ReDawnGate` 只接入 **ALAS++ 原生 WebUI（ReDawnUI）**。不使用 ALAS 时可跳过。升级旧站点前，请先看[备份、迁移与回退](docs/deployment/redawngate.zh.md#升级与回退)。

网关、ALAS++ 和 ReDroid 各自部署和升级。此分支的 Compose 只管理网关。已有安卓容器可直接通过 ADB 接入，更新网关时无需重建安卓容器或迁移 ALAS++ 配置。请将独立的 ALAS++ 源码和配置放在网关构建目录外。

先用原启动器或容器启动 ALAS++。在「ALAS 管理」填写 Gate 可访问的 WebUI 地址（同机示例 `http://127.0.0.1:22267`）和 WebUI 密码，点击「验证并连接」。只有回环连接可使用未设密码的 WebUI。

在工作台点击「打开 ALAS 面板」即可使用原生浮窗。管理员可跨实例管理，普通用户只能访问当前选中且已授权给自己和所选设备的单个实例。

[查看地址示例、配置关联和故障排查 →](docs/deployment/guide.zh.md#连接-alas)

## 工作原理

```mermaid
flowchart LR
    B["浏览器"] <-->|HTTPS / WSS| S["ScrcpyGate"]
    S <-->|ADB| D["Android · scrcpy"]
    S -.-> A["ALAS++ · ReDawnUI（可选）"]
```

服务器通过 ADB 启动设备上的 scrcpy 5.1 服务，将 H.264 视频流转发给浏览器。多人观看时共享同一路视频。服务器校验设备权限和当前控制权后，才会转发操作指令。

### 自动网络档的码率反馈

新安装默认使用自动网络档。每台设备预留 20% 上行带宽，所有观看者共享剩余预算。
默认策略 `controller_first` 优先参考控制者的近期反馈，包括 WebRTC 丢包、网络抖动和重传请求，无法唯一匹配时采用 `shared` 共享策略。
网关仍会参考实际输出和排队丢帧情况调整码率。[设置、生效时间与回退](docs/deployment/configuration.zh.md#encoder)。

## 使用文档

| 我想…… | 查看 |
| --- | --- |
| 安装和连接设备 | [部署与使用指南](docs/deployment/guide.zh.md) · [Docker Compose](docs/deployment/guide.zh.md#docker-compose) · [独立 Docker 部署](docs/deployment/docker-run.zh.md) |
| 了解投屏操作 | [键盘、鼠标和画面方向](docs/deployment/guide.zh.md#工作台操作) · [界面布局](docs/contributing/ui-layout.zh.md) |
| 配置服务 | [环境变量与 YAML](docs/deployment/configuration.zh.md) · [投屏自动停止策略](docs/deployment/configuration.zh.md#投屏自动停止策略) |
| 配置访问 | [网络访问](docs/deployment/configuration.zh.md#网络访问) · [访问明细与 IP 封禁](docs/deployment/configuration.zh.md#访问明细与-ip-封禁) · [反向代理](docs/deployment/guide.zh.md#安全与反向代理) |
| 维护已有实例 | [备份与恢复](docs/deployment/guide.zh.md#备份与恢复) · [版本更新](docs/deployment/guide.zh.md#更新版本) · [常见问题](docs/deployment/guide.zh.md#常见问题) |
| 参与开发 | [本地运行](docs/deployment/guide.zh.md#本地开发) · [贡献指南](CONTRIBUTING.md) · [持续集成与发布](docs/deployment/ci-cd.zh.md) |

> [!IMPORTANT]
> 恢复会替换数据目录。请另存 `.env` 和外部密钥。恢复前请核对归档清单中的 `webscrcpy.db`、`config.yaml`、本地加密密钥和 ADB 身份。

## 反馈与致谢

遇到问题可在 [Issues](https://github.com/Ange-Katrina/ScrcpyGate/issues) 搜索或提交复现步骤。请先隐去设备地址、账号和密钥。安全漏洞请按[安全政策](SECURITY.md)私下报告。

感谢 Go、[scrcpy](https://github.com/Genymobile/scrcpy) 和 [Lucide](https://lucide.dev/) 等开源项目。ScrcpyGate 采用 [Apache 2.0 许可证](LICENSE)，随附组件详见[第三方声明](THIRD_PARTY.md)。
