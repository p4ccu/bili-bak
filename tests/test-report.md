# Phase 3 引擎 3（internal/queue）测试报告

- 执行环境：Linux 容器，无 gcc（按任务约定跳过 `-race`）；所有写测试先用 `newQueueEnv` 把 `testdata/database_sample.sqlite` 复制到 `t.TempDir()`，再调用 `storage.DBManager.EnsureOperationalTables` 幂等创建 `go_jobs`/`go_cache`/`go_locks`，绝不触碰生产库或样本库。
- 依赖：仅新增 `internal/queue/` 包；`go.mod` / `go.sum` 未改动（`github.com/robfig/cron/v3` 已由前置 commit 预置，未执行 `go mod tidy` / `go get`）。

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `go vet ./...` | 通过 |
| 构建 | `go build ./...` | 通过 |
| 单元/集成测试（本包） | `go test ./internal/queue/... -count=1` | 通过（71 个用例，连跑 3 次稳定） |
| 其他包回归 | `go test ./internal/... -count=1` | api / config / logger / queue / service / storage 全部 ok |
| 全仓测试 | `go test ./...` | `web` 包 5 个用例失败（`open index.html: file does not exist`：本工作区 `web/dist` 未构建，属既有环境缺口，不在本任务范围，未改动 `web/`） |

- 覆盖要点（对应 `tests/test-points.md` 的 Phase 3 表）：
  - `go_locks` 互斥 / TTL 过期自动接管 / Renew / Release 错误 owner / `RunExclusive` / 锁 key 命名（替代 Redis `locking:*`、`danmaku_downloading:*`、`schedule:*`）。
  - `go_cache` Set/Get/TTL/SetNX/Increment（保留原 TTL、过期重置）/PurgeExpired/JSON；与 Phase 2 `storage.SystemRepo` 的 `stat_videos_size`、`stat_images_size` 双向读写兼容。
  - `go_jobs`：21 种 Job Type 常量与默认 spec、unique_key 去重、延迟 `run_at`、**40 goroutine 并发 `Claim` 无重复抢占**、队列优先级与隔离、Complete/RetryLater/FailFinal/Cancel、`ReclaimStuck`（attempts<max→pending，>=max→failed，locked_at 缺失视为卡死）。
  - Worker Pool：并发不重复执行、队列隔离与入队唤醒、退避重试 3 次后耗尽的有限重试、单任务超时后 Worker 继续工作、panic 恢复、未注册处理器转 failed、优雅停机等待在飞任务、强制停机取消 ctx、启动回收卡死任务。
  - `download_queue` 协调：`video:{part}`/`audio:{id}` 去重与终态复用、NextBatch 优先级排序、MarkRunning/Pending/Done/Failed、`MarkRetryOrFailed`（MAX_RETRIES=3、`[retry N]` 前缀）、stuck 600s 回收、7 天历史清理（failed 保留）。
  - 调度：7 频率 → Cron 精确映射、`TimeToCron` 合法/非法值、18 项任务注册表键序与默认值、`withoutOverlapping` 与任务闸门、非法 frequency/time/非对象 JSON 回落；`Reload` 热重载不产生重复条目（含 `robfig/cron` 内部条目数断言）、禁用任务跳过、闸门开关、并发只跑一次、`NextRun` 锁定 Asia/Shanghai、轮询兜底 reload、Start/Shutdown。
  - 通知：`httptest` 校验 Telegram `/bot{token}/sendMessage` 表单与 parse_mode、成功/HTTP 500/ok=false/禁用跳过、**传输错误与日志均不带 token（脱敏为 `[REDACTED]`）**；本地假 SMTP 服务器验证 `SendNow` 真实投递（MAIL FROM/RCPT TO/Subject/UTF-8 base64 正文）、`Queue` 未配置跳过与已配置入队 `send_mail`（mail 队列、3 次尝试）、`mail` 队列 Worker 端到端消费。

- 跳过项：`-race`（当前容器无 gcc，按任务约定跳过）。
- 剩余风险：Telegram/SMTP 测试使用本地 `httptest`/假 SMTP，未连接真实 Telegram/SMTP/B 站；`mail` 的 TLS(ssl/starttls) 路径未做真机握手验证（仅明文路径端到端覆盖）；Cron 触发仅验证 `NextRun` 与手工 `RunTask` 链路，未等待真实到点触发（每分钟任务需等 1 分钟，测试以 `RunTask` + 轮询兜底覆盖）。


# Phase 2 测试报告

- 执行环境：Linux 容器，无 gcc（跳过 `-race`）；所有写入测试先复制 `testdata/database_sample.sqlite` / `comments_sample.sqlite` / `comments-db-split.json` 到 `t.TempDir()`。

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `go vet ./...` | 通过 |
| 构建 | `CGO_ENABLED=0 GOOS=linux go build -o bin/bili-bak ./cmd/server` | 通过（18M） |
| 全量测试 | `go test ./...` | 全部通过：api/config/logger/service/storage/web 均 ok |

- 补充验证：`TestSystemInfoColdCacheNonBlockingAndSingleBackgroundScan` 验证冷缓存并发请求均 <100ms、后台仅触发一次扫盘（CAS 防重入）、缓存 TTL 约 1h、ctx 取消时中止且不写脏缓存。
- 跳过项：`-race`（当前容器无 gcc，按任务约定跳过）。
- 剩余风险：Cookie 有效性校验与 Telegram/邮件发送依赖外部网络/SMTP，测试使用无效 Cookie 文本与本地 httptest 假服务，未连接真实 B 站/Telegram/SMTP。

# Phase 3.5A 测试报告

- 执行环境：Linux 容器，无 gcc（按约定跳过 `-race`）；所有作业集成测试先把 `testdata/database_sample.sqlite`、`comments_sample.sqlite`、`comments-db-split.json` 复制到 `t.TempDir()`，不触碰样本/生产库。
- 依赖：未修改 `go.mod`；`internal/jobs` 单向依赖 `storage/bilibili/media/queue/config/logger`。

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `go vet ./...` | 通过 |
| 构建 | `CGO_ENABLED=0 GOOS=linux go build -o /tmp/bili-bak-check ./cmd/server` | 通过 |
| 全量测试 | `go test ./... -count=1` | 全部通过（api/bilibili/config/jobs/logger/media/queue/service/storage/web） |

- 覆盖要点（对应 `tests/test-points.md` Phase 3.5A 表）：
  - 21 个核心 Job + 9 个运维辅助 Job 处理器全部注册；18 项 `scheduled_tasks` 全部绑定。
  - fake B 站上游验证收藏夹同步、分 P 拉取、`name_exclude` 入队前过滤、`120min` 修复、`download_queue` pending→running→done 状态机与 fake yt-dlp 落盘/`.hash`。
  - 评论/弹幕三表写入走 `CommentWriteDB()`（拆分标记激活）；`download_comments` / `download_danmaku` 均不写 `videos.comments_updated_at`；弹幕文件 gzip 原子落盘 + legacy 清理 + `danmaku_files` 索引。
  - -404 冻结状态跳变触发 `notify_video_frozen`；412 触发共享熔断器且后续调用不再访问上游。
  - 定时 `comments_download` 统一默认 incremental=20（非 localCount+0）、显式 0 为 limit=null；04 点 `update_fav_videos` 让位全量；设置保存命中 `scheduled_tasks` 触发 `Scheduler.Reload`。
- 跳过项：`-race`（当前容器无 gcc）。
- 剩余风险：真实 yt-dlp/ffmpeg 未在测试容器安装，下载/转码/图片 WebP 转换通过注入 `media.ProcessRunner` 验证调用链与路径/DB 写入；真实 B 站上游、Telegram、SMTP 未连接（使用 httptest 假服务）。

# Phase 3.5B 测试报告

- 执行环境：Linux 容器，无 gcc（按约定跳过 `-race`）；所有写测试均先复制 `testdata/database_sample.sqlite`、`comments_sample.sqlite`、`comments-db-split.json` 到 `t.TempDir()`，不触碰样本/生产库。
- 依赖：未修改 `go.mod`（仅使用标准库 + 既有 modernc sqlite / robfig cron / x/time）。

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `go vet ./...` | 通过 |
| 全量测试 | `go test ./... -count=1` | 全部通过：cmd/server + api/bilibili/cli/config/jobs/logger/media/queue/service/storage/web |
| 静态单二进制构建 | `CGO_ENABLED=0 GOOS=linux go build -o bin/bili-bak ./cmd/server` | 通过（约 21 MB） |
| 子命令清单验收 | `./bin/bili-bak --help` / `./bin/bili-bak list` | 正常输出 29 条子命令清单（exit 0） |

- 覆盖要点（对应 `tests/test-points.md` Phase 3.5B 表）：
  - 29 条 CLI 子命令全部注册（含 2 条 Legacy），`internal/cli.Registry` 支持 `help/--help/list`、别名与统一 `(ctx,args,out)` 契约。
  - `app:transcode-all` 默认 cpu（忽略配置）、显式 auto 读配置/探测、cuda 模式校验拒绝、开关非 on 跳过。
  - split/archive 在临时样本库上完成真实 DDL 复制（剥离 FK）、行数+长度聚合校验、marker 写入、防呆与恢复。
  - Web 维护工具箱（`/api/system/maintenance/run-command`）真实调用 CLI Registry：短命令（calc-stats 等）同步执行写入 go_cache/程序输出入 logger；长命令写入 `go_jobs.run_cli_command`，由 Worker 调用同一 CLI 子命令并将输出实时写入 logger 环形缓冲（SSE 可观察）。
  - `cmd/server` 单二进制双模式：`serve`（HTTP + Worker Pool + 18 项调度 + 冷缓存异步媒体统计）与子命令模式（不绑定端口/不启动 Cron，按退出码退出并关闭双库）。
  - 优雅停机顺序验证：HTTP Shutdown → Scheduler.Shutdown → WorkerPool.Shutdown（超时取消任务 ctx，联动子进程 PGID）→ 后台扫盘等待 → WAL checkpoint → 双库连接池关闭；随机端口起服请求 `/up` 与 `/api/system/info` 后 cancel，干净返回且 goroutine 回落。
  - 修复既有 `comments_reclaim_space` 在单连接评论库上遍历 rows 时内嵌查询导致的死锁（先缓冲候选行再查 emotes）。
- 跳过项：`-race`（当前容器无 gcc）。
- 剩余风险：B 站上游 / SMTP / Telegram 未真实连接（测试只走样本库与本地假服务）；`stats:send` 仅在开关关闭/未上报分支测试，未真实访问 Umami；`-race` 未执行。

# 容器化与发布链路（Dockerfile / compose / build-and-push）测试报告

- 执行环境：Unraid 宿主 Docker 29.8.2 + Compose v5.6.0（工作区在容器内，宿主数据目录不可见）。
- 变更范围：`Dockerfile`、`.dockerignore`、`docker-compose.yml`、`.env`（本地私有）、`.env.example`、`build-and-push.{sh,bat,ps1}`、`.vscode/{tasks,settings}.json`、`.hadolint.yaml`、`scripts/entrypoint.sh`、`README.md`。**未改动任何 Go 源码与生产数据**。

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态与类型 | `go vet ./...` / `go build ./...` | 通过（rc=0，未改代码，仅回归确认） |
| Dockerfile 规范 | `bash /workspace/documents/tooling/dockerfile-check.sh .` | 通过：FAIL 0 / WARN 0 / MANUAL 4（G-02 digest、G-05 uid、G-09 端点、G-19 端口，均为运行时人工项） |
| hadolint | `bash /workspace/documents/tooling/run-hadolint.sh . /workspace/documents/tooling/.hadolint.yaml` | 通过：检查 1 / 通过 1 / 失败 0（hadolint 2.12.0） |
| compose 渲染 | `docker compose config -q` / `--images` | 通过；镜像 `llllalex/bili-bak:1.0.0`；无 `:latest`；无顶层 `version:` |
| compose 生产挂载 | `docker compose config`（读 `.env`） | 挂载源渲染为既有生产双库目录 → `/data`、既有媒体根目录 → `/app/storage/app/public`（绝对路径见本地 `.env`，不落仓库），与现网生产容器挂载一致 |
| 脚本语法 | `bash -n build-and-push.sh` | 通过 |
| JSON 配置 | `python3 -c "json.load(...)"`（tasks/settings） | 通过 |
| 干跑不回写 | `./build-and-push.sh --dry-run` | 通过：输出 `docker build/push` 计划；执行前后 `.env` 的 sha256 一致 |
| 真实构建 | `./build-and-push.sh --no-push --no-bump` | 通过：3 阶段构建成功（web `pnpm 9.15.9` + vite build；Go `CGO_ENABLED=0` 静态二进制；apt 清华源 + `intel-media-va-driver-non-free 23.1.1` + `yt-dlp 2026.12.12`） |
| 镜像内容 | `docker run --rm --entrypoint sh <img> -c 'cat /app/VERSION; yt-dlp --version; ffmpeg -version'` | `/app/VERSION=1.0.0`；`yt-dlp 2026.12.12`；`ffmpeg 5.1.9-0+deb12u1`；`/usr/bin/setpriv`、`/usr/bin/vainfo` 存在；`intel-media-va-driver-non-free`、`libmfx-gen1.2`、`libva2` 已装 |
| 降权入口 | `docker run --rm <img> /app/bili-bak --help`（不挂任何宿主卷） | entrypoint 输出 `[entrypoint] 修正目录属主: /data (0:0 -> 1000:1000)` 等两行后降权执行；二进制输出 29 条运维子命令，rc=0 |
| 索引权限 | `git ls-files -s build-and-push.sh scripts/entrypoint.sh` | 均为 `100755` |
| 密钥边界 | `git check-ignore -v .env` / `grep -qxF '.env' .dockerignore` | `.env` 命中 `.gitignore:26`；`.dockerignore` 含 `.env`（另有 `.env.*` + `!.env.example`）；`.env` 未被 `git status` 列出 |
| 生产安全 | `docker ps`（只看状态）/ `docker inspect`（只读） | 生产容器（旧版 mybili 及其缓存服务）仍 `Up 4 weeks`，未被重建；测试容器与测试卷已删除，测试端口已释放 |

- 覆盖要点（对应 `tests/test-points.md` 容器化与发布链路表）：
  - Dockerfile 改为 3 阶段（Node 前端 → Go 静态二进制 → Python/ffmpeg/QSV 运行时）：修复旧版 `golang:1.26`、`python:3.12-slim` 未锁 patch、root 运行、无 `APP_VERSION`/OCI LABEL、shell 形式 HEALTHCHECK、`RUN` 内硬编码镜像站（G-15）等问题。
  - 前端产物改为镜像内构建（`pnpm install --frozen-lockfile` + `pnpm run build`），干净检出（`web/dist` 仅 `.gitkeep`）也能产出可用镜像；构建上下文已剔除本地 `web/dist`。
  - QSV 驱动按 `dpkg --print-architecture = amd64` 条件安装，多架构 `buildx` 构建时自动跳过（仍可 CPU 转码）；`TARGETOS/TARGETARCH` 透传给 `go build`。
  - 新增 `scripts/entrypoint.sh`：`umask`、`PUID=0` 拒绝、幂等 `stat -c '%u:%g'` 判断后 `chown -R`、`setpriv --reuid/--regid --clear-groups` 降权（Debian 优先，`su-exec`/`gosu` 兼容兜底），4.25TB 媒体目录避免每次启动全量 chown。
  - `.dockerignore` 补齐受管块并新增 `.env`/`.env.*` 排除（修掉旧版构建上下文会带密钥的隐患），同时移除会挡掉 `scripts/entrypoint.sh` 的 `scripts/` 整目录排除。
  - compose 去硬编码：`image` 用 `${DOCKER_USER}/${IMAGE_NAME}:${VERSION}`（写死 X.Y.Z）、`APP_KEY` 用 `${APP_KEY:?}`、SSO/内网 DNS/端口/路径全部走 `.env`；新增 `security_opt` + `cap_drop: [ALL]` + 最小 `cap_add`、`logging 10m×3`、`healthcheck`、`init: true`、自定义 bridge 网络、`mem_limit: 2g`。
  - 生产值只落在本地 `.env`（git 忽略）：`DATA_DIR`（既有双库目录）、`MEDIA_DIR`（既有媒体根目录）、`HOST_PORT`/`PUID`/`PGID` 取本机生产值，并沿用旧版 mybili 的 `APP_KEY`/`SSO_CLIENT_ID`/`SSO_CLIENT_SECRET`（由运行中的生产容器注入，未打印明文）；该文件曾整体脱敏为占位值，后按用户要求**恢复真实值**（仅本地、已被 `.gitignore`/`.dockerignore` 排除，不入库不入镜像）。
- 跳过项：
  - 未执行 `docker compose up`/`down`（会触碰生产挂载点，按要求禁止）；因此容器内 `/up` 探活与双库读取未在 compose 栈上做端到端验证。
  - 未挂载样本库做容器级 API 冒烟（首次尝试用了宿主不存在的临时路径，Docker 在宿主侧新建空目录导致 `stat /data/database.sqlite` 失败；已放弃该方案，避免任何误挂生产路径风险）。
  - 未执行 `docker push`（无 Tag 授权校验需求，避免污染远端）；多架构 `buildx`、`.bat`/`.ps1` 仅静态校验，未在 Windows 实机运行。
- 剩余风险：
  - QSV 硬件转码未在真实 `/dev/dri` 上跑通（镜像内驱动/oneVPL 已就位，需实机 `vainfo`/`ffmpeg -hwaccel qsv` 复核）。
  - `compose` 默认发布 `host:5151`（生产沿用旧 mybili 端口），与 `docker-compose.yml` 注释中的 `10000+` 私有段默认值不同，属刻意在生产 `.env` 覆盖；仓库通用默认值为 `10090`。
  - 首次 `compose up` 前务必确认 `DATA_DIR`/`MEDIA_DIR` 指向既有生产库（空目录会新建空库），建议先 `docker compose config | grep -A2 'source:'` 核对。


## 本地环境脱敏记录

- 背景：首次生成 `README.md`/`.env.example` 时已用占位值；本地私有 `.env` 曾填入真实 `APP_KEY`/`SSO_CLIENT_ID`/`SSO_CLIENT_SECRET`、个人域名、内网 IP 与生产路径，按要求统一脱敏。
- 处理项：

| 文件 | 脱敏前 | 脱敏后 |
| --- | --- | --- |
| `.env`（本地私有，600） | 真实 `APP_KEY`/`SSO_CLIENT_ID`/`SSO_CLIENT_SECRET`、个人域名 SSO 地址、内网 DNS、个人图床 URL、生产双库/媒体绝对路径、生产端口与 `PUID/PGID` | 全部回落占位值：`CHANGE_ME`、`https://<AUTHENTIK_HOST>/…`、`<PUBLIC_HOST>/<subpath>/…`、`MYBILI_DNS=223.5.5.5`、`UNRAID_ICON=`（空）、`DATA_DIR=./data`、`MEDIA_DIR=./media`、`HOST_PORT=10090`、`PUID/PGID=1000` |
| `scripts/diff_api.py` | 默认 base URL 硬编码内网地址 `<NAS_IP>:1515x` | 改为读环境变量 `PHP_BASE`/`GO_BASE`，兜底 `http://127.0.0.1:15151|15152`（仍支持位置参数） |
| `web/src/lib/url.ts` | 注释示例含个人域名 | 注释示例改 `https://<PUBLIC_HOST>/<subpath>/`（仅注释，未改逻辑） |
| `docs/refactor/api/04_system_tools.md` | issuer / redirect_uri 示例含个人域名 | 示例改 `https://<PUBLIC_HOST>/…` 与 urlencode 形式 `<PUBLIC_HOST>`/`<subpath>` |
| `tests/test-points.md`、`tests/test-report.md` | 记录中出现宿主数据根目录、生产容器名/时间等环境细节 | 改为通用表述（"生产容器""数据目录"） |

- 复核（脱敏后）：
  - 全仓库敏感串扫描（个人域名 / 内网 IP / 生产绝对路径 / 密钥片段）：**0 命中**（排除 `.git`、`node_modules`、`bin`、`dist` 与既有 Go 测试假值 fixtures）。
  - `docker compose config -q` 通过；渲染挂载变为仓库内相对路径 `/workspace/bili-bak/data`、`/workspace/bili-bak/media`，宿主端口 `10090` —— 即脱敏后**默认不再指向生产库**（误操作也不会写到生产目录）。
  - `./build-and-push.sh --dry-run` 现按规范拒绝占位值（`.env 仍是占位值 CHANGE_ME`），需要真实发布前须先填 `DOCKER_USER` 与 `APP_KEY`。
  - `python3 -c "ast.parse(open('scripts/diff_api.py'))"` 通过；`bash -n build-and-push.sh`、tasks/settings JSON、`dockerfile-check.sh`（FAIL 0/WARN 0）保持通过。
  - `vue-tsc -b`：`url.ts` 无错误；`src/pages/VideoView.vue` 有 4 处**改动前即存在**的类型错误（未触及该文件，未修改）。
  - 临时文件（构建日志、hadolint 日志、`.env` 备份、冒烟目录）已删除。
- 恢复方式（如需重新填真实值）：`APP_KEY` 等可从运行中的生产容器 env 读取后写入本地 `.env`（建议用 `docker inspect --format` 重定向到文件，避免回显明文）。
- 后续变更（按用户要求）：
  - 本地 `.env` 已恢复真实生产值（`DOCKER_USER`、`HOST_PORT`、`PUID/PGID`、`DATA_DIR`/`MEDIA_DIR`、`MYBILI_DNS`、`UNRAID_ICON`、`SSO_*` 地址、`APP_KEY`/`SSO_CLIENT_ID`/`SSO_CLIENT_SECRET`），权限 `600`，仍被 `.gitignore` 与 `.dockerignore` 双重排除（`git ls-files .env` 为 0，未进暂存区）；仓库文件（`README.md`、`.env.example`、`docker-compose.yml`、`Dockerfile`）保持脱敏占位值不变。
  - 许可证调整为 **MIT + No Claude（`MIT-NC`）**：`LICENSE` 改为「MIT 正文 + No-Claude 附加条款（禁止 Anthropic 及其 AI 系统使用/训练/摄入本项目，违反即终止授权）」，`Dockerfile` 的 `org.opencontainers.image.licenses` 改为 `"MIT-NC"`，`README.md` 新增「📄 许可证」章节说明。
  - 复核：`dockerfile-check.sh` FAIL 0 / WARN 0（改标签后重跑）、`docker compose config -q` 通过且渲染回生产挂载路径、`./build-and-push.sh --dry-run` 通过且 `.env` 哈希不变。

