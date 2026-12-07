# MUST-1 / MUST-9 取得各目標架構已固定的 PostgreSQL 用戶端。
FROM postgres:19.0-alpine@sha256:cac45fb483caee3668946088a1c0532db89d5285c28dbfeac889b4068296e06f AS postgres-clients

# MUST-4 / MUST-11 只複製匯出、驗證所需的用戶端與其動態函式庫。
RUN set -eu; \
    apk upgrade --no-cache libcrypto3 libssl3; \
    : > /tmp/vidora-client-packages; \
    for tool in pg_dump pg_restore; do \
        binary="$(command -v "$tool")"; \
        install -D -m 0755 "$binary" "/rootfs/usr/local/bin/$tool"; \
        ldd "$binary" > /tmp/vidora-client-libs; \
        awk '{for (i=1;i<=NF;i++) if ($i ~ /^\//) print $i}' /tmp/vidora-client-libs | sort -u | \
          while IFS= read -r dependency; do \
              install -D -m 0755 "$dependency" "/rootfs$dependency"; \
              apk info --who-owns --quiet "$dependency" >> /tmp/vidora-client-packages || true; \
          done; \
    done; \
    install -D -m 0644 /etc/ssl/certs/ca-certificates.crt /rootfs/etc/ssl/certs/ca-certificates.crt; \
    install -D -m 0644 /etc/os-release /rootfs/etc/os-release; \
    install -d /rootfs/lib/apk/db; \
    awk 'FNR==NR { included[$0]=1; next } \
         /^P:/ { name=substr($0,3) } \
         NF { entry=entry $0 "\n"; next } \
         { if (included[name]) printf "%s\n",entry; name=entry="" } \
         END { if (included[name]) printf "%s\n",entry }' \
      /tmp/vidora-client-packages /lib/apk/db/installed > /rootfs/lib/apk/db/installed; \
    install -d -m 1777 /rootfs/tmp

FROM restic/restic:0.20.0@sha256:93999df80d4ac6cb148e82d2ef1fe6a81996f17ff535e772723538211b31555a AS restic

FROM golang:1.27-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34 AS build
WORKDIR /src

# MUST-6 / MUST-12 / MUST-14 / MUST-15 先下載鎖定的相依，建置只讀取程式碼。
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY internal ./internal
COPY cmd/vidora-restic ./cmd/vidora-restic
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go build -p 2 -trimpath -tags netgo,osusergo \
      -ldflags "-s -w -linkmode external -extldflags -static" \
      -o /out/vidora-restic ./cmd/vidora-restic

# MUST-2 / MUST-8 / MUST-16 只保留必要的執行檔和 TLS 憑證，以非 root 執行。
FROM scratch
COPY --from=postgres-clients /rootfs/ /
COPY --from=restic /usr/bin/restic /usr/local/bin/restic
COPY --from=build /out/vidora-restic /usr/local/bin/vidora-restic
ENV PATH=/usr/local/bin HOME=/tmp
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/vidora-restic"]
CMD ["schedule"]
