ARG DENO_VERSION=2.9.7
FROM denoland/deno:bin-${DENO_VERSION} AS deno

FROM python:3.12-slim

COPY --from=deno /deno /usr/local/bin/deno

# CI embeds the release tag as the app version and the source revision for diagnostics.
ARG BUILD_VERSION=""
ARG BUILD_COMMIT=""

# 容器內的程式必須監聽所有介面，主機才能透過 -p 對應連進來；對外暴露的範圍
# 由部署時的 -p 決定（預設只發佈到 127.0.0.1）。未啟用 Google 登入時不要用
# -p 8000:8000 對外開放。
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
RUN pip install --no-cache-dir -r requirements.txt

COPY --chown=vidora:vidora run.py ./
COPY --chown=vidora:vidora vidora ./vidora
COPY --chown=vidora:vidora static ./static

USER vidora

EXPOSE 8000
VOLUME ["/data"]

CMD ["python", "run.py"]
