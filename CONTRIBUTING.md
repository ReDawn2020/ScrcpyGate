# Contributing to ScrcpyGate

For installation and a local development server, follow the
[deployment guide](docs/deployment/guide.md#local-development). For security reports, use
[SECURITY.md](SECURITY.md) instead of a public issue.

## Development environment

- Go 1.27 for the gateway (`server/`) and WebRTC helpers (`rtc/`).
- Python 3.12 with `requirements-dev.txt` for checks and OnePush delivery.
  Running the gateway from source without notifications needs no Python.
  The image also uses Python for SQLite maintenance and CLI compatibility.
  Use the Go CLI in containers, for example
  `docker exec scrcpygate /app/bin/scrcpygate version`.
  `server/cmd/scrcpygate/cli.py` forwards legacy calls such as
  `docker exec scrcpygate python -m app.cli <command>` to the same executable.
- Node.js 24 and npm for the Vue build. Build `frontend/` before testing or compiling the Go server. Go embeds the output; the deployed gateway does not need Node.js.
- A POSIX shell for deployment scripts. On Windows, use Git Bash or WSL for
  the shell commands below.
- Docker Engine and Docker Compose for image and deployment validation.
  Host networking checks require a Linux Docker host. The host-network Compose
  variant requires Compose 2.24 or newer.

The application reads process environment variables, not `.env` automatically.
Run the executable from the repository root or point `SCRCPYGATE_ROOT` there.
For runtime schema changes, edit `server/internal/config/runtime.json` directly.
Keep development data in a local ignored directory and use synthetic accounts
and device examples when preparing a reproduction.

## Making a change

1. Create a focused branch from the current `main`, for example
   `git switch -c fix/describe-the-change`.
2. Keep changes limited to one problem and update affected documentation.
   Keep the English and Chinese README/deployment guides consistent.
3. Run the relevant checks below and explain the result in a pull request.
4. Use English Conventional Commits, such as `fix: handle disconnected devices`
   or `docs: clarify host-network deployment`. Explain the behavior and reason
   in the commit body when the title is insufficient.

Keep private configurations, runtime databases, device addresses, browser
profiles, internal audit material, and generated verification output out of
commits. Do not submit private test fixtures. The public repository keeps its
verification helpers in `tools/` and Vue unit tests in `frontend/tests/`.
Use `.editorconfig` for new edits and avoid unrelated formatting changes.

## Checks before a pull request

Run from the repository root after installing `requirements-dev.txt`:

```sh
python tools/ci.py check-files
python -m ruff check --no-cache tools workers rtc/check_lab.py server/cmd/scrcpygate/cli.py
python -m tools.export_panel --check
python -m unittest discover -s tools -p 'check_*.py'
npm --prefix frontend ci
npm --prefix frontend run check
npm --prefix frontend test
npm --prefix frontend run build
node --test tools/check_redawn_embed.js
SG_PYTHON_INTEROP=1 SG_RTC_INTEROP=1 go -C server test ./...
go -C rtc test ./...
mkdir -p build
go -C server build -o "$PWD/build/scrcpygate" ./cmd/scrcpygate
python tools/check_initial_setup.py --go "$PWD/build/scrcpygate"
python tools/check_redawn_integration.py --go "$PWD/build/scrcpygate"
# Chrome with H.264 playback and ffmpeg with libx264:
python -m tools.check_watch_lifecycle --binary "$PWD/build/scrcpygate" --channel chrome
git diff --check

for file in deploy.sh tools/*.sh rtc/*.sh; do
  sh -n "$file" || exit
done

docker compose --env-file .env.example config --quiet
docker compose --env-file .env.example -f compose.build.yaml config --quiet
docker compose --env-file .env.example -f compose.host.yaml config --quiet
docker compose --env-file .env.example -f compose.ws.yaml config --quiet
pip-audit -r workers/onepush/requirements.txt --progress-spinner off
```

The setup and ReDawn checks use `httpx` and `websockets` from the development
dependencies and start temporary loopback services. They do not need real
devices, production data or a live ALAS server.

The JavaScript loop uses Bash. `check-files` inspects tracked files: stage new
source files explicitly before running it so they are included. For workflow
changes, also run `actionlint -shellcheck= -pyflakes=`. CI verifies scanner
downloads and scans reachable history with redacted Gitleaks output.

For changes that affect the image, on a Linux Docker host run:

```sh
docker build -t scrcpygate-ci:local .
sh tools/ci_smoke.sh scrcpygate-ci:local
```

The smoke helper uses the container name `scrcpygate-ci-smoke` and loopback
ports 15077/15078. Use an isolated development Docker host with those resources
available. It checks both network modes, health/login endpoints, non-root
execution, ADB, and bundled license notices.

CI repeats these checks on native amd64 and arm64 runners. It does not replace
functional regression checks for authentication, device permissions, mirroring,
or real ALAS services. Describe the focused synthetic or device validation you
performed and any gaps; do not attach sensitive logs as evidence.

## Review and publication

Use the [PR and release writing guide](docs/contributing/pull-requests-and-releases.md)
for English titles, concise before/after descriptions, validation results,
upgrade notes and release category labels. New PRs use the repository template;
GitHub's generated release notes group merged PRs by label.

Changes to `main` go through pull requests. Required checks are
`Source and workflow checks`, `Verify image (amd64)`, and `Verify image (arm64)`.
Keep the branch current with `main` and resolve review conversations before
merging. A second maintainer's approval is not required for this solo-maintained
project. Direct pushes, force pushes, and branch deletion are blocked by the
main ruleset.

PRs and pushes to `ReDawnGate` do not publish images. After merge, `main` publishes `edge` and a full commit
SHA tag. Maintainers publish stable images by creating a `vMAJOR.MINOR.PATCH` tag;
only stable version tags update `latest`. Do not add a version tag merely to run
CI. See the [release guide](docs/deployment/ci-cd.md) for digest deployment,
prereleases, and publication recovery.
