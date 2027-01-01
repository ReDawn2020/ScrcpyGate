<div align="center">

<img src="docs/assets/logo.svg" width="88" height="88" alt="ScrcpyGate logo">

# ScrcpyGate

**Share Android devices in a browser. Many viewers, one controller per device.**

[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

English · [简体中文](README.zh.md)

[Quick start](#quick-start) · [Screenshots](#screenshots) · [Connect ALAS](#connect-alas) · [Docs](#docs) · [Get help](https://github.com/Ange-Katrina/ScrcpyGate/issues)

</div>

[Local clients, web delivery controls and optional RDS networking](deploy/sg-rdc/README.en.md)

ScrcpyGate is a self-hosted [scrcpy](https://github.com/Genymobile/scrcpy) gateway for Android phones and emulators. Connect devices to one server, then give teammates access to the ones they need. Each viewer needs only a browser.

![ScrcpyGate workbench with a device list, live stream and control toolbar](docs/assets/screenshots/en-US-mirror.webp)

*Captured from a running ScrcpyGate instance with simulated devices and test video. The displayed performance figures are illustrative.*

`ReDawnGate` runs a Go gateway. Python is still used by the separate OnePush notification worker. [Isolated Windows setup](server/PREVIEW.md)

> [!IMPORTANT]
> **Upgrading?** [Back up the stopped gateway and check the migration steps](docs/deployment/guide.md#upgrading-an-existing-gate) before starting this build or running database commands. It upgrades the main database from v3 to v4. If GeoIP enforced access, verify equivalent filtering at your proxy first, then disable GeoIP with the old release.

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
> Build this branch from source rather than pulling an upstream image. Native ARM64 verification is still pending. Before sharing access, configure an [HTTPS proxy with WebSocket support](docs/deployment/guide.md#security-model) and keep ADB on a private network.

Local password login stays enabled. Existing accounts can [link an OIDC identity](docs/deployment/configuration.md#oidc-sign-in) and keep their device and ALAS permissions.

### Web delivery

Admins can turn web delivery off or back on in **Administration → Site settings**. Before turning it off, sign in to [星港中继 (StarGrove)](https://github.com/ReDawn2020/StarGrove/releases/latest) on Android or Windows with an administrator account and confirm that the control is available. You can restore web access from the same screen in the app. Device control, video and ALAS data requests still require authorization.

## Screenshots

| Grid view | Device management |
| :---: | :---: |
| ![Four test streams in the grid](docs/assets/screenshots/en-US-grid.webp) | ![Connection status and streaming parameters for a device](docs/assets/screenshots/en-US-devices.webp) |
| **Quality and transport** | **Workbench layout** |
| ![Resolution, frame rate and bitrate controls](docs/assets/screenshots/en-US-quality.webp) | ![Toolbar and status bar settings by role](docs/assets/screenshots/en-US-mirror-admin.webp) |

- **Watch together and take turns.** Grant view and control permissions separately for each device and set account expiry dates. Other viewers stay connected while one person interacts.
- **Monitor several devices.** Administrators can arrange [multiple windows (Chinese)](docs/deployment/multiview.zh.md) and request control per device. On phones, tap **Layout** in the preview toolbar for orientation, arrangement, frame rate and zoom.
- **Match quality to your connection.** Pick a [target up to 100 Mbps](docs/deployment/configuration.md#video-bitrate-limits) and a fullscreen preference. A still screen can stream well below the configured frame rate cap.
- **Follow automation tasks.** Connect [ALAS++](#connect-alas) to check task status and open its native panel from the workbench.

## Connect ALAS

`ReDawnGate` connects only to the **native ALAS++ WebUI (ReDawnUI)**. Skip this step if you do not use ALAS. Before upgrading an existing site, read the [migration and rollback notes](docs/deployment/guide.md#upgrading-an-existing-alas-site).

Deploy and upgrade the gateway, ALAS++, and ReDroid independently. The Compose files on this branch manage only the gateway. Connect existing Android containers over ADB. Gateway upgrades leave Android containers and ALAS++ configurations in place. Keep the ALAS++ checkout and configuration outside the gateway build context.

Start ALAS++ with its launcher or container. In **ALAS management**, enter the WebUI URL reachable from Gate (e.g. `http://127.0.0.1:22267` on the same host) and the WebUI password, then click **Verify and connect**. Only loopback connections may use a WebUI without authentication.

Open the native panel in a floating window from the workbench. Administrators can manage multiple instances; regular users can access only the selected instance authorized for their account and device.

[See network examples, user bindings and troubleshooting →](docs/deployment/guide.md#connect-alas)

## How it works

```mermaid
flowchart LR
    B["Browser"] <-->|HTTPS / WSS| S["ScrcpyGate"]
    S <-->|ADB| D["Android · scrcpy"]
    S -.-> A["ALAS++ · ReDawnUI (optional)"]
```

The server starts scrcpy on the device over ADB and shares the H.264 stream with connected browsers. It checks device permissions and control ownership before forwarding input.

### Automatic network preset

New installations use **Auto** for the network budget.
Set the per-device upload budget in the encoder settings or with
`SG_AUTO_UPLINK_MBPS` (default 10). For example, three viewers share 80% of
10 Mbps, giving a target of up to 2.6 Mbps each. Divide a shared uplink among
simultaneously active devices when assigning budgets. This is a target, not
a traffic shaper or an Internet speed test.

Auto uses the modified scrcpy 5.1 server documented in THIRD_PARTY.md.
The shared encoder responds to viewer count, measured compressed output,
WebSocket round-trip delay, queue pressure and WebRTC packet loss, jitter and retransmission requests.
Viewers that do not answer probes still count toward the shared budget and
queue checks. A lone missed reply does not reduce quality when another
viewer has fresh, healthy feedback. Measured congestion still applies and
recovery is gradual. No playback buffering, resolution or frame-rate changes are
requested. Some hardware encoders may ignore runtime bitrate requests.

The default policy (`SG_AUTO_RATE_POLICY=controller_first`) prioritizes a unique
controller with recent feedback. Without a match, the gateway uses the shared policy. All viewers still count toward the budget and
server queue/drop checks. See [configuration and rollback](docs/deployment/configuration.md#automatic-bitrate-feedback).
Select a fixed network preset or **Custom** to disable automatic
bitrate on the next stream. Raw streams keep keyframe requests enabled.

## Docs

| Task | Guides |
| --- | --- |
| Deploy and connect | [Installation guide](docs/deployment/guide.md) · [Docker Compose](docs/deployment/guide.md#docker-compose) · [Standalone Docker](docs/deployment/docker-run.md) |
| Use the workbench | [Keyboard, mouse and rotation](docs/deployment/guide.md#workbench-controls) · [UI layout](docs/contributing/ui-layout.md) |
| Configure the service | [Environment and YAML settings](docs/deployment/configuration.md) · [Automatic stream cleanup](docs/deployment/configuration.md#automatic-stream-cleanup) |
| Configure access | [Network access](docs/deployment/configuration.md#network-access) · [Access records and IP bans](docs/deployment/configuration.md#access-records-and-ip-bans) · [Reverse proxy](docs/deployment/guide.md#security-model) |
| Maintain a deployment | [Backups and recovery](docs/deployment/guide.md#backups-and-recovery) · [Updates](docs/deployment/guide.md#updates) · [Troubleshooting](docs/deployment/guide.md#troubleshooting) |
| Contribute | [Local development](docs/deployment/guide.md#local-development) · [Contributing](CONTRIBUTING.md) · [CI and releases](docs/deployment/ci-cd.md) |

> [!IMPORTANT]
> Restoring a backup replaces the data directory. Keep `.env` and external secrets separately. Check the archive manifest for `webscrcpy.db`, `config.yaml`, the local encryption key and ADB identity before restoring.

## Support and credits

Search [Issues](https://github.com/Ange-Katrina/ScrcpyGate/issues) or open a report with steps to reproduce the problem. Remove device addresses, account details and secrets first. Report vulnerabilities privately through the [security policy](SECURITY.md).

Built with Go, [scrcpy](https://github.com/Genymobile/scrcpy) and [Lucide](https://lucide.dev/). ScrcpyGate is licensed under [Apache 2.0](LICENSE). See [third-party notices](THIRD_PARTY.md) for bundled components.
