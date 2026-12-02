# Vidora production image: the Go server from ./cmd/vidora plus the compiled
# TypeScript frontend. The Python image that shipped until v1.45.0 was removed
# by the PR-13 cutover; see docs/migration/cutover.md.
FROM denoland/deno:bin-2.9.8@sha256:b507583d3c68ba69f3ed2ce5969ae5b8b70f43421c781279c7aea06435263543 AS deno

# TypeScript sources are compiled into static/ so the runtime image ships the
# same browser assets the application serves. `npm run build` must keep running
# both bundles and the publish step (legacy tsc + vite build → static/vue/):
# the COPY below then carries static/*.js and static/vue/ (shells, hashed
# chunks, manifest) into the runtime together. The runtime needs no Node.
FROM --platform=$BUILDPLATFORM node:26-bookworm-slim@sha256:c54438ba7af5c051f986abcbd084d07111a0c442343f3c27941806a4dddcb57c AS frontend

WORKDIR /src

COPY frontend/package.json frontend/package-lock.json ./frontend/
RUN --mount=type=cache,target=/root/.npm \
    cd frontend && npm ci --no-audit --no-fund

COPY frontend ./frontend
COPY static/*.html static/*.css static/favicon.svg ./static/
# scripts/ 提供 build 鏈的 check:assets / publish:assets（npm scripts 以
# ../scripts/frontend/*.mjs 呼叫），缺了它 build:vue 之後會 MODULE_NOT_FOUND。
COPY scripts/frontend/ ./scripts/frontend/
RUN cd frontend \
    && npm run typecheck \
    && npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34 AS backend

WORKDIR /src

ENV CGO_ENABLED=1

# Vidora links SQLCipher through CGO. Cross-compile on the builder's
# architecture to keep Go, GCC and Node out of QEMU during release builds.
ARG BUILDARCH
ARG TARGETARCH
RUN set -eu; \
    if [ "$BUILDARCH" = "$TARGETARCH" ]; then \
        go env CC > /tmp/vidora-cc; \
    else \
        case "$TARGETARCH" in \
            amd64) compiler=x86_64-linux-gnu-gcc; package=gcc-x86-64-linux-gnu ;; \
            arm64) compiler=aarch64-linux-gnu-gcc; package=gcc-aarch64-linux-gnu ;; \
            *) echo "Unsupported cross-build architecture: $TARGETARCH" >&2; exit 1 ;; \
        esac; \
        apt-get update; \
        apt-get install -y --no-install-recommends "$package" "libc6-dev-$TARGETARCH-cross"; \
        rm -rf /var/lib/apt/lists/*; \
        printf '%s\n' "$compiler" > /tmp/vidora-cc; \
    fi

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY scripts/patch-sqlcipher.sh ./scripts/
COPY scripts/patches/sqlcipher-64bit-offset.patch ./scripts/patches/

RUN go mod vendor && /bin/sh scripts/patch-sqlcipher.sh

ARG TARGETOS
RUN --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    CC="$(cat /tmp/vidora-cc)"; \
    export CC; \
    export GOOS="$TARGETOS" GOARCH="$TARGETARCH"; \
    for binary in vidora vidora-ciphercheck vidora-updater vidora-archive vidora-db-migrate vidora-mcp; do \
        go build -p 2 -trimpath -tags 'sqlite_fts5 sqlite_json1' \
            -ldflags '-s -w' -o "/out/$binary" "./cmd/$binary"; \
    done

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e AS runtime

WORKDIR /app

# Install yt-dlp and its locked wheels into a venv without pip or setuptools.
# Keep the bootstrap venv and its Debian packages out of the resulting layer.
# Refresh installed Bookworm packages as well as new dependencies. The slim
# base can retain older packages even when APT provides fixes (for example,
# zlib1g for CVE-2026-85091).
RUN --mount=type=bind,source=docker/requirements.txt,target=/tmp/yt-dlp-requirements.txt \
    apt-get -o Acquire::Retries=0 update \
    && apt-get -o Acquire::Retries=0 upgrade -y --with-new-pkgs --no-install-recommends \
    && apt-get -o Acquire::Retries=0 install -y --no-install-recommends \
        ca-certificates ffmpeg python3 python3-venv \
    && python3 -m venv /tmp/yt-dlp-build \
    && python3 -m venv --without-pip /opt/yt-dlp \
    && /tmp/yt-dlp-build/bin/python -m pip --python /opt/yt-dlp/bin/python install \
        --disable-pip-version-check --no-cache-dir --only-binary=:all: \
        --require-hashes -r /tmp/yt-dlp-requirements.txt \
    && /tmp/yt-dlp-build/bin/python -m pip --python /opt/yt-dlp/bin/python check \
    && rm -rf /tmp/yt-dlp-build \
    && apt-get purge -y python3-venv python3.11-venv \
        python3-pip-whl python3-setuptools-whl python3-distutils python3-lib2to3 \
    && rm -rf /var/lib/apt/lists/* \
    && /opt/yt-dlp/bin/yt-dlp --version \
    && groupadd --system vidora \
    && useradd --system --gid vidora --create-home vidora \
    && mkdir -p /data \
    && chown vidora:vidora /data

COPY --from=deno /deno /usr/local/bin/deno
COPY --from=backend /out/ /usr/local/bin/
COPY --from=frontend /src/static ./static

USER vidora

# Exercise the binaries on the target platform without application data or keys.
RUN VIDORA_DATABASE_KEY="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')" \
    vidora-ciphercheck selfcheck

# Apply release metadata after the expensive layers so build arguments do not
# invalidate dependency installation or the SQLCipher selfcheck.
ARG BUILD_VERSION=""
ARG BUILD_COMMIT=""
# VIDORA_FRONTEND_PAGES can be set to a page subset or emptied to use legacy pages.
ENV VIDORA_HOST=0.0.0.0 \
    VIDORA_PORT=8000 \
    VIDORA_DATA_DIR=/data \
    VIDORA_VERSION=${BUILD_VERSION} \
    VIDORA_BUILD_COMMIT=${BUILD_COMMIT} \
    VIDORA_FRONTEND_PAGES=home,login,share-login,history,workspace,share,admin \
    PATH=/opt/yt-dlp/bin:$PATH

HEALTHCHECK --interval=5s --timeout=5s --start-period=10s --retries=3 \
    CMD ["deno", "eval", "-q", "const r = await fetch('http://127.0.0.1:8000/healthz').catch(() => null); if (!r?.ok) Deno.exit(1)"]

EXPOSE 8000
VOLUME ["/data"]

CMD ["/usr/local/bin/vidora"]
