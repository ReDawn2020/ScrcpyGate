# Deployment and user guide

[Back to ScrcpyGate](../../README.md) · [简体中文](guide.zh.md)

## Quick start

Use a Linux host with Git, Docker Engine and the **Docker Compose plugin 2.24.0 or newer**.
The host needs access to the container registry and a network path to your Android
device or ADB server.

> [!NOTE]
> Build `ReDawnGate` from source. Upstream images are not substitutes for this branch.
> Native ARM64 verification is pending. For an existing site, [prepare the migration first](#upgrading-an-existing-gate).

```sh
git clone --branch ReDawnGate --single-branch https://github.com/ReDawn2020/ScrcpyGate.git
cd ScrcpyGate
docker compose version
./deploy.sh --build-from-source
```

The installer prepares the data directory, starts the service and waits for `/healthz`.
The image runs the Go gateway (`/app/bin/scrcpygate`, default command `serve`). Python remains for the independent OnePush worker, SQLite maintenance and legacy CLI forwarding, not as a second gateway.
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

## Upgrading an existing Gate

> [!IMPORTANT]
> The first writable open of `webscrcpy.db` upgrades schema **v3 → v4**. This includes starting Gate and running management commands such as `ban-list` or `reset-admin`. Back up before using **any** of them. Rehearse on an [isolated copy](../../server/PREVIEW.md#migration-rehearsal-and-rollback), not on live data.

1. **Stop all writers and take a full snapshot.** Keep the original release, the entire [data directory](#backups-and-recovery) including any SQLite `-wal` and `-shm` files, `.env`, external configuration, encryption keys and ADB identity. Back up ALAS separately and check the [ALAS migration steps](#upgrading-an-existing-alas-site) before replacing the old release.
2. **Check the snapshot.** Run `sqlite3 -readonly /path/to/snapshot/webscrcpy.db 'PRAGMA user_version;'`. A valid v3 database upgrades automatically; v4 reopens directly. Use a compatible old release to import any pending `users.json` and bring older populated databases to v3. For newer schemas, use the matching release. Never edit `user_version` or start over with an empty data directory.
3. **Check the old GeoIP policy.** Check `geo_mode` in the old database, runtime overrides and `GEO_MODE` in the environment. Only an unset mode, `off` or `observe` is accepted. `enforce` or an invalid mode blocks startup, even with `GEO_ENFORCE_DISABLED`.
   - If enforcement was enabled or the mode is invalid, configure and verify equivalent filtering at your reverse proxy or firewall, including any exceptions. Prevent direct access around it. **Only then** use the **previous** gateway's `geo-off` command on the v3 data and clear legacy overrides.
   - Remove `GEO_MODE` from `.env` and the service environment. The new gateway has no GeoIP controls. [IP bans and source allowlists](configuration.md#network-access) still apply but do not look up countries.
4. **Prepare the new configuration.** Remove the [retired runtime YAML keys](configuration.md#legacy-runtime-settings) from the copy to be deployed. If you changed the old data, stop writers and take a second snapshot without overwriting the original. Keep the original mount (`./data` → `/app/data` by default), keys, ports and network. Remove old gateway command or entrypoint overrides and [rebuild this branch](#updates). Run only one gateway on that directory.
5. **Verify before reopening access.** Check `/healthz`, sign-in with an existing account, allowed and denied sources, device grants, ADB, mirroring, native ALAS bindings and notifications. Reload open workbench tabs. The first encoder probe repopulates `codec_cache` in the main database. The `device_metrics` compatibility endpoint still reports metrics as unavailable.

The schema change runs in one SQLite transaction. A migration error rolls back that transaction; a later startup failure does **not** undo a committed upgrade. New installations use v4 directly.

| Migration | Main database contents |
| --- | --- |
| Preserved | Accounts, sessions, device permissions, network policy, IP bans, ALAS bindings and credentials, OnePush settings, audit chain, access records and active login proof-of-work state |
| Removed | Personal viewing history, obsolete login challenges, per-IP summaries, region fields, audit alerts and obsolete settings |

The gateway does not import, rewrite or delete legacy `codec-cache.db`, `mirror-history.sqlite3` or MMDB files. Keep them with the original backup for rollback.

**The gateway binary embeds the Vue frontend.** An older gateway may require scripts removed in this release. To roll back, stop the new gateway, save its data separately, then restore the **old binary and assets, complete pre-upgrade snapshot, configuration and matching keys** together. Never point an older release at a v4 database.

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

Leaving your own view does not interrupt other viewers. Only an administrator can
stop a shared capture for everyone, even when a regular user holds control.
Administrators can arrange [multiple windows (Chinese)](multiview.zh.md), acquire control per device and synchronize input across selected devices they control.

For playback issues, administrators can open the single-view diagnostic timeline, record events in the current browser and export JSON. The gateway does not collect these recordings from other viewers or store a diagnostic history. Check **Logs → Runtime logs** for server events. Remove identifying details before sharing an export. See [touch and media measurements (Chinese)](touch-and-media-diagnostics.zh.md).

## Connect ALAS

This branch connects only to a running **native ALAS++ WebUI (ReDawnUI)**. Mirroring works without ALAS. Use the ALAS++ launcher or container to install, update and start the WebUI.

### Upgrading an existing ALAS site

1. **Before replacing the old release**, use its own management tools to stop any ALAS instance it managed and disable automatic startup. The new release cannot manage those processes. Back up the separate ALAS configuration and follow the [Gate upgrade steps](#upgrading-an-existing-gate).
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

For a manually managed bridge deployment, build `ReDawnGate` and give the image's runtime user access to a **new** data directory:

```sh
docker compose -f compose.build.yaml build
app_uid=$(docker run --rm --entrypoint id scrcpygate:local -u)
app_gid=$(docker run --rm --entrypoint id scrcpygate:local -g)
sudo install -d -m 700 -o "$app_uid" -g "$app_gid" ./data
docker compose -f compose.build.yaml up -d --pull never --wait
```

Follow [Quick start](#quick-start) to create your administrator. Keep using `-f compose.build.yaml` for this build.

Plain `compose.yaml` expects an existing `scrcpygate:local` image by default. To check the running version, use `docker compose -f compose.build.yaml exec scrcpygate /app/bin/scrcpygate version` for the build above.

Compose accepts a missing `.env` file. See the [configuration guide](configuration.md)
for overrides or the [standalone Docker guide](docker-run.md) for
deployments without Compose.

### WebRTC behind a reverse proxy

The default Compose file publishes TCP 5000 for the web application and UDP 5001 for WebRTC. Update the port mapping when upgrading an older installation. Keep HTTPS and WebSocket traffic on the existing reverse proxy. For external viewers, forward one UDP port to the gateway and set its LAN address, public IPv4 or DNS name, and external UDP port in the global transport settings. See the [WebRTC deployment guide](../../rtc/README.md).

### Host network and USB

On Linux, use [compose.host.yaml](../../compose.host.yaml) to reach an ADB server on the
host's loopback interface. First confirm that `adb devices` on the host lists the
phone as `device`. Build the image and prepare the data directory as above, skipping the bridge `up` command. Set these values in `.env`
**before starting the service**.

```dotenv
SCRCPYGATE_IMAGE=scrcpygate:local
WEB_SCRCPY_BIND=127.0.0.1
WEB_SCRCPY_PORT=5000
ADB_SERVER_SOCKET=tcp:127.0.0.1:5037
```

```sh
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

Set `SCRCPYGATE_NETWORK_MODE=ws` in `.env` to publish only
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
- Review [Network access](configuration.md#network-access) for source IPs, HTTP scope and effective allowlists. Use [Access records and IP bans](configuration.md#access-records-and-ip-bans) to investigate denied requests. Login verification uses built-in proof of work.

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
> an older archive. It may lack the YAML file, encryption key or ADB identity.

The gateway uses one database, `webscrcpy.db`. The installer archive also includes `config.yaml`, `.alas-token-encryption-key` and the container's `.android/adbkey` and `.android/adbkey.pub` when present. It can include legacy `mirror-history.sqlite3` and private GeoIP configuration files for rollback. The archive is **not** a full directory snapshot. Keep a protected off-host copy and back up a host ADB server's identity separately.

Online backups use SQLite snapshots. A snapshot or transfer failure leaves earlier backups intact. Before a schema upgrade, stop all writers and save the entire data directory separately, including any files outside the archive manifest.

**Preserve manual backups separately.** `--backup` archives, even for v3, count toward the configured retention limit. Unless skipped, `--update` automatically saves a v3 database in a protected `scrcpygate-pre-update-*.tar.gz` archive outside normal pruning. Use `./deploy.sh --list-backups` to locate it. Automatic v4 backups follow normal retention.

To restore, verify the archive and its checksum, preserve the current data and
configuration, then run `./deploy.sh --restore /path/to/backup.tar.gz`. Use
`--no-restart` if you need to put the YAML file back before starting the service.
Use `--data-only` only after the service is stopped. It checks Docker for an active
writer and does not stop or start the service itself, even on a copy failure.
The installer keeps the previous directory as `<data>.pre-restore-<stamp>-<pid>` even with `--data-only`. Protect it like a backup and verify the restored configuration and device access before retiring any copies.

### Updates

For a source installation, follow [Upgrading an existing Gate](#upgrading-an-existing-gate) and update the `ReDawnGate` checkout. To switch from a pinned remote image to the local build, back up `.env` and remove the old `SCRCPYGATE_IMAGE` and `SCRCPYGATE_UPDATE_IMAGE` overrides from both `.env` and the shell. Run `./deploy.sh --build-from-source` in the same project. For manual Compose, rebuild and repeat `up` with the original network and mounts.

`./deploy.sh --update --image IMAGE_REFERENCE` is for sites with a known compatible prebuilt image, not for rebuilding local source. Use the current [update script](ci-cd.md#update-an-existing-bridge-deployment). It reads the schema version before switching images. If the replacement fails, it attempts an image rollback **only if it can confirm the schema version is unchanged**. A changed or unreadable version after the switch requires manual recovery (exit 3).

**Image rollback leaves database changes in place.** Restore the matching snapshot before reverting to an older release. Updating the image also leaves the host's
deployment script and Compose files unchanged. Review those files separately
when upgrading across releases.

## Troubleshooting

| Symptom | First check |
| --- | --- |
| The login page only opens on the server | Use the SSH tunnel in [Quick start](#quick-start) or configure the public proxy. |
| The administrator sees a device but a user cannot | Check that account's device grants and expiry date in **Users and permissions**. |
| A phone stays offline | Check the ADB address, authorization prompt and reachability from the selected Docker network. For USB, check the host ADB server and serial. |
| The page loads but video fails behind a proxy | Verify WebSocket upgrades and the exact public origin, including scheme and port. |
| The container cannot write to `/app/data` | Check the mounted directory against the runtime UID and GID of the [image you built](#docker-compose). |
| Upgrade refuses a legacy GeoIP policy | Follow the [migration checklist](#upgrading-an-existing-gate). Verify replacement filtering, disable the policy with the old release and remove `GEO_MODE` before retrying. |

## Local development

On Linux or macOS with Go 1.27 and Node.js 24, run from the repository root so the gateway can
read `VERSION`. Rebuild both Vue and Go after frontend changes. Use a fresh temporary directory for test data:

```sh
devdir=$(mktemp -d) || exit 1
npm --prefix frontend ci && npm --prefix frontend run build &&
go -C server build -mod=readonly -o "$devdir/scrcpygate" ./cmd/scrcpygate &&
env -i PATH="$PATH" HOME="$devdir" WEB_SCRCPY_DATA_DIR="$devdir/data" \
  WEB_SCRCPY_INTERNAL_BIND=127.0.0.1 WEB_SCRCPY_INTERNAL_PORT=15000 \
  ADB_AUTOCONNECT=false SG_RTC_ENABLED=false \
  "$devdir/scrcpygate" serve
```

Create a test account on the [local login page](http://127.0.0.1:15000/login).
Stop with Ctrl+C. This example isolates login and UI work from production
environment variables. The Go server needs no Python unless you send notifications.
For OnePush tests, install `workers/onepush/requirements.txt` in a virtual
environment and make sure `python` on PATH uses that environment.

On Windows, build the isolated package from the repository root:

```powershell
powershell -NoProfile -ExecutionPolicy RemoteSigned -File tools/build-preview.ps1
```

Extract the entire ZIP to a separate writable directory and run `start-preview.bat`. See the [isolated setup guide](../../server/PREVIEW.md) for ADB and OnePush prerequisites. Use test data and isolated services only. Do not mount live data or connect a rehearsal to production devices, ALAS or notification queues.

[Contributing](../../CONTRIBUTING.md) · [UI layout](../contributing/ui-layout.md) ·
[CI and releases](ci-cd.md) · [Report a vulnerability](../../SECURITY.md)

Licensed under [Apache 2.0](../../LICENSE). See [third-party notices](../../THIRD_PARTY.md)
for bundled software and licenses.
