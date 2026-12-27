# Phase 3 引擎 3（internal/queue）测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 租约锁 `go_locks` | Acquire 互斥（第二持锁者失败）、Release 后重取、错误 owner 不能续期/释放、TTL 过期后被自动接管、Renew 延长租期、RunExclusive 只执行一次 | `internal/queue/locks_test.go` |
| 缓存 `go_cache` | Set/Get 往返、TTL 过期（注入时钟）、SetNX 去重后过期可重入、Increment 从缺失/既有/过期中累加且保留原 TTL、负增量、Delete、PurgeExpired、SetJSON/GetJSON、与 Phase 2 `stat_videos_size` 键值格式兼容 | `internal/queue/cache_test.go` |
| 任务模型与注册表 | 21 种 Job Type 常量、`DefaultJobSpecs` 覆盖与合法值、`Register(jobType, fn)` 覆盖/查询、未知类型回落默认 spec、`Job.Decode` | `internal/queue/registry_test.go` |
| `go_jobs` 持久化 | Enqueue 默认队列/尝试次数、unique_key 去重返回既有 id、RunAt 延迟、原子抢占不重复（多 goroutine 并发 Claim 各自不同 id）、Complete/FailFinal/RetryLater 状态与时间、Cancel 仅 pending、ReclaimStuck 超时回收（attempts<max → pending，>=max → failed） | `internal/queue/store_test.go` |
| Worker Pool | 多队列并发消费（不重复执行 + 并发度不超限）、队列路由隔离（未配置队列不消费）、失败指数退避重试后耗尽转 failed（次数有限、无死循环）、单任务超时控制（context 超时后继续处理下一任务）、处理器 panic 恢复、优雅停机等待在飞任务完成、强制停机取消 context、`mail` 队列默认并发 1 | `internal/queue/pool_test.go` |
| `download_queue` 协调 | unique_key 格式（`video:{part}`/`audio:{id}`）、活动任务去重、终态可复用重置、NextBatch 优先级/ID 排序、MarkRunning/MarkPending/MarkDone/MarkFailed、MarkRetryOrFailed（MAX_RETRIES=3 后转 failed、`[retry N]` 前缀）、stuck 600s 回收、7 天历史清理 | `internal/queue/downloadqueue_test.go` |
| 调度映射 | 7 种频率 → Cron 表达式精确映射、`TimeToCron`（含非法值）、18 项任务注册表键序/默认频率时间/withoutOverlapping/运行时闸门、非法 frequency/time/JSON 回落默认值 | `internal/queue/schedule_test.go` |
| 调度器热重载 | `Reload` 读写 `scheduled_tasks` 后快照更新且不产生重复条目、禁用任务不执行、闸门开关（favorite_sync_enabled 等）跳过、withoutOverlapping 锁生效（并发只跑一次）、`NextRun` 落在 Asia/Shanghai、定时轮询兜底 reload、Start/Shutdown 干净退出 | `internal/queue/scheduler_test.go` |
| Telegram | `httptest` 假服务校验 `/bot{token}/sendMessage` 路径与 form（chat_id/text/parse_mode/disable_notification）、`{ok:true}` 成功、非 200/非 ok 失败、禁用时跳过、默认 API URL 回落、自定义 API URL、错误信息不含 token | `internal/queue/telegram_test.go` |
| 邮件 | `mail_config` 默认值与读取、`Configured()` 语义、未配置 `SendNow` 报错、未配置 `Queue` 跳过并记日志、配置后 `Queue` 入队 `send_mail`（mail 队列/3 次尝试）、本地假 SMTP 服务器验证 SendNow 实际投递（From/To/Subject/正文） | `internal/queue/mail_test.go` |
| 通知编排 | Cookie 过期/分 P 下载完成/视频冻结（frozen false→true 判定）三类事件：入队 job、Telegram HTML 发送、邮件入队、未配置跳过不报错、`Register` 注册 4 个处理器、事件载荷字段 | `internal/queue/notify_test.go` |


# Phase 2 系统/设置/Cookie/队列/Auth 测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 设置 | GET /api/settings 22 键/排除 cookies_content 与 installed_datetime/PHP 真值回落 | `internal/api/system_tools_handler_test.go` |
| 设置 | POST /api/settings JSON 双引号编码、text/plain 裸 JSON 容错、只 upsert 请求键、422 校验、只读 403 | 同上 |
| 安全 | security/status 布尔；api-key 首次生成/0600/绝对路径/rotate 旧 key 失效；禁用 404 | 同上 |
| 密码 | password-login 成功原子改密、当前密码错误 422、长度校验 422 | 同上 |
| Cookie | exist/status、multipart text/plain 上传、JSON 字符串入库、只读 403 | 同上 |
| 系统 | system/info 主库计数 + CommentReadDB 评论/表情计数 + 弹幕文件合计 + PRAGMA db_size + 媒体大小；冷缓存限时<100ms、后台单次扫盘/1h TTL/取消退出 | `internal/api/system_tools_ops_test.go` |
| 定时 | scheduled-tasks 7 频率/18 任务/默认值与 DB 当前值回落 | 同上 |
| 日志 | laravel.log 末 1000 行、未知 type 200 提示、clear 截断/缺失 404、logger 环形缓冲 + SSE | 同上 |
| 队列统计 | queue-stats go_jobs pending 分组、maintenance metadata 下拉/队列 | 同上 |
| 运维 | run-command 未知 400、clear-queue 白名单 500/成功、calc-stats 写 go_cache | 同上 |
| 通知 | test-mail 未配置 HTTP200 code=1；test-telegram 缺参 422/本地假服务成功 | 同上 |
| 下载队列 | 列表 14 键/cover+pivot/image_url、stat 五键、cancel/retry/priority 状态与 422 | `internal/api/download_queue_handler_test.go` |
| SSO | redirect 302/state cookie、callback 校验 400/换 token+userinfo 签发 sso_ticket secure+Lax、logout end_session+清 cookie、缺 client_id 500 | `internal/api/auth_routes_test.go` |
| 密码/本地登录 | 登录页/密码生成 0600、错误 302/限流 Retry-After、成功 signed ticket、logout 清 cookie；local 路由无开关限制 | 同上 |
| 路由验收 | buildAPIRouter 45 条 /api 路由、Auth 8 条路由、NewRouter /up、/storage 无鉴权 Range、media-usage 404 | `internal/api/router_routes_test.go` |

# Phase 3.5A（internal/jobs 21 Job + 18 定时任务接线）测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 注册完整性 | `RegisterAll` 注册 21 种核心 Job + 9 种运维辅助 Job；`WireScheduler` 绑定 18 项 scheduled_tasks；`RegisterAll` 自动调用 `WireScheduler` | `internal/jobs/jobs_integration_test.go` |
| 收藏夹/视频同步 | fake B 站 created/list + resource/list + view：favorite_lists / videos / favorite_list_videos / video_parts 落库；分页清理跟踪与封面/评论副作用入队 | 同上 |
| 过滤与 download_queue | `name_exclude` 入队前拦截；`duration_video_exclude=120min` 边界；scan→download_queue pending→ProcessDownloadQueue→running→download_video(fake yt-dlp)→done + `.mp4`/`.hash`；known size 的 `size_exclude` MB 判定 | 同上 |
| 评论/弹幕 | comments.sqlite 拆分标记下评论与 comment_users 写入三表；`download_comments` 不修改 `videos.comments_updated_at`；`download_danmaku` 合并 legacy+新弹幕写 `{cid}.json.gz`、danmaku_files upsert、清 legacy、写 danmaku_downloaded_at 且不改 comments_updated_at | 同上 |
| 通知/风控 | PullVideoInfo -404：invalid=1、frozen=1（已下载）且派发 notify_video_frozen；HTTP 412 触发全局熔断、后续请求直接 CircuitOpen 且不再访问上游 | 同上 |
| 定时任务语义 | `comments_download` 统一默认 incremental=20 → limit=local+20/sleep=0/comments-batch 且刷新 comments_updated_at；显式 incremental=0 → limit=null 自适应；04:xx `update_fav_videos` 让位全量不投递 | 同上 |
| 封面 | `download_cover_image` 下载 images/{name}、covers/coverables 写入、成功后 debounce 投递 rebuild_videos_cache | 同上 |
| API 接通 | `POST /api/settings` 含 scheduled_tasks 保存后触发 Scheduler.Reload；不含时不触发；`GET /api/cookie/status` 走 bilibili.Client；test-telegram 走 queue.TelegramSender；test-mail 走 queue.MailSender；download-queue retry 成功入队 trigger_process_download_queue | `internal/api/jobs_wiring_test.go` + 既有 api 测试 |

# Phase 3.5B（29 条 CLI 运维子命令 + Web 维护工具箱闭环 + 单二进制入口/优雅停机）测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 注册完整性 | `internal/cli` 注册全部 29 条 §3 子命令（含 Legacy `scheduled-rate-limit:status` / `app:upgrade-redis-to-sqlite`），`--help`/`help`/`list` 输出 29 条中文说明；短别名可用 | `internal/cli/registry_test.go` |
| 参数校验 | 未知命令拒绝；全部 29 条 `--help` 只打印用法不触发 DB；`sync-media` 无动作/`scan-cover-image` 非法 target/`database-maintenance` 无动作/`split-comments-db` 多动作/`archive-legacy-comments` `--drop` 无 execute/密码与 API Key 长度拦截/位置参数校验 | 同上 |
| 转码模式 | `app:transcode-all` 默认 `--hwaccel=cpu` 即使 `transcode_config.hwaccel=qsv` 仍派发 mode=cpu；显式 `--hwaccel=auto` 读配置得 qsv；`--hwaccel=cuda` 模式校验拒绝；开关非 on 跳过；`--status` 不派发 | `internal/cli/transcode_test.go` |
| 无外网维护命令 | 样本库 temp 副本上执行 calculate-system-stats（9 个 go_cache 键）、database-maintenance --init/--analyze、download-diagnose（报告 + prune/reset-stale）、sync-mobile-videos、fix-freeze-status、danmaku-migrate dry-run、comments-backfill-users、comments-reclaim-space、cleanup-orphan-data、make-human-readable-names、optimize-images | `internal/cli/maint_test.go` |
| 认证/密钥/Legacy | password-login 查看/设置/轮换（0600+长度校验）、sso-local-password 轮换、api-key 生成/设置/轮换、stats:send 关闭跳过、scheduled-rate-limit:status list/reset、upgrade-redis-to-sqlite | `internal/cli/auth_legacy_test.go` |
| 分库/归档 | split-comments-db --status/--rollback（旧表缺失防呆与 --force）/--execute（复制+校验+marker+DDL 去外键）；archive-legacy-comments 闸门拒绝、归档/--drop/--restore 全链路 | `internal/cli/split_test.go` / `archive_test.go` |
| 手动同步/下载派发 | sync-media 六类动作（fav-list/fav-videos/fav-page/subscriptions/fix-invalid/video-parts/download）；download-all-comments 轮询默认 incremental=20（limit=local+20/sleep=0/comments_updated_at 刷新）+ 单视频 limit；danmaku-download/download-tags/update-video-stats/scan-video-file/scan-cover-image | `internal/cli/dispatch_test.go` |
| 维护工具箱闭环 | Web `run-command` 白名单（未知/clear-queue/scan-cover target）→ 短命令同步调用 CLI（calc-stats 写缓存）→ 长命令写 go_jobs `run_cli_command`（携带子命令与参数）；`run_cli_command` 处理器真实执行 CLI 并把输出写入 logger 环形缓冲（SSE 可见） | `internal/cli/maintenance_test.go` + `internal/api/system_maintenance_cli_test.go` |
| 单二进制入口 | `--help`/`list` 不依赖库输出 29 条；CLI 子命令模式初始化双库执行后退出码 0，未知命令退出码 1 | `cmd/server/main_test.go` |
| 优雅停机 | 随机端口（PORT=0）起服 → `/up` 200 OK → `/api/system/info` 200 返回版本/时区 → cancel → serve 干净返回 nil（HTTP→Scheduler→WorkerPool→DB 关闭顺序）且 goroutine 回落无明显泄漏 | 同上 |


# 容器化与发布链路（Dockerfile / compose / build-and-push）测试点

| 范围 | 测试点 | 验证方式 |
| --- | --- | --- |
| Dockerfile 结构 | 首行 `# syntax=docker/dockerfile:1`；基础镜像全部锁到 `major.minor.patch`（node / golang / python）；无 `:latest`；Runtime 阶段无 `COPY . .`；ENTRYPOINT/CMD 为 JSON 数组 | `dockerfile-check.sh` G-01/G-02/G-03/G-04/G-12 |
| Dockerfile 运行时 | 非 root（入口 `PUID/PGID` 降权 + `setpriv --clear-groups`，禁止 PUID=0）；`HEALTHCHECK 30s/5s/15s/3` 打 `/up`；`EXPOSE 8081` 与 `PORT` 一致；OCI 五项 LABEL；`APP_VERSION` 注入并落 `/app/VERSION` | `dockerfile-check.sh` G-05/G-09/G-10/G-19/G-20 + `docker run ... cat /app/VERSION` |
| 缓存与源 | apt `--no-install-recommends` + 同层 `rm -rf /var/lib/apt/lists/*`；pip 走 cache mount 且不叠加 `--no-cache-dir`；pnpm `--frozen-lockfile`；国内源全部 `ARG` 注入（置空回落官方源） | `dockerfile-check.sh` G-06/G-07/G-15 + hadolint |
| 前端内嵌链路 | 干净检出（`web/dist` 只有 `.gitkeep`）也能构建：阶段 1 `pnpm install --frozen-lockfile` + `pnpm run build` → `COPY --from=web dist` 供 `go:embed all:dist` | 真实 `docker build`（构建上下文已剔除 `web/dist`） |
| 构建上下文 | `.dockerignore` 含受管块与 `.env`/`.env.*`/`!.env.example`；忽略 `web/dist`、`web/node_modules`、`docs/`、`testdata/`、`tests/`、`*.sqlite*`、`storage/`、`data/`；不得出现 `!.env` | `grep -qxF` 断言 + `git check-ignore` |
| compose 规范 | 无顶层 `version:`；`image` 写死 `X.Y.Z`（无 `:latest`）；变量全部 `${VAR}` / `${VAR:?}`；`security_opt: no-new-privileges` + `cap_drop: [ALL]` + 最小 `cap_add`；`logging 10m×3`；`healthcheck 30s/5s/15s/3`；`restart: unless-stopped`；`TZ=Asia/Shanghai`；Unraid 标签 | `docker compose config -q` / `--images` / `grep` 断言 |
| compose 生产挂载 | `.env` 的 `DATA_DIR`/`MEDIA_DIR` 指向既有生产双库与媒体根目录；渲染结果与旧版 mybili 容器挂载一致（`/data`、`/app/storage/app/public`）；绝不在空目录上启动 | `docker compose config` 渲染比对 + `docker inspect mybili` |
| 打包脚本 | 版本号严格 `X.Y.Z`、默认 patch +1、双标签、仅两次 push 全成功后回写 `.env`；`--no-push`/`--no-bump`/`--dry-run`/`--platform`；多架构自动 buildx 且禁 `--no-push`；重复发布保护 `--allow-overwrite`；`set -euo pipefail` + `trap` 行号 | `bash -n` + `--dry-run`（前后 `.env` sha256 一致）+ `--no-push --no-bump` 真实构建 |
| 脚本 / 按钮 | `.bat`、`.ps1` 与 `.sh` 参数语义等价；`.vscode/tasks.json` 提供 `build-push`/`build-only`/`build-dry-run`；`.vscode/settings.json` 用 `VsCodeTaskButtons` 暴露按钮 | JSON 解析 + 与标准模板逐行 diff |
| 权限与降权 | 索引模式 `100755`；镜像内入口 `COPY --chmod=0755` + `sed` 清洗 CRLF；`PUID=0` 拒绝启动；属主一致跳过递归 `chown`；非 root 启动仅补目录并透传 | `git ls-files -s` + `docker run` 观察 entrypoint 输出 |
| 脱敏 | 仓库只提交 `.env.example`（`CHANGE_ME` / `<NAS_IP>` / `<PUBLIC_HOST>` 占位）；`.env` 同时被 `.gitignore` 与 `.dockerignore` 排除；README 无真实域名/内网 IP/密钥 | `git check-ignore -v .env` + 全文 grep |
| 回归安全 | 改动不触碰生产库/媒体目录：不执行 `docker compose up`、不挂生产路径启动测试容器、不写生产数据目录 | 生产容器仍持续运行未被重建；测试容器/卷已清理 |

# 生产容器构建与降权启动修复（Trixie 底座 / QSV / 属主修正 / 4.25TB 媒体）测试点

| 范围 | 测试点 | 验证方式 |
| --- | --- | --- |
| 底座与 `non-free` | `RUNTIME_IMAGE=python:3.12.16-slim-trixie`（Debian 13）；`debian.sources` 追加 `contrib non-free non-free-firmware` 位于 `if [ -n "${APT_MIRROR}" ]` 之外，`APT_MIRROR=""` 走官方源也能装 `intel-media-va-driver-non-free` | `dockerfile-check.sh` + 实际 `docker build`（分别用国内源与 `--build-arg APT_MIRROR=""`）+ `dpkg -l` 断言 |
| 运行时环境 | 移除 `APP_DIRS`；`ENV` 含 `CHOWN_MEDIA=false`、`HOME=/app/storage/app`、`XDG_CACHE_HOME=/app/storage/app/.cache`；镜像内预建 `/app/storage/app/.cache`；`ffmpeg` 为 7.x 且 `libmfx-gen1.2` / `intel-media-va-driver-non-free` 已装 | `docker run --rm --entrypoint sh <img> -c 'env; ls -ld /app/storage/app/.cache; ffmpeg -version; dpkg -l'` |
| 健康检查 / 标签 | `HEALTHCHECK` 为 shell 形式并按 `${PORT}` 展开（改 `PORT` 后探活仍命中）；`org.opencontainers.image.licenses="LicenseRef-MITNC-1.0"` | `docker inspect` + `dockerfile-check.sh` G-09/G-10 + hadolint |
| 入口脚本语法 | POSIX `sh -n`；`HOME`/`XDG_CACHE_HOME` 显式 export；`setpriv` 优先、`--groups` 与 `--clear-groups` 互斥；保留 `su-exec`/`gosu` 兜底；`dockerfile-check.sh` G-05（`--clear-groups` 存在、无 `--init-groups`、`PUID != 0`） | `sh -n scripts/entrypoint.sh` + `dockerfile-check.sh` |
| `/data` 属主修正 | 预置 `root:root` 的 `*.sqlite` / `-wal` / `-shm`（含一层子目录）在启动后被修正为 `PUID:PGID`；`find -maxdepth 2` 失败路径回落 `chown -R` | 临时目录 + `docker run -v` 观察 `stat -c '%u:%g'` |
| 非递归边界 | `CHOWN_MEDIA=false` 时 `/app/storage/app/public/videos/nested.mp4`（深层文件）属主 **不被** 改动；顶层与 7 个一级子目录被修正；`CHOWN_MEDIA=true` 时才递归 | 临时目录 + `docker run -v` 前后 `stat` 对比 |
| 降权身份 | Unraid 模拟 `PUID=99`/`PGID=100`：`id` 输出 `uid=99 gid=100`；`/dev/dri` 存在时附加组含渲染节点 GID；`/dev/dri` 不存在时回落 `--clear-groups` | `docker run --user 0 ... id` + 伪 `/dev/dri` 目录（文件 GID != PGID） |
| yt-dlp 可写性 | 降权后 `HOME=/app/storage/app`，可创建/删除 `/app/storage/app/cookie.txt` 与 `.cache` 下文件；`/root` 不可写（验证不再依赖 `/root`） | `docker run` 内 `sh -c 'echo x > $HOME/cookie.txt && rm $HOME/cookie.txt'` |
| 硬件转码 | 无 `/dev/dri` 环境：`ffmpeg -init_hw_device qsv` 预期失败（环境限制）；镜像内 ffmpeg/QSV 运行时版本匹配（7.x + `libmfx-gen1.2`）→ 有核显实机可通过 `h264_qsv` | 版本断言 + 记录环境限制 |
| 部署配置与文档 | `docker-compose.yml` / `.env.example` 含 `CHOWN_MEDIA`（默认 `false`）与 `PUID=99`/`PGID=100` 说明；已清理 `APP_DIRS`；`README.md` 含经入口脚本降权执行 `docker exec` 的运维命令、分层属主策略、Trixie/QSV 与许可证标签说明 | `docker compose config` + `grep` 断言 |
| 构建脚本 | `build-and-push.{sh,ps1,bat}` 未硬编码 `RUNTIME_IMAGE`/`bookworm`（底座只在 `Dockerfile` 的 `ARG` 内） | `grep -n 'bookworm\|RUNTIME_IMAGE'` |
| 范围红线 | 未改动 `cmd/`、`internal/`、`web/src/`；未执行 `docker compose up` / 不触碰生产挂载点 | `git status --short` |

# 运维工具箱参数与 B 站字段容错修复（`--fav` 科学计数法 / bool 字段）测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 工具箱数字参数（回归生产 `--fav 非法: 非法整数: "1.24416686e+08"`） | `DecodeJSONBodyUseNumber` 保留数字字面量为 `json.Number`（对照 `DecodeJSONBody` 仍得 float64）；空体/非法 JSON/末尾多余内容语义与 `DecodeJSONBody` 一致 | `internal/api/json_test.go` |
| 工具箱 API 入参 | `POST /api/system/maintenance/run-command`：`favId` 为 JSON 数字（124416686/953972086）时 `run_cli_command` payload 为 `--fav=124416686`（无 `e+08`）；`page1` 为 `true/false/1/0` 的布尔与数字形态；`type=sub` 忽略 `favId`；科学计数法字面量原样透传；非法 JSON 仍返回 500 `{success:false,message:"执行失败: …"}` | `internal/api/system_maintenance_cli_test.go` |
| 服务层参数转换 | `maintenanceStringParam`：`float64` 整数值输出十进制整数（124416686 → `124416686`）、`json.Number` 原文、`int/int64/bool/float32/缺键`；`maintenanceBoolParam`：`json.Number` 0/1/0.5/非法值；`maintenanceIntParam`：`json.Number` 整数/科学计数法/非法值/默认值 | `internal/service/system_ops_params_test.go` |
| CLI 整数解析 | `parseInt64Loose`：十进制、正负号、`1.24416686e+08`/`124416686.0`；拒绝 `1.5`/`abc`/`12abc`/`1e300`/`NaN`/`Inf`/`0x1f`；`parseOptionalInt64` 空串→0、错误信息保持 `非法整数: "abc"`；`optionalPositionalInt64` 正整数与科学计数法位置参数 | `internal/cli/helpers_test.go` |
| 工具箱端到端 | 服务层 `sync-target` 传 `float64`/`json.Number`/科学计数法/字符串 `favId` 时 payload 正确；`app:sync-media --fav-videos --fav=1.24416686e+08` 真正派发 `update_fav_videos`（payload `{"fav":124416686,"page":1}`）；`run_cli_command` 处理器执行历史坏参数任务成功 | `internal/cli/maintenance_test.go` |
| `FlexInt` 容错解析 | 整数/负数/大整数、浮点（截断）、`true/false`、字符串数字/`true`/`false`/空串、`null`；拒绝对象/数组/`"abc"`；序列化仍输出整数 | `internal/bilibili/flex_test.go` |
| UP 主投稿（生产 `UpArchiveVideo.item.state` bool 失败） | `GetUpVideos` 解析 `"state":true/false/0` 条目成功，其余字段与 `last_aid` 不受影响 | 同上 |
| 视频详情（生产 `VideoInfo.is_upower_exclusive` bool 失败） | `GetVideoInfo` 解析 `is_upower_exclusive`/`is_union_video`/`state` 为 bool 成功（1/1/1） | 同上 |
| 其它 `state` 字段统一容错 | `FavFolder`/`FavFolderInfo`/`ArchiveVideo`/`SeasonMeta`/`SeriesMeta`/`VideoTag` 等 `state` 字段改用 `FlexInt`，序列化仍为整数 | `internal/bilibili/types_*.go` + `flex_test.go` |

# 运维页面改造 + B 站交互（WBI / 本地化 / 品牌）测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| WBI（nav -101 容错） | nav 返回 `code=-101` 且带 `data.wbi_img` 时：`GetCommentMainPage`、`GetDanmaku`、`GetVideoPartFromWbiApi` 均能签名成功（query 含 `w_rid`/`wts`，nav 仅请求 1 次）；`-101` 且 `data=null` 仍报错（`ErrWBIKeysUnavailable`/Cookie 过期）；`GetNavInfo`/`GetCurrentUser`/`CheckCookie` 仍严格按 -101 返回失败/`false` | `internal/bilibili/wbi_nav_test.go` |
| `/api/system/info` Go 运行时信息 | 新增 `go_version`/`go_os`/`go_arch`/`num_cpu`/`gomaxprocs`，取值与 `runtime.*` 一致；`database_version` 为版本号；兼容字段 `php_version`/`php_sapi`/`php_cli_version`/`laravel_version` 仍存在 | `internal/api/system_tools_ops_test.go`（`TestSystemInfoGoRuntimeFields`） |
| 日志读取来源（合并日志页） | 环形缓冲优先（有内容即返回，忽略 legacy 文件）；环形缓冲为空时回落 `storage/logs/laravel.log`；两者皆无时返回 `No logs found for [type] at path: ...` | 既有 `TestLogsReadClearAndRingBuffer` + 新增 `TestClearLogsWithoutLegacyFileClearsRingBuffer` |
| 清空日志 | 无 legacy `laravel.log` 时清空仍成功（清空环形缓冲）；清空后新日志可见、旧日志不可见；`supervisor` 缺文件仍 404；已知类型文件存在时仍截断为 0 字节 | 同上 |
| 日志格式化 / 文案 | `FormatLogEntry` 输出 `[ts] LEVEL: message k=v`（无 `production.` 前缀，attrs 键排序）；`horizon_snapshot` 任务日志为 `jobs: 队列监控快照已记录（go_jobs）`（不含 horizon/Redis/Laravel/PHP 字样） | `internal/service/log_format_test.go`、`internal/jobs/system_jobs_test.go` |
| 静态资源（logo / favicon） | `web/public/assets/images/{favicon.svg,logo-white.svg,notfound.webp}` 进入 `web/dist/assets/images/`；SPA 处理器在根路径与 `/mybili` 子路径均返回 200 且 Content-Type 为 `image/svg+xml` / `image/webp`；`dist/index.html` 标题为 `Bili-bak` 且无 `Mybili` 残留 | `web/embed_test.go`（`TestDistImageAssetsServed`、`TestDistIndexTitleAndBrand`） |
| 前端品牌与文案（构建产物断言） | 构建产物含 `Bili-bak`、`Go 队列积压探针`、`p4ccu/bili-bak`；不含 `Laravel 业务`/`守护进程`/`Horizon 队列`/`Mybili`/`PHP 版本`/`Laravel 版本`/`abcdpm/mybili` | `npm run build` + `grep` 断言（见 test-report） |
| 前端类型检查 | `npx vue-tsc -b` 无新增错误（仅剩 `VideoView.vue` 4 处既有错误） | `web` 目录 |
| 生产只读巡检（不改数据） | 容器健康、Cookie `exist=true/logged=true`、队列 pending=0、`download_queue` failed=10（均为 2026-12-23 legacy 记录）、`/dev/dri` 存在（GID 18）、`/data` 与媒体挂载可读写 | `docker inspect/logs/exec curl`（见 test-report） |
| B 站公网只读探针 | 匿名（无 Cookie）下 `GetVideoInfo`/`GetVideoParts`/`GetVideoTags`/`GetDanmaku`（1402 条）/`FetchVideoComments`（20 条）均成功；`yt-dlp 2026.12.12` 以仓库参数 `-f bestvideo+bestaudio/best --playlist-items 1` 模拟解析成功 | 临时探针测试（已删除）+ `docker run --rm bili-bak:local yt-dlp --simulate` |

# 视频/弹幕/评论无法下载修复（自动链路补全 + 头像封面去重）测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 分P → 下载/弹幕联动 | `enqueuePartFollowUps`：未下载分P → `scan_video_local_file{download:true}`（slow）；未抓/超过 7 天弹幕 → `download_danmaku`（slow）；已下载且 7 天内抓过弹幕的分P不派发；`unique_key` 形如 `scan_video_local_file:<id>`/`download_danmaku:<id>`；重复调用幂等去重；`danmaku_download_enabled=off` 时仅派发下载检查 | `internal/jobs/part_followups_test.go`（`TestEnqueuePartFollowUps`） |
| 收藏同步触发拉分P | 收藏夹同步新视频 → 派发 `pull_video_info`（bvid）与 `download_comments`；重复同步不重复派发；`page` 变化 → 重新派发 `pull_video_info`；已有 coverables 的 UP 头像不再重复派发 `download_cover_image` | 同上（`TestSyncFavoriteVideoItemTriggersPartSync`） |
| `pull_video_info` 联动 | 拉取视频信息建 2 个分P → 自动派发 2 个 `scan_video_local_file` + 2 个 `download_danmaku` | 同上（`TestPullVideoInfoEnqueuesFollowUps`） |
| `no_parts_valid` 兜底联动 | 每小时补建分P后同样自动派发下载检查与弹幕下载 | 同上（`TestUpdateNoPartsValidVideoEnqueuesFollowUps`） |
| 生产只读诊断依据 | 目标视频 `BV17uSnzhEjw` 在库中 `video_parts=0`、`download_queue` 无记录、`comments=0`；`go_jobs` 无任何 `scan_video_local_file`/`download_danmaku` 历史；`download_comments`(job 548) 因旧镜像 bool 反序列化 bug 3 次失败；`download_cover_image` 22,367 条（11,316 唯一 payload，最高重复 210 次）确认头像重复派发 | 只读 SQL/接口查询（见 test-report） |

# nav 响应字段类型漂移修复（`NavInfo.money` 小数）测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| nav 字段兼容 | 登录态 `nav` 返回 `money: 908.2`（小数）与 `email_verified: true` 时 `GetNavInfo`/`GetCurrentUser` 解析成功（Money=908.2、EmailVerified=1） | `internal/bilibili/wbi_nav_test.go`（`TestGetNavInfoToleratesFloatMoney`） |
| WBI 隔离 | nav 其它字段类型漂移（如 `money:"not-a-number"`）使严格 `GetNavInfo` 报错时，仅解析 `wbi_img` 的 WBI 取键仍成功，`GetCommentMainPage`/`GetDanmaku` 不受影响 | 同上（`TestWBIFetchIsolatesNavFieldDrift`） |
