ARG DENO_VERSION=2.9.7
FROM denoland/deno:bin-${DENO_VERSION} AS deno

FROM python:3.12-slim

COPY --from=deno /deno /usr/local/bin/deno

# The commit is recorded so /api/config can name the running build (G01).
ARG BUILD_COMMIT=""

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    VIDORA_HOST=0.0.0.0 \
    VIDORA_PORT=8000 \
    VIDORA_DATA_DIR=/data \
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
