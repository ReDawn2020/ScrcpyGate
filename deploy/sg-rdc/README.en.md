# Local clients and optional RDS networking

[简体中文](README.md)

Check that an administrator can sign in from the installed client before disabling web delivery in Site settings. New browser documents, static assets and browser-based ALAS pages then return 404. Existing sessions may remain open. The client can restore delivery with the same administrator account. API access, native ALAS operations, media, session checks, device permissions and CSRF checks stay enabled. Keep HTTPS and the normal Host rules in place.

Networking defaults to off. A regular URL works without RDS. Paste a join code in the client and verify any approval fingerprint. Each device needs its own identity. Select a Gate if several are available. RDS negotiates direct or relayed transport for data and WebSocket video.

- Built-in mode uses the matching `sg-rds`, `easytier-core` and `easytier-cli` beside the server executable. The optional [StarGrove worker](https://github.com/ReDawn2020/StarGrove/blob/v1.2.0/BUILD.md) uses RDS 0.6.2 and EasyTier 2.7.2 without a TUN or system DNS changes. Never reuse a system RDC device credential.
- External mode on Linux reuses the host RDC connection without registering again. In TUN mode the Gate endpoint listens on TCP 15788 only on the selected RDC interface and accepts connections from its subnet. Gate still checks sign-in and device permissions. Do not publish this port in Docker or forward it publicly. Normal web Host rules still apply to `.rds` names.
- With Docker, build the host adapter from `server` using `go build -o sg-rdc-adapter ./cmd/sg-rdc-adapter`. Place the binary next to the service file and follow the [host setup commands](README.md#linux-docker-使用外部-rdc). Merge the override into the existing service with the numeric group ID. No privileged container, host networking, Docker socket or access to RDC keys is needed. Set `SG_RDC_INTERFACE` in `/etc/sg-rdc-adapter.conf` to select one RDC TUN. Only use `SG_RDC_NO_TUN=1` for an explicitly userspace-only host RDC. Restart the adapter after changes. Native Linux installations may use these environment variables directly without the adapter.

If StarGrove cannot find Gate, check that both devices are online and allowed to communicate in the same group. Check whether the host firewall blocks TCP 15788 on the RDC interface. Older RDC versions may also block discovery with a port allowlist. Opening the Gate website does not test the dedicated endpoint.

Keep another access route before switching modes or disabling networking. For rollback, restore web delivery, disable RDS and restore the previous application with its matching data and keys. The host RDC and its registrations are managed separately.
