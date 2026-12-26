# syntax=docker/dockerfile:1

FROM golang:1.26 AS builder

WORKDIR /src
ENV GOPROXY=https://goproxy.cn,direct

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /out/bili-bak ./cmd/server

FROM debian:bookworm-slim

ENV TZ=Asia/Shanghai \
    PORT=8081 \
    APP_TIMEZONE=Asia/Shanghai \
    DEBIAN_FRONTEND=noninteractive

# 切换清华镜像源并启用 non-free / non-free-firmware（用于 Intel QSV 核显驱动）
RUN if [ -f /etc/apt/sources.list.d/debian.sources ]; then \
      sed -i 's|deb.debian.org|mirrors.tuna.tsinghua.edu.cn|g; s|security.debian.org|mirrors.tuna.tsinghua.edu.cn|g; s|Components: main|Components: main contrib non-free non-free-firmware|g' /etc/apt/sources.list.d/debian.sources; \
    fi && \
    apt-get update && \
    apt-get install -y --no-install-recommends \
      ca-certificates \
      tzdata \
      curl \
      ffmpeg \
      intel-media-va-driver-non-free \
      vainfo \
      python3 \
      python3-pip && \
    ln -snf /usr/share/zoneinfo/Asia/Shanghai /etc/localtime && \
    echo "Asia/Shanghai" > /etc/timezone && \
    pip3 install --no-cache-dir --break-system-packages \
      -i https://pypi.tuna.tsinghua.edu.cn/simple \
      yt-dlp && \
    apt-get clean && \
    rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY --from=builder /out/bili-bak /app/bili-bak

EXPOSE 8081

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD curl -fsS http://127.0.0.1:${PORT}/up || exit 1

ENTRYPOINT ["/app/bili-bak"]
CMD ["serve"]