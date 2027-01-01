# Local clients and optional RDS networking

[简体中文](README.md)

Check that an administrator can sign in from the installed client before disabling web delivery in Site settings. New browser documents, static assets and browser-based ALAS pages then return 404. Existing sessions may remain open. The client can restore delivery with the same administrator account. API access, native ALAS operations, media, session checks, device permissions and CSRF checks stay enabled. Keep HTTPS and the normal Host rules in place.

Networking defaults to off. A regular URL works without RDS. Paste a join code in the client and verify any approval fingerprint. Each device needs its own identity. Select a Gate if several are available. RDS negotiates direct or relayed transport for data and WebSocket video.

- Built-in mode uses the matching `sg-rds`, `easytier-core` and `easytier-cli` from [StarGrove](https://github.com/ReDawn2020/StarGrove) beside the server executable without a TUN or system DNS changes. Never reuse a system RDC device credential.
- External mode on Linux reuses the host RDC connection without registering again. In TUN mode the Gate endpoint listens only on the selected RDC interface and accepts connections from its subnet. Gate still checks sign-in and device permissions. Do not publish this port in Docker or forward it publicly. Normal web Host rules still apply to `.rds` names.
- With Docker, build the host adapter from `server` using `go build -o sg-rdc-adapter ./cmd/sg-rdc-adapter`. Place the binary next to the service file and follow the [host setup commands](README.md#linux-docker-使用外部-rdc). Merge the override into the existing service with the numeric group ID. No privileged container, host networking, Docker socket or access to RDC keys is needed. Set `SG_RDC_INTERFACE` in `/etc/sg-rdc-adapter.conf` to select one RDC TUN. Only use `SG_RDC_NO_TUN=1` for an explicitly userspace-only host RDC. Restart the adapter after changes. Native Linux installations may use these environment variables directly without the adapter.

### Optional RDS port

The dedicated TCP port defaults to `15788`, independent of the web port. To resolve a conflict, set e.g. `SG_RDS_GATE_PORT=48921` (1–65535). An invalid or busy port never triggers a fallback to another port.

- **Built-in:** Set the variable in Gate's environment or Compose `.env`, then restart Gate or recreate its container. Gate listens on loopback and sends the actual port to `sg-rds` as a JSON number named `GatePort`.
- **Docker with external RDC:** Set the variable only in the host's `/etc/sg-rdc-adapter.conf` and restart `sg-rdc-adapter.service`. When upgrading, install the new unit and run `systemctl daemon-reload` before restarting the adapter.
- **Native Linux with external RDC:** Set the variable in Gate's environment and restart Gate. Its user must be able to write to the host's `/run/sg-rdc`. For systemd, use `RuntimeDirectory=sg-rdc` and `RuntimeDirectoryMode=0755` in the service section.

Discovering a custom port requires compatible RDS, RDC or built-in worker, and StarGrove versions. Use the default port with older components. In TUN mode the listening process atomically writes the port number to the host's `/run/sg-rdc/<virtual IPv4>.port` with mode `0644` and removes it on close. This directory is separate from the container's private socket mount at the same path.

If StarGrove cannot find Gate, check that both devices are online and allowed to communicate in the same group. Check the port file and the host firewall on the RDC interface. Older RDC versions may also block discovery with a port allowlist. Opening the Gate website does not test the dedicated endpoint.

Keep another access route before switching modes or disabling networking. For rollback, restore web delivery, disable RDS and restore the previous application with its matching data and keys. The host RDC and its registrations are managed separately.
