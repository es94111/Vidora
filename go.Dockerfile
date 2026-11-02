# Go backend image (PR-12). The Python image in ./Dockerfile stays the
# production image until the PR-13 cutover, so this file builds the ported
# server and its own tag rather than replacing `latest`.
ARG DENO_VERSION=2.9.8
ARG NODE_VERSION=24
ARG GO_VERSION=1.27

FROM denoland/deno:bin-${DENO_VERSION} AS deno

# TypeScript sources are compiled into static/ so the runtime image ships the
# same browser assets the Python image serves.
FROM node:${NODE_VERSION}-bookworm-slim AS frontend

WORKDIR /src

COPY frontend/package.json frontend/package-lock.json ./frontend/
RUN cd frontend && npm ci --no-audit --no-fund

COPY frontend ./frontend
COPY static ./static
RUN cd frontend \
    && npm run typecheck \
    && npm run build

FROM golang:${GO_VERSION}-bookworm AS backend

WORKDIR /src

ENV CGO_ENABLED=1

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN go build -trimpath -tags 'sqlite_fts5 sqlite_json1' \
        -ldflags '-s -w' -o /out/vidora ./cmd/vidora \
    && go build -trimpath -tags 'sqlite_fts5 sqlite_json1' \
        -ldflags '-s -w' -o /out/vidora-ciphercheck ./cmd/vidora-ciphercheck

FROM debian:bookworm-slim

COPY --from=deno /deno /usr/local/bin/deno

# CI embeds the release tag as the app version and the source revision for diagnostics.
ARG BUILD_VERSION=""
ARG BUILD_COMMIT=""

# yt-dlp lives in a venv because Debian's Python refuses system-wide pip.
ARG YTDLP_VERSION=""
ENV VIDORA_HOST=0.0.0.0 \
    VIDORA_PORT=8000 \
    VIDORA_DATA_DIR=/data \
    VIDORA_VERSION=${BUILD_VERSION} \
    VIDORA_BUILD_COMMIT=${BUILD_COMMIT} \
    PATH=/opt/yt-dlp/bin:$PATH

WORKDIR /app

# pip and setuptools are build-time only. yt-dlp does not use them at run time,
# and pip's vendored copies carry open CVEs, so both are removed afterwards.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates ffmpeg python3 python3-venv \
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

# Executed natively for each target platform, without application data or keys.
RUN VIDORA_DATABASE_KEY="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')" \
    vidora-ciphercheck selfcheck
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD python3 -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8000/healthz', timeout=3).read()"

EXPOSE 8000
VOLUME ["/data"]

CMD ["/usr/local/bin/vidora"]
