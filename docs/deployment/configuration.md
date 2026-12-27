# Configuration

ScrcpyGate configuration has three layers.

1. Compose deployment settings cover the image, host port, data directory and network mode.
2. Application environment settings cover security, ADB, mirroring, logging and ALAS limits.
3. Database settings are owned by the admin console and SQLite.

A normal installation does not need a `.env` file. Application settings use code defaults and `.env` is only for overrides.
Both Compose entrypoints load `.env` through an optional `env_file`. A missing file is allowed. This requires Docker Compose 2.24.0 or newer.

## Recommended settings

| Use case | Variable | Default | Notes |
| --- | --- | --- | --- |
| Host bind | `WEB_SCRCPY_BIND` | `127.0.0.1` | In bridge mode this controls the published host address. The container still listens on `0.0.0.0:5000`. |
| Host port | `WEB_SCRCPY_PORT` | `5000` | Published host port in bridge mode. |
| Data path | `WEB_SCRCPY_DATA_HOST` | `./data` | Host path for the Compose bind mount. |
| Public URL | `PUBLIC_BASE_URL` | empty | Complete HTTP/HTTPS URL behind the reverse proxy. |
| Image | `SCRCPYGATE_IMAGE` | `scrcpygate:local` | [Build this branch](guide.md#quick-start) or supply a known compatible image. |
| ADB | `ADB_AUTOCONNECT` | `true` | Allows the network ADB `adb connect` fallback. |
| ADB | `ADB_SERVER_SOCKET` | empty | Reuses a host ADB server only with host networking. |
| ADB | `ADB_PATH` | empty | Finds `adb` through `PATH` when empty. |
| Mirroring | `SCRCPY_STREAM_MODE` | `raw` | Keeps Raw v2 as the default transport. |
| ALAS checks | `ALAS_HEALTH_CHECK_ENABLED` | `false` | Read-only checks report issues without starting or restarting instances. Per-user exit checks are independent. |
| ALAS checks | `ALAS_HEALTH_CHECK_INTERVAL_SECONDS` | `86400` | Check interval. Values are clamped to 5 minutes–7 days. |
| ALAS checks | `ALAS_HEALTH_CHECK_STARTUP_DELAY_SECONDS` | `60` | Delay before the first pass after application startup. |
| Logging | `LOG_LEVEL` | `INFO` | Application log level. |

## First administrator

On a fresh `ReDawnGate` source build, leave `INITIAL_ADMIN_PASSWORD` and `INITIAL_ADMIN_PASSWORD_FILE` unset to [create the administrator on the login page](guide.md#quick-start). The default `MIN_PASSWORD_LENGTH` is 12. If prompted, use the private one-time code in the data directory's `admin_setup_code.txt` (`0600`). It is not a password; the service removes it after setup.

For unattended setup, set **one** of those variables: the initial password or the path to a readable, mounted secret inside the container. This creates `admin` only on a fresh database. Existing and migrated accounts are not reset. `SCRCPYGATE_ADMIN_PASSWORD_FILE` controls generated initial password files on older images and in compatibility commands, not setup codes. Web setup does not create a plaintext password file.

### Administrator recovery

In Bash on the host, open the active Compose project and check that it uses the original data directory and a current image from this branch. This reads the new password from standard input without echoing it or passing it as a command-line argument:

```bash
(
  IFS= read -rs -p 'New administrator password: ' new_pass || exit 1
  printf '\n'
  printf '%s\n' "$new_pass" | docker compose exec -T scrcpygate /app/bin/scrcpygate reset-admin --stdin
)
```

The command resets the administrator named `admin`, or the sole administrator if there is no such admin. It does not create accounts or choose between ambiguous targets. After a successful reset, old sessions for that account expire. Sign in with the new password. The legacy `./deploy.sh --reset-admin` still generates and prints a temporary password; keep that output out of logs.

## Deployment checks

Run `docker compose config --quiet` with the same Compose files as your deployment to validate the Compose configuration. For an installer-managed site, `./deploy.sh --check` checks the environment and service; `./deploy.sh --check-production` reviews production settings. After startup, `docker compose exec scrcpygate /app/bin/scrcpygate healthcheck` probes `/healthz`. It does not test ADB or the external proxy.

## Runtime settings in the admin console

Each page saves its own overrides. Choose **Inherit** and save to remove an override.

| Location | Settings |
| --- | --- |
| Quality & transfer → Runtime settings | WebRTC master switch, encoder, transport, ADB discovery and per-device WebRTC |
| Security → Login sessions | Session limits, persistence and active sessions |
| Security → Network access | [Client IPs, HTTP and effective allowlists](#network-access) |
| Site settings | Login page name, notice, version visibility and deployment diagnostics |
| Log audit → Storage and maintenance | Logging levels, file rotation and watch history retention |

## WebRTC and scrcpy

Open **Quality & transfer → Transport link → WebRTC settings**. This opens the global **Transport and connections** group in Runtime settings. Save there. The next capture uses the new settings without a service restart.

- `transport.SG_RTC_ENABLED` defaults to `true` and respects each device's opt-in and any deployment restriction in `SG_RTC_TARGET`. Turning it off sends new viewers over WebSocket and starts new captures over standard ADB. Existing peers keep playing. Turning it back on preserves the device choices.
- Standard mirroring and WebRTC both use the bundled scrcpy 5.1. WebRTC requires Raw v2. An exact `SG_RTC_TARGET` enables that device by default and restricts WebRTC to that address. With no target, enable WebRTC per device.

## Video bitrate limits

Built-in and custom presets accept **0.1–100 Mbps**. The site and device `encoder.max_mbps` ceilings default to 100 Mbps. The lower limit wins. Upgrading does not change preset targets or remove a saved limit: check both scopes and runtime YAML if a stream still stops at 10 Mbps. Start a new stream after changing encoder settings.

Choose **Follow quality** to avoid an additional network tier cap. The device encoder may still limit the rate. In **Auto**, a single viewer needs an uplink budget of at least 125 Mbps to target 100 Mbps after the 20% reserve. This is a target, not guaranteed throughput.

## Automatic bitrate feedback

For **Auto** network mode, set **Quality & transfer → Runtime settings → Video encoder** globally or per device.
Alternatively set `encoder.SG_AUTO_RATE_POLICY` in runtime YAML or use the environment variable
`SG_AUTO_RATE_POLICY`. Device and global admin overrides take precedence over environment/YAML.
The encoder reads the setting on the **next device stream start**, not when another tab joins the existing stream.
The control lease itself is checked throughout that stream.

| Value | Which viewer’s feedback influences the same shared encoder? |
| --- | --- |
| `shared` (default) | Keep the existing logic: any viewer's sustained high RTT/WebRTC loss can lower the target. |
| `controller_first` | Use the controller’s network feedback (RTT, loss and probe timeouts) if the current device lease matches exactly one live, non-grid viewer that previously acknowledged a probe. Otherwise use the shared policy. A healthy spectator does not hide a controller’s timeout. |

Both modes count **all** viewers for the per-device budget (`SG_AUTO_UPLINK_MBPS`, default 10 Mbps, 20% headroom).
Queue overflow/drops at the gateway and measured fanout overshoot can still lower the shared target, even under
controller-first. One poor spectator can receive worse playback; this is not independent per-viewer encoding or a traffic shaper.

The workbench reports the effective video budget after the 20% reserve, the active viewer count and the estimated
capacity at the minimum shared target (normally 0.1 Mbps per viewer). For example, 0.5 Mbps configured leaves
0.4 Mbps for video: four viewers fit at the minimum; the fifth shows **Uplink budget too low**. The warning does
not block or disconnect viewers. Actual traffic can still exceed the target, and changing the budget requires a new stream.

`SG_AUTO_UPLINK_MBPS` may come from the shell or Compose `--env-file`. If omitted there, the regular service still uses
its own `.env` value. An explicitly empty value falls through to runtime YAML or the built-in default. Saved global/device
settings still take precedence; a new budget applies when that device starts its next stream.

To undo the policy on this version, set `shared` and start a new device stream. **Before reverting to V8**,
select **Inherit** for this new key in each global/device scope that saved it and save the changes.
Remove the key from runtime YAML as well. Saving an explicit `shared` is not enough on older releases
which do not recognize the key. Existing V8 settings need no migration.

## Network access

Open **Security → Network access** (`/security#network`) as an administrator. Until the first save, the existing deployment rules apply; the form shows suggestions. [Back up the data](guide.md#backups-and-recovery) first. Settings import and reset do not change this policy.

1. Check the client IP and protocol Gate sees. If they are wrong, fix the [proxy](#minimal-reverse-proxy-setup) before saving. Switch to HTTPS before requiring it.
2. Set the maximum source scope: `local` means loopback only; `lan` includes loopback, RFC 1918 IPv4 and IPv6 unique local addresses (ULA); `public` includes all sources.
3. Choose where to allow plain HTTP: `none` (HTTPS only), `local`, `lan` or `public`, no wider than the source scope. For example, `public` with HTTP `local` requires HTTPS outside loopback. Secure cookies (`SESSION_COOKIE_SECURE=true` or an HTTPS `PUBLIC_BASE_URL`) force HTTP to `none`. This page cannot disable that protection.
4. Optionally enter up to 256 IPs or CIDR blocks, separated by commas or newlines. Leave blank for no extra restriction. Otherwise **include your own source**: clients must match both the list and the scopes. IP bans and geographic restrictions still apply.

For a phone on a trusted LAN without HTTPS, set both scopes to `lan`. If remote users must also connect, set the source scope to `public` and keep HTTP at `lan` to require HTTPS outside the LAN. Gate rejects a save that would block your current connection.

**Use HTTPS for external access.** HTTP can expose passwords and session cookies. Allowing HTTP beyond loopback requires confirmation on every save. Once configured, the login page can compute the required proof over permitted HTTP even without Web Crypto. This does not bypass the login challenge or grant permissions.

Save to apply immediately. Gate closes WebSockets that no longer qualify; `/healthz` is exempt. Saving does not change deployment settings, publish ports or modify firewalls. If locked out, reconnect from an allowed address over an allowed protocol or use the pre-change backup.

The read-only lists show **effective rules**, not additional ways to allow HTTP. `Host` checks the requested server name; `Origin` checks the browser origin. Trusted proxy IPs identify who may supply forwarding headers. Geo exceptions apply only to geographic checks. ALAS hostnames and networks govern **outbound** connections (a matching hostname or all resolved IPs in allowed networks). OnePush notification hosts allow private destinations; public targets still require HTTPS.

## Minimal reverse-proxy setup

Set the public URL and source boundary when using a reverse proxy.

```dotenv
PUBLIC_BASE_URL=https://scrcpy.example.com
ALLOWED_HOSTS=scrcpy.example.com
ALLOWED_ORIGINS=https://scrcpy.example.com
TRUST_PROXY=true
TRUSTED_PROXY_IPS=127.0.0.1,::1
SESSION_COOKIE_SECURE=true
```

Do not trust a proxy just because it has a private IP. Explicitly enable `TRUST_PROXY` and restrict `TRUSTED_PROXY_IPS` to actual proxy addresses as seen by Gate. The example assumes a loopback peer. With a saved network policy, a trusted proxy must **overwrite** client-supplied headers and send both `X-Forwarded-For` (real client IP) and `X-Forwarded-Proto` (`http` or `https` as seen by the client), including on WebSocket upgrades. Do not enable `ALLOW_NULL_ORIGIN` or `ALLOW_MISSING_WEBSOCKET_ORIGIN` to work around a source validation problem.

## ALAS and OnePush keys

Gate uses one local key to encrypt the ReDawnUI password (`v1:`) and OnePush settings (`p1:`) separately. This key is not the WebUI password. Go preserves the existing formats without conversion. Back up the original key securely with its database. For decryption errors, restore that key rather than generating a replacement.

- In production, inject `ALAS_TOKEN_ENCRYPTION_KEY` from a secret manager (32 bytes in hex or URL-safe Base64). Otherwise Gate uses `ALAS_TOKEN_ENCRYPTION_KEY_FILE` (`/app/data/.alas-token-encryption-key` in standard Compose). On a fresh installation the Go service provisions a local key at startup.
- For a read-only check, use `docker compose exec scrcpygate /app/bin/scrcpygate alas-token-status --check`. This reports redacted key status, not WebUI availability.
- Back up before rotating. Configure the service and CLI with the same data directory, new current key and temporary `ALAS_TOKEN_ENCRYPTION_KEY_PREVIOUS` (old key). Recreate the container to apply changes, then run `docker compose exec scrcpygate /app/bin/scrcpygate migrate-alas-token`. Confirm `ok=true` and `needs_rotation=false`, check connectivity and notifications, then remove the previous key, recreate the container and verify again. Installer equivalents: `./deploy.sh --migrate-alas-token` and `./deploy.sh --token-status`.

## ALAS access and automatic actions

Account expiry or deactivation revokes access, closes affected connections and releases control without stopping ALAS instances. A user with run permission can stop a task manually. ALAS shutdown actions may close the game or emulator.

Periodic checks and **Start ALAS on exit if needed** are independent and both default to off. Periodic checks only report issues. If a user opts into start on exit, Gate waits about 60 seconds after their last page disconnects, then rechecks the account, device access, binding and run permission. It only attempts to start bound instances in `stopped` or `error` state. Reconnecting during the grace period cancels the check.

To keep a manually stopped instance stopped, review every shared user's exit preference and ALAS's own recovery settings. For older sites, see [migration and rollback](guide.md#upgrading-an-existing-alas-site).

## Advanced variables

- `ADB_*` controls device probing, reconnects and the opt-in rotation fallback.
- `SCRCPY_*` controls encoder hints, Raw v2 limits, timeouts and socket keepalive.
- `VIDEO_*` and `MIRROR_*` control queues, viewer cleanup and record upload limits.
- `ALAS_*` controls ALAS proxy sizes, policy traversal budgets, outbound restrictions and the daily health check.
- `LOGIN_*`, `MIN_PASSWORD_LENGTH` and `PASSWORD_PBKDF2_ITERATIONS` control login protection and password policy.
- `LOG_*` and `AUDIT_*` control logging, queues and audit retention bounds.

All other supported overrides remain documented in `.env.example`. Values read during process or module initialization require a container restart after changes.
Database settings are not reset by environment defaults. Existing database values retain their existing precedence.

## Compose rules

Compose interpolation and the container environment are separate stages. `${VAR:-default}` is resolved while Compose parses YAML,
`env_file` passes variables into the container, and explicit service `environment` values take precedence. Host shell variables do not enter the container unless Compose declares them.

Official references:

- [Docker Compose environment variables](https://docs.docker.com/compose/how-tos/environment-variables/)
- [Docker Compose environment precedence](https://docs.docker.com/compose/how-tos/environment-variables/envvars-precedence/)
- [Compose `env_file` specification](https://docs.docker.com/reference/compose-file/container-spec/#env_file)
- [Compose interpolation](https://docs.docker.com/reference/compose-file/interpolation/)

## Automatic stream cleanup

Open **Admin → Quality & transport → Auto-stop**. Settings are stored in SQLite. No Compose changes are needed.

New installations release control after 5 minutes without a successful device command. Viewing continues. The workbench stops watching after 30 minutes without interaction or 5 minutes in a hidden tab, whichever occurs first. Focus loss is optional. Switching tabs does not restart a running focus timer. Grid view can opt out of inactivity only.

The 60-second warning is included in the timeout. Clicks, drags, scrolling and keyboard input count as activity. Heartbeats, pointer movement without dragging, automatic reconnects and incoming frames do not. Keep watching resets inactivity only. Restart stopped views manually. The server checks deadlines using the latest browser reports. Frozen tabs may miss warnings.

The last viewer leaving normally starts a 30-second cleanup timer. Network loss uses a separate 15-second grace period. Returning viewers and pending reservations protect the stream. A device-wide session limit, disabled by default, ends viewing for everyone on that device.

On upgrade, existing unattended stream delays are converted from minutes to seconds for both timers. A previous zero preserves the runtime grace setting for normal departures and initializes the network delay to 5 seconds. Both new inactivity timers start disabled on upgrades. Existing visibility and focus durations are retained and now include the warning. Reload workbench tabs after upgrading.
