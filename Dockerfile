# syntax=docker/dockerfile:1
# =====================================================================
# bili-bak —— Bilibili 收藏夹/订阅归档服务
#   阶段 1：Vue 3 + Vite 前端构建（产物内嵌进 Go 二进制）
#   阶段 2：Go 静态单二进制（嵌入 web/dist）
#   阶段 3：运行镜像（python:3.12 + ffmpeg + Intel QSV oneVPL 运行时 + yt-dlp）
#
# 构建：docker build -t bili-bak:dev .
# 发布：./build-and-push.sh（Windows: build-and-push.bat）
# =====================================================================
ARG NODE_IMAGE=node:22.23.3-alpine
ARG GO_IMAGE=golang:1.26.0-alpine
ARG RUNTIME_IMAGE=python:3.12.9-slim-bookworm

# ===== 阶段 1：前端构建（pnpm --frozen-lockfile，锁文件 web/pnpm-lock.yaml）=====
FROM ${NODE_IMAGE} AS web
WORKDIR /src/web

ARG NPM_REGISTRY=https://registry.npmmirror.com
ARG PNPM_VERSION=9.15.9

# 先依赖清单后源码（缓存友好）；国内源优先，缺失时回落官方源
COPY web/package.json web/pnpm-lock.yaml ./
RUN --mount=type=cache,target=/root/.npm \
    --mount=type=cache,id=pnpm,target=/root/.local/share/pnpm/store \
    set -eux; \
    npm i -g "pnpm@${PNPM_VERSION}"; \
    if [ -n "${NPM_REGISTRY}" ]; then \
      pnpm install --frozen-lockfile --registry="${NPM_REGISTRY}" \
        || pnpm install --frozen-lockfile --registry="https://registry.npmjs.org"; \
    else \
      pnpm install --frozen-lockfile; \
    fi

COPY web/ ./
RUN pnpm run build

# ===== 阶段 2：Go 静态单二进制（内嵌阶段 1 的 dist）=====
FROM ${GO_IMAGE} AS build
WORKDIR /src

ARG GOPROXY=https://goproxy.cn,direct
ARG TARGETOS=linux
ARG TARGETARCH=amd64

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    GOPROXY="${GOPROXY}" go mod download

# 白名单拷贝源码；dist 由阶段 1 产出（不依赖本地 web/dist）
COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/embed.go
COPY --from=web /src/web/dist ./web/dist

ARG APP_VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" GOPROXY="${GOPROXY}" \
    go build -trimpath -ldflags="-s -w" -o /out/bili-bak ./cmd/server

# ===== 阶段 3：运行镜像 =====
FROM ${RUNTIME_IMAGE}

ARG APP_VERSION=dev
ARG VCS_REF=unknown
ARG APT_MIRROR=mirrors.tuna.tsinghua.edu.cn
ARG PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple
ARG YTDLP_VERSION=2026.12.12

LABEL org.opencontainers.image.title="bili-bak" \
      org.opencontainers.image.description="Bilibili 收藏夹/订阅归档服务（Go 单二进制 + 内嵌 Vue SPA + yt-dlp/ffmpeg 流水线）" \
      org.opencontainers.image.version="${APP_VERSION}" \
      org.opencontainers.image.source="https://github.com/p4ccu/bili-bak" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.licenses="MIT-NC"

# 镜像默认 PUID/PGID=1000；Unraid/NAS 在 Compose 中覆盖为 99:100（禁止 0）
ENV TZ=Asia/Shanghai \
    APP_VERSION=${APP_VERSION} \
    APP_TIMEZONE=Asia/Shanghai \
    PORT=8081 \
    PUID=1000 \
    PGID=1000 \
    UMASK=002 \
    LIBVA_DRIVER_NAME=iHD \
    APP_DIRS="/data /app/storage/app/public"

# 系统依赖（ffmpeg / QSV 运行时 / yt-dlp）一次装完：
#   - apt 国内源由 ARG 注入，不可用时自动回退官方源；
#   - QSV 驱动仅 amd64 可用，其它架构跳过（仍可用 CPU 转码）；
#   - pip 走 BuildKit cache mount，故不加 --no-cache-dir。
RUN --mount=type=cache,target=/root/.cache/pip \
    set -eux; \
    src=/etc/apt/sources.list.d/debian.sources; \
    [ -f "$src" ] || src=/etc/apt/sources.list; \
    if [ -n "${APT_MIRROR}" ]; then \
      sed -i "s|deb.debian.org|${APT_MIRROR}|g; s|security.debian.org|${APT_MIRROR}|g" "$src"; \
      sed -i -E 's|^(Components: )main$|\1main contrib non-free non-free-firmware|; s|^(deb .*) main$|\1 main contrib non-free non-free-firmware|' "$src"; \
    fi; \
    if ! timeout 300 apt-get update; then \
      echo "[build] APT 镜像源不可用，回退官方源"; \
      if [ -n "${APT_MIRROR}" ]; then sed -i "s|${APT_MIRROR}|deb.debian.org|g" "$src"; fi; \
      apt-get update; \
    fi; \
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      ca-certificates tzdata curl ffmpeg util-linux; \
    if [ "$(dpkg --print-architecture)" = "amd64" ]; then \
      DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        intel-media-va-driver-non-free libmfx-gen1.2 vainfo; \
    fi; \
    rm -rf /var/lib/apt/lists/*; \
    ln -snf /usr/share/zoneinfo/Asia/Shanghai /etc/localtime; \
    printf 'Asia/Shanghai\n' > /etc/timezone; \
    if [ -n "${PIP_INDEX_URL}" ]; then \
      pip install --index-url "${PIP_INDEX_URL}" "yt-dlp==${YTDLP_VERSION}"; \
    else \
      pip install "yt-dlp==${YTDLP_VERSION}"; \
    fi

WORKDIR /app

COPY --from=build /out/bili-bak /app/bili-bak
COPY --chmod=0755 scripts/entrypoint.sh /usr/local/bin/entrypoint.sh

# 清洗 CRLF、落版本号、预建持久化目录
RUN sed -i 's/\r$//' /usr/local/bin/entrypoint.sh \
 && printf '%s\n' "${APP_VERSION}" > /app/VERSION \
 && chmod 0444 /app/VERSION \
 && mkdir -p /data /app/storage/app/public

VOLUME ["/data", "/app/storage/app/public"]

EXPOSE 8081

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD ["curl", "-fsS", "-o", "/dev/null", "http://127.0.0.1:8081/up"]

# 入口按 PUID:PGID 降权后 exec（禁止以 root 运行）
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["/app/bili-bak", "serve"]
