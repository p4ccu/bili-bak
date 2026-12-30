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
| Dockerfile 规范 | `Dockerfile 静态规范核验脚本` | 通过：FAIL 0 / WARN 0 / MANUAL 4（G-02 digest、G-05 uid、G-09 端点、G-19 端口，均为运行时人工项） |
| hadolint | `hadolint --config .hadolint.yaml Dockerfile` | 通过：检查 1 / 通过 1 / 失败 0（hadolint 2.12.0） |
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


# 生产容器构建与降权启动修复（Trixie 底座 / QSV / 属主修正 / 4.25TB 媒体）测试报告

- 变更范围：`Dockerfile`、`scripts/entrypoint.sh`、`docker-compose.yml`、`.env.example`、`README.md`（+ 本文档与 `tests/test-points.md`）。**未改动 `cmd/`、`internal/`、`web/` 任何源码，未执行 `git commit`**。
- 环境：docker daemon 运行在 Unraid OS 7.4 主机（`/dev/dri` 真实存在：`card0` / `renderD128`，GID 18）；工作区容器无 `/dev/dri`，且 daemon 看不到工作区 `/tmp`，故卷测试统一改用 docker named volume。

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态（脚本） | `sh -n scripts/entrypoint.sh` / `bash -n build-and-push.sh` | 通过 |
| 静态（Dockerfile 规范） | `Dockerfile 静态规范核验脚本` | 通过：FAIL 0 / WARN 0 / MANUAL 4（G-02 digest、G-05 uid、G-09 端点、G-19 端口，均为运行时人工项） |
| hadolint | `hadolint --config .hadolint.yaml Dockerfile` | 通过：检查 1 / 通过 1 / 失败 0 |
| compose | `docker compose config -q` / `--images` / `grep '^version:'` | 通过；镜像 `llllalex/bili-bak:1.0.0`；无 `:latest`；无顶层 `version:`；渲染出 `CHOWN_MEDIA: "false"` 与生产 `PUID/PGID` |
| 脚本与 JSON | `python3 -c json.load`（tasks/settings）、`./build-and-push.sh --dry-run` | 通过；dry-run 前后 `.env` 的 `sha256sum` 一致（未回写版本） |
| 真实构建（国内源） | `docker build -t bili-bak:local .` | 通过（rc=0）；`ffmpeg 7:7.1.6-0+deb13u1`、`intel-media-va-driver-non-free 25.2.3+ds1-1`、`libmfx-gen1.2 25.1.4-1`、`yt-dlp 2026.12.12` 均装成 |
| 真实构建（官方源） | `docker build --build-arg APT_MIRROR='' -t bili-bak:trixie-official .` | 通过（rc=0）；`debian.sources` 为 `URIs: http://deb.debian.org/debian` + `Components: main contrib non-free non-free-firmware`，同样装上 `intel-media-va-driver-non-free` / `libmfx-gen1.2` / `ffmpeg 7.1.6` |
| 镜像运行时 | `docker run --rm --entrypoint sh <img> -c 'cat /etc/os-release; ffmpeg -version; yt-dlp --version; dpkg -l; ls -ld /app/storage/app/.cache; echo $HOME $XDG_CACHE_HOME'` | `Debian GNU/Linux 13 (trixie)`；`ffmpeg version 7.1.6-0+deb13u1`；`yt-dlp 2026.12.12`；`HOME=/app/storage/app`、`XDG_CACHE_HOME=/app/storage/app/.cache`；`.cache` 已预建 |
| 镜像元数据 | `docker inspect`（Healthcheck / Labels） | `Test: CMD-SHELL curl -fsS "http://127.0.0.1:${PORT}/up" >/dev/null || exit 1`（shell 形式，保留 `${PORT}` 展开）；`org.opencontainers.image.licenses=LicenseRef-MITNC-1.0` |
| HEALTHCHECK 端口展开 | 容器内 `python3 -m http.server 9999` 提供 `/up` 且 `-e PORT=9999` | `docker inspect .State.Health.Status` = `healthy`（证明按 `${PORT}` 而非写死 8081 探活） |
| 降权身份（模拟 Unraid） | `docker run --device /dev/dri -e PUID=99 -e PGID=100 <img> sh -c id` | `[entrypoint] 降权启动: uid=99 gid=100 groups=18（/dev/dri 附加组）`；`uid=99 gid=100(users) groups=100(users),18` |
| 附加组边界 | 无 `/dev/dri` → `groups=100(users)`（`--clear-groups`）；节点 GID 与 `PGID` 相同 → 走 `--clear-groups`；多节点同 GID → 去重（`groups=281` 仅一次） | 全部符合预期（`--groups` 与 `--clear-groups` 互斥） |
| yt-dlp 可写性 | `-e PUID=99 -e PGID=100 <img> sh -c 'echo x > $HOME/cookie.txt; rm ...; touch $XDG_CACHE_HOME/probe; touch /root/probe'` | `cookie.txt` 写入/删除成功（`99:100`）、`.cache/probe` 创建成功、`/root` 不可写（`ROOT_NOT_WRITABLE`） |
| /data 属主修正 | named volume 预置 `database.sqlite`(0:0)、`database.sqlite-wal`(0:0)、`comments.sqlite`(33:33)、`sub/old.sqlite`(0:33)、符号链接 `link.sqlite` | 启动后全部修正为 `99:100`（符号链接保持原样未被 chown）；毫秒级完成 |
| 非递归边界 | 同一 volume 预置 `public/videos/nested.mp4`(0:0) 与 7 个一级子目录(0:0)；`CHOWN_MEDIA=false` | 顶层 + 7 个一级子目录变为 `99:100`，`videos/nested.mp4` 仍为 `0:0`（未递归） |
| `CHOWN_MEDIA=true` | 同上，`-e CHOWN_MEDIA=true` | 输出 `CHOWN_MEDIA=true：递归修正媒体目录属主`，`videos/nested.mp4` 变为 `99:100` |
| QSV 真机 | `docker run --rm --device /dev/dri -e PUID=99 -e PGID=100 <img> sh -c 'ffmpeg -init_hw_device qsv=hw:/dev/dri/renderD128 ... -c:v h264_qsv -f null -'` | **rc=0**；`libva info: Found init function __vaDriverInit_1_22`、`va_openDriver() returns 0`，`h264_qsv` 编码成功（Bookworm + ffmpeg 5.1 的 libmfx1 不兼容问题已解决） |
| 构建脚本硬编码检查 | `grep -n 'bookworm\|RUNTIME_IMAGE\|APP_DIRS' build-and-push.{sh,ps1,bat} docker-compose.yml .env.example scripts/entrypoint.sh` | 0 命中（底座只在 `Dockerfile` 的 `ARG RUNTIME_IMAGE` 内定义） |
| Go 回归 | `go vet ./...` / `go build ./...` / `go test ./... -count=1` | 全部通过（12 个包全 `ok`，含 `web`；未改 Go 代码） |
| 生产安全 | `docker ps` / 测试容器与 named volume 清理 | 生产容器（portainer/authentik/emby/nginx 等）均保持原状未被重建；`bili-hc-test`、`bilitest-*` 卷与 `trixie-test`/`trixie-official` 镜像已删除 |

- 覆盖要点（对应 `tests/test-points.md` 新增表）：
  - 底座由 `python:3.12.9-slim-bookworm` 切到 `python:3.12.16-slim-trixie`（Debian 13 + ffmpeg 7.1.6），真机 `/dev/dri/renderD128` 上 `h264_qsv` 实测 rc=0。
  - `non-free` 组件放开移到 `if [ -n "${APT_MIRROR}" ]` 之外：国内源与官方源（`APT_MIRROR=''`）两条构建路径都验证能装 `intel-media-va-driver-non-free`。
  - 移除 `APP_DIRS`；新增 `CHOWN_MEDIA=false`、`HOME=/app/storage/app`、`XDG_CACHE_HOME=/app/storage/app/.cache` 并预建 `.cache`；`pip` 在构建期显式 `PIP_CACHE_DIR=/root/.cache/pip` 以免 cache mount 因 HOME 改变而失效。
  - `HEALTHCHECK` 改 shell 形式按 `${PORT}` 探活（实测 `PORT=9999` → healthy）；响应体用 `>/dev/null` 而非 `-o /dev/null`，避免 `dockerfile-check` G-14 把探活误判为外网下载（G-14 要求 `sha256sum -c`）。
  - 入口脚本重写为 POSIX `sh` + `set -eu`：`/data` 用 `find -maxdepth 2 \( ! -uid -o ! -gid \) ! -type l -exec chown {} +`（非零退出才回落 `chown -R`）；`/app/storage/app` 与 `.cache` 仅非递归；媒体根默认只修顶层 + 7 个一级子目录，`CHOWN_MEDIA=true` 才 `chown -R`；`/dev/dri` 节点 GID 去重后经 `setpriv --groups=` 注入，为空才 `--clear-groups`，保留 `su-exec`/`gosu` 兜底。
  - `docker-compose.yml` / `.env.example` 增补 `CHOWN_MEDIA`（默认 `false`）与 Unraid `PUID=99`/`PGID=100` 说明；`README.md` 增补分层属主策略表、Trixie/QSV 说明、**经入口脚本降权执行 `docker exec` 运维子命令** 的规范、`readonly database` / `yt-dlp` 缓存 / QSV 排障条目，并同步许可证标签写法。
- 跳过项：
  - 未在真实 4.25 TB 媒体目录上验证「不卡启动」（无法触碰生产数据）；改为 named volume 上验证「非递归不触碰深层文件」+ 代码路径核对。
  - 未执行 `docker compose up`（不触碰生产挂载点）；容器内 `/up` 与双库端到端未在 compose 栈验证。
  - 未执行 `git commit`（按任务要求）。
- 剩余风险：
  - `CHOWN_MEDIA=true` 的 `chown -R` 在 4.25 TB 目录上耗时可能数十分钟到数小时，仅在首次整体迁移使用；`find /data -maxdepth 2` 在极端挂载异常时会回落 `chown -R /data`（/data 仅双库，体量小）。
  - `docker exec` 直跑二进制（不经入口脚本）仍会以 root 执行，属使用者操作规范问题，已在 README 显式警示。
  - `.env` 中若有人把 `HOME`/`STORAGE_APP_PATH` 改成不可写目录，`yt-dlp` 仍会失败（入口脚本按 `STORAGE_APP_PATH` 推导并修正属主）。

# 运维工具箱参数与 B 站字段容错修复测试报告

- 生产日志依据（只读 `docker logs bili-bak`，未查看/修改生产库与媒体目录）：
  - `queue: 任务最终失败 attempts=1 error=--fav 非法: 非法整数: "9.53972086e+08" / "1.24416686e+08" job_type=run_cli_command`（job 1/2/5）
  - `[UP主管理] 解析UP主视频响应失败: json: cannot unmarshal bool into Go struct field UpArchiveVideo.item.state of type int`（update_subscription 多任务）
  - `[视频管理] 解析视频信息失败: json: cannot unmarshal bool into Go struct field VideoInfo.is_upower_exclusive of type int`（download_comments/pull_video_info）
- 根因：
  1. `LogView.vue` 直接回传 `metadata` 里的数字 `favId`，Go 以 `map[string]any` 解码得到 `float64`，`maintenanceStringParam` 用 `%v` 格式化 → `1.24416686e+08`，CLI `strconv.ParseInt` 拒绝；而 PHP 侧 `json_decode` 整数分支得到 `124416686`。
  2. B 站 `space/archive/cursor` 的 `state`、`web-interface/view` 的 `is_upower_exclusive` 实际会返回 `true/false`，按 `int` 反序列化整包失败。
- 变更范围：`internal/api/{json.go,json_test.go,system_tools_handler.go,system_maintenance_cli_test.go}`、`internal/service/{system_ops_service.go,system_ops_params_test.go}`、`internal/cli/{helpers.go,helpers_test.go,maintenance_test.go}`、`internal/bilibili/{types_flex.go,types_fav.go,types_subscription.go,types_video.go,flex_test.go}`、`tests/*`。**未改动 `web/src/`（前端保持冻结）、`cmd/`、生产库与媒体目录**。

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 格式化 | `gofmt -l internal cmd` | 无输出（全部已格式化） |
| 静态检查 | `go vet ./...` | 通过（修复了自测中 1 处 `Errorf` 动词误用） |
| 构建 | `go build ./...` | 通过 |
| 定向测试 | `go test ./internal/bilibili/... ./internal/cli/... ./internal/service/... ./internal/api/... -count=1` | 4 个包全部 ok |
| 全量测试 | `go test ./... -count=1` | 12 个包全部 ok（cmd/server、api、bilibili、cli、config、jobs、logger、media、queue、service、storage、web） |

- 覆盖要点（对应 `tests/test-points.md` 新增表）：
  - `DecodeJSONBodyUseNumber`（`UseNumber` + 末尾多余 token 拒绝）只用于 `run-command`，其它接口继续走 `DecodeJSONBody`（float64 契约不变）；测试同时断言两者对照结果。
  - `maintenanceStringParam` 对 `float64`/`float32` 整数值输出十进制整数（`124416686`，不再是 `1.24416686e+08`），`json.Number` 保留原文；`maintenanceBoolParam`/`maintenanceIntParam` 补齐 `json.Number` 分支（`0` 仍为假、`0.5` 为真，与 PHP 真值语义一致）。
  - `parseInt64Loose` 兼容 `1.24416686e+08`/`124416686.0` 这类「精确整数」写法（等价 PHP `(int)`），但 `1.5`/`abc`/`1e300`/`NaN`/`Inf` 仍报错，不静默截断/丢精度；错误信息保持 `非法整数: "…"`，`--fav 非法: %w` 包装形态不变。
  - `FlexInt` 兼容整数/浮点/bool/数字字符串/null，非法值仍报错；套用到 `UpArchiveVideo.state`、`VideoInfo.state/is_union_video/is_upower_exclusive` 以及 `FavFolder/FavFolderInfo/ArchiveVideo/SeasonMeta/SeriesMeta/VideoTag` 的 `state` 字段，序列化仍输出整数（线上字段类型不变）。
  - 端到端回归：`sync-target` + 数字 `favId` → `run_cli_command` payload `--fav=124416686`；`app:sync-media --fav=1.24416686e+08` 与历史坏参数 `run_cli_command` 任务均能成功派发 `update_fav_videos`（payload `{"fav":124416686,"page":1}`）。
- 跳过项：未执行 `-race`（沙箱容器无 gcc，与既有各 Phase 约定一致）；未真实调用 B 站接口（用 `httptest` 伪造上游响应复现生产 payload）。
- 剩余风险 / 待办：
  - 生产库中已失败的 `run_cli_command` 记录（job 1/2/5）与失败的 `update_subscription` 记录不会被自动重跑，需在镜像更新后从界面重新触发（`clear-queue` 的 `all` 分支只清 failed 任务，属既有语义）。
  - 其它 B 站字段若也出现 int/bool 混用，可复用 `bilibili.FlexInt` 一类修复；本次只覆盖日志里实际出现与同名字段的 `state` 系列。
  - 本次未构建镜像/未重启生产容器（按任务要求“不要乱动生产环境”）。

# 运维页面改造 + B 站交互排查测试报告

- 生产巡检（**全部只读**：`docker inspect` / `docker logs` / `docker exec ls` / 只读 GET 接口；未写入任何库、未改任何生产文件）：
  - 容器：`llllalex/bili-bak`（`APP_VERSION=1.0.2`），`running` / `healthy`，`PUID=1000 PGID=100`，`SSO_ENABLED=false`/`PASSWORD_LOGIN_ENABLED=false`。
  - Cookie（第 7 项）：`GET /api/cookie/exist` → `{"exist":true}`；`GET /api/cookie/status` → `{"logged":true}` —— **登录态正常**。
  - 队列：`GET /api/system/queue-stats?queue=default` → `queue_total=0`（当前无积压）；`GET /api/download-queue/stat` → `pending=0 running=0 done=103 failed=10`；10 条 failed 的 `created_at` 为 `2026-12-23`（**旧版 PHP 时期遗留**，非本次 Go 部署产生），错误信息为 `yt-dlp` 下载中断。
  - 挂载：`/data`（shfs 1.9T，剩 316G）双库属主 `1000:100`，`comments.sqlite` 4.1GB + `database.sqlite` 3.9GB；媒体根 `59T`（剩 7.3T）；`/dev/dri/{card0,renderD128}` 存在（GID 18）。
  - 日志：`update_subscription` 60 条、`run_cli_command` 3 条、`download_comments` 3 条失败，错误为 `UpArchiveVideo.item.state`/`VideoInfo.is_upower_exclusive` bool 反序列化与 `--fav` 科学计数法（**上一轮修复未部署到生产镜像**，生产仍为 v1.0.2）。
- 本轮新发现并修复的关键缺陷（B 站交互）：
  1. **WBI keys 在 `nav` 返回 `-101` 时被整体丢弃**：B 站 `/x/web-interface/nav` 在未登录/登录态失效时仍返回 `data.wbi_img`，旧版 `WbiSigner` 直接读 data 不判 code；Go 侧 `doJSON` 遇非零业务码直接报错，导致**弹幕（seg.so）、评论（reply/wbi/main）、WBI 分 P 全部失败**。已新增 `doJSONTolerate` + `getNavInfoForWbi`（仅 `-101` 且带 data 时容错，仍触发 Cookie 过期日志/通知；`GetNavInfo`/`GetCurrentUser`/`CheckCookie` 保持严格）。
  2. **合并日志后「清空日志」404 且空文件挡住新日志**：Go 只写环形缓冲不写 `storage/logs/laravel.log`，生产点「清空日志」必然 404；且一旦创建空文件，`/api/system/logs` 会优先返回空文件导致新日志不可见。已改为环形缓冲优先（legacy 文件仅作回退），`ClearLogFile` 对 `laravel` 在无文件时也清空环形缓冲并返回成功（`supervisor` 保持 404）。
- 变更范围：Go 侧 `internal/bilibili/{response.go,api_nav.go,wbi_nav_test.go}`、`internal/service/{system_service.go,system_ops_service.go,log_format_test.go}`、`internal/jobs/{system_jobs.go,system_jobs_test.go}`、`internal/queue/schedule.go`、`internal/api/{system_tools_handler.go,system_tools_ops_test.go}`；Web 侧 `web/index.html`、`web/src/{App.vue,language.ts,pages/About.vue,pages/LogView.vue,pages/ProgressView.vue,pages/SettingsView.vue}`、`web/public/assets/images/{favicon.svg,logo-white.svg,notfound.webp}`、`web/embed_test.go`；文档 `tests/*`。**未改动 `cmd/`，未触碰生产数据/容器**。

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 前端构建 | `cd web && npm run build`（vite 5.4.21） | 通过（rc=0，产出 `dist/assets/index-CnQaE6T7.js` 等，`dist/assets/images/*` 3 个资源已拷贝） |
| 前端类型 | `cd web && npx vue-tsc -b` | 仅剩 `VideoView.vue` 4 处**既有**类型错误（与改动无关，改动文件零错误） |
| 构建产物断言 | `grep -c` 于 `web/dist/assets/index-*.js` | `Laravel 业务`=0、`守护进程`=0、`Horizon 队列`=0、`Mybili`=0、`PHP 版本`=0、`Laravel 版本`=0、`abcdpm/mybili`=0；`Bili-bak`=3、`Go 队列积压探针`=1 |
| 静态检查 | `gofmt -l internal cmd web` / `go vet ./...` | 无输出 / rc=0 |
| 构建 | `go build ./...` | 通过 |
| 全量测试 | `go test ./... -count=1` | **12 个包全部 ok**（含新增 WBI/Cookie/日志/系统信息/静态资源用例） |
| B 站公网只读探针 | 临时测试（匿名、无 Cookie，`LIVE_PROBE=1 go test ./internal/bilibili -run TestLiveProbe2`） | `GetVideoInfo`✓ `GetDanmaku` **1402 条**（首条 `80年代迪厅必放金曲`）、`FetchVideoComments` **20 条**（首条 rpid=3760801399）、`GetVideoParts` 1 个；探针文件已删除 |
| yt-dlp 探针 | `docker run --rm --entrypoint sh bili-bak:local -c 'yt-dlp --version; yt-dlp -f "bestvideo+bestaudio/best" --playlist-items 1 --simulate ... BV1GJ411x7h7'` | `2026.12.12`；解析成功（提示 1080P 高码率需 Cookie；容器内有有效 Cookie） |

- 逐项对应（用户 11 条）：
  1. LogView 去掉「Laravel 业务 / 守护进程」切换按钮，单一日志视图（后端只读一路环形缓冲）。
  2. 「Horizon 队列积压探针 (抽样前 100000 条)」→「Go 队列积压探针 (go_jobs，抽样前 500 条)」（后端实际抽样上限 500）。
  3. 补齐缺失静态资源 `web/public/assets/images/{favicon.svg,logo-white.svg,notfound.webp}`（此前 `public/` 只有 `.gitkeep`，logo 与 favicon 全部 404）。
  4. 关于页系统信息改为 Go 运行时信息（`go_version`/`go_os`/`go_arch`/`num_cpu`/`gomaxprocs` + SQLite 版本），仓库地址改为 `https://github.com/p4ccu/bili-bak`；接口保留旧字段兼容。
  5. 页面品牌 `Mybili/mybili` → `Bili-bak`（标题、导航栏、关于页、邮件默认发件人名）；`ProgressView` 里失效的 `/horizon` 链接改指向 `/logs`。
  6. `UpArchiveVideo.item.state` bool 失败：上一轮已用 `FlexInt` 修复（本轮工作区保持），生产镜像待更新。
  7. Cookie 状态：生产实测 `logged=true`（正常）。
  8. 生产容器巡检结论见上（健康、无积压、失败任务为旧版遗留）。
  9. B 站交互全量排查：发现并修复 WBI `-101` 丢 keys 缺陷（弹幕/评论/分P）；核对 fav/subscription/video/tag/card/audio 等 12 个接口参数与 `rules/01_bilibili_client.md` 一致；yt-dlp 参数模板实测可解析。
  10. 新增测试见 `tests/test-points.md` 对应表；全量回归 12 包通过。
  11. 日志表述：`FormatLogEntry` 去掉 Laravel `production.` 通道前缀；`horizon_snapshot` 文案改为 `jobs: 队列监控快照已记录（go_jobs）`、定时任务描述改为「记录 go_jobs 队列监控快照」；`stats_send` 文案改为「使用统计上报已跳过（未接入外部统计后端）」。
- 跳过项：未执行 `-race`（环境无 gcc，沿用既有约定）；未重建/重启生产容器（未获部署授权，按“谨慎修改生产”处理）；未在 4.25TB 媒体上回归入口脚本（本轮未改 `scripts/entrypoint.sh`）。
- 剩余风险/后续动作：
  - 生产镜像仍为 `1.0.2`，**需重新构建并部署**才会包含本轮 + 上一轮全部修复（bool 字段、`--fav`、WBI、日志/UI）。
  - 生产 `go_jobs` 中已 failed 的任务（`run_cli_command`、`update_subscription`、`download_comments`）与 `download_queue` 的 10 条 2026-12-23 遗留 failed 记录不会自动重跑，需要在界面重试/重新触发。
  - `GetVideoTags` 在业务码非 0 时 Go 仍返回 error（旧版返回 `[]`），会触发任务重试；本轮未改以免影响既有重试语义，如需严格对齐可后续调整。

# 视频/弹幕/评论无法下载排查与修复报告（目标视频 BV17uSnzhEjw）

## 生产只读排查（未修改任何数据/容器）

- 容器：`llllalex/bili-bak`（latest=1.0.3，含上一轮修复）00:29 启动，`healthy`；日志已有新文案（`jobs: 队列监控快照已记录（go_jobs）`）。
- 目标视频：`videos.id=117852963080733`（`BV17uSnzhEjw`），属收藏夹 `953972086 课程/教程`（不在 `fav_exclude` 的 902721586/3898802686 内）。
  - `video_downloaded_num=0`、`video_downloaded_at=NULL`、`comments_updated_at=NULL`。
  - `video_parts` **0 行** → 视频下载与弹幕都以 `video_parts` 为前提，直接无任务可做。
  - `download_queue` 无该视频任何记录（pending/running/done/failed 全无）。
  - `comments.sqlite` 中 `comments where video_id=117852963080733` = **0 行**；`go_jobs` 唯一失败任务 `id=548 job_type=download_comments payload.video_id=117852963080733`（23:50 创建视频时派发，3 次均因 `VideoInfo.is_upower_exclusive` bool 反序列化失败，旧镜像缺陷，已修复但未重试）。
- 对比旧版 PHP 时期同一账号的样本视频（`117858046576434` 等）：video 创建后 ~40-60s 内 `video_parts` 建行，随后 ~40s 内 `download_queue` 入队并完成下载、`danmaku_downloaded_at` 也已写入、评论已抓取（10~13 条）——说明旧版存在事件驱动的「视频保存 → 拉分P → 入队下载/弹幕」链路。
- `go_jobs` 全量分布证明 Go 侧链路缺失：`scan_video_local_file`、`download_danmaku` 历史 0 条；`pull_video_info` 仅 8 条（均来自订阅/统计路径）。
- 附带缺陷：`download_cover_image` 已累计 22,367 条（11,316 唯一 payload，最高同一头像重复 210 次，其中 00 点这一小时 20,896 条）——`syncFavoriteVideoItem` 对每个视频的 UP 头像无条件派发，无 `coverables` 判重，每 10 分钟同步都会放大。
- 其他：`update_subscription` 有一个 seasons 订阅上游返回 `-404 啥都木有`（真实空合集），每次重试 3 次后失败，属既有行为；`default` 队列 pending=1（该订阅），其余队列 0。

## 根因

1. **收藏夹同步不拉分P**：Go `syncFavoriteVideoItem` 只保存 `videos`（+ 封面、仅新视频派发评论），从未像旧版 `VideoUpdated → VideoPartUpdate` 那样派发 `pull_video_info`；订阅路径才会。→ 新收藏视频 `video_parts` 为空。
2. **分P 建好后不派发下载/弹幕**：`handlePullVideoInfo` 与 `updateNoPartsValidVideo` 只 `upsert video_parts`，缺少旧版 `VideoPartUpdated` 事件副作用（`CheckVideoPartFileToDownloadAction` 入队下载、`VideoPartDanmakuDownload` 自动弹幕）。→ 即使每小时 `no_parts_valid` 补了分P，`go_jobs` 里也不会出现下载/弹幕任务。
3. **评论**：仅创建视频时派发一次 `download_comments`；本视频首次派发时被旧镜像的 `VideoInfo.is_upower_exclusive` bool bug 打挂，镜像更新后不会自动补跑（要等每日 03:00 `comments_download`：视频 `comments_updated_at IS NULL`，全库仅 17 条 NULL，03:00 批次（按 NULL 优先、上限 255）会覆盖到它；或手动「全量视频评论下载」）。
4. **UP 头像封面重复派发**（附带）：无 `coverables` 判重导致 2.2 万条冗余任务。

## 修复（Go，未触碰生产数据）

- 新增 `internal/jobs/part_followups.go`：
  - `enqueuePartFollowUps`：按 `video_parts` 现状对每个分P 派发 `scan_video_local_file{download:true}`（未 `video_download_path`）与 `download_danmaku`（`danmaku_download_enabled=on` 且未抓/超过 7 天）；均带 `unique_key` 去重。
  - `upperAvatarCovered`：封面关联判重。
- `internal/jobs/sync_jobs.go`：`syncFavoriteVideoItem` 新增 `pageChanged` 计算；`created || pageChanged`（且 `invalid=0`）派发 `pull_video_info`；UP 头像派发前判重；`handlePullVideoInfo` 建分P后调用 `enqueuePartFollowUps`。
- `internal/jobs/system_jobs.go`：`updateNoPartsValidVideo` 补建分P后调用 `enqueuePartFollowUps`（兜底链路）。
- 新增测试 `internal/jobs/part_followups_test.go`（4 个用例，见 test-points）。

## 验证

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `gofmt -l internal cmd web` / `go vet ./...` | 无输出 / rc=0 |
| 构建 | `go build ./...` | 通过 |
| 定向测试 | `go test ./internal/jobs -run 'PartFollowUps\|SyncFavoriteVideoItemTriggersPartSync\|PullVideoInfoEnqueuesFollowUps\|UpdateNoPartsValidVideoEnqueuesFollowUps' -v` | 4/4 PASS |
| 全量回归 | `go test ./... -count=1` | 12 包全部 ok |

## 后续动作（需部署/人工操作）

- 需重建镜像并更新容器使本轮修复生效（当前生产 1.0.3 不含本轮改动）。
- 部署后：
  - 目标视频：等下一次整点 `no_parts_valid`（每小时）自动建分P并入队下载/弹幕；或立即执行管理命令 `app:update-no-parts-valid-video --id=117852963080733 --force`（会补分P并触发下载与弹幕）。
  - 评论：工具箱点「全量视频评论下载」，或等 03:00 `comments_download`（会选中该视频）。
- 已存在的 22k 条历史 `download_cover_image` 为 done 记录，无 pending 积压；修复后新同步不再重复派发。

# nav 响应字段类型漂移修复测试报告

- 生产报错（v1.0.4，job 24352 download_danmaku / 24355 download_comments）：
  `bilibili: 解析 nav 响应失败: json: cannot unmarshal number 908.2 into Go struct field NavInfo.money of type int64`
  → 登录态下 `nav.money` 为小数，`NavInfo.Money int64` 解析失败导致 WBI keys 不可用，弹幕/评论任务全部重试失败。
- 修复：
  - `NavInfo.Money` 改为 `float64`，`EmailVerified` 改为 `FlexInt`（兼容 0/1 与 bool）；
  - `getNavInfoForWbi` 改为只解析 `wbi_img` 字段，nav 其它字段类型漂移不再拖垮弹幕/评论/分P 的 WBI 签名（严格 `GetNavInfo` 仍会报错，不掩盖真实问题）。
- 验证：`gofmt -l` 无输出；`go vet ./...`、`go build ./...` 通过；新增 2 个回归测试通过；`go test ./... -count=1` 12 包全部 ok。
- 运维提示：需重建镜像部署；若部署时 24352/24355 仍在 pending 重试窗口内，新镜像会直接跑通，否则重新触发「全量视频评论下载 / 全量视频弹幕下载」。`get seasons list ... -404 啥都木有` 为上游空合集（订阅 seasons 数据不存在），与本问题无关。

# Dockerfile 构建缓存优化记录

- 问题：旧 Dockerfile 把「每次发布都会变化」的 `ENV APP_VERSION=${APP_VERSION}` 放在 apt/pip 重层之前，且 apt 与 pip 合并为同一个 532MB RUN；
  因此 `build-and-push.sh` 每次 bump 版本（`--build-arg APP_VERSION`）或改 `YTDLP_VERSION` 都会整层重装 ffmpeg/QSV 依赖（实测 ~68s）。
- 调整：
  - web 阶段：`npm i -g pnpm` 单独成层（只随 PNPM_VERSION 变），依赖装/构建层保持不变；
  - runtime 阶段：apt 层（仅随 `APT_MIRROR` 变，新增 `/var/cache/apt` deb 缓存挂载）与 pip 层（仅随 `YTDLP_VERSION`/`PIP_INDEX_URL` 变）拆开；
  - `APP_VERSION`/`VCS_REF` 的 ARG/ENV/LABEL 全部移到镜像末尾；`COPY --from=build` 业务二进制也移到依赖层之后；
  - 移除 Go 阶段未使用的 `ARG APP_VERSION=dev`；`PIP_INDEX_URL/YTDLP_VERSION` 的 ARG 放在两次 RUN 之间（同时避开 hadolint DL3059）。
- 实测（本地 BuildKit，同一镜像内容/大小仍 666MB）：

| 场景 | 优化前 | 优化后 |
| --- | --- | --- |
| 全缓存重建（no-op） | 7s | **4s** |
| 发版 bump `APP_VERSION` | 整层重建（≈68s 量级） | **6s**（apt/pip 全部 CACHED） |
| 改 `YTDLP_VERSION`/`PIP_INDEX_URL` | **68s**（apt+pip 合并层重跑） | **10s**（仅 pip 层重建） |
| 首次改造后构建 | — | 69s（一次性） |

- 校验：`dockerfile-check.sh` FAIL 0/WARN 0；`run-hadolint.sh` 通过；`docker compose config -q` 通过；镜像内 `APP_VERSION`/`/app/VERSION`、yt-dlp 2026.12.12、ffmpeg 7.1.6、HOME/XDG 与入口降权均正常；`--build-arg APP_VERSION=9.9.9` 产物 `/app/VERSION=9.9.9`。

# 生产日志修复（412 风控 / 头像权限 / 合集 -404 / 视频日志 BV+标题）测试报告

## 生产日志根因

- **412 雪崩**：`app:sync-media --fav-videos --fav=124416686`（单收藏夹 2.8 万条 → 约 720 个 `update_fav_videos` 分页任务）瞬间并发派发，`fav/resource/list` 持续打满触发 HTTP 412；Go 熔断器打开后未持久化 `bilibili:suspend`（`processDownloadQueue` 的 suspend 判断成死代码）、未安排 `bilibili_suspend_resume`，队列任务遇 `CircuitOpenError` 直接消耗 3 次重试后 437 个永久 `failed`（旧版 `BilibiliSuspendService` 会写 Redis suspend 2h + 延迟恢复 Job + 暂停限流 worker）。
- **头像 permission denied**：旧版 PHP 容器遗留的 `avatars/*.jpg` 为 `root:root 0644`；目录虽为 `777 root:root`（可写可 rename），但 Go `os.WriteFile` 直接 `open(O_WRONLY|O_CREAT|O_TRUNC)` 覆盖旧文件被内核拒绝。
- **合集 -404**：订阅 #10（seasons `mid=650825426 list_id=7449808`）上游返回 `code=-404 message=啥都木有`（合集已不存在/为空），每次定时任务重试 3 次后失败并刷错误日志。
- **视频日志缺 BV/标题**：队列 WARN/ERROR 只有 `job_id/job_type`；job 内日志多为 `video_id`/`video_part_id`/`cid`，未带 `bvid`/`title`。该视频（`117852963080733` / `BV17uSnzhEjw`）其实已于 `00:58:18` 入下载队列、`00:59:03` 下载完成（status=done），故默认「待下载+下载中」页签不显示，需切到「已完成」。

## 修复（对齐旧版 `/workspace/mybili` 风控方案 + 只增强，不改数据/接口契约）

- `internal/bilibili`：`BreakerConfig.OnTrip`（锁外回调）；新增 `Config.SuspendUntil` 在 `waitPermission` 中依据持久化 `bilibili:suspend` 拦截出站请求（进程重启后仍遵守 2h 暂停）。
- `internal/queue`：新增 `DeferError/DeferUntil` 与 `JobStore.Defer`（回退 attempts、不消耗重试次数）；Worker 处理 DeferError（记录延后日志）；`Pool.SetLabeler` 为队列日志注入视频字段。
- `internal/jobs`：`NewRiskControlHook`（写 `bilibili:suspend` 值=恢复 Unix 秒/TTL=冷却时长，安排或顺延唯一 `bilibili_suspend_resume` 任务）；`handleBilibiliSuspendResume` 按缓存续延/恢复并触发下载队列；`gateBilibili` 包装全部 B 站依赖 Job（暂停期延后；下载 Job 归还 `download_queue` pending 干净退出）；`deferDownloadOnRisk` 处理 yt-dlp 412；批量收藏夹分页任务按 `FavVideoSyncStagger=1.5s` 错峰派发；seasons/series `-404` 记 WARN 并跳过；`labels.go` 统一查询 `video_id/bvid/title` 并覆盖全部视频相关日志（含 yt-dlp / 转码 / 弹幕存储 / Emby 硬链 / 评论图片/头像/表情）。
- `internal/media`：`WriteFileAtomic`（同目录临时文件 + rename，可替换旧 root 属主只读文件）；图片优化器转换前移除旧 `.webp`；yt-dlp/转码/优化器日志支持透传视频字段。
- `internal/service` / `internal/api`：弹幕存储与视频删除、弹幕/评论/数据刷新入队失败日志补 `video_id/bvid/title`。

## 验证

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `gofmt -l cmd internal web` / `go vet ./...` | 无输出 / rc=0 |
| 构建 | `go build ./...` | 通过 |
| 定向测试 | `go test ./internal/bilibili ./internal/queue ./internal/jobs ./internal/media -run 'OnTrip\|SuspendUntil\|Defer\|Labeler\|RiskControl\|GateBilibili\|Seasons\|DownloadVideo412\|Avatar\|Staggers\|WriteFileAtomic\|StaleTarget' -count=1 -v` | 全部 PASS |
| 全量回归 | `go test ./... -count=1` | 12 包全部 ok |
| Race | `CGO_ENABLED=1 go test -race ...` | 环境无 gcc，无法执行（记录为剩余风险；新增回调/标签器已按锁外回调+mutex 设计并有并发相关单测） |

## 运维后续（需重建镜像部署后生效）

- 重建并推送镜像后更新生产容器（当前 v1.0.5 不含本轮修复；`NavInfo.money` 修复已在 v1.0.5）。
- 部署后旧的 437 条 failed `update_fav_videos` 不会自动补跑；重新同步收藏夹（工具箱「同步该收藏夹」）即可，新的批量任务会错峰执行，遇 412 自动暂停 2h 并在恢复后继续而非 failed。
- 头像/配图/封面此前的 root 属主文件：新写入路径通过 rename 自动替换；无需手工递归 chown（4.25TB 媒体目录不动）。
- 下载队列中该视频已完成：请切换到「已完成」页签查看；当前 `pending/running` 为 0、容器内无 yt-dlp/ffmpeg 进程。


# 进度页标注 / UP 头像 / 存量补偿 / 自动转码 / 设置表单 / 旧队列清理 测试与排查报告

## 生产只读排查结论

- **「好晕，难道是晕碳了吗」灰色封面且不在下载队列**：视频 `117785065693169`（`BV1PUC9zHEYv`）于 `00:30` 在旧镜像（1.0.3）中创建，仅建了 `video_parts`（id 29833），当时版本没有 `enqueuePartFollowUps`，因此既无 `download_queue` 行也无 `download_danmaku`；后续收藏夹同步因 `page` 未变化不再派发 `pull_video_info`。封面文件本身存在（`images/df8e0ab4…webp`）；灰色是进度页对 `video_downloaded_num=0 && audio_downloaded_num=0` 的 `grayscale-image` 样式。全库同类存量仅 **8 个视频**（00:30 批次），已加自动补偿。
- **「11.26 李大霄直播」UP 主头像缺失**：`coverables` 存在 `App\Models\Upper` + `coverable_id=3546762616769022`（=UP 主 mid），封面文件 `images/3f6b9ce7…webp` 也存在；`VideoService.GetVideoDetail` 误用 upper 表自增主键 `u.ID`（11806）查封面，导致 API 返回 `upper.cover_info: null`。已改为 `u.Mid`。
- **自动转码**：`transcode_video_enabled=on`、`transcode_config={auto,26,veryfast}`；目标视频 `117852963080733` 下载于 `00:59:02`，`transcode_video` Job 24354 在 `00:59:26` 产出 `_mobile.mp4`，ffprobe 为 **H.264 High / yuv420p / AAC LC / +faststart**；容器内 `/dev/dri` 映射且业务进程 `Uid=1000 Gid=100 Groups=18`，实测以该身份运行 `ffmpeg -hwaccel qsv -c:v h264_qsv` 成功（`rc=0`）。存量已下载但缺 mobile 的分 P 42 个（多为 12-26 旧数据），可用 `app:transcode-all --hwaccel=auto` 补跑。
- **设置页**：读取线上 `settings` 行与前端 `SettingsView.vue` 绑定逐项核对；9 个开关 + 过滤/合集/定时任务/评论/转码/Telegram/邮件表单结构均可通过校验并回写；唯一小问题为 `size_exclude.custom_size` 未用 `.number`（提交字符串，后端可解析但类型不一致），已改 `v-model.number`。
- **旧 PHP 队列机制**：Go 生产 `go_jobs` 仅出现 `default/fast/slow/transcode/comments`，`bilibili-rate-limit` 队列 0 条；旧 PHP Horizon/Redis 队列已不再是运行依赖。`supervisor-bilibili-rate-limit` 在旧 PHP 中也没有具体 Job，仅服务 suspend Pause/Continue，Go 由共享限流器 + 412 熔断 + suspend 缓存门禁替代。`download_queue` 是共享业务事实表（非队列实现），继续保留。`scheduled-rate-limit:status`、`app:upgrade-redis-to-sqlite` 为无副作用的 Legacy 只读/提示命令，保留作迁移排查用。
- **yt-dlp 依赖**：视频 DASH（bestvideo+bestaudio）仍需处理 B 站 playurl/WBI 签名、登录 Cookie、格式选择、分片重试与 ffmpeg 合并；Go 目前只实现了 API 元数据/弹幕/评论与 audio-sid 直链，替换成本高且易受上游签名变更影响。建议继续保留 yt-dlp（固定版本，已由构建参数管理），仅通过解析其输出提供实时进度（本轮已完成）；若未来要移除，可评估新增 Go 原生 playurl+DASH+ffmpeg mux 通道（保留 yt-dlp 作兜底）。

## 本轮修改

- **进度标注**：`media.DownloadProgressTracker`（内存、无 schema 变更）；`media.ParseYTDLPProgressLine`；`ExecRunner.CommandSpec.OnLine` 流式行回调；`YTDLP` 解析 `[download]` 进度并写入进度表（`TrackKey=video_part_id`）；新接口 `GET /api/progress/downloads`；`ProgressView.vue` 2s 轮询并在灰色封面叠加「待下载」/「下载中 XX% · 速度 · 进度条」（`/api/progress` 原契约不变，`/api/download-queue` 14 键不变）。
- **UP 头像**：`video_service.go` 详情封面查询 `u.ID` → `u.Mid`。
- **存量补偿**：`enqueuePartFollowUpsByVideo`；`updateNoPartsValidVideo` 增加「有分 P 无下载无活动队列」扫描（24h 缓存；`--force` 可绕过）。
- **自动转码/iOS**：ffmpeg 模板增加 `-pix_fmt yuv420p`、`-ac 2`；硬件编码失败清理半成品后回退 CPU 重试；新增自动入队转码断言与回退测试。
- **设置表单**：新增覆盖 9 开关 + 全部嵌套表单与 422 校验的回归测试；`custom_size` 改 `v-model.number`。
- **旧队列清理**：`DefaultQueueConfigs` 移除空闲 `bilibili-rate-limit` Worker 组（保留队列名常量供运维元数据兼容）。
- **前端类型**：修复 `VideoView.vue` 既有 4 处类型错误，`npm run typecheck` 通过。

## 验证

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `gofmt -l cmd internal web` / `go vet ./...` | 无输出 / rc=0 |
| Go 构建 | `go build ./...` | 通过 |
| Go 全量测试 | `go test ./... -count=1` | 12 包全部 ok |
| 前端类型 | `cd web && npm run typecheck` | 通过（0 error） |
| 前端构建 | `cd web && npm run build` | 通过（vite 5.4.21） |

## 部署后建议动作

1. 重建推送镜像并更新容器（当前容器 v1.0.6 不含本轮改动）。
2. 立即补跑存量分 P 视频（好晕等 8 条）：`docker exec -it bili-bak /usr/local/bin/entrypoint.sh /app/bili-bak app:update-no-parts-valid-video --force`；之后它们会进入下载队列，进度页显示「待下载/下载中」。
3. 如历史 42 个已下载缺 mobile 的分 P 需要 iOS 播放：`docker exec -it bili-bak /usr/local/bin/entrypoint.sh /app/bili-bak app:transcode-all --hwaccel=auto`。
4. 刷新视频详情页确认「11.26 李大霄直播」UP 头像恢复（API `upper.cover_info.image_url`）。

# 生产 2 小时监控报告复盘：412 反复触发与恢复雪崩修复

## 2 小时监控/日志结论（2026-12-28 02:28–15:40）

- 自动化脚本 04:28 产出报告：`PASS=2 / WARN=7 / FAIL=1`；FAIL 为下载测试视频 `117845581111128` 停留在 `download_queue=pending`，原因是 04:00:34 再次触发 HTTP 412 并进入 2h suspend，`process_download_queue` 被风控门禁跳过（预期保护，不是下载逻辑失败）。
- 412 时间线：`04:00:34 → 06:01:16 → 08:01:42 → 10:02:08 → 12:02:36 → 14:03:17`，**每 2 小时恢复后约 30–60 秒再次 412**，循环 6 次；`bilibili:suspend` 最近一次写入 `14:03:17`，到期 `16:03:17`。
- 积压规模：`go_jobs` pending 5032→5247，其中 `update_fav_videos` 2766 行仅 56 种 payload（多数为每 10 分钟增量任务反复堆积，单 payload 重复 60+ 次）、`update_subscription` 1544 行仅 23 种、`update_fav_list` 67 行仅 1 种；唯一待办约 950 个（`pull_video_info` 648、`download_comments` 202、fav 页 56、订阅 23、fix_invalid 20、fav_list 1）。
- 根因：
  1. `fix_invalid_fav_videos` 定时任务为每个收藏夹派发 `page=0` 单 Job，handler 对 page=0 调用 `GetFavResourceList(ctx,id,0)` 会**循环拉取该收藏夹全部页**；43 个 Job 并发循环分页，04:00 与全量 552 个 `update_fav_videos` 页任务叠加，34 秒内打爆 `fav/resource/list` 触发 412。
  2. suspend 期间 10 分钟一次的 `update_fav_videos`/`update_subscription` 等定时任务仍继续派发新 Job，12 小时累积 4000+ 重复 pending。
  3. 每次 `bilibili_suspend_resume` 到期先 `Breaker().Reset()` 清空 strikes 并把全部 pending 的 `run_at` 同时到期，恢复瞬间数百请求并发 → 立刻再次 412（冷却永远回到 2h，无法指数退避）。
- v1.0.7 于 15:22 部署后验证：`/api/progress/downloads`=200、视频 `117852963080733` 的 `upper.cover_info.image_url=/storage/images/3f6b9ce7…webp`（UP 头像修复生效）；容器仍遵守 `bilibili:suspend` 至 16:03:17。

## 本轮修复

- **暂停期不派发**：`skipScheduledBilibiliTask` 在 suspend 期间跳过 8 个依赖 B 站 API 的定时任务（`no_parts_valid --force` 保留手动执行）。
- **恢复前去重 + 错峰**：`prepareBilibiliResume` 在恢复 Job 中把重复 pending 置 `cancelled`，并将剩余 B 站任务在 30 分钟内均匀错峰（1.5s–30s，按 `update_fav_list → update_subscription → update_fav_videos → fix_invalid → pull_video_info → download_comments` 优先级）。
- **保留指数退避**：恢复仅清理 suspend 缓存；熔断器自然到期不再 `Reset()`，连续 412 才能 2h→4h→8h。
- **修复 `fix_invalid` 扇出**：定时与 CLI 均改为按页派发 + `unique_key` + 1.5s 错峰；handler page<=0 限制为第 1 页；CLI `--fix-invalid` 支持 `--fav/--fav-page`。
- **唯一 key 防堆积**：`update_fav_videos` / `fix_invalid_fav_videos` / `update_subscription` / `update_fav_list` / `pull_video_info` / 批量 `download_comments` 全部加 `unique_key`；`update_subscription` 也加入 1.5s 错峰。
- **生产即时止血（仅 `go_jobs`）**：15:39 以 uid=1000:100 执行 `/tmp/bili-bak-prod-dedupe.py --apply`：取消重复 pending **4297** 条（`update_fav_videos` 2710、`update_subscription` 1521、`update_fav_list` 66），保留 950 条唯一任务并从 16:03:20 起按 1.895s 间隔错峰到 16:33:18；另设 16:02:35 二次执行捕获暂停倒计时期间新增的重复任务。

## 验证

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `gofmt -l cmd internal web` / `go vet ./...` | 无输出 / rc=0 |
| 构建 | `go build ./...` | 通过 |
| 全量测试 | `go test ./... -count=1` | 12 包全部 ok（含新增 3 个回归测试） |
| 前端 | `npm run typecheck` / `npm run build` | 上一轮已通过；本轮未改前端 |
| 生产即时验证 | 15:39 dedupe 脚本 dry-run + apply；`suspend` 仍生效且 pending=950 唯一任务错峰 | 待 16:03 恢复后复核日志（预期无 412、任务逐个消化） |

# 会话页交互优化 + Cookie 加密自动同步（v1.0.8）测试报告

## 功能与安全设计

- **会话页（CookieView）**：状态卡片（文件/登录状态徽章、加载/检查/上传禁用态）、支持点击与拖拽上传 `.txt`、操作反馈提示、自动刷新、最近检查时间；右侧“自动同步”卡片展示加密推送地址（一键复制）、密钥配置状态、设置入口、油猴脚本安装链接、3 步指引与加密安全说明。保持现有白卡片/紫粉渐变按钮/圆角徽章风格。
- **设置页新增“Cookie 同步”分组**：始终可见；状态徽章、当前密钥（掩码/显隐/复制）、随机生成（43 位 base64url）、自定义密钥（≥16 位保存）、推送地址复制、使用步骤与安全说明；`/settings?tab=cookieSync` 可以直接从会话页跳转定位；该分组有独立保存动作，故隐藏底部全局“保存设置”。
- **密钥与加密**：
  - 新增配置 `COOKIE_PUSH_KEY_FILE`（默认 `{主库同目录}/cookie-push-key.txt`，0600 原子写），不写入 22 键 `settings` 表；
  - `POST /api/cookie/push` 请求 `{version,nonce,timestamp,ciphertext}`，密钥 `SHA-256(UTF-8)`，AES-256-GCM，AAD=`bili-bak-cookie-push:v1`，12 字节随机 nonce，±600s 时间窗 + 进程内 nonce 防重放 + 60 次/分钟/IP 限流；解密后校验 Netscape 7 列格式且包含 `SESSDATA`；内容未变化返回 `unchanged:true`（避免重复触发 B 站校验/收藏夹同步）；变化时写入 `cookies_content`（JSON 字符串），校验有效则按原逻辑入队 `update_fav_list`；
  - SSO/密码登录门禁对 `/api/cookie/push` 精确路径放行（handler 解密校验即鉴权），其它 Cookie/设置密钥接口仍要求票据或 API Key。
- **油猴脚本**：`web/public/userscript/bili-bak-cookie-sync.user.js`（静态托管 `/userscript/...`），通过 `GM_cookie` 读取包含 HttpOnly `SESSDATA` 的 B 站 Cookie（无 GM_cookie 时回退 `document.cookie` 并提示），生成 Netscape 7 列文本；使用 WebCrypto AES-GCM 加密，`GM_xmlhttpRequest` 跨域提交；支持菜单配置/立即推送/查看状态、右下角同步按钮、每 5 分钟自动检测 Cookie 变化（30 分钟内未变化不重复推送）；不记录 Cookie/密钥明文。
- **其它兼容**：原 `/api/cookie/upload`、`/api/cookie/exist|status`、`GET /api/settings` 22 键与 API Key 语义保持不变；新增 API 路由使总数 46→49；`.env.example` / `README.md` / `docs/refactor/api/04_system_tools.md §8` 已同步。

## 验证

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `gofmt -l cmd internal web` / `go vet ./...` | 无输出 / rc=0 |
| Go 构建 | `go build ./...` | 通过 |
| Go 全量测试 | `go test ./... -count=1` | 12 包全部 ok（含新增加密/密钥/推送/门禁/路由/脚本托管/Node 向量互通测试） |
| 前端类型 | `cd web && npm run typecheck` | 0 error |
| 前端构建 | `cd web && npm run build` | 通过（Vite 5.4.21，dist/userscript 已生成） |
| 脚本语法 | `node --check web/public/userscript/bili-bak-cookie-sync.user.js` | 通过 |
| 协议互通 | Node WebCrypto 按脚本算法生成固定密文向量 → Go `decryptCookiePushRequest` 解密还原 cookies | 通过（`TestCookiePushInteropWithUserscriptVector`） |
| 本地实机 UI/E2E | 临时样例库启动本地产物（端口 18081）：Playwright 打开 `/cookie`、`/settings?tab=cookieSync`，确认中文排版/卡片/按钮/文案正常；页面点击“随机生成”/保存自定义密钥后文件 0600 且状态变为已配置；Node WebCrypto 按脚本协议 POST `/api/cookie/push` 返回 200 `{success:true,valid:false,unchanged:false}`（测试假 Cookie），`cookies_content` 落库为 JSON 字符串且 `/api/cookie/exist=true` | 通过 |
| 油猴脚本独立配置项 | 菜单拆分为“配置 bili-bak 服务地址”和“配置 Cookie 推送密钥”两个独立命令；分别校验/保存（URL http(s)、密钥 16–128 位；已有密钥时提示掩码且留空不变）；单项保存后提示另一项待配置，两项齐备后自动推送一次；悬浮按钮按缺失项分别进入对应配置 | `node --check` 通过；`web/embed_test.go` 断言新命令存在 |

# Race 测试补齐记录（2026-12-28 17:02）

- 环境更新：`gcc (Ubuntu 13.3.0-6ubuntu2~24.04.2) 13.3.0` 可用，`go1.26.0 linux/amd64`，`CGO_ENABLED=1`、`CC=gcc`。
- 执行命令：`CGO_ENABLED=1 go test -race ./... -count=1`（后台运行，日志 `/tmp/bili-bak-race.log`）。
- 结果：**EXIT=0，12 个包全部 ok，无 data race**：
  - `cmd/server` 1.483s
  - `internal/api` 9.805s
  - `internal/bilibili` 1.463s
  - `internal/cli` 8.874s
  - `internal/config` 1.035s
  - `internal/jobs` 21.747s
  - `internal/logger` 1.198s
  - `internal/media` 2.337s
  - `internal/queue` 8.396s
  - `internal/service` 2.414s
  - `internal/storage` 3.790s
  - `web` 1.070s
- 说明：此前各阶段报告中“环境无 gcc / 跳过 `-race`”的记录均已由本次全量 race 运行覆盖；剩余风险不再包含缺少 gcc，历史记录保留仅作当时上下文。

# 油猴 GM_cookie URL 匹配与 HttpOnly 权限引导修复（2026-12-28）

## 生产日志问题

- `GM_cookie.list error the URL needs to be included by the scripts @include or @match tag`：脚本传入 `https://www.bilibili.com` / `https://api.bilibili.com` / `https://passport.bilibili.com`（无尾斜杠），Tampermonkey 按 `@match *://*.bilibili.com/*` 校验 URL 不通过，导致 Cookie 列表为空。
- `未找到 SESSDATA`：同时 Tampermonkey 的“允许脚本访问 Cookie”若为“除了 HttpOnly”，HttpOnly 的 `SESSDATA` 不可读。

## 修复

- 脚本查询 URL 改为当前页面 `window.location.href` + 带尾斜杠的 `https://www/api/passport.bilibili.com/`，并显式增加 `@match https://www/api/passport.bilibili.com/*`。
- 记录并透出 `GM_cookie.list` 错误详情；缺少 `SESSDATA` 时提示将 Tampermonkey 设置 → 安全 → “允许脚本访问 Cookie”改为“所有 Cookie（包含 HttpOnly）”，不要选择“除了 HttpOnly”。
- 会话页与设置页新增醒目的权限引导（`permissionHint`），并更新 `docs/refactor/api/04_system_tools.md §8`。

## 验证

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 语法 | `node --check web/public/userscript/bili-bak-cookie-sync.user.js` | 通过 |
| 前端类型/构建 | `cd web && npm run typecheck && npm run build` | 通过（dist 已更新） |
| 回归测试 | `go test ./web ./internal/api -count=1` | 通过（`web` 断言新增 `@match`、`window.location.href` 与权限引导文案） |

# 油猴脚本版本号与 env 同步（2026-12-28）

- 源文件 `web/public/userscript/bili-bak-cookie-sync.user.js` 的 `@version` 同步为 `.env` 当前 `VERSION=1.0.10`。
- Vite 构建新增 `syncUserscriptVersion` 插件：优先读取 `APP_VERSION`（或 `VITE_APP_VERSION`），否则读取仓库根 `.env` 的 `VERSION`，重写 `dist/userscript/bili-bak-cookie-sync.user.js` 的 `@version`。
- Go `web.NewSPAHandler` 新增 `Options.Version`（`internal/api/router.go` 传入 `cfg.AppVersion`，即容器环境 `APP_VERSION`/Compose 的 `VERSION`），响应油猴脚本时运行时重写 `// @version`；仅接受 2–4 段十进制版本号（`dev` 等非法值保持源文件版本）。
- 验证：
  - `npm run build` → `dist/userscript` `@version      1.0.10`（读取 `.env`）；
  - `APP_VERSION=2.3.4 npm run build` → `@version      2.3.4`；再次普通构建恢复 `1.0.10`；
  - `go test ./web ./internal/api -count=1`：通过（含 `SPAHandler` 按 `Options.Version=9.9.9` 重写、Router 按 `cfg.AppVersion=1.2.3` 重写断言）；
  - `node --check web/public/userscript/bili-bak-cookie-sync.user.js`：通过。

## 追加：服务地址误填完整推送地址导致 404

- 生产日志：`POST /api/cookie/push/api/cookie/push status=404`（脚本 `cfg.server` 已包含 `/api/cookie/push`，脚本又追加一次）。
- **最终约定（按用户确认）**：脚本发送时**不追加 `/api/cookie/push`**，以用户提交的地址为准原样发送。
  - `getConfig()` 仅 trim 首尾空白，不剥离/不拼接路径；
  - 配置项更名为“配置 bili-bak 推送地址”，保存时校验合法 http(s) URL；
  - `const pushUrl = cfg.server` 直接 POST；404 报错提示确认该地址为完整推送地址（通常以 `/api/cookie/push` 结尾）且脚本不会自动追加路径；
  - 会话页/设置页说明与步骤统一为“直接粘贴完整推送地址，原样发送、不追加路径”。
- 验证：`node --check`、`npm run typecheck` / `npm run build`、`go test ./web ./internal/api -count=1`（`web/embed_test.go` 断言 `configurePushUrl`、`配置 bili-bak 推送地址`、`const pushUrl = cfg.server;`）通过。

## 追加：Cookie 校验反馈区分“格式内容正确”与“风控暂停未校验”

- 生产现象：`/api/cookie/status` 在 `bilibili:suspend` 生效期间被门禁拦截（日志 `bilibili suspend active`、`duration_ms=0`），旧实现只返回 `{logged:false}`，页面显示“无效”，用户误以为收到的 Cookie 格式/内容有问题。
- 修复：
  - `SystemService.ValidateCookieContent` 拆分格式/内容检查与 B 站登录校验，返回 `CookieValidationResult{format_valid,cookie_count,has_sessdata,logged,suspended,suspend_until,reason}`；`CookieSuspendUntil` 读取 `go_cache bilibili:suspend`；暂停期间不调用 B 站、仍如实返回格式检查结果；旧 `CheckCookieValid` 兼容保留；
  - `/api/cookie/status` 返回完整结构；`/api/cookie/upload`、`/api/cookie/push` 追加同样字段（保留 `success/valid/unchanged`）；暂停期间推送有效 Cookie 不入队 `update_fav_list`；日志追加 `format_valid/cookie_count/suspended`；
  - 会话页新增“内容检查”行（格式有效/缺少 SESSDATA/格式无效），“登录状态”在暂停时显示“风控暂停 + 预计恢复时间”，上传/检查提示区分格式有效与登录校验；油猴脚本按响应提示“Cookie 格式有效（N 项），已保存；B 站风控暂停中，暂未进行登录校验（预计 XX 恢复）”。
- 验证：`go test ./internal/service ./internal/api -count=1`、`npm run typecheck`、`npm run build`、`node --check` 通过。
| 备注 | 未在本轮执行真实 B 站账号的油猴端到端推送（需用户在浏览器安装脚本并配置密钥）；接口/加密/UI 均由上述自动化覆盖 | 剩余验证需部署后人工确认 |




# 迭代：封面/播放量丢失修复、队列多任务进度、UI 重设计与全站去 emoji（2026-12-28）

## 根因定位

- 收藏夹同步会派发封面下载，但订阅（UP/合集/系列）同步只写入 `videos.cover` 原始 URL，不派发 `download_cover_image`；随后 `pull_video_info` 以 `oldCover == info.Pic` 跳过封面下载，导致 `coverables` 无记录、视频详情 `cover_info=null`（生产实测 4 条新下载订阅视频缺封面）。
- 订阅周期同步在上游统计缺失/为 0 时以 `view:0` 覆写 `videos.view`，导致新视频真实播放量被清零（本地保留合并后不再覆写）。

## 修复

- `internal/jobs/video_meta.go`：`applyVideoViewField` 非破坏式合并 `view`；`enqueueVideoCoverIfNeeded` 以 `coverables`+`covers.url` 判定缺封面/URL 变化并派发 `download_cover_image`（`unique_key=download_cover_image:video:<id>`）。
- `sync_jobs.go`：收藏夹同步、`pull_video_info`、UP/收藏夹/合集/系列订阅同步统一套用上述逻辑，并在上游 cover 为空时保留既有 cover；`pull_video_info` 保留空 pic 时的既有封面。
- 新增 `GET /api/download-queue/tasks`（`DownloadQueueService.ListJobTasks` + handler）返回弹幕/评论/封面/转码任务列表与五状态统计。
- 前端：App 主题切换（`dark` class + localStorage + 全局深色覆盖）、进度页重写、下载队列分类/状态切换与视频实时进度、视频页单行操作栏、SearchBar 重做、全站 emoji 清理；油猴悬浮按钮去 🍪。

## 验证结果

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `gofmt -l internal cmd`、`go vet ./...` | 无输出/通过 |
| Go 构建 + 全量测试 | `go build ./...`、`go test ./... -count=1` | 全部通过（12 包 ok） |
| 并发 race | `CGO_ENABLED=1 go test -race ./internal/jobs ./internal/api ./internal/service -count=1` | 通过（见最终执行） |
| 前端类型/构建 | `cd web && npm run typecheck && npm run build` | 通过（dist 已更新） |
| 脚本语法 | `node --check web/public/userscript/bili-bak-cookie-sync.user.js` | 通过 |
| 浏览器实测 | 隔离临时样本库启动本地 server（不接触生产库），Playwright 截图验证进度页（浅色/深色/移动端）、下载队列视频/弹幕页、视频播放页 7 按钮操作行、主题切换（`html.dark` + localStorage） | 布局/交互符合预期，无控制台 JS 异常（样本媒体文件 404 除外） |
| emoji 扫描 | Python emoji 正则遍历 `web/src` 与 `web/public` | 0 处 UI emoji |

## 生产历史数据修复建议（部署新版本后执行）

- `app:scan-cover-image --target=video`：为既有缺本地封面的视频补派发封面下载（新同步也会自动补齐）。
- `app:update-video-stats`：为既有 `view=0` 的失效统计重新拉取播放量（新数据不再被同步清零）。

# 追加：Cookie 同步配置迁入会话页 + 定时任务进度（2026-12-28）

## 改动

- 设置页删除 `cookieSync` 分组、模板块及密钥状态/保存/轮换逻辑；会话页自动同步卡片接管完整配置项（状态、当前密钥显隐/复制、随机生成、自定义保存、推送地址、安装脚本、步骤与安全说明）。
- 调度器新增内存运行态：`StartedAt/LastStatus/LastMessage/LastRunAt/LastFinishedAt/LastDuration/RunCount/SuccessCount/FailureCount`，覆盖 running/success/failed/skipped_disabled/skipped_gate/skipped_gate_error/skipped_overlap/skipped_no_handler。
- 新增 `GET /api/system/scheduled-tasks/progress`（API 路由 50→51），返回 18 项任务的配置、当前运行进度/耗时、下次执行时间与最近执行结果；新增 `ScheduledTasksProgressView.vue` 与 `/scheduled-tasks` 路由，进度页新增「定时任务进度」入口。

## 验证结果

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| Go 静态/构建/全量测试 | `gofmt -l internal cmd`、`go vet ./...`、`go build ./...`、`go test ./... -count=1` | 通过（12 包 ok） |
| Go race | `CGO_ENABLED=1 go test -race ./internal/queue ./internal/api ./internal/jobs ./internal/service -count=1` | 通过（见最终执行） |
| 前端 | `cd web && npm run typecheck && npm run build` | 通过 |
| 浏览器实测 | 隔离样本库本地实例 Playwright：`/settings` 无 Cookie 同步分组；`/cookie` 自定义密钥保存后接口回读成功；`/progress` 点击「定时任务进度」进入 `/scheduled-tasks`，渲染 18 项任务并显示周期、cron、下次执行（倒计时）、当前状态/进度与最近结果 | 符合预期 |
| 接口实测 | `GET /api/system/scheduled-tasks/progress` → 200，`scheduler_available=true`，summary `{total:18, enabled:18, running:0, failed_last:0}`，含 next_run/cron | 符合预期 |

# 追加：深色模式/移动端、连播入口清单、进度布局、统一弹窗、运维工具箱命令（2026-12-28）

## 改动概要

- 深色模式：补齐半透明/200-300 级背景、浅色渐变与边框覆盖；订阅 UP 主内联背景在深色下按主色压暗；缺省封面占位图 `notfound.webp` 在深色下压暗（`Image.vue` → `filter: brightness(0.16) contrast(1.15)`）；收藏夹/订阅自定义开关补深色样式；日志页重写为深色友好语义样式。
- 布局：进度页搜索栏移入头部（视频管理按钮左侧同排），下载计数与百分比移至已下载开关左侧；视频管理/下载队列新增返回按钮，视频管理移除右侧进度/下载队列入口；首页与订阅主页面移除顶部标题（订阅目录内部不变）；导航在 `<lg` 使用抽屉避免 iPad 竖屏溢出；输入框移动端字号强制 16px。
- 连播：新增 `GET /api/progress/playlist`（仅已下载视频，按 `video_downloaded_at DESC`，路由 51→52）；`VideoView` 按入口选择清单（收藏夹内部排序 / 订阅内部排序 / 进度页最近下载顺序），订阅播放页新增右侧播放清单与来源标识，路由参数监听覆盖 `/video/:id`。
- 弹窗：新增全局 `AppDialog` 与 `BaseModal`，新增 `confirmDialog`/`alertDialog`；移除所有原生 `confirm`/`alert`；日志/设置/视频页本地 Toast 统一到全局 `ToastContainer`；日志页确认框、订阅创建/删除、视频管理删除、视频详情删除统一交互与深色样式。
- 运维工具箱：新增媒体文件/失效状态/封面统计/评论弹幕数据库维护/下载队列诊断等按钮与输入项；后端支持 `scan-video-file`、`sync-mobile-videos`、`optimize-images`、`fix-freeze-status`、`process-download-queue`、`update-no-parts`、`download-diagnose`、指定订阅同步、`scan-cover --id`、`danmaku-migrate --dry-run`、`comments-backfill --batch`。

## 验证结果

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| Go 静态/构建/测试 | `go vet ./...`、`go build ./...`、`go test ./... -count=1` | 通过（全部 12 包 ok；含新增播放清单排序与运维命令参数测试） |
| Go race（相关包） | `CGO_ENABLED=1 go test -race ./internal/api ./internal/service -run 'TestVideoHandlerProgressPlaylistOrderedByDownloadedAt|TestMaintenanceRunCommandExpandedTools|TestMaintenanceRunCommandNumericParams|TestRouterMountsAllRoutes' -count=1` | 通过（internal/api ok 1.495s） |
| 前端 | `cd web && npx vue-tsc --noEmit`、`npm run build` | 通过 |
| 深色模式 | Playwright 深色遍历首页/进度/视频管理/下载队列/订阅/收藏/视频详情/设置全部标签/会话/关于/日志；检测背景亮度 >175 的元素 | 0 处（仅 ArtPlayer 控件与导航高亮除外）；日志/设置/订阅/收藏开关/视频 UP 主卡片实测为深色 |
| 布局断言 | Playwright 1440px 坐标断言 | 搜索栏与视频管理同排且居左；百分比与已下载开关同排且居左；首页/订阅主页面标题为空；视频管理/下载队列有返回按钮且视频管理正文无进度/下载队列链接 |
| 连播清单 | Playwright 实测 `/video/:id`、`/subscription/3/video/:id`、`/fav/124416686/video/:id`；点击第二项验证路由与 selected 高亮 | 进度清单标题 `Playlist Recent Downloads`（首项「第一女明星」），订阅 `Playlist Subscription`（20 项），收藏 `Playlist Favorites`（6 项）；`/video` 切换后 URL 与 active=1 正确，订阅切换 URL 正确 |
| 统一弹窗 | 全局 grep + Playwright 点击 `数据库 VACUUM`、订阅创建 | 无原生弹窗调用；深色弹窗 `rgb(23,26,32)`、16px 圆角；390×844 下弹窗宽 366 且完整在视口内；Cancel/Esc 关闭 |
| 响应式 | Playwright 390×844、820×1180、1024×768 遍历 10 个主要页面 | 全部 `scrollWidth == innerWidth` 无横向溢出；iPhone/iPad 表单控件字号全部 16px；iPad 竖屏隐藏桌面导航并显示抽屉（深色背景 `rgb(23,26,32)`） |
| 剩余风险 | 样本库媒体文件缺失导致浏览器 console 媒体 404；`-race` 仅覆盖改动相关包；真实设备 iOS Safari 未实机测试（以视口/字号/溢出规则模拟） | 均不影响本次功能与类型 |

# 追加：进度/系统信息预计算、连播稳定、封面兜底、下载后延迟刷新、评论超时治理、视频管理重设计（2026-12-28）

## 生产只读诊断（未修改生产数据）

- 进度页慢：`/api/progress` 每次请求实时聚合 25,544 条 videos + 连播清单；前端分块多次请求重复计算；生产 `system/info` 每次实时 `COUNT(*)` 9.4M 评论。
- 评论区卡住：`comments-batch` 任务把 `本地评论数 + 20` 当抓取目标（生产实测 limit=375/1012/1054/1266/1333/1605），叠加每条主评论楼中楼抓取（1–2s/页、最多 3 页），触发 30m Job 超时被回收器重置（job 26047/26051 等 attempts=2）；`comments` 队列 2 并发被长任务长期占满。
- 视频下载队列：当前无 pending/running（done 128 / failed 7，均为历史失败）；`508539944` 断点续传 2.85GB `.part` 触发 `HTTP Error 424: Failed Dependency`；`116318099611510` 为稿件状态异常 `62012`（不可重试）；其余 5 条为历史 yt-dlp 下载/合并失败且旧错误截断只保留前 500 字进度日志，实际 `ERROR` 原因被截掉；残留多个 `.f*.mp4/.m4a/.part`。
- 评论历史失败 2 条为旧版 JSON 类型漂移（`NavInfo.money` float、`VideoInfo.is_upower_exclusive` bool），当前代码已用 `float64` + `FlexInt` 修复，但生产失败记录仍保留。

## 改动验证

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| Go 全量静态/构建/测试 | `gofmt -l internal cmd`、`go vet ./...`、`go build ./...`、`go test ./... -count=1` | 通过（全部包 ok） |
| Go race（相关包） | `CGO_ENABLED=1 go test -race ./internal/bilibili ./internal/queue ./internal/jobs ./internal/service ./internal/api -count=1` | 通过（见最终执行） |
| 前端 | `cd web && npx vue-tsc --noEmit && npm run build` | 通过 |
| 进度/系统信息性能 | 本地样本实例 `curl /api/progress?limit=1`、`/api/system/info` | 200，均 <1ms（缓存命中） |
| 连播稳定 | Playwright `/progress` → 点击视频 → 点击右侧清单第一项 → 点击下一个：清单 48 项顺序前后一致，active 0→1，URL 切换，`/api/progress/playlist` 请求数 1→1 | 通过 |
| 首页封面兜底 | 样本库缺失本地封面时页面触发 `/api/fav/<id>/videos` 兜底请求（8 个收藏夹） | 通过 |
| 视频管理页 | Playwright 桌面/390px 深色：卡片 30、查看按钮 0、删除按钮 30、无横向溢出（修复 select 固有宽度导致的 118px 溢出）、统计/卡片/输入框深色背景正确 | 通过 |
| 返回按钮 | `/scheduled-tasks` 与 `/videos` / 下载队列共用 `PageBackButton` 相同 class/尺寸/aria | 通过 |
| 生产恢复建议 | 部署新版本后 pending 评论任务按 6m 预算自动完成；历史失败视频先清理对应 `.part`/分片残留再重试，`62012` 标为失效跳过；历史评论失败可在新版本重试 | 待部署执行 |

## 2026-12-28 追加：定时任务排序、高危运维入口移除、播放清单初始定位、多 P 选集紧凑化

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| Go 全量 | `go vet ./...`、`go build ./...`、`go test ./... -count=1` | 通过（全部包 ok） |
| 前端 | `cd web && npx vue-tsc --noEmit`、`npm run build` | 通过 |
| 定时任务排序 | Playwright 实测默认 DOM 顺序与按 next_run 升序（含高频 tie-break）完全一致；切换高频优先后按频率分组排序；切回默认顺序一致；390px 无横向溢出 | 通过 |
| 运维工具 | Playwright `/logs` 断言页面无 `VACUUM`、`孤儿数据`、`db-vacuum`、`cleanup-orphans` 文案/按钮；评论空间回收仍保留但不含 VACUUM 选项 | 通过 |
| 播放清单默认与切换 | Playwright `/fav/3981816386/video/117816858510843`：初始当前索引 11，首项=索引 9，activeIdx=2；点击下一个视频后 URL 切换、首项更新为索引 10、当前视频索引 12 位于 activeIdx=2，高亮立即更新 | 通过 |
| 多 P 选集 | 同一 2P 视频：保持平铺按钮（无 select），卡片高度 114px（原为播放器等高），播放清单紧随其下；390px 无横向溢出；分 P 切换逻辑保留 | 通过 |

## 2026-12-29 追加：移动端 B 站样式视频页、订阅两列、GitHub 按钮与长视频续传保护

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| Go 静态/构建/测试 | `gofmt -l internal cmd`、`go vet ./...`、`go build ./...`、`go test ./... -count=1` | 通过 |
| Go race（相关包） | `CGO_ENABLED=1 go test -race ./internal/queue ./internal/jobs -count=1` | 通过 |
| 前端 | `cd web && npx vue-tsc --noEmit && npm run build` | 通过 |
| 移动视频页 | Playwright 390×844：播放器 390×219.4 置顶；简介/评论 tab 紧邻；标题单行 22px；简介默认折叠 45.5px ↔ 展开 364px；切换评论后仅评论可见、播放清单/标题隐藏；滚动后小火箭 50×50 可见；无横向溢出 | 通过 |
| 平板/桌面视频页 | Playwright 820×1180：双栏 `352px 288px`、播放器 352×198.9（16:9）、标题单行 28px、简介默认折叠可展开、评论与播放清单均可见、移动 tab 隐藏；1440×1000：双栏 `864px 288px`、简介完整展示且无展开按钮 | 通过 |
| 订阅 / GitHub / 下载队列 | Playwright 390×844：订阅网格 `169px 169px`（2 列）、卡片 304px 高；GitHub 按钮 152.8×36 居中且文本与按钮中心一致；`/download-queue` 无「视频管理」入口 | 通过 |
| 长视频续传保护 | `DownloadQueueStuckTimeout` 3700s，3600s 不回收、3800s 回收；`TestRequeueLongDownloadOnContextEnd` 验证取消上下文的下载任务回 pending 且 `retry_count=0` | 通过 |
| 剩余风险 | 样本库媒体文件缺失导致浏览器媒体 404；真实 iOS Safari 未实机测试；`download_queue` 单次 Job 超时仍为 3600s，极长视频可能跨多个 1 小时窗口续传（每个窗口从 `.part` 继续，不再重复派发） | 不阻塞本次需求 |

## 2026-12-29 追加：自动连播预加载、失效队列清理、416/424 自愈与默认发布时间排序

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| Go 测试 | `go test ./internal/jobs ./internal/cli ./internal/api -count=1` + 全量测试 | 通过 |
| 前端 | `npx vue-tsc --noEmit`、`npm run build` | 通过 |
| 默认排序 | Playwright `/videos`：请求含 `sort=pubtime&order=desc`，首卡与 API 最新 pubtime 视频一致（「圣诞快乐呀…」）；排序下拉默认 pubtime | 通过 |
| 失效队列清理 | Playwright `/download-queue` 失败页签含失效视频 failed 行，点击「清理无效视频队列」确认后该行消失、其他 failed 行保留；CLI 测试断言 DB 状态 cancelled | 通过 |
| 断点续传自愈 | 单测覆盖 416/424 触发清理 `.part` 且不误删其他任务文件；生产 Apex 残留 `/app/storage/app/public/videos/508539944.part495648238.f30120.mp4.part` 部署后重试可自动清理 | 通过（待部署实测） |
| 预加载 | 事件转发 `playing/waiting/paused` 与 Range 低优先级预取逻辑通过类型检查/构建；仅在开启连播且播放稳定后触发，跳过 SaveData/2G，切集/缓冲即 abort | 通过（实现验证；实际提速取决于浏览器 HTTP 缓存/NAS 缓存） |

## 2026-12-29 追加：调度重载日志降噪、图片原子落盘、空 dist 兜底与开源合规

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 静态/构建 | `gofmt -l internal cmd web`、`go vet ./...`、`go build ./...`、`git diff --check` | 通过 |
| 验收门禁（race） | `CGO_ENABLED=1 go test -race ./internal/queue/... ./internal/media/... ./web/... -count=1` | 通过（3 包全部 ok） |
| 全量 Go 测试 | `go test ./... -count=1` | 通过（12 个包全部 ok） |
| 调度日志 | 首次 Reload 输出 Info；无变化 Reload 仅 Debug；禁用开关 / Cron 变化各输出一次 Info；再次无变化不增加 Info | 通过 |
| 图片原子替换 | WebP 目标只读（0444）但父目录可写：转换期间旧目标保持 stale、最终内容替换为 webp-out、权限 644、无 `.tmp-*` 残留；失败不破坏旧目标；评论头像同样覆盖成功 | 通过 |
| 空 dist 兜底 | 仅 `.gitkeep` 的 `fstest.MapFS`：`/`、`/index.html`、`/fav/123`、`/video/42` 均返回 503 + `text/plain` + `cd web && pnpm run build` 提示 | 通过 |
| 开源合规 | `NOTICE` 已添加；`web/package.json` JSON 合法且含 `"license": "SEE LICENSE IN LICENSE"` | 通过 |
| 隐私扫描 | 全仓只读正则扫描（383 个文本文件）：内网 IP 0 命中；发现项仅输出清单，未删除任何文档 | 已输出清单待确认 |

## 2026-12-29 追加：Phase 3 下载队列 / 系统运维 / 任务与设置校验覆盖率补全

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 静态与构建 | `gofmt -l internal cmd web`、`go vet ./...`、`go build ./...` | 通过（无输出/退出 0） |
| 全量测试 | `go test ./... -count=1` | 通过（12 个包全部 ok） |
| Race（相关包） | `CGO_ENABLED=1 go test -race ./internal/api ./internal/service ./internal/jobs ./internal/queue -count=1` | 通过（4 包全部 ok） |
| 覆盖率 | `go test ./internal/storage ./internal/service ./internal/jobs ./internal/api -cover -count=1` | storage 67.7%、service 57.6%、jobs 54.4%、api 78.8% |
| 设置校验/限流目标 | `settings_validation.go` 除 `validateConditionalInt` 未被调用方传入 `rangeCheck` 的 91.7% 外全部 100%；`rate_limiter.go` 构造函数/clear 100%、allow 92.9%（剩余为防御性 `secs<1` 分支） | 通过 |
| 下载队列目标 | `download_queue_service.go` 辅助函数与 Stat/Cancel/Retry/SetPriority 100%，List 87.1%；storage `download_queue_repo.go` 75%~100% | 通过 |
| 系统服务/运维目标 | `system_service.go` 定时任务与辅助函数 100%，GetSystemInfo 88.2%、measureDirSize 80%；`system_ops_service.go` 日志路径/尾读/Telegram/Mail/CookieSuspend 100%，ValidateCookieContent 93.4% | 通过 |
| 任务目标 | `download_jobs.go` handleDownloadVideo 83.2%、部分清理/风控回滚/槽位路径 100%；`sync_jobs.go` 新增 412 中断+恢复用例；`comment_jobs.go` infoStat/头像 100% | 通过 |
| 覆盖边界说明 | 设置校验层无文件系统路径字段：未知/路径穿越 key 被丢弃；运维命令的 target/id/subId/queue 白名单拦截已覆盖；超长 JSON body（10 MiB+1）与超长配置字段均被拒绝 | 已验证 |
| 未覆盖/剩余风险 | `handleDownloadAudio` 及部分订阅类型分支（seasons/series/favorite 订阅）仍未有新增用例覆盖；`handleScanVideoLocalFile` 仅覆盖既有集成路径；`DownloadQueueStatusCounts`/`List` 的 SQL 错误分支未注入故障模拟 | 不阻塞本次补测 |

## 2026-12-29 追加：CI 无样本库环境（纯合成测试夹具自动回落）

- 背景：GitHub Actions 全新 clone 不包含 `.gitignore` 排除的 `testdata/*.sqlite`，`CGO_ENABLED=1 go test -race -count=1 ./...` 因 `open ../../testdata/database_sample.sqlite: no such file or directory` 失败。
- 方案（方案 A，纯 Go 开箱即用）：新增 `internal/testfixture`，读取 `docs/refactor/schema_database.sql` 与 `schema_comments.sql` 建表，写入 100% 虚构、确定性的合成数据（200 videos / 255 parts / 43 favorite_lists / 23 subscriptions / 249 danmaku_files=21849 / 11808 comments / 9008 comment_users / 3000 emotes 等）；各测试 helper 在 `testdata/*_sample.sqlite` 缺失时自动生成临时副本，存在时仍复制既有样本。未提交任何 `*.sqlite`，`.gitignore` 保持不变。

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 静态/构建 | `go vet ./...`、`go build ./...` | 通过 |
| 夹具自测 | `go test -count=1 ./internal/testfixture` | 通过（表规模、聚合 count、回落生成/存在复制分支） |
| 干净环境全量（模拟 CI） | 将 `testdata/*.sqlite` 移至 `/tmp` 后执行 `go vet ./... && CGO_ENABLED=1 go test -race -count=1 ./...` | 通过（全部 13 个包 ok，EXIT=0） |
| 恢复样本回归 | 还原 `testdata/*.sqlite` 后 `go test -count=1 ./...` | 通过（全部 13 个包 ok） |

## 2026-12-30 追加：进度页深色封面尺寸、定时任务手动执行与单页配置整合、通知渠道统一

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 静态/构建（Go） | `gofmt -l cmd internal`、`go vet ./...`、`go build ./...` | 通过（无输出，GO_STATIC_OK） |
| 全量 Go 测试（race） | `CGO_ENABLED=1 go test -race -count=1 ./...` | 通过（13 个包全部 ok，EXIT=0） |
| 新增接口/调度器用例 | `go test -race -count=1 -run 'TestSchedulerTriggerTaskManual\|TestScheduledTaskManualRunEndpoint' ./internal/queue ./internal/api` | 通过 |
| 路由计数 | `internal/api/router_routes_test.go` 52 → 53（新增 `POST /api/system/scheduled-tasks/{key}/run`） | 通过 |
| 前端类型检查 | `cd web && corepack pnpm run typecheck`（vue-tsc -b） | 通过 |
| 前端 i18n 门禁 | `cd web && corepack pnpm run check:i18n` | 通过（zh/en 各 899 keys 对称、无硬编码中文） |
| 前端构建 | `cd web && corepack pnpm run build` | 通过（170 modules，dist 产物正常） |
| 进度页尺寸修复 | `ProgressView.vue` 卡片/封面/进度条均补齐浅色 `border border-transparent` 与统一 `p-3`，无 dark-only padding/border | 已修复 |
| 备注 | 本机未直接安装 pnpm，使用 `corepack pnpm`（9.15.9，与 packageManager 一致）执行前端门禁 | 已验证 |

## 2026-12-30 追加：进度页「已下载视频 / 未下载视频」维度重构（完整缓存口径）

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 静态/构建（Go） | `gofmt -l cmd internal`、`go vet ./...`、`go build ./...` | 通过（无输出，GO_STATIC_OK） |
| 全量 Go 测试（race） | `CGO_ENABLED=1 go test -race -count=1 ./...` | 通过（13 个包全部 ok，EXIT=0） |
| 新增/调整用例 | `TestVideoRepoDownloadedUndownloadedCriteria`、`TestVideoRepoListFiltersAndStats`、`TestVideoServiceProgress`、`TestVideoHandlerProgress`、`TestVideoHandlerDownloadedStatusFilters` | 通过 |
| 前端类型检查 | `cd web && corepack pnpm run typecheck` | 通过 |
| 前端 i18n 门禁 | `cd web && corepack pnpm run check:i18n` | 通过（zh/en 各 904 keys 对称、无硬编码中文） |
| 前端构建 | `cd web && corepack pnpm run build` | 通过（170 modules） |
| 口径说明 | downloaded/undownloaded 基于 `videos.page` + `video_downloaded_num` + `audio_downloaded_num` 单次聚合/snapshot 计算，无扫盘、无 N+1；`/api/progress` 元素新增 `is_downloaded`，`status=downloaded/undownloaded` 筛选新增且 `downloaded=yes/no` 旧参数保留 | 已验证 |

## 2026-12-30 追加：移动端评论图片放大预览点击空白区域关闭修复

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 静态/构建（Go） | `gofmt -l cmd internal`、`go vet ./...`、`go build ./...` | 通过（GO_BUILD_OK） |
| 前端 i18n 门禁 | `cd web && corepack pnpm run check:i18n` | 通过（zh/en 904 keys 对称、零硬编码中文） |
| 前端类型检查 | `cd web && corepack pnpm run typecheck` | 通过 |
| 前端构建 | `cd web && corepack pnpm run build` | 通过（170 modules） |
| 嵌入测试（验收门禁） | `CGO_ENABLED=1 go test -race -count=1 ./web/...` | 通过（ok github.com/p4ccu/bili-bak/web） |
| 全量 Go 测试（race） | `CGO_ENABLED=1 go test -race -count=1 ./...` | 见本轮日志（13 个包） |
| 浏览器实测（Playwright 探针） | 390×844 触摸模式 + 1280×800 桌面模式：空白点击关闭（窄图左右留白 / 宽图上下留白）、点图不关闭、滑动/双指缩放不误关闭、箭头/Esc 正常 | 全部通过（临时探针文件已清理） |

## 2026-12-30 追加：设置页精简与邮件开关、定时任务 Cron 配置紧凑化、进度页底部时间对齐

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 静态/构建（Go） | `gofmt -l cmd internal`、`go vet ./...`、`go build ./...` | 通过（gofmt 无输出，GO_STATIC_OK） |
| 全量 Go 测试（race） | `CGO_ENABLED=1 go test -race -count=1 ./...` | 通过（13 个包全部 ok，EXIT=0） |
| 新增后端用例 | `TestValidateSettingsMailEnabledAndCronExpressions`、`TestMailEnabledPresetBackwardCompat`、`TestMailSenderEnabledSwitchAndQueueGate`、`TestNotifierMailEnabledGate`、`TestNormalizeCronAndNextRun`、`TestLegacyPresetToCronMappingTable`、`TestResolveTaskConfigCronExpressions`、`TestSchedulerReloadCronExpressionsAndNextRun`、`TestScheduledTasksCronSupport` | 通过 |
| 兼容性调整 | settings 键位 24→25、GET 预设 22→23（新增 `mail_enabled`）；`/api/system/scheduled-tasks` 保留旧 frequency/time 并新增 default/current `cron`；`/api/system/scheduled-tasks` frequencies 仍返回 7 个旧枚举 | 现有测试同步更新并通过 |
| 前端 i18n 门禁 | `cd web && corepack pnpm run check:i18n` | 通过（zh/en 各 910 keys 对称、en 无中文/全角标点、占位符一致；789 处静态 t() 均已定义、无硬编码中文） |
| 前端类型检查 | `cd web && corepack pnpm run typecheck` | 通过 |
| 前端构建 | `cd web && corepack pnpm run build` | 通过（171 modules，dist 产物正常） |
| 备注 | 本机未直接安装 pnpm，使用 `corepack pnpm`（9.15.9，与 packageManager 一致）执行前端门禁 | 已验证 |

## 2026-12-30 追加：创建新订阅分段滑块与链接格式提示（仅前端）

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 后端格式核对（只读） | 阅读 `internal/service/fav_sub_service.go`、`internal/service/fav_sub_service_test.go`、`internal/api/fav_sub_handler_test.go`、`docs/refactor/api/01_favorites_subs.md §3.6` | 已核对 4 种类型真实 URL 规则，未改 Go 代码 |
| 前端 i18n 门禁 | `cd web && corepack pnpm run check:i18n` | 通过（zh/en 各 925 keys 对称、en 无中文/全角标点、占位符一致；800 处静态 t() 均已定义、无硬编码中文） |
| 前端类型检查 | `cd web && corepack pnpm run typecheck` | 通过（vue-tsc -b） |
| 前端构建 | `cd web && corepack pnpm run build` | 通过（171 modules，dist 产物正常） |
| 嵌入 Go 测试 | `CGO_ENABLED=1 go test -race -count=1 ./web/...` | 通过（ok github.com/p4ccu/bili-bak/web） |
| 改动范围 | 仅 `web/src/pages/Subscription.vue`、`web/src/language.ts`（及测试文档） | 无 Go 后端/API/DB 变更 |
| 备注 | 本机未直接安装 pnpm，使用 `corepack pnpm`（9.15.9，与 packageManager 一致） | 已验证 |

## 2026-12-30 追加：创建新订阅弹窗固定高度布局（仅前端）

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 实测基线（改前） | Playwright 当前弹窗各类型高度：桌面 384–405.5px、375px 401.5–423px、320px 英文 401.5–442.5px | 确认随类型跳动；并发现移动端底部按钮被 flex-1 压至约 20px |
| 改后实测（Playwright） | 1280×800 / 375×667 / 320×568 全类型中英文：面板 460 / 520 / 520px 恒定；body 无滚动；inputTop 与 hintH 稳定；按钮 40px；375×420 仅 body 滚动（面板 388px） | 通过 |
| 交互兼容探针 | ESC 关闭、遮罩关闭、body.modal-open 锁定、ArrowLeft/ArrowRight 切换与焦点、thumb transform 97px/transition 0.2s cubic-bezier、深色轨道/滑块颜色 | 通过 |
| 前端 i18n 门禁 | `cd web && corepack pnpm run check:i18n` | 通过（zh/en 各 925 keys 对称；801 处静态 t() 均已定义；无硬编码中文） |
| 前端类型检查 | `cd web && corepack pnpm run typecheck` | 通过（vue-tsc -b） |
| 前端构建 | `cd web && corepack pnpm run build` | 通过（171 modules，dist 产物正常） |
| 嵌入 Go 测试 | `CGO_ENABLED=1 go test -race -count=1 ./web/...` | 通过（ok github.com/p4ccu/bili-bak/web） |
| 全量 Go 测试（race） | `CGO_ENABLED=1 go test -race -count=1 ./...` | 通过（13 个包全部 ok，EXIT=0） |
| 改动范围 | 仅 `web/src/components/BaseModal.vue`、`web/src/pages/Subscription.vue`（及测试文档） | 无 Go 后端/API/DB 变更；未 commit |

## 2026-12-30 追加：进度页卡片底部时间栏贴齐卡片底部（仅前端）

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 改前复现（Playwright mock /api/progress） | 超长标题未截断且多行；时间栏紧随标题，offset 随标题行数变化 | 复现未贴底问题，确认 `block` 与 `line-clamp-2` 冲突 |
| 改后实测（Playwright） | 1280×800 桌面：同一行 1/2 行标题卡片等高 255.8px，时间栏 bottom 541.8 全等、距卡底 13px；375×667：行高 215.6px，时间栏 bottom 541.6 全等；超长标题稳定 2 行；无裁切 | 通过 |
| 明暗/叠层回归 | coverRatio 1.333、角标与叠层位置未变、浅/深色卡片尺寸一致（沿用 border-transparent 占位）；窄屏 `flex-wrap` 时间栏无溢出 | 通过 |
| 前端 i18n 门禁 | `cd web && corepack pnpm run check:i18n` | 通过（zh/en 各 925 keys；801 处静态 t() 已定义；无硬编码中文） |
| 前端类型检查 | `cd web && corepack pnpm run typecheck` | 通过（vue-tsc -b） |
| 前端构建 | `cd web && corepack pnpm run build` | 通过（171 modules，dist 正常） |
| 嵌入 Go 测试 | `CGO_ENABLED=1 go test -race -count=1 ./web/...` | 通过（ok github.com/p4ccu/bili-bak/web） |
| 全量 Go 测试（race） | `CGO_ENABLED=1 go test -race -count=1 ./...` | 通过（13 个包全部 ok，EXIT=0） |
| 改动范围 | 仅 `web/src/pages/ProgressView.vue`、`web/src/components/ProgressVideo.vue`、`web/src/components/ProgressVideoRow.vue`（及测试文档） | 无 Go/API/i18n 文案变更；未 commit |

## 2026-12-30 追加：v1.1.0 正式版本发布准备（CI/Release/版本号/CHANGELOG）

| 层级 | 命令/方式 | 结果 |
| --- | --- | --- |
| 工作流 YAML/脚本校验 | PyYAML 解析 `ci.yml` / `release.yml` / `docker-compose.yml`；提取全部 `run` 脚本执行 `bash -n` | 通过 |
| Release 元数据/说明模拟 | 本地模拟 `Resolve image metadata`：`ghcr.io/p4ccu/bili-bak` 与 `docker.io/llllalex/bili-bak` 均产出 `1.1.0` / `1.1` / `latest`；双 secrets 缺失时仅 GHCR 并输出 warning；模拟 `Prepare GitHub Release notes` 输出完整 1.1.0 CHANGELOG 段与双仓库拉取命令 | 通过 |
| 前端 i18n/构建 | `cd web && corepack pnpm run check:i18n && corepack pnpm run build && corepack pnpm run typecheck` | 通过（925 keys 对称；171 modules；`mybilibili@1.1.0`） |
| Go 静态 | `gofmt -l cmd internal`、`go vet ./...`、`go build ./...` | 通过 |
| Go 全量测试（race） | `CGO_ENABLED=1 go test -race -count=1 ./...` | 通过（13 个包全部 ok，EXIT=0） |
| Shell / Dockerfile 门禁 | `sh -n scripts/entrypoint.sh`、`bash -n build-and-push.sh`、shellcheck（docker `koalaman/shellcheck:v0.10.0`）检查 `scripts/entrypoint.sh` 与 `build-and-push.sh`、hadolint 2.12.0（`run-hadolint.sh`）、`dockerfile-check.sh` | 全部通过（hadolint 1/1，dockerfile-check FAIL 0/WARN 0） |
| Compose 与本地脚本 | `docker compose config -q`、`docker compose --env-file .env.example config --images` 输出 `CHANGE_ME/bili-bak:1.1.0`；`./build-and-push.sh --dry-run` 退码 0 且 `.env` sha256 未变化；`git ls-files -s build-and-push.sh` = 100755 | 通过 |
| Secrets 检查 | `command -v gh` | 本机未安装 gh CLI，无法执行 `gh secret list`；需在配置好 gh 的终端确认 `DOCKERHUB_USERNAME` / `DOCKERHUB_TOKEN` 存在（不打印值） |
| 工作区检查 | `git status --short`、find 临时 .log/.sqlite-wal/release-body.md | 仅预期版本/发布/文档文件修改，无临时测试产物 |
