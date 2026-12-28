# Advanced deployment: `docker run`

[English](docker-run.md) · [简体中文](docker-run.zh.md) · [Back to README](../../README.md)

Use [Docker Compose](guide.md#docker-compose) where available. The `docker run` examples use the same Go image: the entrypoint is `/app/bin/scrcpygate` and the default command is `serve`. Leave both in place when starting the service. Python is used by the separate OnePush worker, not by the gateway.

> [!NOTE]
> If you take this path, upgrades, restarts at boot and rollbacks are yours to handle. Compose
> costs one small file and gives you `up -d`, `pull`, `logs -f` and `restart: unless-stopped`
> for free, so use it unless something prevents you.

## 1. Select an image

Build the `ReDawnGate` branch rather than pulling an upstream image. Native ARM64 verification is pending. For an existing site, first read [Upgrading an existing Gate](guide.md#upgrading-an-existing-gate) and [Lifecycle and upgrades](#5-lifecycle-and-upgrades).

```sh
git clone --branch ReDawnGate --single-branch https://github.com/ReDawn2020/ScrcpyGate.git
cd ScrcpyGate
IMAGE=scrcpygate:local
docker build -t "$IMAGE" .
docker run --rm "$IMAGE" version
```

Use the same shell for the commands below so `IMAGE` retains your selection.

## 2. Prepare the data directory

For a **new** installation, give the image's runtime user write access to the data directory:

```sh
app_uid=$(docker run --rm --entrypoint id "$IMAGE" -u)
app_gid=$(docker run --rm --entrypoint id "$IMAGE" -g)
sudo install -d -m 700 -o "$app_uid" -g "$app_gid" ./data
```

After starting **either** network mode below, open the [login page](http://127.0.0.1:5000/login). On a fresh `ReDawnGate` database, choose an administrator username and confirm your password (at least 12 characters by default) to sign in. Existing and migrated accounts keep their credentials.

Direct loopback access needs no code. For bridge, remote or proxied access, run `sudo cat ./data/admin_setup_code.txt` on the host if prompted. This private one-time code (`0600`) is not a password. Never share it; the service deletes the file after setup.

To preconfigure `admin` instead, mount a secret and set `INITIAL_ADMIN_PASSWORD_FILE` to its container path, or use `read -rs INITIAL_ADMIN_PASSWORD && export INITIAL_ADMIN_PASSWORD` in Bash and add `-e INITIAL_ADMIN_PASSWORD` to `docker run`. Do not set both.

## 3. Bridge networking with a published port

This bridge example publishes only the HTTP port. For WebRTC, also review the UDP mapping in [`compose.yaml`](../../compose.yaml) and the [WebRTC guide](../../rtc/README.md).

```sh
docker run -d --name scrcpygate --restart unless-stopped \
  -p 127.0.0.1:5000:5000 \
  -e PUBLIC_BASE_URL=http://127.0.0.1:5000 \
  -e ALLOWED_HOSTS=127.0.0.1,localhost \
  --cap-drop ALL --security-opt no-new-privileges \
  --log-driver local --log-opt max-size=20m --log-opt max-file=5 \
  -v "$PWD/data:/app/data" \
  "$IMAGE"
```

Then open `http://127.0.0.1:5000`. Change `-p` and `PUBLIC_BASE_URL` together before exposing the
service; keep the bind address on `127.0.0.1` until a reverse proxy / WAF terminates TLS in front
of it.

## 4. Host networking

This is what [`compose.host.yaml`](../../compose.host.yaml) does. There is no port mapping — the
container binds the host port itself through `WEB_SCRCPY_BIND` / `WEB_SCRCPY_PORT`, and
`127.0.0.1` inside the container **is the host**:

```sh
docker run -d --name scrcpygate --restart unless-stopped --net=host \
  -e WEB_SCRCPY_BIND=127.0.0.1 -e WEB_SCRCPY_PORT=5000 \
  -e PUBLIC_BASE_URL=http://127.0.0.1:5000 \
  -e ALLOWED_HOSTS=127.0.0.1,localhost \
  -e ADB_SERVER_SOCKET=tcp:127.0.0.1:5037 \
  --cap-drop ALL --security-opt no-new-privileges \
  --log-driver local --log-opt max-size=20m --log-opt max-file=5 \
  -v "$PWD/data:/app/data" \
  "$IMAGE"
```

Keep `WEB_SCRCPY_BIND` / `WEB_SCRCPY_PORT` consistent with `PUBLIC_BASE_URL`, because the app
really listens there.

**Reusing the host's adb server.** With `--net=host`, `ADB_SERVER_SOCKET=tcp:127.0.0.1:5037`
points the container's adb client at the server you already run on the host — the one that sees
your USB devices in `adb devices`. Leave the variable unset and the container starts (and owns)
its own adb server, which is what you want for network ADB (`adb connect`) only.

**USB inside the container.** To hand USB devices to the container instead, drop
`ADB_SERVER_SOCKET` and add `--device /dev/bus/usb --privileged` (or equivalent udev/cgroup
rules). Reusing the host adb server is usually simpler and avoids the extra privileges.

## 5. Lifecycle and upgrades

The image stores container-managed ADB authorization keys in `/app/data/.android`, which
survives container replacement when you keep the same data mount. Older images used
`/tmp/.android`. Before removing an old container, stop mirroring and copy its existing
identity once (no device key contents are printed):

```sh
docker exec scrcpygate sh -c 'if [ -d /tmp/.android ]; then test ! -e /app/data/.android || exit 1; cp -a /tmp/.android /app/data/.android; fi'
```

An existing destination is never overwritten; check that it already holds the intended identity
before continuing. If the old container was already deleted, restore those keys from a backup or
authorize the new identity on the device. This migration is unnecessary when using the host's ADB server.
On a fresh installation, Go provisions a local encryption key at startup. For retained encrypted data, restore the original [ALAS and OnePush key](configuration.md#alas-and-onepush-keys). An HTTPS `PUBLIC_BASE_URL` enables Secure cookies.

Before replacing the old container, follow the [migration checklist](guide.md#upgrading-an-existing-gate). Stop writers and keep the original image, full directory snapshot, encryption and ADB keys, and environment. Use the old release to import any pending `users.json` and bring older populated databases to v3. Replace any GeoIP restrictions at the proxy, verify them, then disable the policy with the old release and remove `GEO_MODE` from `docker run` and environment files. The first writable open with the new image upgrades `webscrcpy.db` from v3 to v4 in one transaction.

```sh
docker logs -f scrcpygate            # follow logs
docker restart scrcpygate            # restart
docker stop scrcpygate && docker rm scrcpygate   # remove the container (data stays in ./data)
```

Build the new checkout and repeat the original `docker run` command with the same data mount, keys and network settings. To roll back, stop the new gateway and restore the old image **and** its matching snapshot. Never point the older image at the upgraded live database.

## 6. Administration without Compose

The in-container CLI is the same one the Compose instructions use; only the command prefix
differs:

```sh
docker exec scrcpygate /app/bin/scrcpygate version
docker exec scrcpygate /app/bin/scrcpygate healthcheck
docker exec scrcpygate /app/bin/scrcpygate alas-token-status --check
```

To reset `admin` or the sole administrator, follow [Administrator recovery](configuration.md#administrator-recovery) in Bash. Replace `docker compose exec -T scrcpygate` with `docker exec -i scrcpygate` and keep `reset-admin --stdin`. Do not allocate a TTY.

Only authorize printed output when you need the legacy random temporary password:

```sh
docker exec -e SCRCPYGATE_SHOW_GENERATED_PASSWORD=true scrcpygate /app/bin/scrcpygate reset-admin
```

Health endpoint: `GET /healthz`.

## Mapping back to Compose

| This page | Compose equivalent |
| --- | --- |
| `docker run -p …` (section 3) | `docker compose up -d` with `compose.yaml` |
| `docker run --net=host …` (section 4) | `docker compose -f compose.host.yaml up -d` |
| manual rebuild and re-run (section 5, bridge) | `docker compose -f compose.build.yaml up -d --build --wait` |
| `docker exec …` (section 6) | `docker compose exec scrcpygate /app/bin/scrcpygate <command>` |

Environment variables, volumes and the security posture (`cap_drop`, `no-new-privileges`,
logging limits) are all defined in the compose files — if you need more than the flags shown
above, read them and translate the corresponding entries.
