# Versioning

The root [`VERSION`](../../VERSION) file is the single source for the product
version. It contains `MAJOR.MINOR.PATCH`, optionally followed by a prerelease
such as `-rc.1`, without a leading `v`. The initial release version is `1.0.0`.

| Change | Example |
| --- | --- |
| Compatible bug or security fix | `1.0.0` → `1.0.1` |
| Compatible feature | `1.0.0` → `1.1.0` |
| Breaking API, configuration or deployment change | `1.0.0` → `2.0.0` |
| Release candidate | `1.1.0-rc.1` → `1.1.0` |

Increment `VERSION` for every delivered update, including updates delivered on
`dev` and source deployment bundles. Choose the increment from the table above.
One delivery may contain several commits; intermediate edits, CI retries, and
repackaging the same source do not require another increment. Never decrease
or reuse a version for a later delivery.

Before committing or pushing a delivery, update `VERSION`, include English
change notes and any upgrade instructions, and refresh `ScrcpyGate-deploy`
from the verified commit. A version in the source tree is not evidence that
its image or GitHub Release has been published.

## Runtime and builds

- Source runs and local Docker/Compose builds use `VERSION`.
- The Go CLI, administrator sidebar and login footer share the same runtime version.
- `Builds` appends a development identifier to branch and PR builds, for example
  `1.0.0-dev.main.g0123456789ab`. This distinguishes snapshots from a release.
- A tag build requires the exact tag `v` plus `VERSION`. Its image version is
  the source version; CI also records it in `org.opencontainers.image.version`.
- Branch image aliases are `edge`, `dev` and `dev-WebRTC`. `ReDawnGate` does
  not publish a branch image. Stable tags publish `latest`; prereleases do not.
- At runtime, the Go server reads `VERSION` under the application root.
  Setting `SCRCPYGATE_VERSION` in the environment does not override it.
- Direct `docker build --build-arg SCRCPYGATE_VERSION=...` can set an explicit
  build version. The build validates it and writes it to the image's version
  file. Use the unprefixed form, such as `1.0.0-rc.1`; never use a branch name,
  `latest` or a digest. Build metadata containing `+` is intentionally excluded
  so versions can also be used in Docker tags.

To check a source build, run the following from the repository root:

```sh
mkdir -p build
go -C server build -o "$PWD/build/scrcpygate" ./cmd/scrcpygate
./build/scrcpygate version
```

If running the executable from another directory, set `SCRCPYGATE_ROOT` to the
checkout path. For a running container, use
`docker exec scrcpygate /app/bin/scrcpygate version`.

## Publish

Follow [CI/CD](../deployment/ci-cd.md#publish-a-release) and the
[release writing guide](pull-requests-and-releases.md#release-notes). Push the
matching annotated tag only when ready to publish the verified source. Wait
for both architecture checks and GHCR publication, then create the GitHub
Release using its existing tag and verified image digest.

Adding or editing `VERSION` does not create a Git tag, GitHub Release or image
publication by itself.
