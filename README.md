# bili-bak

> 基于 Go 单二进制（内嵌 Vue 3 SPA）的 Bilibili 收藏夹 / 订阅归档服务：直接复用旧版 mybili 的双 SQLite 库与 TB 级媒体目录，零迁移接管收藏夹同步、视频/音频下载、转码、评论与弹幕抓取、Emby 硬链接整理。

## ✨ 核心特性

- **单二进制**：Go 程序内嵌 Vue SPA，无 Redis / PHP-FPM / Nginx / Supervisor 依赖；外部只调用 `yt-dlp` 与 `ffmpeg`。
- **双库零破坏**：`database.sqlite`（主库，FK ON）与 `comments.sqlite`（评论/用户/表情，FK OFF）按 `comments-db-split.json` 标记路由，读写连接池分离 + WAL。
- **完整业务链路**：收藏夹同步、UP 主订阅、分 P 视频/音频下载、QSV/NVENC/CPU 转码、封面与表情 WebP 处理、评论与弹幕抓取（gzip 原子落盘）、Emby 硬链接整理。
- **可运维**：18 项动态定时任务（热重载）、29 条运维子命令、`slog` + 环形缓冲 + SSE 实时日志、Telegram / 邮件通知。
- **容器友好**：多阶段构建、非 root 运行（`PUID`/`PGID`/`UMASK` 降权）、健康检查 `/up`、支持反向代理子路径与 Authentik OIDC。
- **数据迁移兼容**：与旧版 mybili 共用 `APP_KEY`，可直接接管既有登录票据与媒体目录结构。

## 🚀 快速开始（Docker Compose）

新建 `.env`（可参考仓库 `.env.example`，**不要提交**）：

```dotenv
DOCKER_USER=CHANGE_ME          # Docker Hub 账号
IMAGE_NAME=bili-bak
VERSION=1.0.0
HOST_PORT=10090
PUID=1000                      # Unraid / NAS 改为 99
PGID=1000                      # Unraid / NAS 改为 100
APP_KEY=CHANGE_ME              # 与旧版 mybili 的 APP_KEY 保持一致
DATA_DIR=./data                # 双库目录
MEDIA_DIR=./media              # 媒体根目录（videos/ images/ danmaku/ …）
```

新建 `docker-compose.yml`：

```yaml
services:
  bili-bak:
    image: llllalex/bili-bak:1.0.0     # 生产写死版本号；右侧容器端口勿动
    container_name: bili-bak
    restart: unless-stopped
    ports:
      - "10090:8081"
    environment:
      TZ: Asia/Shanghai
      PUID: 1000
      PGID: 1000
      UMASK: "002"
      APP_KEY: "${APP_KEY:?请在 .env 中设置 APP_KEY}"
      DB_DATABASE: "/data/database.sqlite"
    volumes:
      - ./data:/data
      - ./media:/app/storage/app/public
```

启动服务：

```bash
docker compose up -d
```

启动后访问 `http://<NAS_IP>:10090` 即可使用（健康检查 `GET /up` 返回 `200` 表示就绪）。


## ⚙️ 配置说明

### 环境变量

| 变量名 | 默认值 | 必填 | 说明 |
| --- | --- | --- | --- |
| `TZ` | `Asia/Shanghai` | 否 | 容器时区 |
| `PUID` | `1000` | 否 | 运行进程 UID（Unraid 推荐 `99`，禁止 `0`） |
| `PGID` | `1000` | 否 | 运行进程 GID（Unraid 推荐 `100`） |
| `UMASK` | `002` | 否 | 新建文件权限掩码（目录 `775` / 文件 `664`） |
| `PORT` | `8081` | 否 | 容器内监听端口（`EXPOSE 8081`，勿改） |
| `APP_TIMEZONE` | `Asia/Shanghai` | 否 | 应用业务时区（定时任务与时间格式化） |
| `APP_VERSION` | 构建时注入 | 否 | 镜像版本（`--build-arg APP_VERSION`，同时落 `/app/VERSION`） |
| `APP_KEY` | 无 | 是 | `sso_ticket` 的 HMAC-SHA256 键，须与旧版 mybili 一致 |
| `APP_WEBSITE_ID` | 空 | 否 | Umami 站点 ID（填写且站点开启统计时才注入脚本） |
| `DB_DATABASE` | `database/database.sqlite` | 是 | 主库路径，容器内固定 `/data/database.sqlite` |
| `COMMENTS_DB_DATABASE` | 同目录 `comments.sqlite` | 否 | 评论库路径（标记存在时生效） |
| `COMMENTS_DB_MARKER` | 同目录 `comments-db-split.json` | 否 | 拆分标记，**仅按文件是否存在决定路由** |
| `STORAGE_APP_PATH` | `storage/app` | 否 | 容器内固定 `/app/storage/app` |
| `STORAGE_PUBLIC_PATH` | `${STORAGE_APP_PATH}/public` | 否 | 容器内固定 `/app/storage/app/public` |
| `DANMAKU_PATH` | `${STORAGE_PUBLIC_PATH}/danmaku` | 否 | 弹幕 gzip 文件目录 |
| `HUMAN_READABLE_DIR` | `${STORAGE_PUBLIC_PATH}/medias` | 否 | Emby 硬链接输出目录 |
| `API_KEY_FILE` | 同目录 `api-key.txt` | 否 | 接口 API Key 文件（容器内 `/data/api-key.txt`） |
| `LIBVA_DRIVER_NAME` | `iHD` | 否 | Intel QSV 驱动名（核显转码） |
| `SSO_ENABLED` | `false` | 否 | 开启 Authentik OIDC 登录门禁 |
| `SSO_ISSUER` | 空 | 否 | Authentik Provider issuer（末尾带 `/`） |
| `SSO_CLIENT_ID` / `SSO_CLIENT_SECRET` | 空 | 否 | Authentik 应用凭据（启用 SSO 时必填） |
| `SSO_REDIRECT_URI` | 空 | 否 | 回调地址；子路径前缀由其去掉 `/auth/sso/callback` 推导 |
| `SSO_POST_LOGOUT_REDIRECT_URI` | 空 | 否 | 登出后跳转地址 |
| `SSO_SCOPE` | `openid profile email` | 否 | OIDC scope |
| `SSO_TICKET_TTL_HOURS` | `24` | 否 | 登录票据有效期（小时） |
| `SSO_BASE_PATH` | 空 | 否 | 覆盖由回调地址推导出的子路径前缀 |
| `SSO_LOCAL_PASSWORD_FILE` | 同目录 `sso-local-password.txt` | 否 | 隐藏本地登录密码文件 |
| `PASSWORD_LOGIN_ENABLED` | `false` | 否 | 开启密码登录门禁 |
| `PASSWORD_LOGIN_FILE` | 同目录 `password-login.txt` | 否 | 密码文件路径 |
| `PASSWORD_LOGIN_TTL_HOURS` | `24` | 否 | 登录有效期（小时） |
| `PASSWORD_LOGIN_BASE_PATH` | 空 | 否 | 密码登录子路径前缀 |
| `BILIBILI_SETTING_READ_ONLY` | 空 | 否 | 置 `1`/`true` 后设置类接口只读（运维保护） |

### 持久化目录

| 容器路径 | 用途 | 备注 |
| --- | --- | --- |
| `/data` | `database.sqlite`、`comments.sqlite`、`comments-db-split.json`、`api-key.txt`、登录密码文件 | 必须挂载持久化，建议 SSD |
| `/app/storage/app/public` | 媒体根目录：`videos/`、`images/`、`avatars/`、`emotes/`、`danmaku/`、`medias/` | 现有媒体数据路径结构不可变，直接挂载既有目录 |

### 端口与健康检查

- **服务端口**：容器内监听 `8081`（`EXPOSE 8081`），宿主侧默认 `10090`（10000+ 私有段）。
- **健康检查**：`GET /up`（30s 间隔探活、超时 5s、连续失败 3 次判不健康）。
- **静态媒体**：`/storage/*` 无需登录、支持 HTTP `Range` 断点续播。
- **镜像构建参数**（`docker compose build.args` / `--build-arg`）：`APT_MIRROR`、`PIP_INDEX_URL`、`NPM_REGISTRY`、`GOPROXY`、`YTDLP_VERSION`、`VCS_REF`，置空即回落官方源。


## 🔧 进阶部署（可选）

### Unraid / NAS 权限对齐

镜像默认 `PUID=1000`、`PGID=1000`、`UMASK=002`。Unraid 环境下在 Compose 中覆盖为 `PUID=99`、`PGID=100`、`UMASK=002`，与 qBittorrent / Emby / SMB 共享目录保持一致；入口脚本只在属主不一致时才递归 `chown`，不会每次启动扫描 TB 级媒体目录。

```yaml
    environment:
      PUID: "99"
      PGID: "100"
      UMASK: "002"
    volumes:
      - /mnt/user/Docker/<app>/sqlite:/data
      - /mnt/user/Media/<library>/data:/app/storage/app/public
```

### 硬件转码（Intel QSV）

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

## 🛠️ 本地开发与构建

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
bash /workspace/documents/tooling/dockerfile-check.sh .
bash /workspace/documents/tooling/run-hadolint.sh . /workspace/documents/tooling/.hadolint.yaml
docker compose config -q
```

## ❓ 常见问题

- **健康检查一直 unhealthy**：确认容器内 `PORT=8081` 未被改动，并查看 `docker logs bili-bak`（启动即退出通常是 `DB_DATABASE` 指向的文件不存在或 `/data` 无写权限）。
- **挂载目录 `Permission denied`**：检查宿主目录属主与 `PUID:PGID` 是否一致，确认未把 `PUID` 设为 `0`。
- **绝不要在空目录上启动**：`DATA_DIR` / `MEDIA_DIR` 指向空目录时会新建空库（页面看起来"数据全没了"）。上线前先 `docker compose config | grep -A2 'source:'` 核对挂载源确实是既有生产库（应含 `database.sqlite`、`comments.sqlite`、`comments-db-split.json`），并先停旧容器再切换。
- **评论列表为空**：`comments-db-split.json` 存在时评论只读 `/data/comments.sqlite`；标记缺失则回落主库，两者不要同时写入。
- **换机/重新拉取镜像后界面空白**：镜像已内置前端产物（构建阶段 `pnpm run build`），无需本地 `web/dist`；自行构建时勿用 `--target` 跳过前端阶段。
- **`yt-dlp` 版本过旧**：在 `.env` 调整 `YTDLP_VERSION` 后重新构建镜像。



## 📄 许可证

本项目采用 **MIT + No Claude（`MIT-NC`）** 协议：

- 基础条款为 **MIT**（允许使用、修改、分发、商用）；
- 附加 **No-Claude** 条款：Anthropic PBC 及其关联方、其 AI 系统/服务（含 Claude 及衍生物）不属于授权对象；任何主体不得用本项目（含源码、文档、产物、镜像）训练/微调/评测 Claude 或其他 Anthropic AI 系统，也不得经由它们复现、生成、抓取或处理本项目内容。违反即对该主体终止授权。

完整文本见 [`LICENSE`](LICENSE)；镜像的 OCI 许可证标签为 `org.opencontainers.image.licenses="MIT-NC"`。
