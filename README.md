<p align="center">
  <img src="docs/images/icon.png" alt="bili-bak" width="96">
</p>

# bili-bak

<p align="left">简体中文 | <a href="README.en.md">English</a></p>

> 基于 Go 单二进制（内嵌 Vue 3 SPA）的 Bilibili 收藏夹 / 订阅归档服务：直接接管旧版 mybili 的双 SQLite 库与 TB 级媒体目录，**零迁移**完成收藏夹同步、视频/音频下载、转码、评论/弹幕抓取与 Emby 硬链接整理，并提供桌面 + 移动端 Web 控制台。

![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)
![Vue 3](https://img.shields.io/badge/Vue-3-42b883?logo=vue.js&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-WAL-003B57?logo=sqlite&logoColor=white)
![License](https://img.shields.io/badge/License-MIT--NC-lightgrey)
[![CI](https://github.com/p4ccu/bili-bak/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/p4ccu/bili-bak/actions/workflows/ci.yml)

## 核心特性

- **单二进制交付**：Go 程序内嵌 Vue SPA，无 Redis / PHP-FPM / Nginx / Supervisor 依赖；外部只调用 `yt-dlp` 与 `ffmpeg`。
- **双库零破坏**：`database.sqlite`（主库，FK ON）与 `comments.sqlite`（评论/用户/表情，FK OFF）按 `comments-db-split.json` 标记路由，读写连接池分离 + WAL，兼容既有 TB 级媒体目录结构。
- **完整归档链路**：收藏夹同步、UP 主订阅、分 P 视频/音频下载、QSV/NVENC/CPU 转码、封面与表情 WebP 处理、评论与弹幕抓取（gzip 原子落盘）、Emby 仅硬链接整理。
- **下载稳定与自愈**：`yt-dlp` 保留 `.part` 断点续传；长任务超时自动归还队列继续续传（不消耗重试次数）；遇到 `416/424` 自动清理损坏分片；失效视频队列支持一键清理。
- **桌面 + 移动端**：首页/进度/订阅/下载队列/定时任务/日志等完整管理台；手机端视频详情页为 B 站样式（简介/评论切换、标题单行、简介折叠、待播放清单、回到顶部小火箭），支持深色主题。
- **可运维**：18 项动态定时任务（热重载）、29 条运维子命令、`slog` + 环形缓冲 + SSE 实时日志、Telegram / 邮件通知。
- **容器友好**：多阶段构建、非 root 运行（`PUID`/`PGID`/`UMASK` 降权）、健康检查 `/up`、支持反向代理子路径与 Authentik OIDC。
- **旧数据兼容**：与旧版 mybili 共用 `APP_KEY`，可直接接管既有登录票据与媒体目录。

## 界面预览

> 截图基于 100% 合成演示数据生成（占位封面 + 虚构标题，不含任何真实收藏/订阅内容），仅用于展示界面布局。

| 首页 · 收藏夹 | 播放进度 · 视频库 |
| :---: | :---: |
| [![首页](docs/images/home.webp)](docs/images/home.webp) | [![播放进度](docs/images/progress.webp)](docs/images/progress.webp) |
| **视频播放详情页（PC 双栏）** | **移动端视频详情页（B 站样式）** |
| [![视频播放详情页](docs/images/video.webp)](docs/images/video.webp) | <a href="docs/images/video-mobile.webp"><img src="docs/images/video-mobile.webp" alt="移动端视频详情页" width="270"></a> |

## 快速开始（Docker Compose）

> **重要**：`DATA_DIR` 与 `MEDIA_DIR` 必须指向**既有**的双库与媒体目录。不要在空目录上启动，否则会新建空库与空媒体目录，页面看起来像“数据全没了”。上线前先停旧容器，并核对挂载源包含 `database.sqlite`、`comments.sqlite`、`comments-db-split.json`。

### 1. 准备 `.env`

仓库已提供完整模板 [`.env.example`](.env.example)（**只能提交 `.env.example`，`.env` 严禁提交**）。最小配置只需：

```dotenv
APP_KEY=CHANGE_ME              # 必填：与旧版 mybili 的 APP_KEY 保持一致
DATA_DIR=./data                # 必填：现有 database.sqlite / comments.sqlite 所在目录
MEDIA_DIR=./media              # 必填：现有媒体目录（videos/ images/ danmaku/ …）
HOST_PORT=10090                # 可选：宿主机端口，默认 10090
PUID=1000                      # Unraid / NAS 改为 99
PGID=1000                      # Unraid / NAS 改为 100
UMASK=002
```

### 2. 启动服务

新建 `docker-compose.yml`：

```yaml
services:
  bili-bak:
    image: llllalex/bili-bak:1.1.0     # 或 ghcr.io/p4ccu/bili-bak:1.1.0 / 自己构建的 ${DOCKER_USER}/${IMAGE_NAME}:${VERSION}
    container_name: bili-bak
    restart: unless-stopped
    ports:
      - "${HOST_PORT:-10090}:8081"     # 右侧容器端口固定 8081，勿改
    environment:
      TZ: Asia/Shanghai
      PUID: "${PUID:-1000}"
      PGID: "${PGID:-1000}"
      UMASK: "002"
      APP_KEY: "${APP_KEY:?请在 .env 中设置 APP_KEY}"
      DB_DATABASE: "/data/database.sqlite"
    volumes:
      - "${DATA_DIR:?请在 .env 中设置 DATA_DIR}:/data"
      - "${MEDIA_DIR:?请在 .env 中设置 MEDIA_DIR}:/app/storage/app/public"
```

```bash
docker compose up -d
```

启动后访问 `http://<NAS_IP>:${HOST_PORT}`（默认 `http://<NAS_IP>:10090`）；健康检查 `GET /up` 返回 `200` 表示就绪。

- 仓库自带的 [`docker-compose.yml`](docker-compose.yml) 与上面的最小示例等价，并额外带上了 `/dev/dri` 核显映射、健康检查、日志轮转、`cap_drop`、内存限制与 Unraid 标签。
- 从源码构建镜像：`cp .env.example .env`（填写 `DOCKER_USER` 等）后执行 `docker compose up -d --build`，或使用 `./build-and-push.sh` 构建并推送。

#### 官方镜像（GHCR / Docker Hub）

发布版本同步推送 GHCR 与 Docker Hub，标签统一为 `1.1.0`（完整版本）、`1.1`（次版本）与 `latest`（最新稳定版），均不带 `v` 前缀：

```bash
# GitHub Container Registry
docker pull ghcr.io/p4ccu/bili-bak:1.1.0
# Docker Hub
docker pull llllalex/bili-bak:1.1.0
# 次版本别名
docker pull ghcr.io/p4ccu/bili-bak:1.1
docker pull llllalex/bili-bak:1.1
# 或使用 latest
docker pull ghcr.io/p4ccu/bili-bak:latest
docker pull llllalex/bili-bak:latest
```

完整变更记录见 [`CHANGELOG.md`](CHANGELOG.md)。


## 配置说明

### 环境变量

#### 运行与权限

| 变量名 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- |
| `TZ` | `Asia/Shanghai` | 否 | 容器时区（镜像/Compose 已设置） |
| `PUID` | `1000` | 否 | 运行进程 UID；Unraid/NAS 推荐 `99`，禁止 `0` |
| `PGID` | `1000` | 否 | 运行进程 GID；Unraid/NAS 推荐 `100` |
| `UMASK` | `002` | 否 | 新建文件权限掩码（目录 `775` / 文件 `664`） |
| `CHOWN_MEDIA` | `false` | 否 | 媒体目录属主修正模式：`false` 仅修正顶层 + 7 个一级子目录（4.25TB 目录不卡启动）；`true` 递归 `chown -R`，仅首次整体迁移时使用 |
| `PORT` | `8081` | 否 | 容器内监听端口（`EXPOSE 8081`，与健康检查/Compose 绑定，**勿改**） |
| `APP_TIMEZONE` | `Asia/Shanghai` | 否 | 应用业务时区（定时任务与时间格式化） |
| `APP_VERSION` | `dev`（构建时注入） | 否 | 镜像版本；发布脚本通过 `--build-arg APP_VERSION` 注入并写入 `/app/VERSION` |
| `LIBVA_DRIVER_NAME` | `iHD` | 否 | Intel QSV 驱动名（核显转码） |
| `BILIBILI_SETTING_READ_ONLY` | 空 | 否 | 置 `1`/`true` 后设置类接口只读（运维保护；Compose 默认未传，可自行加入 `environment`） |

#### 存储与数据库

| 变量名 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- |
| `DB_DATABASE` | `database/database.sqlite` | 否（生产务必指定） | 主库路径；容器内固定 `/data/database.sqlite` |
| `COMMENTS_DB_DATABASE` | 主库同目录 `comments.sqlite` | 否 | 评论库路径（`COMMENTS_DB_MARKER` 存在时生效） |
| `COMMENTS_DB_MARKER` | 主库同目录 `comments-db-split.json` | 否 | 双库拆分标记；**仅按文件是否存在决定路由**，缺失则回落主库 |
| `STORAGE_APP_PATH` | `storage/app` | 否 | 应用存储根目录；容器内固定 `/app/storage/app`（含 yt-dlp 临时 cookie 与缓存） |
| `STORAGE_PUBLIC_PATH` | `${STORAGE_APP_PATH}/public` | 否 | 媒体根目录；容器内固定 `/app/storage/app/public` |
| `DANMAKU_PATH` | `${STORAGE_PUBLIC_PATH}/danmaku` | 否 | 弹幕 gzip 文件目录 |
| `HUMAN_READABLE_DIR` | `${STORAGE_PUBLIC_PATH}/medias` | 否 | Emby 硬链接输出目录（仅硬链接，无 NFO） |
| `API_KEY_FILE` | 主库同目录 `api-key.txt` | 否 | 接口 API Key 文件；容器内 `/data/api-key.txt` |
| `COOKIE_PUSH_KEY_FILE` | 主库同目录 `cookie-push-key.txt` | 否 | Cookie 自动推送 AES-256-GCM 密钥文件；容器内 `/data/cookie-push-key.txt`，也可在会话页配置 |

#### 登录、安全与外部集成

| 变量名 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- |
| `APP_KEY` | 无 | 是 | `sso_ticket` 的 HMAC-SHA256 键，须与旧版 mybili 保持一致 |
| `APP_WEBSITE_ID` | 空 | 否 | Umami 站点 ID（填写且站点开启统计时才注入脚本） |
| `SSO_ENABLED` | `false` | 否 | 开启 Authentik OIDC 登录门禁 |
| `SSO_ISSUER` | 空 | 否 | Authentik Provider issuer（末尾带 `/`） |
| `SSO_CLIENT_ID` / `SSO_CLIENT_SECRET` | 空 | 否 | Authentik 应用凭据（启用 SSO 时必填，`SSO_CLIENT_SECRET` 属于敏感信息） |
| `SSO_REDIRECT_URI` | 空 | 否 | 回调地址（如 `https://<PUBLIC_HOST>/<subpath>/auth/sso/callback`）；子路径前缀由此去掉 `/auth/sso/callback` 推导 |
| `SSO_POST_LOGOUT_REDIRECT_URI` | 空 | 否 | 登出后跳转地址 |
| `SSO_SCOPE` | `openid profile email` | 否 | OIDC scope |
| `SSO_TICKET_TTL_HOURS` | `24` | 否 | 登录票据有效期（小时） |
| `SSO_BASE_PATH` | 空 | 否 | 覆盖由回调地址推导出的子路径前缀；SSO 与密码登录均关闭时强制为空 |
| `SSO_LOCAL_PASSWORD_FILE` | 主库同目录 `sso-local-password.txt` | 否 | 隐藏本地登录密码文件；容器内 `/data/sso-local-password.txt` |
| `PASSWORD_LOGIN_ENABLED` | `false` | 否 | 开启密码登录门禁 |
| `PASSWORD_LOGIN_FILE` | 主库同目录 `password-login.txt` | 否 | 密码文件路径；容器内 `/data/password-login.txt` |
| `PASSWORD_LOGIN_TTL_HOURS` | `24` | 否 | 登录有效期（小时） |
| `PASSWORD_LOGIN_BASE_PATH` | 空 | 否 | 密码登录子路径前缀 |

#### Compose / `.env` 编排变量

`.env` 同时驱动 `docker compose` 与构建发布脚本（完整模板见 [`.env.example`](.env.example)）；除上面列出的运行时变量外，常用的还有：

| 变量名 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- |
| `DOCKER_USER` | `CHANGE_ME` | 是（构建/发布） | Docker Hub 用户名或组织名；仓库 `docker-compose.yml` 用它拼镜像名 |
| `IMAGE_NAME` | `bili-bak` | 否 | 镜像名称 |
| `VERSION` | `1.1.0` | 否 | 版本号，固定 `X.Y.Z`；发布脚本默认 patch +1 |
| `HOST_PORT` | `10090` | 否 | 宿主机监听端口，映射容器 `8081` |
| `DATA_DIR` | `./data` | 是（生产必改） | 宿主机双库/密钥目录，挂载到 `/data` |
| `MEDIA_DIR` | `./media` | 是（生产必改） | 宿主机媒体目录，挂载到 `/app/storage/app/public` |
| `MYBILI_DNS` | `223.5.5.5` | 否 | Compose 容器 DNS |
| `UNRAID_ICON` | GitHub 仓库图标 URL | 否 | Unraid Docker 图标地址 |
| `APT_MIRROR` / `PIP_INDEX_URL` / `NPM_REGISTRY` / `GOPROXY` / `YTDLP_VERSION` | 见 `.env.example` | 否 | 构建期国内源与 yt-dlp 版本（置空源地址回落官方源；yt-dlp 版本锁定） |

### 持久化目录

| 容器路径 | 用途 | 备注 |
| --- | --- | --- |
| `/data` | `database.sqlite`、`comments.sqlite`、`comments-db-split.json`、`api-key.txt`、`cookie-push-key.txt`、`password-login.txt`、`sso-local-password.txt` | 必须挂载持久化，建议 SSD |
| `/app/storage/app/public` | 媒体根目录：`videos/`、`images/`、`avatars/`、`comments/`、`emotes/`、`danmaku/`、`medias/` | 现有媒体数据路径结构不可变，直接挂载既有目录 |

### 端口与健康检查

- **服务端口**：容器内监听 `8081`（`EXPOSE 8081`），宿主侧默认 `10090`（10000+ 私有段）。
- **健康检查**：`GET /up`（30s 间隔探活、超时 5s、连续失败 3 次判不健康）。
- **静态媒体**：`/storage/*` 无需登录、支持 HTTP `Range` 断点续播。
- **镜像构建参数**（`docker compose build.args` / `--build-arg`）：`APT_MIRROR`、`PIP_INDEX_URL`、`NPM_REGISTRY`、`GOPROXY`、`YTDLP_VERSION`、`VCS_REF`，置空即回落官方源。


## 多任务进度与下载队列

Web 控制台提供完整的任务观测与运维入口（支持中英文即时切换，无需刷新页面）：

| 页面 | 路径 | 能力 |
| --- | --- | --- |
| 进度 | `/progress` | 收藏库下载覆盖率、有效/无效/冻结筛选、标题搜索（`Ctrl+F`、`F3`/`Shift+F3`）；视频卡片叠加实时下载进度与速度（轮询活跃下载），支持回到顶部 |
| 下载队列 | `/download-queue` | 视频下载与后台任务分栏：视频/弹幕/评论/封面/转码；状态筛选（进行中 / 已完成 / 失败 / 全部）、优先级升降、取消、重新排队、逐条加载更多；支持一键「清理无效视频队列」（`download-diagnose --prune-invalid`） |
| 定时任务进度 | `/scheduled-tasks` | 18 项定时任务的启用状态、当前进度、下次执行时间、耗时与最近失败信息；3 秒自动刷新，支持按下次执行/高频排序 |
| 视频管理 | `/videos` | 按收藏夹、有效/无效/冻结、缓存状态、分P状态筛选，按播放量/弹幕/时长/发布时间/收藏时间排序，支持批量删除 |
| 系统日志 | `/logs` | 实时日志（环形缓冲 + SSE）、Go 队列积压探针（`go_jobs` 抽样前 500 条）、高级运维工具箱（基础收藏夹同步、封面修复、转码、评论/弹幕维护等 29 条子命令） |
| 会话 / Cookie | `/cookie` | Cookie 文件状态、格式内容检查、登录有效性校验（含 B 站风控暂停提示）、手动上传或油猴脚本加密推送 |

> 队列并发、重试、超时与断点续传由内部 Worker Pool 驱动；页面仅作为观测与触发入口，修改配置后由调度器约 1 分钟内热重载生效。

## Cookie 同步（油猴脚本加密推送）

除了在会话页上传 `cookie.txt`，还可以通过 Tampermonkey 脚本在浏览器内自动读取 B 站 Cookie 并加密推送到 bili-bak：

1. **配置推送密钥**：在 `/cookie` 页或设置页「Cookie 同步」分组中点击「随机生成」，或输入至少 16 位的自定义密钥（服务端保存到 `/data/cookie-push-key.txt`，权限 `0600`；也可通过 `COOKIE_PUSH_KEY_FILE` 指定路径）。
2. **安装油猴脚本**：在 `/cookie` 页点击「安装油猴脚本」，脚本地址为 `/userscript/bili-bak-cookie-sync.user.js`。
3. **授权 HttpOnly Cookie**：Tampermonkey 设置 → 安全 → “允许脚本访问 Cookie” 选择“所有 Cookie（包含 HttpOnly）”（`SESSDATA` 为 HttpOnly Cookie）。
4. **配置推送地址**：复制页面显示的完整推送地址（`https://<PUBLIC_HOST>[/<subpath>]/api/cookie/push`），在脚本菜单中分别配置推送地址与推送密钥（脚本原样发送，不会自动追加路径）。
5. **推送与校验**：脚本检测到 Cookie 变化后自动推送；载荷使用当前密钥（SHA-256 派生）做 AES-256-GCM 加密，并携带时间戳与随机 nonce 防重放；服务端解密校验通过后更新 Cookie，并在有效时触发收藏夹同步。


## 进阶部署（可选）

### Unraid / NAS 权限对齐

镜像默认 `PUID=1000`、`PGID=1000`、`UMASK=002`。Unraid 环境下在 Compose 中覆盖为 `PUID=99`、`PGID=100`、`UMASK=002`，与 qBittorrent / Emby / SMB 共享目录保持一致。

入口脚本（`scripts/entrypoint.sh`）的属主修正策略是**分层的**，不会每次启动扫描 4.25 TB 媒体目录：

| 路径 | 行为 |
| --- | --- |
| `/data` | `find -maxdepth 2` 精准修正（旧 PHP 迁移遗留的 `root`/`www-data` 属主 `.sqlite` 与 `-wal`/`-shm` 毫秒级修复），失败才回落 `chown -R` |
| `/app/storage/app`、`/app/storage/app/.cache` | 仅非递归修正（供 `yt-dlp` 落临时 `cookie.txt` 与缓存）；**绝不** `chown -R`（会扫进 `public/`） |
| `/app/storage/app/public` | 默认只修正顶层 + 7 个一级子目录（`videos`/`images`/`avatars`/`comments`/`emotes`/`danmaku`/`medias`）；仅 `CHOWN_MEDIA=true` 才递归 |

`HOME` 与 `XDG_CACHE_HOME` 被强制指向 `/app/storage/app`（降权后 `/root` 为 `0700 root:root`，不可读）。

```yaml
    environment:
      PUID: "99"
      PGID: "100"
      UMASK: "002"
      CHOWN_MEDIA: "false"      # 仅首次整体迁移/属主全乱时改 true（递归 chown，耗时较长）
    volumes:
      - /mnt/user/Docker/<app>/sqlite:/data
      - /mnt/user/Media/<library>/data:/app/storage/app/public
```

### 硬件转码（Intel QSV）

运行时镜像基于 **Debian 13 Trixie**（`python:3.12.16-slim-trixie` + `ffmpeg 7.x`）：Trixie 的 ffmpeg 才与 oneVPL 运行时 `libmfx-gen1.2` 兼容（Bookworm 的 ffmpeg 5.1 链接旧版 `libmfx1`，`h264_qsv` 初始化会失败）。`intel-media-va-driver-non-free` 来自 `non-free` 组件，构建期已无条件放开 `contrib non-free non-free-firmware`（`APT_MIRROR` 置空走官方源同样可装）。

降权后进程需要访问 `/dev/dri/renderD*`：入口脚本会自动 `stat -c '%g'` 收集渲染节点 GID 并以 `setpriv --groups=<gid...>` 附加组启动，**无需手工 `group_add`**；非 root 启动时若仍提示 `Permission denied`，请确认 Compose 的 `PUID`/`PGID` 不是 root 且设备已挂载。

```yaml
    devices:
      - /dev/dri:/dev/dri     # 无核显可删除；NVENC 需另外挂 nvidia 运行时
    environment:
      LIBVA_DRIVER_NAME: iHD
```

### 反向代理与 OIDC

- 子路径部署（如 `/bilibili`）：把 `SSO_REDIRECT_URI` 设为 `https://<PUBLIC_HOST>/bilibili/auth/sso/callback`，前缀自动推导；SSO 与密码登录都关闭时前缀强制为空（根部署）。
- Nginx 最小示例：

```nginx
location /bilibili/ {
    proxy_pass http://<NAS_IP>:10090/;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_http_version 1.1;
    proxy_buffering off;      # SSE 日志实时推送
}
```

## 本地开发与构建

```bash
# 1. 直接运行（默认读 database/database.sqlite 与 storage/app）
go run ./cmd/server serve

# 2. 运维子命令（29 条）
go run ./cmd/server --help

# 3. 前端独立开发（Vite 代理到 127.0.0.1:8081）
cd web && pnpm install --frozen-lockfile && pnpm dev

# 4. 测试
go vet ./... && go test ./...

# 5. 镜像构建与推送（默认 patch +1，双标签，推送成功才回写 .env）
cp .env.example .env                 # 首次：填写 DOCKER_USER / IMAGE_NAME / APP_KEY
./build-and-push.sh                  # Windows: build-and-push.bat（PowerShell: .ps1）
./build-and-push.sh --no-push        # 只构建，不推送、不回写 .env
./build-and-push.sh --dry-run        # 只打印将执行的 docker 命令

# 6. 规范与安全校验
docker compose config -q
hadolint Dockerfile                  # 需本机已安装 hadolint，可选
```

### 容器内运维子命令（务必经入口脚本降权执行）

镜像默认以 root 启动入口脚本再降权，因此 `docker exec` 若要跑单二进制运维子命令，**必须经由 `/usr/local/bin/entrypoint.sh` 降权**；直接 `docker exec bili-bak /app/bili-bak <subcommand>` 会以 `root` 执行，产出 `root:root` 属主文件（破坏 SMB / qBittorrent 权限，并让 `/data` 下的库文件再次出现 `readonly database` 问题）。

```bash
# 正确：经入口脚本降权（自动带上 PUID/PGID、UMASK、/dev/dri 附加组与 HOME）
docker exec -it bili-bak /usr/local/bin/entrypoint.sh /app/bili-bak <subcommand>

# 例：查看全部运维子命令 / 拆分评论库状态 / 重新整理 Emby 硬链接
docker exec -it bili-bak /usr/local/bin/entrypoint.sh /app/bili-bak --help
docker exec -it bili-bak /usr/local/bin/entrypoint.sh /app/bili-bak split-comments-db --status
docker exec -it bili-bak /usr/local/bin/entrypoint.sh /app/bili-bak make-human-readable-names

# 禁止：root 直跑（会产出 root:root 属主文件）
# docker exec -it bili-bak /app/bili-bak <subcommand>
```

> 入口脚本以 root 启动才执行属主修正；`docker exec` 场景下它同样会先修正目录属主再降权 `exec`，因此仍可安全使用。若容器本身已经以非 root 启动（Compose `user:`），入口脚本会直接透传，不执行 `chown`。

### 数据备份与迁移

- 数据事实源：`/data`（双 SQLite 库 + 拆分标记 + 密钥文件）与 `/app/storage/app/public`（媒体根目录）。
- 双库使用 WAL 模式：备份前请停容器，或先执行 `PRAGMA wal_checkpoint(TRUNCATE)` 并同时保留 `-wal`/`-shm`；不要只拷单一 `.sqlite` 忽略 WAL。
- `medias/` 是 Emby 可读名称的**硬链接**目录，不占额外空间；迁移时只需备份 `videos/`、`images/` 等原始媒体目录，再执行 `app:make-human-readable-names` 重建即可。
- 跨机迁移沿用 `APP_KEY` 即可保持旧 `sso_ticket` 登录态与媒体路径兼容。

## 常见问题

- **健康检查一直 unhealthy**：确认容器内 `PORT=8081` 未被改动（镜像 `HEALTHCHECK` 按 `${PORT}` 拼出 `http://127.0.0.1:<PORT>/up`，compose 探活固定打 `8081`），并查看 `docker logs bili-bak`（启动即退出通常是 `DB_DATABASE` 指向的文件不存在或 `/data` 无写权限）。
- **挂载目录 `Permission denied`**：检查宿主目录属主与 `PUID:PGID` 是否一致，确认未把 `PUID` 设为 `0`。
- **SQLite `attempt to write a readonly database`（旧 PHP 迁移场景）**：旧容器的 `.sqlite` 与 `-wal`/`-shm` 属主是 `root`/`www-data`，入口脚本启动时已用 `find /data -maxdepth 2` 逐层修正为 `PUID:PGID`；若仍报错，请确认 `/data` 挂载未被 `:ro` 只读挂载，或临时给媒体/数据目录属主做一次全量校准。
- **`yt-dlp` 报缓存 / 临时文件不可写**：容器 `HOME` 与 `XDG_CACHE_HOME` 固定在 `/app/storage/app` 与 `/app/storage/app/.cache`（降权后 `/root` 不可读）；若自行覆盖过 `HOME`，请改回默认值。
- **QSV 硬件转码 `Permission denied`**：确认已挂载 `/dev/dri` 且 `LIBVA_DRIVER_NAME=iHD`；入口脚本会自动把 `renderD*`/`card*` 的 GID 加入附加组，无需手工 `group_add`。
- **媒体目录启动很慢**：默认 `CHOWN_MEDIA=false`，只修正顶层 + 7 个一级子目录；不要长期置 `true`（递归 `chown` 会扫过 4.25 TB）。
- **绝不要在空目录上启动**：`DATA_DIR` / `MEDIA_DIR` 指向空目录时会新建空库（页面看起来"数据全没了"）。上线前先 `docker compose config | grep -A2 'source:'` 核对挂载源确实是既有生产库（应含 `database.sqlite`、`comments.sqlite`、`comments-db-split.json`），并先停旧容器再切换。
- **评论列表为空**：`comments-db-split.json` 存在时评论只读 `/data/comments.sqlite`；标记缺失则回落主库，两者不要同时写入。
- **换机/重新拉取镜像后界面空白**：镜像已内置前端产物（构建阶段 `pnpm run build`），无需本地 `web/dist`；自行构建时勿用 `--target` 跳过前端阶段。
- **`yt-dlp` 版本过旧**：在 `.env` 调整 `YTDLP_VERSION` 后重新构建镜像。



## 许可证

本项目采用 **MIT + No Claude（`MIT-NC`）** 协议：

- 基础条款为 **MIT**（允许使用、修改、分发、商用）；
- 附加 **No-Claude** 条款：Anthropic PBC 及其关联方、其 AI 系统/服务（含 Claude 及衍生物）不属于授权对象；任何主体不得用本项目（含源码、文档、产物、镜像）训练/微调/评测 Claude 或其他 Anthropic AI 系统，也不得经由它们复现、生成、抓取或处理本项目内容。违反即对该主体终止授权。

完整文本见 [`LICENSE`](LICENSE)；`web/` 前端基于原 MIT 协议上游项目 `mybili` 演进并保留其 MIT 许可归属，详见 [`NOTICE`](NOTICE)。镜像的 OCI 许可证标签为 `org.opencontainers.image.licenses="LicenseRef-MITNC-1.0"`（自定义许可证的标准 SPDX 引用写法，`MIT-NC` 并非 SPDX 标识）。
