<div align="center">

<img src="docs/assets/logo.svg" width="88" height="88" alt="ScrcpyGate logo">

# ScrcpyGate

**Share Android devices in a browser. Many viewers, one controller per device.**

[![Builds](https://github.com/Ange-Katrina/ScrcpyGate/actions/workflows/Builds.yml/badge.svg?branch=dev)](https://github.com/Ange-Katrina/ScrcpyGate/actions/workflows/Builds.yml?query=branch%3Adev)
[![Container](https://img.shields.io/badge/GHCR-amd64%20%7C%20arm64-2496ED.svg)](https://github.com/Ange-Katrina/ScrcpyGate/pkgs/container/scrcpygate)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

English · [简体中文](README.zh.md)

[Quick start](#quick-start) · [Screenshots](#screenshots) · [Connect ALAS](#connect-alas) · [Docs](#docs) · [Get help](https://github.com/Ange-Katrina/ScrcpyGate/issues)

</div>

ScrcpyGate is a self-hosted [scrcpy](https://github.com/Genymobile/scrcpy) gateway for Android phones and emulators. Connect devices to one server, then give teammates access to the ones they need. Each viewer needs only a browser.

![ScrcpyGate workbench with a device list, live stream and control toolbar](docs/assets/screenshots/en-US-mirror.webp)

*Captured from a running ScrcpyGate instance with simulated devices and test video. The displayed performance figures are illustrative.*

[Isolated Go preview and rollback](server/PREVIEW.md) · The default deployment remains unchanged.

## Quick start

Use a Linux host that can reach your Android devices. Install Git, Docker Engine and Docker Compose plugin 2.24.0 or later, then run the installer.

```sh
git clone --branch ReDawnGate --single-branch https://github.com/ReDawn2020/ScrcpyGate.git
cd ScrcpyGate
docker compose version
./deploy.sh --build-from-source
```

1. **Create the administrator account.** Open the [login page](http://127.0.0.1:5000/login) on the host. On a fresh install, choose a username, enter a password (at least 12 characters by default) and confirm it to sign in. If prompted, enter the one-time code from `./data/admin_setup_code.txt`. Keep it private. See [first login and remote access](docs/deployment/guide.md#quick-start).
2. **Connect a device.** Enable debugging and open **Admin → Devices → Add device**. Enter the ADB address, for example `192.0.2.10:5555`, using the actual connection port. Approve the device prompt if shown. For USB, configure [host networking](docs/deployment/guide.md#host-network-and-usb) first.
3. **Start viewing.** Select the device in the workbench and start the stream. Choose **Acquire control** to send touch or keyboard input.

> [!NOTE]
> Web setup requires the `ReDawnGate` source build above. `./deploy.sh --install` defaults to the published `dev` image; [older images](docs/deployment/guide.md#docker-compose) use `admin` and an initial password. Before sharing access, configure an [HTTPS proxy with WebSocket support](docs/deployment/guide.md#security-model) and keep ADB on a private network.

## Screenshots

| Grid view | Device management |
| :---: | :---: |
| ![Four test streams in the grid](docs/assets/screenshots/en-US-grid.webp) | ![Connection status and streaming parameters for a device](docs/assets/screenshots/en-US-devices.webp) |
| **Quality and transport** | **Workbench layout** |
| ![Resolution, frame rate and bitrate controls](docs/assets/screenshots/en-US-quality.webp) | ![Toolbar and status bar settings by role](docs/assets/screenshots/en-US-mirror-admin.webp) |

- **Watch together and take turns.** Grant view and control permissions separately for each device and set account expiry dates. Other viewers stay connected while one person interacts.
- **Find the device that needs attention.** Check live screens and connection status in the grid, then open a single view to take control.
- **Match quality to your connection.** Pick a preset and a fullscreen preference. A still screen can stream well below the configured frame rate cap.
- **Follow automation tasks.** Optionally connect [ALAS](https://github.com/LmeSzinc/AzurLaneAutoScript) to check task status and open its interface from the workbench.

## Connect ALAS

**ALAS++ / ReDawnUI (default on new sites):** Build this branch from source rather than pulling the published `dev` image. Start ALAS++ normally, select **ReDawn** in **ALAS management**, then verify the WebUI URL (e.g. `http://127.0.0.1:22267` on the same host) and WebUI password. No companion is needed. Only loopback connections may use a WebUI without authentication. See the [ReDawnGate setup and rollback notes (Chinese)](docs/deployment/redawngate.zh.md).

**Gyre / legacy Runtime:** Existing addresses, tokens and bindings remain usable. Only this mode needs the offline companion or an existing Runtime. Select **Gyre → Enter manually** and verify the address and token. See [installation, upgrades and rollback](docs/deployment/guide.md#connect-alas).

The workbench opens the native ALAS interface in a floating window. In ReDawn, administrators can manage multiple instances; regular users can access only the selected instance bound to their device and account. The optional Runtime field API is independent of this interface.

[See network examples, user bindings and troubleshooting →](docs/deployment/guide.md#connect-alas)

## How it works

```mermaid
flowchart LR
    B["Browser"] <-->|HTTPS / WSS| S["ScrcpyGate"]
    S <-->|ADB| D["Android · scrcpy"]
    S -.-> A["ReDawnUI or legacy Runtime (optional)"]
```

The server starts scrcpy on the device over ADB and shares the H.264 stream with connected browsers. It checks device permissions and control ownership before forwarding input.

### Automatic network preset

Select **Auto** in the network presets and save before starting a new stream.
Set the per-device upload budget in the encoder settings or with
`SG_AUTO_UPLINK_MBPS` (default 10). For example, three viewers share 80% of
10 Mbps, giving a target of up to 2.6 Mbps each. Divide a shared uplink among
simultaneously active devices when assigning budgets. This is a target, not
a traffic shaper or an Internet speed test.

Auto uses the modified scrcpy 5.1 server documented in THIRD_PARTY.md.
The shared encoder responds to viewer count, measured compressed output,
WebSocket round-trip delay, queue pressure and browser WebRTC packet loss.
Viewers that do not answer probes still count toward the shared budget and
queue checks. A lone missed reply does not reduce quality when another
viewer has fresh, healthy feedback. Measured congestion still applies and
recovery is gradual. No playback buffering, resolution or frame-rate changes are
requested. Some hardware encoders may ignore runtime bitrate requests.

By default (`SG_AUTO_RATE_POLICY=shared`), a viewer with sustained high RTT
or reported WebRTC loss can lower the shared target. With `controller_first`,
a uniquely bound, probe-capable controller's feedback takes precedence over
spectators' network reports. All viewers still count toward the budget and
server queue/drop checks. See [configuration and rollback](docs/deployment/configuration.md#automatic-bitrate-feedback).
Select a fixed network preset or follow the quality target to disable automatic
bitrate on the next stream. Go raw streams and Python WebRTC keep keyframe requests enabled.

## Docs

| Task | Guides |
| --- | --- |
| Deploy and connect | [Installation guide](docs/deployment/guide.md) · [Docker Compose](docs/deployment/guide.md#docker-compose) · [Standalone Docker](docs/deployment/docker-run.md) |
| Use the workbench | [Keyboard, mouse and rotation](docs/deployment/guide.md#workbench-controls) · [UI layout](docs/contributing/ui-layout.md) |
| Configure access | [Environment and YAML settings](docs/deployment/configuration.md) · [Reverse proxy](docs/deployment/guide.md#security-model) |
| Maintain a deployment | [Backups and recovery](docs/deployment/guide.md#backups-and-recovery) · [Updates](docs/deployment/guide.md#updates) · [Troubleshooting](docs/deployment/guide.md#troubleshooting) |
| Contribute | [Local development](docs/deployment/guide.md#development-uvicorn) · [Contributing](CONTRIBUTING.md) · [CI and releases](docs/deployment/ci-cd.md) |

> [!IMPORTANT]
> Restoring a backup replaces the data directory. Keep `.env` and external secrets separately. Check the archive manifest for `config.yaml`, ADB identity and mirror history before restoring older backups.

## Support and credits

Search [Issues](https://github.com/Ange-Katrina/ScrcpyGate/issues) or open a report with steps to reproduce the problem. Remove device addresses, account details and secrets first. Report vulnerabilities privately through the [security policy](SECURITY.md).

Built with [scrcpy](https://github.com/Genymobile/scrcpy), [FastAPI](https://github.com/fastapi/fastapi) and [Lucide](https://lucide.dev/). ScrcpyGate is licensed under [Apache 2.0](LICENSE). See [third-party notices](THIRD_PARTY.md) for bundled components.
