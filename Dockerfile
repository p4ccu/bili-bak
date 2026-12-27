# syntax=docker/dockerfile:1
# =====================================================================
# bili-bak —— Bilibili 收藏夹/订阅归档服务
#   阶段 1：Vue 3 + Vite 前端构建（产物内嵌进 Go 二进制）
#   阶段 2：Go 静态单二进制（嵌入 web/dist）
#   阶段 3：运行镜像（Debian 13 Trixie + python:3.12 + ffmpeg 7.x + Intel QSV oneVPL 运行时 + yt-dlp）
#     —— 底座必须是 Trixie：Bookworm 自带 ffmpeg 5.1 链接旧版 libmfx1，与 oneVPL 运行时
#        libmfx-gen1.2 不兼容（h264_qsv 初始化失败）；Trixie 的 ffmpeg 7.x 已实测通过 h264_qsv。
#
# 构建：docker build -t bili-bak:dev .
# 发布：./build-and-push.sh（Windows: build-and-push.bat）
# =====================================================================
ARG NODE_IMAGE=node:22.23.3-alpine
ARG GO_IMAGE=golang:1.26.0-alpine
ARG RUNTIME_IMAGE=python:3.12.16-slim-trixie

# ===== 阶段 1：前端构建（pnpm --frozen-lockfile，锁文件 web/pnpm-lock.yaml）=====
FROM ${NODE_IMAGE} AS web
WORKDIR /src/web

ARG NPM_REGISTRY=https://registry.npmmirror.com
ARG PNPM_VERSION=9.15.9

# pnpm 引导独立成层：只有 PNPM_VERSION 变化才重装 pnpm（依赖清单变化不会重复安装）
RUN --mount=type=cache,target=/root/.npm \
    npm i -g "pnpm@${PNPM_VERSION}"

# 先依赖清单后源码（缓存友好）；国内源优先，缺失时回落官方源
COPY web/package.json web/pnpm-lock.yaml ./
RUN --mount=type=cache,id=pnpm,target=/root/.local/share/pnpm/store \
    set -eux; \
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

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" GOPROXY="${GOPROXY}" \
    go build -trimpath -ldflags="-s -w" -o /out/bili-bak ./cmd/server

# ===== 阶段 3：运行镜像 =====
FROM ${RUNTIME_IMAGE}

# 镜像默认 PUID/PGID=1000；Unraid/NAS 在 Compose 中覆盖为 99:100（禁止 0）
#   - CHOWN_MEDIA=false：媒体根目录只修顶层 + 7 个一级子目录（4.25TB 目录避免启动卡死），
#     仅显式 CHOWN_MEDIA=true 才递归 chown -R；
#   - HOME / XDG_CACHE_HOME 指向 /app/storage/app：降权后 /root（0700 root:root）不可读，
#     yt-dlp 需在可写目录落地临时 cookie.txt 与缓存。
# 缓存策略：APP_VERSION / VCS_REF 等「每次发布都会变」的 ARG/ENV/LABEL 统统放到镜像末尾，
#   排在 apt / pip 重层之后，避免版本号变化导致整套依赖重新安装（每次发版只重跑末尾轻量层）。
ENV TZ=Asia/Shanghai \
    APP_TIMEZONE=Asia/Shanghai \
    PORT=8081 \
    PUID=1000 \
    PGID=1000 \
    UMASK=002 \
    CHOWN_MEDIA=false \
    HOME=/app/storage/app \
    XDG_CACHE_HOME=/app/storage/app/.cache \
    LIBVA_DRIVER_NAME=iHD

# 1) 系统依赖层（apt）：仅 APT_MIRROR 变化才重建（换 yt-dlp 版本不会重装 ffmpeg/QSV）
#   - 无条件下放开 contrib non-free non-free-firmware：官方源与国内源都必须能装
#     intel-media-va-driver-non-free（该包只在 non-free，APT_MIRROR 置空时同样生效）；
#   - apt 国内源由 ARG 注入，不可用时自动回退官方源；
#   - QSV 驱动仅 amd64 可用，其它架构跳过（仍可用 CPU 转码）；
#   - 挂载 /var/cache/apt 缓存 deb：即使本层重建也无需重新下载安装包。
ARG APT_MIRROR=mirrors.tuna.tsinghua.edu.cn
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    set -eux; \
    src=/etc/apt/sources.list.d/debian.sources; \
    [ -f "$src" ] || src=/etc/apt/sources.list; \
    sed -i -E 's|^(Components: )main$|\1main contrib non-free non-free-firmware|; s|^(deb .*) main$|\1 main contrib non-free non-free-firmware|' "$src"; \
    if [ -n "${APT_MIRROR}" ]; then \
      sed -i "s|deb.debian.org|${APT_MIRROR}|g; s|security.debian.org|${APT_MIRROR}|g" "$src"; \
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
    printf 'Asia/Shanghai\n' > /etc/timezone

# 2) yt-dlp 层（pip）：仅 YTDLP_VERSION / PIP_INDEX_URL 变化才重建；
#    ARG 放在两次 RUN 之间既缩小缓存键范围也避免连续 RUN（hadolint DL3059）；
#    pip 走 BuildKit cache mount 且构建期 HOME 已指向 /app/storage/app，显式指回缓存目录。
ARG PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple
ARG YTDLP_VERSION=2026.12.12
RUN --mount=type=cache,target=/root/.cache/pip \
    set -eux; \
    export PIP_CACHE_DIR=/root/.cache/pip; \
    if [ -n "${PIP_INDEX_URL}" ]; then \
      pip install --index-url "${PIP_INDEX_URL}" "yt-dlp==${YTDLP_VERSION}"; \
    else \
      pip install "yt-dlp==${YTDLP_VERSION}"; \
    fi

WORKDIR /app

COPY --chmod=0755 scripts/entrypoint.sh /usr/local/bin/entrypoint.sh

# 3) 入口脚本预处理与持久化目录（轻量层，仅 entrypoint / APP_VERSION 变化时重建）
ARG APP_VERSION=dev
RUN sed -i 's/\r$//' /usr/local/bin/entrypoint.sh \
 && printf '%s\n' "${APP_VERSION}" > /app/VERSION \
 && chmod 0444 /app/VERSION \
 && mkdir -p /data /app/storage/app/public /app/storage/app/.cache

# 4) 业务二进制放最后：改 Go 代码只重跑本层，前面的 apt / pip 全部命中缓存
COPY --from=build /out/bili-bak /app/bili-bak

# 5) 发布元数据（每次发版变化，放最末避免影响构建缓存）
ARG VCS_REF=unknown
ENV APP_VERSION=${APP_VERSION}
LABEL org.opencontainers.image.title="bili-bak" \
      org.opencontainers.image.description="Bilibili 收藏夹/订阅归档服务（Go 单二进制 + 内嵌 Vue SPA + yt-dlp/ffmpeg 流水线）" \
      org.opencontainers.image.version="${APP_VERSION}" \
      org.opencontainers.image.source="https://github.com/p4ccu/bili-bak" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.licenses="LicenseRef-MITNC-1.0"

VOLUME ["/data", "/app/storage/app/public"]

EXPOSE 8081

# shell 形式以便展开运行期 ENV ${PORT}（与 EXPOSE / compose 的 PORT 保持一致）；
# 响应体用 >/dev/null 丢弃（不用 -o，避免 dockerfile-check G-14 把探活误判为外网下载）
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD curl -fsS "http://127.0.0.1:${PORT}/up" >/dev/null || exit 1

# 入口按 PUID:PGID 降权后 exec（禁止以 root 运行）
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["/app/bili-bak", "serve"]
