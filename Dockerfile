ARG PYTHON_IMAGE=python:3.12-alpine
FROM --platform=$BUILDPLATFORM node:24-alpine AS web-build
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/tsconfig.json frontend/vite.config.ts ./
COPY frontend/public/ public/
COPY frontend/src/ src/
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS rtc-build
ARG TARGETARCH
WORKDIR /src/rtc
COPY rtc/go.mod rtc/go.sum ./
RUN go mod download
COPY rtc/*.go rtc/build.sh ./
RUN sh build.sh "$TARGETARCH"
RUN set -eu; \
    mkdir /licenses; \
    cp "$(go env GOROOT)/LICENSE" /licenses/Go; \
    CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" go list -mod=readonly -deps \
      -f '{{with .Module}}{{if not .Main}}{{.Dir}}{{end}}{{end}}' . > /tmp/modules; \
    modcache=$(go env GOMODCACHE); \
    sort -u /tmp/modules | while read -r dir; do \
      [ -n "$dir" ] || continue; \
      name=$(echo "${dir#"$modcache"/}" | tr / _); \
      cp "$dir/LICENSE" "/licenses/$name"; \
    done

FROM rtc-build AS go-build
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download && go mod verify
COPY server/cmd/scrcpygate/ cmd/scrcpygate/
COPY server/internal/ internal/
COPY --from=web-build /src/server/internal/web/dist/ internal/web/dist/
RUN set -eu; \
    export CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH"; \
    go build -mod=readonly -trimpath -ldflags="-s -w" -o /src/scrcpygate ./cmd/scrcpygate; \
    go list -mod=readonly -deps -f '{{with .Module}}{{if not .Main}}{{.Dir}}{{end}}{{end}}' ./cmd/scrcpygate > /tmp/go-modules; \
    modcache=$(go env GOMODCACHE); \
    mkdir /go-licenses; \
    sort -u /tmp/go-modules | while read -r dir; do \
      [ -n "$dir" ] || continue; \
      name=$(echo "${dir#"$modcache"/}" | tr / _); \
      mkdir "/go-licenses/$name"; \
      cp "$dir"/LICENSE* "/go-licenses/$name/"; \
    done

# Keep the old target for isolated installations. Go owns the HTTP server;
# Python supports OnePush, SQLite maintenance and the legacy CLI adapter.
FROM ${PYTHON_IMAGE} AS go-preview
WORKDIR /app
ENV PYTHONDONTWRITEBYTECODE=1 \
    WEB_SCRCPY_BIND=0.0.0.0 \
    WEB_SCRCPY_DATA_DIR=/app/data \
    HOME=/app/data
RUN apk add --no-cache android-tools libstdc++ curl && \
    addgroup -S app && adduser -S -G app app && mkdir -m 700 /app/data && chown app:app /app/data
COPY workers/onepush/requirements.txt workers/onepush/
ARG PIP_INDEX_URL
RUN if [ -z "$PIP_INDEX_URL" ]; then unset PIP_INDEX_URL; fi; \
    python -m pip install --no-cache-dir -r workers/onepush/requirements.txt
COPY --from=go-build /src/scrcpygate /app/bin/scrcpygate
COPY --from=go-build /go-licenses/ /app/licenses/server/
COPY --from=rtc-build /src/build/rtc/ /app/bin/
COPY --from=rtc-build /licenses/ /app/licenses/rtc/
COPY app/codec/codec-probe.jar app/codec/
COPY server/cmd/scrcpygate/cli.py app/cli.py
COPY workers/onepush/ workers/onepush/
COPY --from=web-build /src/server/internal/web/dist/licenses.txt /app/licenses/frontend.txt
COPY --from=web-build /src/server/internal/web/dist/assets/LUCIDE_LICENSE /app/licenses/LUCIDE_LICENSE
COPY LICENSE THIRD_PARTY.md VERSION scrcpy-server scrcpy-server-auto-5.1 ./
# Bake the verified release or development version into the same file the Go CLI reads.
ARG SCRCPYGATE_VERSION
RUN python - <<'PY'
import os, re
from pathlib import Path
path = Path('VERSION')
version = os.getenv('SCRCPYGATE_VERSION') or path.read_text().strip()
number = r'(?:0|[1-9][0-9]*)'
part = rf'(?:{number}|[0-9]*[A-Za-z-][0-9A-Za-z-]*)'
if len(version) > 127 or not re.fullmatch(rf'{number}\.{number}\.{number}(?:-{part}(?:\.{part})*)?', version):
    raise ValueError('Invalid ScrcpyGate version')
path.write_text(version + '\n')
PY
USER app
LABEL io.scrcpygate.managed="true"
EXPOSE 5000/tcp 5001/udp
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/app/bin/scrcpygate", "healthcheck"]
ENTRYPOINT ["/app/bin/scrcpygate"]
CMD ["serve"]

FROM go-preview AS go-runtime
