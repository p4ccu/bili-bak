<p align="center">
  <img src="docs/images/icon.png" alt="bili-bak" width="96">
</p>

# bili-bak

<p align="left"><a href="README.md">Chinese</a> | English</p>

> Single-binary Go service (with an embedded Vue 3 SPA) for archiving Bilibili favorites and subscriptions: it takes over the legacy mybili dual SQLite databases and terabyte-scale media directory with **zero migration**, covering favorite sync, video/audio download, transcoding, comment/danmaku fetching and Emby hard-link organization, with a desktop + mobile web console.

![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)
![Vue 3](https://img.shields.io/badge/Vue-3-42b883?logo=vue.js&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-WAL-003B57?logo=sqlite&logoColor=white)
![License](https://img.shields.io/badge/License-MIT--NC-lightgrey)
[![CI](https://github.com/p4ccu/bili-bak/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/p4ccu/bili-bak/actions/workflows/ci.yml)

## Features

- **Single-binary delivery**: the Go binary embeds the Vue SPA; no Redis / PHP-FPM / Nginx / Supervisor required. Only `yt-dlp` and `ffmpeg` are invoked externally.
- **Non-destructive dual databases**: `database.sqlite` (main DB, FK ON) and `comments.sqlite` (comments / users / emotes, FK OFF) are routed by the `comments-db-split.json` marker, with separated read/write pools + WAL, fully compatible with the existing terabyte-scale media layout.
- **Complete archive pipeline**: favorite sync, uploader subscriptions, multi-part video/audio download, QSV/NVENC/CPU transcoding, cover and emote WebP processing, comment/danmaku fetching (atomic gzip files), Emby hard-link organization.
- **Resilient downloads**: `yt-dlp` keeps `.part` files for resume; long-running tasks time out and return to the queue to continue resuming (without consuming retry attempts); broken fragments are cleaned automatically on `416/424`; invalid video queue items can be pruned in one click.
- **Desktop + mobile**: full console for home / progress / subscriptions / download queue / scheduled tasks / logs; the mobile video page mirrors the Bilibili style (intro/comments tabs, single-line title, collapsible intro, upcoming playlist, back-to-top rocket), with a dark theme.
- **Operable**: 18 dynamic scheduled tasks (hot reload), 29 maintenance subcommands, `slog` + ring buffer + SSE live logs, Telegram / email notifications.
- **Container friendly**: multi-stage build, non-root execution (`PUID`/`PGID`/`UMASK` privilege drop), `/up` health check, reverse-proxy subpath support and Authentik OIDC.
- **Legacy compatible**: shares `APP_KEY` with legacy mybili, so existing login tickets and media directories keep working.

## Screenshots

> The screenshots are generated from 100% synthetic demo data (placeholder covers + fictional titles, no real favorites or subscriptions), and only illustrate the UI layout. The captured interface is shown in Chinese; the same pages can be switched to English instantly in the app.

| Home - Favorites | Progress - Video Library |
| :---: | :---: |
| [![Home](docs/images/home.webp)](docs/images/home.webp) | [![Progress](docs/images/progress.webp)](docs/images/progress.webp) |
| **Video detail page (desktop two-column)** | **Mobile video detail page (Bilibili style)** |
| [![Video detail](docs/images/video.webp)](docs/images/video.webp) | <a href="docs/images/video-mobile.webp"><img src="docs/images/video-mobile.webp" alt="Mobile video detail" width="270"></a> |

## Quick Start (Docker Compose)

> **Important**: `DATA_DIR` and `MEDIA_DIR` must point to the **existing** dual databases and media directory. Do not start against empty directories, otherwise new empty databases and an empty media directory will be created and the UI will look like "all data is gone". Stop the old container first and verify that the mounted sources contain `database.sqlite`, `comments.sqlite` and `comments-db-split.json`.

### 1. Prepare `.env`

The repository ships a complete template [`.env.example`](.env.example) (**only `.env.example` may be committed; never commit `.env`**). The minimal configuration is:

```dotenv
APP_KEY=CHANGE_ME              # Required: keep the same APP_KEY as legacy mybili
DATA_DIR=./data                # Required: directory with existing database.sqlite / comments.sqlite
MEDIA_DIR=./media              # Required: existing media directory (videos/ images/ danmaku/ ...)
HOST_PORT=10090                # Optional: host port, default 10090
PUID=1000                      # Use 99 on Unraid / NAS
PGID=1000                      # Use 100 on Unraid / NAS
UMASK=002
```

### 2. Start the service

Create `docker-compose.yml`:

```yaml
services:
  bili-bak:
    image: llllalex/bili-bak:1.1.0     # Or ghcr.io/p4ccu/bili-bak:1.1.0 / your own ${DOCKER_USER}/${IMAGE_NAME}:${VERSION}
    container_name: bili-bak
    restart: unless-stopped
    ports:
      - "${HOST_PORT:-10090}:8081"     # The container port is fixed at 8081, do not change
    environment:
      TZ: Asia/Shanghai
      PUID: "${PUID:-1000}"
      PGID: "${PGID:-1000}"
      UMASK: "002"
      APP_KEY: "${APP_KEY:?Set APP_KEY in .env}"
      DB_DATABASE: "/data/database.sqlite"
    volumes:
      - "${DATA_DIR:?Set DATA_DIR in .env}:/data"
      - "${MEDIA_DIR:?Set MEDIA_DIR in .env}:/app/storage/app/public"
```

```bash
docker compose up -d
```

After startup, open `http://<NAS_IP>:${HOST_PORT}` (default `http://<NAS_IP>:10090`); `GET /up` returning `200` means the service is ready.

- The bundled [`docker-compose.yml`](docker-compose.yml) is equivalent to the minimal example above and additionally includes `/dev/dri` mapping, health check, log rotation, `cap_drop`, memory limits and Unraid labels.
- To build the image from source: `cp .env.example .env` (fill in `DOCKER_USER`, etc.), then run `docker compose up -d --build`, or use `./build-and-push.sh` to build and push.

#### Official Images (GHCR / Docker Hub)

Release versions are published to GHCR and Docker Hub with matching tags: `1.1.0` (full version), `1.1` (minor), and `latest` (latest stable), without a `v` prefix:

```bash
# GitHub Container Registry
docker pull ghcr.io/p4ccu/bili-bak:1.1.0
# Docker Hub
docker pull llllalex/bili-bak:1.1.0
# Minor alias
docker pull ghcr.io/p4ccu/bili-bak:1.1
docker pull llllalex/bili-bak:1.1
# Or latest
docker pull ghcr.io/p4ccu/bili-bak:latest
docker pull llllalex/bili-bak:latest
```

See [`CHANGELOG.md`](CHANGELOG.md) for the full change history.


## Configuration

### Environment Variables

#### Runtime & Permissions

| Variable | Default | Required | Description |
| --- | --- | --- | --- |
| `TZ` | `Asia/Shanghai` | No | Container timezone (already set in image / Compose) |
| `PUID` | `1000` | No | Process UID; recommended `99` on Unraid/NAS, `0` is forbidden |
| `PGID` | `1000` | No | Process GID; recommended `100` on Unraid/NAS |
| `UMASK` | `002` | No | File mode mask for new files (directories `775` / files `664`) |
| `CHOWN_MEDIA` | `false` | No | Media ownership fix mode: `false` fixes only the top level + 7 first-level subdirectories (keeps 4.25TB startup fast); `true` runs recursive `chown -R`, use only for the first full migration |
| `PORT` | `8081` | No | In-container listen port (`EXPOSE 8081`, bound by health check/Compose, **do not change**) |
| `APP_TIMEZONE` | `Asia/Shanghai` | No | Business timezone (scheduled tasks and time formatting) |
| `APP_VERSION` | `dev` (injected at build) | No | Image version; the release script injects it via `--build-arg APP_VERSION` and writes it to `/app/VERSION` |
| `LIBVA_DRIVER_NAME` | `iHD` | No | Intel QSV driver name (iGPU transcoding) |
| `BILIBILI_SETTING_READ_ONLY` | empty | No | Setting `1`/`true` makes settings endpoints read-only (maintenance protection; not passed by default in Compose, add it to `environment` if needed) |

#### Storage & Databases

| Variable | Default | Required | Description |
| --- | --- | --- | --- |
| `DB_DATABASE` | `database/database.sqlite` | No (always set in production) | Main DB path; fixed to `/data/database.sqlite` in the container |
| `COMMENTS_DB_DATABASE` | `comments.sqlite` next to main DB | No | Comments DB path (effective when `COMMENTS_DB_MARKER` exists) |
| `COMMENTS_DB_MARKER` | `comments-db-split.json` next to main DB | No | Split marker; routing depends **only on file existence**, falls back to the main DB when absent |
| `STORAGE_APP_PATH` | `storage/app` | No | App storage root; fixed to `/app/storage/app` in the container (contains yt-dlp temp cookie and cache) |
| `STORAGE_PUBLIC_PATH` | `${STORAGE_APP_PATH}/public` | No | Media root; fixed to `/app/storage/app/public` in the container |
| `DANMAKU_PATH` | `${STORAGE_PUBLIC_PATH}/danmaku` | No | Danmaku gzip file directory |
| `HUMAN_READABLE_DIR` | `${STORAGE_PUBLIC_PATH}/medias` | No | Emby hard-link output directory (hard links only, no NFO) |
| `API_KEY_FILE` | `api-key.txt` next to main DB | No | API key file; `/data/api-key.txt` in the container |
| `COOKIE_PUSH_KEY_FILE` | `cookie-push-key.txt` next to main DB | No | AES-256-GCM key file for cookie auto push; `/data/cookie-push-key.txt` in the container, also configurable on the Cookie page |

#### Login, Security & Integrations

| Variable | Default | Required | Description |
| --- | --- | --- | --- |
| `APP_KEY` | none | Yes | HMAC-SHA256 key for `sso_ticket`; must match legacy mybili |
| `APP_WEBSITE_ID` | empty | No | Umami website ID (script is injected only when set and analytics is enabled) |
| `SSO_ENABLED` | `false` | No | Enable Authentik OIDC login gate |
| `SSO_ISSUER` | empty | No | Authentik Provider issuer (with trailing `/`) |
| `SSO_CLIENT_ID` / `SSO_CLIENT_SECRET` | empty | No | Authentik app credentials (required when SSO is enabled; `SSO_CLIENT_SECRET` is sensitive) |
| `SSO_REDIRECT_URI` | empty | No | Callback URL (e.g. `https://<PUBLIC_HOST>/<subpath>/auth/sso/callback`); the subpath prefix is derived by stripping `/auth/sso/callback` |
| `SSO_POST_LOGOUT_REDIRECT_URI` | empty | No | Post-logout redirect URL |
| `SSO_SCOPE` | `openid profile email` | No | OIDC scope |
| `SSO_TICKET_TTL_HOURS` | `24` | No | Login ticket lifetime (hours) |
| `SSO_BASE_PATH` | empty | No | Overrides the subpath prefix derived from the callback URL; forced empty when both SSO and password login are disabled |
| `SSO_LOCAL_PASSWORD_FILE` | `sso-local-password.txt` next to main DB | No | Hidden local login password file; `/data/sso-local-password.txt` in the container |
| `PASSWORD_LOGIN_ENABLED` | `false` | No | Enable password login gate |
| `PASSWORD_LOGIN_FILE` | `password-login.txt` next to main DB | No | Password file path; `/data/password-login.txt` in the container |
| `PASSWORD_LOGIN_TTL_HOURS` | `24` | No | Login validity period (hours) |
| `PASSWORD_LOGIN_BASE_PATH` | empty | No | Password login subpath prefix |

#### Compose / `.env` Variables

`.env` drives both `docker compose` and the build/release scripts (full template in [`.env.example`](.env.example)); besides the runtime variables above, the commonly used ones are:

| Variable | Default | Required | Description |
| --- | --- | --- | --- |
| `DOCKER_USER` | `CHANGE_ME` | Yes (build/release) | Docker Hub user or organization; the repository `docker-compose.yml` uses it to compose the image name |
| `IMAGE_NAME` | `bili-bak` | No | Image name |
| `VERSION` | `1.1.0` | No | Version number, always `X.Y.Z`; the release script bumps patch by +1 |
| `HOST_PORT` | `10090` | No | Host listen port, mapped to container `8081` |
| `DATA_DIR` | `./data` | Yes (change in production) | Host directory for databases/keys, mounted to `/data` |
| `MEDIA_DIR` | `./media` | Yes (change in production) | Host media directory, mounted to `/app/storage/app/public` |
| `MYBILI_DNS` | `223.5.5.5` | No | Compose container DNS |
| `UNRAID_ICON` | GitHub repository icon URL | No | Unraid Docker icon URL |
| `APT_MIRROR` / `PIP_INDEX_URL` / `NPM_REGISTRY` / `GOPROXY` / `YTDLP_VERSION` | see `.env.example` | No | Build-time mirrors and yt-dlp version (empty mirrors fall back to official sources; yt-dlp version is pinned) |

### Persistent Directories

| Container path | Purpose | Notes |
| --- | --- | --- |
| `/data` | `database.sqlite`, `comments.sqlite`, `comments-db-split.json`, `api-key.txt`, `cookie-push-key.txt`, `password-login.txt`, `sso-local-password.txt` | Must be persisted, SSD recommended |
| `/app/storage/app/public` | Media root: `videos/`, `images/`, `avatars/`, `comments/`, `emotes/`, `danmaku/`, `medias/` | Existing media layout is immutable; mount the existing directory directly |

### Ports & Health Check

- **Service port**: the container listens on `8081` (`EXPOSE 8081`); the host defaults to `10090` (10000+ private range).
- **Health check**: `GET /up` (30s interval, 5s timeout, 3 consecutive failures mark unhealthy).
- **Static media**: `/storage/*` requires no login and supports HTTP `Range` seeking.
- **Image build args** (`docker compose build.args` / `--build-arg`): `APT_MIRROR`, `PIP_INDEX_URL`, `NPM_REGISTRY`, `GOPROXY`, `YTDLP_VERSION`, `VCS_REF`; empty values fall back to official sources.


## Multi-task Progress & Download Queue

The web console provides full task observability and maintenance entry points (switch between Chinese and English instantly, no page reload required):

| Page | Path | Capabilities |
| --- | --- | --- |
| Progress | `/progress` | Download coverage of the favorite library, valid/invalid/frozen filters, title search (`Ctrl+F`, `F3`/`Shift+F3`); video cards overlay live download progress and speed (polling active downloads), back-to-top support |
| Download Queue | `/download-queue` | Split view for video downloads and background jobs: video/danmaku/comments/cover/transcode; status filters (active / completed / failed / all), priority up/down, cancel, requeue, incremental "load more"; one-click "clear invalid video queue" (`download-diagnose --prune-invalid`) |
| Scheduled Tasks | `/scheduled-tasks` | Enabled state, current progress, next run time, elapsed time and last failure of the 18 scheduled tasks; 3s auto refresh, sort by next run / high frequency |
| Video Management | `/videos` | Filter by favorite, valid/invalid/frozen, cache status, multi-part status; sort by views/danmaku/duration/publish time/favorite time; batch delete |
| Logs | `/logs` | Live logs (ring buffer + SSE), Go queue backlog probe (first 500 sampled rows of `go_jobs`), advanced operations toolbox (29 subcommands covering favorite sync, cover repair, transcode, comment/danmaku maintenance and more) |
| Cookie | `/cookie` | Cookie file status, format/content check, login validity check (including Bilibili risk-control pause notice), manual upload or encrypted userscript push |

> Queue concurrency, retries, timeouts and resume are driven by the internal Worker Pool; the pages are for observation and triggering only. Configuration changes are hot-reloaded by the scheduler within about 1 minute.

## Cookie Sync (Encrypted Userscript Push)

Besides uploading `cookie.txt` on the Cookie page, a Tampermonkey userscript can read Bilibili cookies in the browser and push them to bili-bak encrypted:

1. **Configure a push key**: on `/cookie` or in the "Cookie Sync" group of Settings, click "Generate Random", or enter a custom key of at least 16 characters (stored on the server at `/data/cookie-push-key.txt` with mode `0600`; the path can also be set via `COOKIE_PUSH_KEY_FILE`).
2. **Install the userscript**: click "Install Userscript" on `/cookie`; the script URL is `/userscript/bili-bak-cookie-sync.user.js`.
3. **Allow HttpOnly cookies**: Tampermonkey Settings -> Security -> "Allow scripts to access cookies" must be "All cookies (including HttpOnly)" (`SESSDATA` is an HttpOnly cookie).
4. **Configure the push URL**: copy the full push URL shown on the page (`https://<PUBLIC_HOST>[/<subpath>]/api/cookie/push`) and configure the push URL and push key separately in the userscript menu (the script sends the URL as-is and never appends a path).
5. **Push and verify**: the script auto-pushes when cookies change; payloads are encrypted with AES-256-GCM using the current key (SHA-256 derived) with timestamp and random nonce replay protection; the server decrypts and verifies the payload before updating the cookie, and triggers a favorite sync when valid.


## Advanced Deployment (Optional)

### Unraid / NAS Permission Alignment

The image defaults to `PUID=1000`, `PGID=1000`, `UMASK=002`. On Unraid, override them in Compose to `PUID=99`, `PGID=100`, `UMASK=002` to stay consistent with qBittorrent / Emby / SMB shared directories.

The ownership fix policy of the entrypoint script (`scripts/entrypoint.sh`) is **layered**, so it never scans the 4.25 TB media directory on every start:

| Path | Behavior |
| --- | --- |
| `/data` | Precise fix with `find -maxdepth 2` (repairs legacy `root`/`www-data` owned `.sqlite`, `-wal` and `-shm` files left by the old PHP deployment in milliseconds); falls back to `chown -R` only on failure |
| `/app/storage/app`, `/app/storage/app/.cache` | Non-recursive fix only (so `yt-dlp` can write the temporary `cookie.txt` and cache); **never** `chown -R` (it would walk into `public/`) |
| `/app/storage/app/public` | By default only the top level + 7 first-level subdirectories (`videos`/`images`/`avatars`/`comments`/`emotes`/`danmaku`/`medias`) are fixed; recursive only when `CHOWN_MEDIA=true` |

`HOME` and `XDG_CACHE_HOME` are forced to `/app/storage/app` (after dropping privileges, `/root` is `0700 root:root` and unreadable).

```yaml
    environment:
      PUID: "99"
      PGID: "100"
      UMASK: "002"
      CHOWN_MEDIA: "false"      # Set to true only for the first full migration / when ownership is a mess (recursive chown, slow)
    volumes:
      - /mnt/user/Docker/<app>/sqlite:/data
      - /mnt/user/Media/<library>/data:/app/storage/app/public
```

### Hardware Transcoding (Intel QSV)

The runtime image is based on **Debian 13 Trixie** (`python:3.12.16-slim-trixie` + `ffmpeg 7.x`): only Trixie's ffmpeg is compatible with the oneVPL runtime `libmfx-gen1.2` (Bookworm's ffmpeg 5.1 links the old `libmfx1`, so `h264_qsv` initialization fails). `intel-media-va-driver-non-free` comes from the `non-free` component; the build enables `contrib non-free non-free-firmware` unconditionally (works with official sources as well when `APT_MIRROR` is empty).

After dropping privileges, the process needs access to `/dev/dri/renderD*`: the entrypoint script automatically collects render node GIDs with `stat -c '%g'` and starts the process with `setpriv --groups=<gid...>`, so **no manual `group_add` is needed**. If `Permission denied` still appears when starting as non-root, make sure Compose `PUID`/`PGID` are not root and the device is mounted.

```yaml
    devices:
      - /dev/dri:/dev/dri     # Remove if there is no iGPU; NVENC requires the nvidia runtime mounted separately
    environment:
      LIBVA_DRIVER_NAME: iHD
```

### Reverse Proxy & OIDC

- Subpath deployment (e.g. `/bilibili`): set `SSO_REDIRECT_URI` to `https://<PUBLIC_HOST>/bilibili/auth/sso/callback`; the prefix is derived automatically. When both SSO and password login are disabled, the prefix is forced to empty (root deployment).
- Minimal Nginx example:

```nginx
location /bilibili/ {
    proxy_pass http://<NAS_IP>:10090/;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_http_version 1.1;
    proxy_buffering off;      # SSE live log streaming
}
```

## Local Development & Build

```bash
# 1. Run directly (reads database/database.sqlite and storage/app by default)
go run ./cmd/server serve

# 2. Maintenance subcommands (29)
go run ./cmd/server --help

# 3. Standalone frontend dev (Vite proxies to 127.0.0.1:8081)
cd web && pnpm install --frozen-lockfile && pnpm dev

# 4. Tests
go vet ./... && go test ./...

# 5. Image build and push (patch +1 by default, dual tags, .env written back only after a successful push)
cp .env.example .env                 # First time: fill in DOCKER_USER / IMAGE_NAME / APP_KEY
./build-and-push.sh                  # Windows: build-and-push.bat (PowerShell: .ps1)
./build-and-push.sh --no-push        # Build only, no push, no .env write-back
./build-and-push.sh --dry-run        # Print the docker commands only

# 6. Lint and security checks
docker compose config -q
hadolint Dockerfile                  # Optional, requires hadolint installed locally
```

### Maintenance Subcommands Inside the Container (must run via the entrypoint)

The image starts as root and then drops privileges in the entrypoint, so to run the single-binary maintenance subcommands through `docker exec`, you **must go through `/usr/local/bin/entrypoint.sh`** for the privilege drop. Running `docker exec bili-bak /app/bili-bak <subcommand>` directly executes as `root` and produces `root:root` owned files (breaking SMB / qBittorrent permissions and causing `readonly database` errors on the files under `/data` again).

```bash
# Correct: privilege drop via the entrypoint (automatically sets PUID/PGID, UMASK, /dev/dri supplementary groups and HOME)
docker exec -it bili-bak /usr/local/bin/entrypoint.sh /app/bili-bak <subcommand>

# Examples: list all maintenance subcommands / split DB status / rebuild Emby hard links
docker exec -it bili-bak /usr/local/bin/entrypoint.sh /app/bili-bak --help
docker exec -it bili-bak /usr/local/bin/entrypoint.sh /app/bili-bak split-comments-db --status
docker exec -it bili-bak /usr/local/bin/entrypoint.sh /app/bili-bak make-human-readable-names

# Forbidden: running as root directly (produces root:root owned files)
# docker exec -it bili-bak /app/bili-bak <subcommand>
```

> The entrypoint only fixes ownership when started as root; in the `docker exec` case it still fixes directory ownership first and then `exec`s with dropped privileges, so it remains safe. If the container itself already runs as non-root (Compose `user:`), the entrypoint passes through directly without `chown`.

### Backup & Migration

- Sources of truth: `/data` (dual SQLite databases + split marker + key files) and `/app/storage/app/public` (media root).
- Both databases use WAL mode: stop the container before backup, or run `PRAGMA wal_checkpoint(TRUNCATE)` first and keep `-wal`/`-shm` together; do not copy only a single `.sqlite` file while ignoring WAL.
- `medias/` is the **hard-link** directory of Emby-readable names and takes no extra space; when migrating, only back up the original media directories such as `videos/` and `images/`, then rebuild with `app:make-human-readable-names`.
- Cross-machine migration only needs to keep `APP_KEY` to preserve old `sso_ticket` logins and media path compatibility.

## FAQ

- **Health check stays unhealthy**: make sure `PORT=8081` is unchanged inside the container (the image `HEALTHCHECK` builds `http://127.0.0.1:<PORT>/up` from `${PORT}`, while the compose probe targets `8081`), and check `docker logs bili-bak` (exiting immediately at startup usually means the `DB_DATABASE` file is missing or `/data` is not writable).
- **Mounted directory `Permission denied`**: check that the host directory owner matches `PUID:PGID`, and make sure `PUID` is not set to `0`.
- **SQLite `attempt to write a readonly database` (legacy PHP migration)**: the old container's `.sqlite`, `-wal` and `-shm` files were owned by `root`/`www-data`; the entrypoint already fixes them layer by layer with `find /data -maxdepth 2` at startup. If the error persists, confirm `/data` is not mounted `:ro`, or run one full ownership correction on the data/media directories.
- **`yt-dlp` reports cache / temp file not writable**: the container `HOME` and `XDG_CACHE_HOME` are fixed to `/app/storage/app` and `/app/storage/app/.cache` (`/root` is unreadable after privilege drop); if you overrode `HOME`, change it back.
- **QSV transcoding `Permission denied`**: confirm `/dev/dri` is mounted and `LIBVA_DRIVER_NAME=iHD`; the entrypoint automatically adds the GIDs of `renderD*`/`card*` to the supplementary groups, so manual `group_add` is unnecessary.
- **Slow startup with large media**: the default `CHOWN_MEDIA=false` only fixes the top level + 7 first-level subdirectories; do not leave it `true` permanently (recursive `chown` walks 4.25 TB).
- **Never start against empty directories**: pointing `DATA_DIR` / `MEDIA_DIR` at empty directories creates empty databases (the UI looks like "all data is gone"). Before going live, verify the mount sources with `docker compose config | grep -A2 'source:'` (they should contain `database.sqlite`, `comments.sqlite`, `comments-db-split.json`) and stop the old container first.
- **Comment list is empty**: when `comments-db-split.json` exists, comments are read only from `/data/comments.sqlite`; when the marker is missing it falls back to the main DB. Never write to both at the same time.
- **Blank UI after switching machines / pulling the image again**: the image already embeds the frontend build (`pnpm run build` during the build stage), so no local `web/dist` is required; when building yourself, do not use `--target` to skip the frontend stage.
- **`yt-dlp` version too old**: adjust `YTDLP_VERSION` in `.env` and rebuild the image.



## License

This project uses the **MIT + No Claude (`MIT-NC`)** license:

- The base terms are **MIT** (use, modification, distribution and commercial use are allowed);
- An additional **No-Claude** clause applies: Anthropic PBC and its affiliates, and their AI systems/services (including Claude and derivatives) are not licensed users; no entity may use this project (including source code, documentation, artifacts and images) to train, fine-tune or evaluate Claude or other Anthropic AI systems, nor to reproduce, generate, scrape or process this project's content through them. Any violation terminates the license for that entity.

The full text is in [`LICENSE`](LICENSE); the `web/` frontend evolved from the original MIT upstream project `mybili` and retains its MIT license attribution, see [`NOTICE`](NOTICE). The OCI license label of the image is `org.opencontainers.image.licenses="LicenseRef-MITNC-1.0"` (the standard SPDX reference form for custom licenses; `MIT-NC` is not an SPDX identifier).





