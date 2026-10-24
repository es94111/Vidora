ARG DENO_VERSION=2.9.7
FROM denoland/deno:bin-${DENO_VERSION} AS deno

FROM python:3.12-slim

COPY --from=deno /deno /usr/local/bin/deno

# CI embeds the release tag as the app version and the source revision for diagnostics.
ARG BUILD_VERSION=""
ARG BUILD_COMMIT=""

# Wildcard bind requires VIDORA_PUBLIC_ORIGIN + VIDORA_TRUSTED_PROXIES.
# Publish only to loopback behind a configured HTTPS proxy; no direct LAN mode.
ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    VIDORA_HOST=0.0.0.0 \
    VIDORA_PORT=8000 \
    VIDORA_DATA_DIR=/data \
    VIDORA_VERSION=${BUILD_VERSION} \
    VIDORA_BUILD_COMMIT=${BUILD_COMMIT}

WORKDIR /app

RUN apt-get update \
    && apt-get install -y --no-install-recommends ffmpeg \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system vidora \
    && useradd --system --gid vidora --create-home vidora \
    && mkdir -p /data \
    && chown vidora:vidora /data

COPY requirements.txt ./
RUN pip install --no-cache-dir --only-binary=sqlcipher3 -r requirements.txt

COPY --chown=vidora:vidora run.py ./
COPY --chown=vidora:vidora vidora ./vidora
COPY --chown=vidora:vidora static ./static

USER vidora

# Executed natively for each target platform, without application data or keys.
RUN python -m vidora.cipher_check
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8000/healthz', timeout=3).read()"

EXPOSE 8000
VOLUME ["/data"]

CMD ["python", "run.py"]
