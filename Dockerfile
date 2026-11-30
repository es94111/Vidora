# Vidora production image: the Go server from ./cmd/vidora plus the compiled
# TypeScript frontend. The Python image that shipped until v1.45.0 was removed
# by the PR-13 cutover; see docs/migration/cutover.md.
ARG DENO_VERSION=2.9.8
ARG NODE_VERSION=26
ARG GO_VERSION=1.27

FROM denoland/deno:bin-${DENO_VERSION} AS deno

# TypeScript sources are compiled into static/ so the runtime image ships the
# same browser assets the application serves. `npm run build` must keep running
# both bundles and the publish step (legacy tsc + vite build → static/vue/):
# the COPY below then carries static/*.js and static/vue/ (shells, hashed
# chunks, manifest) into the runtime together. The runtime needs no Node.
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-bookworm-slim AS frontend

WORKDIR /src

COPY frontend/package.json frontend/package-lock.json ./frontend/
RUN cd frontend && npm ci --no-audit --no-fund

COPY frontend ./frontend
COPY static ./static
# scripts/ 提供 build 鏈的 check:assets / publish:assets（npm scripts 以
# ../scripts/frontend/*.mjs 呼叫），缺了它 build:vue 之後會 MODULE_NOT_FOUND。
COPY scripts ./scripts
RUN cd frontend \
    && npm run typecheck \
    && npm run build

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-bookworm AS backend

WORKDIR /src

ENV CGO_ENABLED=1

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY scripts/patch-sqlcipher.sh ./scripts/
COPY scripts/patches/sqlcipher-64bit-offset.patch ./scripts/patches/

RUN go mod vendor && /bin/sh scripts/patch-sqlcipher.sh

# Vidora links SQLCipher through CGO. Cross-compile on the builder's
# architecture to keep Go, GCC and Node out of QEMU during release builds.
ARG BUILDARCH
ARG TARGETOS
ARG TARGETARCH
RUN set -eu; \
    if [ "$BUILDARCH" != "$TARGETARCH" ]; then \
        case "$TARGETARCH" in \
            amd64) compiler=x86_64-linux-gnu-gcc; package=gcc-x86-64-linux-gnu ;; \
            arm64) compiler=aarch64-linux-gnu-gcc; package=gcc-aarch64-linux-gnu ;; \
            *) echo "Unsupported cross-build architecture: $TARGETARCH" >&2; exit 1 ;; \
        esac; \
        apt-get update; \
        apt-get install -y --no-install-recommends "$package" "libc6-dev-$TARGETARCH-cross"; \
        rm -rf /var/lib/apt/lists/*; \
        export CC="$compiler"; \
    fi; \
    export GOOS="$TARGETOS" GOARCH="$TARGETARCH"; \
    for binary in vidora vidora-ciphercheck vidora-updater vidora-archive vidora-db-migrate vidora-mcp; do \
        go build -p 2 -trimpath -tags 'sqlite_fts5 sqlite_json1' \
            -ldflags '-s -w' -o "/out/$binary" "./cmd/$binary"; \
    done

FROM debian:bookworm-slim

COPY --from=deno /deno /usr/local/bin/deno

# CI embeds the release tag as the app version and the source revision for diagnostics.
ARG BUILD_VERSION=""
ARG BUILD_COMMIT=""

# yt-dlp is the one remaining Python component: the media pipeline shells out to
# it for downloads and it has no equivalent binary. It lives in a venv because
# Debian's Python refuses system-wide pip. Everything else in this image is Go.
ARG YTDLP_VERSION=""
# Vue 3 前端預設全開（計畫 4.3 的頁面開關）：重建映像後即以 Vue 3 執行全部
# 七個頁面。部署時可覆寫 VIDORA_FRONTEND_PAGES（逗號分隔子集，例如
# "home,history"）；設為空字串即回到全 legacy 頁面（頁面級回滾）；未知值
# 會啟動失敗並列出合法值。開啟頁面的產物在啟動時驗證完整（缺 chunk 不起服）。
ENV VIDORA_HOST=0.0.0.0 \
    VIDORA_PORT=8000 \
    VIDORA_DATA_DIR=/data \
    VIDORA_VERSION=${BUILD_VERSION} \
    VIDORA_BUILD_COMMIT=${BUILD_COMMIT} \
    VIDORA_FRONTEND_PAGES=home,login,share-login,history,workspace,share,admin \
    PATH=/opt/yt-dlp/bin:$PATH

WORKDIR /app

# pip and setuptools are build-time only. yt-dlp does not use them at run time,
# and pip's vendored copies carry open CVEs, so both are removed afterwards.
# Disable retries while updating APT, then install its security-fixed package
# versions, including librsvg2-2 (CVE-2026-96889), libzstd1 (CVE-2026-124851),
# and the four preinstalled PAM packages (CVE-2025-6020, fixed in 1.5.2-6+deb12u3).
RUN apt-get -o Acquire::Retries=0 update \
    && apt-get -o Acquire::Retries=0 install -y --no-install-recommends \
        apt libapt-pkg6.0 librsvg2-2 libzstd1 libpam-modules libpam-modules-bin libpam-runtime libpam0g \
        ca-certificates ffmpeg python3 python3-venv \
    && rm -rf /var/lib/apt/lists/* \
    && python3 -m venv /opt/yt-dlp \
    && /opt/yt-dlp/bin/pip install --no-cache-dir --upgrade pip \
    && /opt/yt-dlp/bin/pip install --no-cache-dir "yt-dlp[default]${YTDLP_VERSION:+==$YTDLP_VERSION}" \
    && /opt/yt-dlp/bin/pip uninstall -y pip setuptools \
    && rm -rf /opt/yt-dlp/lib/python3*/site-packages/pip \
              /opt/yt-dlp/lib/python3*/site-packages/setuptools \
              /opt/yt-dlp/lib/python3*/site-packages/pip-*.dist-info \
              /opt/yt-dlp/lib/python3*/site-packages/setuptools-*.dist-info \
    && groupadd --system vidora \
    && useradd --system --gid vidora --create-home vidora \
    && mkdir -p /data \
    && chown vidora:vidora /data

COPY --from=backend /out/ /usr/local/bin/
COPY --from=frontend --chown=vidora:vidora /src/static ./static

USER vidora

# Exercise the binaries on the target platform without application data or keys.
RUN VIDORA_DATABASE_KEY="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')" \
    vidora-ciphercheck selfcheck
HEALTHCHECK --interval=5s --timeout=5s --start-period=10s --retries=3 \
    CMD deno eval -q "const r = await fetch('http://127.0.0.1:8000/healthz').catch(() => null); if (!r || !r.ok) Deno.exit(1)"

EXPOSE 8000
VOLUME ["/data"]

CMD ["/usr/local/bin/vidora"]
