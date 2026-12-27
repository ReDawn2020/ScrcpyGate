# Deployment and user guide

[Back to ScrcpyGate](../../README.md) · [简体中文](guide.zh.md)

## Quick start

Use a Linux host with Git, Docker Engine and the **Docker Compose plugin 2.24.0 or newer**.
The host needs access to the container registry and a network path to your Android
device or ADB server.

> [!NOTE]
> Build `ReDawnGate` from source for web-based administrator setup and native ReDawn management.
> `./deploy.sh --install` defaults to the published `ghcr.io/ange-katrina/scrcpygate:dev` image.
> See [Docker Compose](#docker-compose) for first login on older images.

```sh
git clone --branch ReDawnGate --single-branch https://github.com/ReDawn2020/ScrcpyGate.git
cd ScrcpyGate
docker compose version
./deploy.sh --build-from-source
```

The installer prepares the data directory, starts the service and waits for `/healthz`.
On a fresh database with neither `INITIAL_ADMIN_PASSWORD` nor `INITIAL_ADMIN_PASSWORD_FILE` set, it leaves administrator creation to the login page.

1. Open the [login page](http://127.0.0.1:5000/login) on the host. Choose an administrator username and enter the password twice (at least 12 characters by default).
2. Direct loopback access needs no code. With Docker bridge networking, remote access or a proxy, enter the one-time setup code if prompted. Read it on the server with `sudo cat ./data/admin_setup_code.txt` (default path, mode `0600`). It is not a password. Never share it; the service deletes the file after setup.
3. Submit the form to sign in automatically, then [add your first device](#connect-a-device).

For existing or migrated accounts, sign in as before. If you supplied an initial password on a new installation, sign in as `admin` with it. Startup never resets existing accounts.

**Installing on a remote server?** The default bridge deployment listens on the
server's loopback interface. Run this on your computer, replacing `user@server`
with your SSH destination, then open the same local URL.

```sh
ssh -N -L 5000:127.0.0.1:5000 user@server
```

Finish administrator setup locally or over SSH before opening access to others through an [HTTPS reverse proxy](#security-model).

## Connect a device

1. Enable debugging on an Android device you manage. For network ADB, make sure
   the device accepts ADB connections from the deployment network. Complete pairing
   first if your device requires it.
2. Open **Devices** (`/devices`) as an administrator. Choose **Add device** and enter
   the ADB address, for example `192.0.2.10:5555`. Use the actual connection port shown
   by Android. Accept the authorization prompt on the device if it appears.
3. Open **Users and permissions** (`/users`) to grant access to additional accounts. Give view-only
   access to people who only need to watch.
4. Open the workbench (`/mirror`), select the device and start viewing. Choose
   **Acquire control** before sending touch, keyboard or navigation commands.

**Using USB?** If the host already lists your phone in `adb devices`, follow the
[host network instructions](#host-network-and-usb) and use the device serial.

### Workbench controls

| Action | How it works |
| --- | --- |
| Navigate | Right-click for Back or wake, middle-click for Home. Use the toolbar on touch screens. |
| Multi-touch | After acquiring control, pinch to zoom or hold two spots while dragging with a third finger. Lifting one finger leaves the others active. Up to 10 simultaneous touches are supported, depending on your touch screen and browser. Switching tabs or rotating the view ends the current gesture. |
| Enter text | Under **More → Text input**, choose the local input method for clipboard paste or the device input method for physical keystrokes. The active Android field must support paste for clipboard input. |
| Change orientation | Rotate the local picture or restore automatic orientation under **More**. The Android rotation setting stays unchanged. |
| Adjust quality | Select a preset in the display settings. A change may be deferred while other viewers share the stream. |

The configured FPS cap and target bitrate describe encoder settings. Actual frame
rate and bitrate vary with screen activity and device capabilities. A still screen
can produce very few frames. A resolution tier such as 720p preserves the device's
aspect ratio.

For multiple devices, see [Multi-window mirroring (Chinese)](multiview.zh.md).

## Connect ALAS

This branch connects only to a running **native ALAS++ WebUI (ReDawnUI)**. Mirroring works without ALAS. Use the ALAS++ launcher or container to install, update and start the WebUI.

### Upgrading an existing ALAS site

1. **Before replacing the old release**, use its own management tools to stop any ALAS instance it managed and disable automatic startup. The new release cannot manage those processes. Stop writers and [back up Gate data](#backups-and-recovery), the old release, `.env`, matching keys and the separate ALAS configuration.
2. Existing verified native connections keep their URL and password. If the database lacks `alas_mode` or its value is not `redawn`, the connection is **disabled and unverified**, even if old enabled and ready flags remain. Gate does not connect automatically or use a legacy token as a WebUI password.
3. Bindings still refer to instances by name. Before reconnecting, check each name against the actual account, device grants, shared users, start-on-exit preferences and OnePush templates and recipients. Remove mismatched bindings under **Users & ownership**, then [verify and connect](#verify-and-connect).
4. To roll back, stop the new Gate and restore the **old release, pre-upgrade data snapshot and matching keys** together. Gate backups do not include remote ALAS data. See also [ReDawnGate (Chinese)](redawngate.zh.md).

### Choose a WebUI URL

Start ALAS++ and choose an address reachable from **Gate's network**. Enter only the scheme, host and actual port. Omit paths and credentials.

| Deployment | Example WebUI URL |
| --- | --- |
| Both services run on the same host, directly or with host networking | `http://127.0.0.1:22267` |
| Both containers share a Docker network and the ALAS service is named `alas` | `http://alas:22267` using the internal service port |
| ALAS runs on another LAN machine or on the host of a bridge container | `http://192.168.1.20:22267` with the WebUI listening on a reachable private interface |

In bridge mode, `127.0.0.1` refers to the Gate container itself. **Only loopback connections may skip authentication.** For all other connections, enable password authentication in the WebUI. Restrict inbound access and keep the WebUI off the public internet. Use trusted HTTPS or a secure tunnel across untrusted networks.

### Verify and connect

1. Open **ALAS management** (`/alas`) as an administrator. In the setup wizard, enter the **WebUI URL** and **WebUI password**, then click **Verify and connect**. Gate saves and enables the connection only after successful verification. If you choose **Skip for now**, reopen the wizard under **Connection settings → Setup wizard**.
2. Alternatively, enter the URL and password in **Connection settings**. Turn on **Enable the ALAS service** and, if wanted, **Show ALAS in the workbench**. **Test connection** does not save anything. Confirm with **Save settings**.
3. Refresh **Config directory** and check the instance names, status and current tasks. Connecting or refreshing does not create instances.

Saved passwords are never displayed. A blank field reuses a saved password only for the same verified address. Re-enter it after changing the scheme, host or port. **Clear credentials** disables the connection and clears the saved password and verification status. Even a passwordless loopback connection must then be verified again.

### Grant access to a regular user

In **Users & ownership**, select a user and click **Add binding**. Choose a device and ALAS instance. Verify device viewing permission, review **Run and edit** and the default selection, then click **Create binding**. Each configuration binds to one device. Multiple users can share it, with separate permissions and defaults. Editing the shared configuration affects everyone using it. Administrators do not need a personal binding.

Sharing preserves the existing OnePush recipient. Review personal notification targets. Account expiry or deactivation revokes access without stopping ALAS. Periodic checks only report issues and are independent of [start on exit](configuration.md#alas-access-and-automatic-actions).

Sign in as the user, select the linked device and open the native panel in the workbench. Confirm that only the selected authorized instance is accessible. If only administrators see it, verify ownership, device viewing permission and workbench visibility.

### Connection troubleshooting

| Symptom | What to check |
| --- | --- |
| Timeout or unreachable WebUI | Check the listener, port and firewall from Gate's network. For a denied destination, review `ALAS_ALLOWED_HOSTS` and `ALAS_ALLOWED_CIDRS`. For a fixed LAN address, restrict the network list with a value such as `ALAS_ALLOWED_CIDRS=192.168.1.20/32`. Recreate the container after editing `.env`. |
| Invalid password or decryption error | Use the WebUI password, not your Gate login. For decryption errors, restore the [encryption key](configuration.md#alas-and-onepush-keys) that belongs with the database. |
| The web page loads but the directory request fails | Check that the WebUI's `/healthz` returns `ok: true` and `ui: ReDawnUI` and that any reverse proxy supports WebSocket upgrades at `/api/v1/ws`. |

## Other installation options

Choose one deployment method per instance. The examples below assume a fresh
checkout and the default `./data` directory.

### Docker Compose

For a manually managed bridge deployment, prepare the data directory and build `ReDawnGate`:

```sh
sudo install -d -m 700 -o 100 -g 101 ./data
docker compose -f compose.build.yaml up -d --build --wait
```

Follow [Quick start](#quick-start) to create your administrator. Keep using `-f compose.build.yaml` for this build.

**Older `dev` images only:** `docker compose up -d --pull always --wait` uses the published image by default. On a fresh database, sign in as `admin` with the initial password printed by the old installer or read it with `sudo cat ./data/initial_admin_password.txt` and change it. The old file is removed on password change/reset or during cleanup after 24 hours.

Compose accepts a missing `.env` file. See the [configuration guide](configuration.md)
for overrides or the [standalone Docker guide](docker-run.md) for
deployments without Compose.

### WebRTC behind a reverse proxy

The default Compose file publishes TCP 5000 for the web application and UDP 5001 for WebRTC. Update the port mapping when upgrading an older installation. Keep HTTPS and WebSocket traffic on the existing reverse proxy. For external viewers, forward one UDP port to the gateway and set its LAN address, public IPv4 or DNS name, and external UDP port in the global transport settings. See the [WebRTC deployment guide](../../rtc/README.md).

### Host network and USB

On Linux, use [compose.host.yaml](../../compose.host.yaml) to reach an ADB server on the
host's loopback interface. First confirm that `adb devices` on the host lists the
phone as `device`. Prepare the data directory as above and set these values in `.env`
**before starting the service**.

```dotenv
SCRCPYGATE_IMAGE=scrcpygate:redawngate
WEB_SCRCPY_BIND=127.0.0.1
WEB_SCRCPY_PORT=5000
ADB_SERVER_SOCKET=tcp:127.0.0.1:5037
```

```sh
docker build -t scrcpygate:redawngate .
docker compose -f compose.host.yaml up -d --pull never --wait
```

> [!WARNING]
> Host networking uses the host's interfaces directly. Without an explicit bind
> address, the host variant defaults to `127.0.0.1`. Keep ADB private and use
> `-f compose.host.yaml` for subsequent Compose commands on this instance.

### Port overrides and WebSocket-only deployments

Keep persistent values in the project `.env`. To layer a temporary port file, run
`sh ./deploy.sh --compose --env-file ports.env config --quiet`. The equivalent
bridge command is `docker compose --env-file .env --env-file ports.env -f compose.yaml config --quiet`.
Passing only the second file can reset the image, mounts, ports and runtime options.
Keep full configuration output private. Temporary files apply to that invocation only.

For prebuilt images, set `SCRCPYGATE_NETWORK_MODE=ws` in `.env` to publish only
the HTTP TCP port and disable WebRTC while retaining saved preferences. This requires
the updated image, deployment script, `compose.yaml`, `compose.unpublished.yaml`
and `compose.ws.yaml`. Use `-f compose.ws.yaml` for manual management.
Change back to `bridge` to restore UDP. Switching requires a maintenance window for
`sh ./deploy.sh --restart`, which disconnects viewers. The dashboard WebRTC
switch alone keeps the UDP publication available for later use.

## Configuration

| Location | What belongs here |
| --- | --- |
| [`.env.example`](../../.env.example) → `.env` | Host binding, port, data path, image reference, public URL and environment overrides. |
| [`config.example.yaml`](../../config.example.yaml) → `data/config.yaml` | Optional grouped application settings. Enable with `SCRCPYGATE_CONFIG_FILE=/app/data/config.yaml` in `.env`. |
| Admin console (`/admin`) | Accounts, device grants, login protection, quality profiles, notifications and role-specific workbench settings. |

For settings supported by all layers, saved admin overrides take precedence over
nonempty environment values, then YAML, then built-in defaults. Recreate the
container after changing `.env` so Compose passes the new values to the application.

### Security model

The browser connects to ScrcpyGate over HTTP and WebSocket. The gateway checks
device permissions and control ownership. Toolbar visibility only changes what
users see. Keep ADB endpoints on a private network.

- Terminate TLS at a reverse proxy that supports WebSocket upgrades. Set
  `PUBLIC_BASE_URL`, `ALLOWED_HOSTS` and `ALLOWED_ORIGINS` to match the public site.
- Set `SESSION_COOKIE_SECURE=true` for HTTPS. When enabling `TRUST_PROXY`, restrict
  `TRUSTED_PROXY_IPS` to the proxy addresses seen by the application.
- Follow the [proxy configuration example](configuration.md#minimal-reverse-proxy-setup)
  and run `./deploy.sh --check-production` against your deployment's `.env`.
- Test geographic access rules in observation mode before enforcing them. An
  unavailable or stale database can block access in enforcement mode.

## Operations

Run `./deploy.sh` in an interactive terminal for the menu, or use
`./deploy.sh --help` for the full command list. These examples apply to the
installer-managed bridge deployment.

| Task | Command |
| --- | --- |
| Check the environment and service | `./deploy.sh --check` |
| Inspect status or recent logs | `./deploy.sh --status` · `./deploy.sh --logs 100` |
| Start, stop or restart | `./deploy.sh --start` · `./deploy.sh --stop` · `./deploy.sh --restart` |
| Create or list backups | `./deploy.sh --backup` · `./deploy.sh --list-backups` |
| Reset the password for `admin` or the sole administrator | [Supply a new password via stdin](configuration.md#administrator-recovery) or generate a temporary one with `./deploy.sh --reset-admin` |
| Remove the service and keep its data | `./deploy.sh --uninstall` |

### Backups and recovery

> [!IMPORTANT]
> Save **`.env`, external secrets and any custom configuration files separately**.
> Restoring an archive replaces the data directory. Check `MANIFEST` before restoring
> an older archive. It may lack the YAML file, pairing keys or history.

The archive includes `webscrcpy.db` and, when present, `mirror-history.sqlite3`,
`config.yaml`, `.alas-token-encryption-key`, GeoIP settings and the container's
`.android/adbkey` and `.android/adbkey.pub`. Keep a private off-host copy of the
archive. A host ADB server keeps its own identity outside this directory.

Online backups snapshot each database separately. If a snapshot or transfer fails,
the command leaves earlier backups intact. For a single point in time across both
databases, stop all writers before running the backup.

To restore, verify the archive and its checksum, preserve the current data and
configuration, then run `./deploy.sh --restore /path/to/backup.tar.gz`. Use
`--no-restart` if you need to put the YAML file back before starting the service.
Use `--data-only` only after the service is stopped. It checks Docker for an active
writer and does not stop or start the service itself, even on a copy failure.
Check the restored configuration and device access before discarding the old copy.

### Updates

If you built `ReDawnGate` from source, review [Upgrading an existing ALAS site](#upgrading-an-existing-alas-site) and rebuild this branch using your original deployment method. The published `dev` image may not contain this branch.

For an existing, running installation, review the [published images](https://github.com/Ange-Katrina/ScrcpyGate/pkgs/container/scrcpygate)
and [backup notes](#backups-and-recovery) first. To follow the saved update source, run

```sh
./deploy.sh --update
```

To select an image explicitly, use `./deploy.sh --update --image IMAGE_REFERENCE`.
Use a published digest for a reproducible deployment. The updater checks service
health and attempts to restore the previous image if the replacement fails.

**Image rollback leaves database changes in place.** An incompatible migration may
require the matching data backup. Updating the image also leaves the host's
deployment script and Compose files unchanged. Review those files separately
when upgrading across releases.

## Troubleshooting

| Symptom | First check |
| --- | --- |
| The login page only opens on the server | Use the SSH tunnel in [Quick start](#quick-start) or configure the public proxy. |
| The administrator sees a device but a user cannot | Check that account's device grants and expiry date in **Users and permissions**. |
| A phone stays offline | Check the ADB address, authorization prompt and reachability from the selected Docker network. For USB, check the host ADB server and serial. |
| The page loads but video fails behind a proxy | Verify WebSocket upgrades and the exact public origin, including scheme and port. |
| The container reports a permission error on `.init-db.lock` | Check that the mounted data directory is writable by UID 100 and GID 101. |
| Geographic rules block administrator access | Run `./deploy.sh --geo-off` on the host, then review the policy and database status. |

## Development (uvicorn)

For local development, use Python 3.12, install ADB on the host and run from the
repository root. Use a separate data directory for development.

```sh
python3.12 -m venv .venv
. .venv/bin/activate
python -m pip install -r requirements-dev.txt
export WEB_SCRCPY_DATA_DIR="$HOME/.local/share/scrcpygate-dev"
export PUBLIC_BASE_URL=http://127.0.0.1:5000
export ALLOWED_HOSTS=127.0.0.1,localhost
export SESSION_COOKIE_SECURE=false
python -m uvicorn app.main:app --host 127.0.0.1 --port 5000
```

Direct Uvicorn runs read the process environment. Export any overrides you need
from the [configuration reference](configuration.md). The static
frontend requires no build step.

[Contributing](../../CONTRIBUTING.md) · [UI layout](../contributing/ui-layout.md) ·
[CI and releases](ci-cd.md) · [Report a vulnerability](../../SECURITY.md)

Licensed under [Apache 2.0](../../LICENSE). See [third-party notices](../../THIRD_PARTY.md)
for bundled software and licenses.
