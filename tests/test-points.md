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

# 生产日志修复：412 风控（兼容旧版方案）、头像权限、合集 -404 与视频日志 BV/标题测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 熔断回调 | `BreakerConfig.OnTrip` 仅在首次触发/冷却延长时回调（已打开重复 Trip 不重复回调）；回调在锁外执行（回调内读 `Status()` 不死锁）；`TripFor` 延长触发回调、缩短冷却不触发 | `internal/bilibili/breaker_test.go`（`TestCircuitBreakerOnTripCallback`） |
| 持久化 suspend 门禁 | 进程重启（内存熔断器关闭）但 `go_cache bilibili:suspend` 未到期时，客户端在任何上游请求前返回 `CircuitOpenError{Source:"bilibili:suspend"}` 且上游零请求；到期后自动放行 | `internal/bilibili/suspend_gate_test.go` |
| 412 suspend 持久化 | 熔断触发时写入 `bilibili:suspend`（值为恢复时间 Unix 秒，`expires_at`=until）并安排 `bilibili_suspend_resume`（unique_key 固定）；冷却顺延更新已有 pending 恢复任务 run_at 不重复入队 | `internal/jobs/risk_control_test.go`（`TestRiskControlHookPersistsSuspendAndSchedulesResume`） |
| 恢复任务 | 暂停未结束执行恢复任务返回 `DeferError`（不提前清缓存）；结束后重置熔断器、删除 suspend 缓存并入队 `trigger_process_download_queue` | 同上 |
| B 站任务门禁 | suspend 期间所有 B 站依赖任务直接延后不触达上游；执行中 `RiskControlError` 转为 `DeferError`；普通错误保持原样不误判风控 | `internal/jobs/risk_control_test.go`（`TestGateBilibiliDefersWhileSuspendedAndOnRiskError`） |
| 下载槽位归还 | yt-dlp 输出 412：触发熔断并持久化 suspend、`download_queue.status` 归还 `pending` 且 `retry_count` 不变、任务干净退出（不消耗 attempts）；暂停期间被派发的下载任务同样归还槽位、不执行 yt-dlp | `internal/jobs/risk_control_test.go`（`TestDownloadVideo412DefersAndReleasesDownloadQueue`、`TestGateBilibiliReleasesDownloadQueueDuringSuspend`） |
| 队列延后机制 | `queue.DeferError` 让任务退回 `pending`、回退 attempts（不消耗重试次数）、`run_at=Until`；到期后重新执行成功；延后日志含 labeler 视频字段且不产生“任务最终失败” | `internal/queue/defer_test.go`（`TestPoolDeferErrorDefersWithoutConsumingAttempt`） |
| 队列日志视频字段 | 最终失败/重试/延后日志合并 labeler 注入的 `video_id/bvid/title` | `internal/queue/defer_test.go`（`TestPoolFinalFailureLogIncludesLabelerAttrs`） |
| 风控风暴错峰 | 批量收藏夹分页同步（`update_fav_videos` / `update_fav_videos_all` / `fix_invalid_fav_videos`）首条立即、后续按 `FavVideoSyncStagger`(1.5s) 递增 `run_at` 错峰派发（降低 fav/resource/list 持续打满触发 412） | `internal/jobs/risk_control_test.go`（`TestEnqueueFavVideosStaggersBulkPages`） |
| 合集 -404 | 上游 `seasons_archives_list` 返回 `-404 啥都木有` 时不重试报错：WARN 日志带 `subscription_id/name/mid/season_id`、刷新 `last_check_at`、任务成功（series 同理） | `internal/jobs/risk_control_test.go`（`TestSeasonsSubscription404SkipsGracefully`） |
| 头像权限（root 属主旧文件） | `WriteFileAtomic` 以同目录临时文件 + rename 替换只读既有文件（旧版 root:root 0644 在降权后可写目录中可被替换），无临时文件残留、权限符合预期；图片优化器先移除旧 `.webp` 目标再转换 | `internal/media/fsutil_test.go` |
| 视频日志 BV/标题 | 队列日志 labeler 覆盖 `video_part_id`/`video_id`/`bvid`/`model_type=video`（含 `video` 字段冻结通知）；UP 头像封面不误报；评论头像失败等 job 内日志携带 `video_id/bvid/title`（`processCommentAvatar` 回归）；yt-dlp/转码/弹幕存储/Emby 硬链失败日志透传视频字段 | `internal/jobs/risk_control_test.go`（`TestJobLogLabelerIncludesBVIDAndTitle`、`TestCommentAvatarWarningIncludesVideoIdentity`） |


# 进度页下载标注 / UP 头像 / 存量补偿 / 转码 / 设置表单 / 旧队列清理测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| yt-dlp 进度解析 | `[download] 12.3% of ... at 1.23MiB/s` / `Unknown B/s` / `100% ... in` / KiB/s 解析百分比与字节/秒；非进度行忽略 | `internal/media/progress_test.go` |
| 子进程流式行回调 | `ExecRunner` 设置 `OnLine` 时按 `\r`/`\n` 切分实时回调且完整保留 `Output`；不设置 `OnLine` 行为不变 | `internal/media/progress_test.go`、`internal/media/exec_test.go` |
| 进度表与完成清理 | `DownloadRequest.TrackKey` 开始登记、收到 yt-dlp 进度行后更新百分比/速度、下载结束（成功/失败）清理条目 | `internal/media/progress_test.go` |
| 进度页活动下载接口 | `GET /api/progress/downloads`：running 优先、pending 计数；running 返回实时 `progress`/`speed`（1 位小数/字节每秒）；清空后 `list:[]` 非 null；路由总数 46（旧 45 + 新增 1） | `internal/api/progress_downloads_test.go`、`internal/api/router_routes_test.go` |
| 进度页 UI | `ProgressView.vue` 每 2s 轮询活动下载接口；灰色封面叠加「待下载」或「下载中 XX% + 速度 + 进度条」，不改 `/api/progress` 既有契约；`npm run typecheck` + `npm run build` 通过 | `web/src/pages/ProgressView.vue`、`web/src/api/video.ts` |
| UP 主头像缺失 | 详情页 `upper.cover_info.cover_image` 按 `coverables.coverable_id = upper.mid` 解析（非 upper 自增 ID），修复生产视频「11.26 李大霄直播…」UP 头像缺失 | `internal/service/video_service_test.go`（`TestVideoDetailUpperAvatarCoverByMid`） |
| 存量分 P 补偿 | `updateNoPartsValidVideo` 额外扫描「有分 P、无下载路径、无活动 download_queue」的有效视频，补派 `scan_video_local_file{download:true}` 与 `download_danmaku`；24h 缓存防重复；覆盖生产 00:30 旧版本遗留的「好晕，难道是晕碳了吗」等视频 | `internal/jobs/part_followups_test.go`（`TestUpdateNoPartsValidVideoBackfillsExistingParts`） |
| 自动转码 / iOS | 新下载成功自动入队 `transcode_video`；ffmpeg 模板统一 `-pix_fmt yuv420p` + `-ac 2` + AAC 128k + `+faststart`；硬件编码（qsv/nvenc）失败自动清理半成品并回退 CPU 重试，成功后回写 `mobile_download_path`；生产实测 QSV 在 PUID=1000+render 组可用、输出 H.264 High yuv420p + AAC LC | `internal/jobs/jobs_integration_test.go`、`internal/jobs/transcode_test.go`、`internal/media/ffmpeg_args_test.go` |
| 设置页开关与表单 | 9 个开关逐一 on/off 保存且 DB 为 JSON 字符串；过滤（含字符串形态 custom_size）/fav_exclude/定时任务/评论配置/转码配置/Telegram/邮件配置完整回读；非法枚举、越界、非法邮箱、启用 Telegram 缺 token 返回 422；前端 `custom_size` 改用 `v-model.number` | `internal/api/settings_forms_test.go` |
| 旧 PHP 队列清理 | 移除空闲 `bilibili-rate-limit` Worker 组（无任何 Job 入队该队列；Go 由共享限流器 + 412 熔断 + suspend 缓存替代）；队列拓扑测试更新为 5 组 | `internal/queue/pool_test.go` |
| 前端类型回归 | 修复 `VideoView.vue` 既有 4 个 TS 类型错误（`FavVideo`/`cover_image_url`/`upper_name`/`danmaku_count`），`npm run typecheck` 0 错误 | `web/src/api/fav.ts`、`web/src/pages/VideoView.vue` |

# 412 反复触发 / 恢复雪崩 / 积压去重错峰测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 风控暂停期定时派发闸门 | suspend 生效时 `update_fav` / `update_fav_videos` / `update_fav_videos_all` / `fix_invalid_fav_videos` / `comments_download` / `video_stats` / `update_subscription` / `no_parts_valid` 8 个定时任务均跳过且不产生任何 `go_jobs`（`no_parts_valid --force` 可显式绕过） | `internal/jobs/risk_control_test.go`（`TestScheduledBilibiliTasksSkippedWhileSuspended`） |
| 恢复前积压去重 | `handleBilibiliSuspendResume` 执行前按 `(job_type,payload)` 将重复 pending 置为 `cancelled`（`last_error=deduplicated pending duplicate`），不同 payload 的 `pull_video_info` 保留 | `internal/jobs/risk_control_test.go`（`TestPrepareBilibiliResumeDedupesAndSpreads`） |
| 恢复后错峰释放 | 剩余 pending B 站任务在 30 分钟内均匀错峰（最小 1.5s / 最大 30s），首个 `run_at` 晚于恢复时间且跨度 >1.5s，避免恢复瞬间 5000+ 任务同时到期再次 412 | 同上 |
| 恢复不重置退避 | 熔断器自然到期恢复时不调用 `Reset()`（保留 strikes，连续 412 才能 2h→4h→8h 指数退避）；仅熔断器仍打开时才重置 | `internal/jobs/risk_control_test.go` + 代码审查 |
| `fix_invalid_fav_videos` 按页扇出 | 定时与 CLI `--fix-invalid` 均按收藏夹 `media_count/40` 逐页派发、page 从 1 开始、每页唯一 key `fix_invalid_fav_videos:<fav>:<page>`、按 `FavVideoSyncStagger` 错峰；不再出现 page=0 任务；`handleFixInvalidFavVideos` 收到 page<=0 仅处理第 1 页，不再单 Job 循环全部收藏夹所有页 | `internal/jobs/risk_control_test.go`（`TestFixInvalidFanoutPerPage`）、`internal/cli/dispatch_test.go`（`TestSyncMediaDispatch`） |
| 定时/CLI 任务唯一 key | `update_fav_videos` / `fix_invalid_fav_videos` / `update_subscription` / `update_fav_list` / `pull_video_info` / `download_comments`（批处理）均带 `unique_key`，pending/running 期间重复调度不再堆积重复任务 | `internal/jobs/risk_control_test.go`、`internal/jobs/part_followups_test.go`、`internal/cli/dispatch_test.go` |
| 生产积压清理脚本 | `/tmp/bili-bak-prod-dedupe.py --apply`：仅操作 `go_jobs`（uid=1000:100），幂等去重 pending + 从 suspend 截止后 3s 起按 30 分钟窗口错峰重排 `run_at`；16:02:35 二次执行捕获暂停倒计时期间新增重复任务 | 生产只读+运维操作记录（见 test-report） |

# 会话页交互优化 + Cookie 加密自动同步（油猴脚本 / 设置密钥）测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 加密协议 / 向量互通 | SHA-256 派生密钥 + AES-256-GCM（AAD `bili-bak-cookie-push:v1` + 12B Base64URL nonce + 绑定 `version/timestamp/nonce`）加解密往返；错误密钥/篡改密文认证失败；过期时间戳、版本错误、nonce 长度错误；Node WebCrypto 按油猴脚本同算法生成的固定密文向量可被 Go 解密并还原 cookies | `internal/api/cookie_push_test.go`（`TestCookiePushCryptoRoundTripAndFailures`、`TestCookiePushInteropWithUserscriptVector`） |
| 推送密钥文件 | 自定义密钥 16–128 位 trim、空/过短/过长/控制字符拒绝；随机生成 43 位 base64url；文件权限 0600；缺失密钥返回 `ErrCookiePushKeyNotConfigured` | `internal/api/cookie_push_test.go`（`TestCookiePushKeyFileAndNormalization`） |
| 设置密钥接口 | `GET /api/settings/cookie-push-key` 未配置返回 `configured=false/key=""` 且不自动创建；非法自定义密钥 422 `errors`；保存自定义密钥 0600；`rotate:true` 生成新 43 位密钥并回读；只读开关 403 | `internal/api/cookie_push_test.go`（`TestCookiePushKeyEndpoints`）+ 代码审查 |
| 加密推送接口 | 未配置密钥 503；非法 JSON 400；错误密钥 401；过期时间戳 400；有效推送 200 `{success:true,valid:true,unchanged:false}` 并写入 `settings.cookies_content` JSON 字符串、有效时 `update_fav_list` 入队一次、`/api/cookie/exist=true`；同请求重放 400（nonce）；新 nonce 同内容 200 `unchanged:true` 且不重复调用校验/入队；缺 `SESSDATA` 400；无效 Cookie 保存但 `valid:false` 不入队 | `internal/api/cookie_push_test.go`（`TestCookiePushEndpointFlow`） |
| 门禁边界 | SSO 开启时 `/api/cookie/push` 无 `sso_ticket`/API Key 放行（handler 解密自认证）；`/api/cookie/status`、`/api/cookie/upload`、`/api/settings/cookie-push-key`、`/api/cookie/push/extra` 仍 401 | `internal/api/cookie_push_test.go`（`TestGateAllowsEncryptedCookiePushOnly`） |
| 路由与配置 | API 路由总数 46→49；`COOKIE_PUSH_KEY_FILE` 默认 `database/cookie-push-key.txt` 与覆盖 `/data/cookie-push.txt`；`.env.example` / README 环境变量与数据卷说明同步 | `internal/api/router_routes_test.go`、`internal/config/config_test.go` |
| 油猴脚本静态托管 | `web/public/userscript/bili-bak-cookie-sync.user.js` 随 `npm run build` 复制到 dist 且内嵌；`/userscript/...` 与 `/mybili/userscript/...` 均 200、`javascript` Content-Type；含 `GM_cookie`/`GM_xmlhttpRequest`/AES-GCM/`/api/cookie/push`；`node --check` 通过 | `web/embed_test.go`（`TestDistCookieSyncUserscriptServed`） |
| 油猴脚本独立配置项 | 油猴菜单拆分为“配置 bili-bak 推送地址”与“配置 Cookie 推送密钥”两个独立命令，分别校验/保存（推送地址需合法 http(s) 完整 URL，密钥 16–128 位且输入时掩码提示、留空保持不变）；仅配置其中一项时提示另一项待配置，两项齐备后自动触发一次推送；悬浮按钮按缺失项依次进入对应配置，两项齐备时改为立即同步 | `web/public/userscript/bili-bak-cookie-sync.user.js`、`web/embed_test.go`、`node --check` |
| 油猴 GM_cookie URL 与 HttpOnly 权限引导 | `GM_cookie.list` 查询当前页面 URL + 显式 `@match` 的 `https://www/api/passport.bilibili.com/`（全部带尾斜杠）；脚本缺少 `SESSDATA` 时提示将 Tampermonkey 设置 → 安全 → “允许脚本访问 Cookie”改为“所有 Cookie（包含 HttpOnly）”（不能选“除了 HttpOnly”）；会话页与设置页展示同样的权限引导；脚本内不再出现无斜杠的 B 站域名 URL | `web/public/userscript/bili-bak-cookie-sync.user.js`、`web/src/pages/{CookieView,SettingsView}.vue`、`web/embed_test.go`、`node --check` + UI 构建 |
| 油猴脚本版本随环境同步 | 源文件 `@version` 与 `.env` `VERSION` 对齐（当前 1.0.10）；Vite 构建按 `APP_VERSION` 优先、否则根 `.env` `VERSION` 重写 dist 中 `@version`（实测 `APP_VERSION=2.3.4` → `@version 2.3.4`，重置构建回 1.0.10）；Go `SPAHandler` 按 `Options.Version`（来自 `cfg.AppVersion`/容器 `APP_VERSION`）在响应脚本时重写 `@version`；Router 集成测试断言 testutil 的 `AppVersion=1.2.3` 返回 `// @version      1.2.3` | `web/vite.config.ts`、`web/embed.go`、`web/embed_test.go`、`internal/api/router.go`、`internal/api/router_routes_test.go`、`npm run build` + `go test ./web ./internal/api` |
| 油猴推送地址以用户提交为准 | 配置项为完整加密推送 URL（页面显示 `.../api/cookie/push`）；脚本发送时直接使用用户提交的地址（`const pushUrl = cfg.server`），不追加、不删改路径（仅 trim 首尾空白）；保存时校验合法 http(s) URL；404 报错提示确认地址为完整推送地址且不会自动追加路径；页面/设置页说明同步为“原样发送、不追加路径” | `web/public/userscript/bili-bak-cookie-sync.user.js`、`web/embed_test.go`、`node --check` |
| Cookie 校验反馈与风控暂停区分 | `/api/cookie/status`、`/api/cookie/upload`、`/api/cookie/push` 返回 `format_valid`/`cookie_count`/`has_sessdata`/`suspended`/`suspend_until`/`reason`（保留 `logged`/`valid`）；风控暂停时仍反馈格式内容有效（`format_valid=true, has_sessdata=true, cookie_count>0, suspended=true`）且不请求 B 站、不入队收藏夹同步；恢复后正常校验；真正登录失效时 `format_valid=true, logged=false, suspended=false, reason` 含未登录；会话页分开展示“内容检查/登录状态/风控暂停（含恢复时间）”，上传暂停时显示警告提示；油猴脚本按 `suspended/format_valid/cookie_count` 反馈 | `internal/service/system_ops_service.go`、`internal/api/{system_tools_handler.go,cookie_push_handler.go}`、`internal/api/cookie_push_test.go`（`TestCookieStatusDistinguishesFormatAndSuspended`）、`web/src/pages/CookieView.vue`、`web/public/userscript/bili-bak-cookie-sync.user.js` |
| 会话页 UI | 状态卡片（文件/登录状态徽章、加载/检查/上传禁用态）、拖拽/选择上传、错误与成功提示、自动同步卡片（加密地址复制、密钥状态、配置入口、安装脚本、步骤、安全说明）；沿用现有 `bg-white rounded-lg shadow-lg` / 紫粉渐变按钮风格 | `web/src/pages/CookieView.vue`、`npm run typecheck` + `npm run build` |
| 设置页 UI | 新增“Cookie 同步”分组（始终显示）：状态、当前密钥掩码/显隐/复制、随机生成、自定义密钥保存、推送地址复制、使用步骤与安全说明；支持 `/settings?tab=cookieSync` 直达；新增分组后隐藏底部“保存设置”避免混淆 | `web/src/pages/SettingsView.vue`、`web/src/language.ts`、`npm run typecheck` + `npm run build` |




## 2026-12-28 迭代：封面/播放量丢失修复、队列多任务进度、UI 重设计与去 emoji

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 订阅同步保留播放量 | 上游 stat 缺失或为 0 且已有播放量 >0 时不覆写；新视频可写入正数 | `internal/jobs/video_meta_test.go`（`TestApplyVideoViewField`、`TestSyncUpSubscriptionPreservesViewAndEnqueuesCover`） |
| 下载/同步后封面补齐 | 订阅/收藏/详情同步发现 `coverables` 无记录或 URL 变化时派发 `download_cover_image`，相同 URL 不重复；pull 对同 URL 缺本地封面也派发；上游空 pic 不覆盖已有 cover | 同上 + `TestPullVideoInfoPreservesCoverAndViewThenEnqueuesCover` |
| 队列任务接口 | 四分类过滤/状态统计/分页/视频与分P摘要/封面 target/`list` 非 null/非法分类 400；路由 50 条 | `internal/api/download_queue_handler_test.go`（`TestDownloadQueueTasksEndpoint`）、`internal/api/router_routes_test.go` |
| 主题切换 | 导航语言按钮左侧存在日/月主题按钮；切换写入 `theme` 并给 `html` 加/去 `dark`；刷新后保持 | Playwright 本地隔离实例（浅/深截图、`document.documentElement.className` 与 `localStorage.theme` 校验） |
| 进度页重设计 | 无「查看任务」链接；搜索为常驻输入框；无渐变/发光；扁平选择下划线 + 计数；仅异常/多P显示标签；桌面/移动自适应 | Playwright 桌面浅色、桌面深色、移动端深色截图 + 类型检查/构建 |
| 下载队列多任务 | 视频/弹幕/评论/封面/转码切换；视频运行态显示进度百分比/速度（无进度则 indeterminate）；任务分类显示状态/重试次数/分P/封面/target | Playwright 本地实例视频与弹幕页截图 + API 响应检查 |
| 视频页操作栏 | 7 个操作同一行（横向可滚动兜底）、统一中性描边样式、删除红色语义、无 emoji | Playwright 1440px 截图；模板检查 |
| 全站去 emoji | `web/src` 与油猴脚本 UI 字符串中无 emoji（B站抓取的标题/弹幕/评论内容原样保留） | Python emoji 正则扫描结果为 0 |


## 2026-12-28 追加：Cookie 同步配置迁入会话页 + 定时任务进度页

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 设置页移除 Cookie 同步分组 | 设置页分组不含 Cookie 同步（`?tab=cookieSync` 不再生效），保存按钮条件不再依赖 cookieSync | Playwright 实测 `/settings` 分组仅 Features/Filters/Scheduled Tasks/Comments/Transcode/Notifications（英文环境），无 Cookie Sync 文案 |
| 会话页接管密钥配置 | 会话页自动同步卡片包含推送状态、当前密钥（掩码/显隐/复制）、随机生成、自定义密钥保存、推送地址复制、安装脚本、步骤与安全说明 | 隔离样本实例 Playwright 输入自定义密钥并保存，`GET /api/settings/cookie-push-key` 返回 `configured=true,key=<REDACTED>`；截图确认布局 |
| 定时任务运行态快照 | 调度器记录 running/startedAt/lastStatus/lastMessage/lastRunAt/lastFinishedAt/lastDuration/计数；成功、失败、禁用、闸门关闭、重复触发、无执行器路径均正确 | `internal/queue/scheduler_test.go`（`TestSchedulerSnapshotRuntimeStatus` + 并发快照断言） |
| 定时任务进度接口 | `GET /api/system/scheduled-tasks/progress` 返回 18 项任务、summary（total/enabled/running/failed_last）、周期/cron/next_run/next_run_in_seconds、当前状态/耗时、最近结果/错误/耗时/计数；未注入 scheduler 时 `scheduler_available=false` 且仍返回 18 项与兜底 cron；路由总数 51 | `internal/api/system_tools_ops_test.go`（`TestScheduledTasksProgressEndpoint`）、`internal/api/router_routes_test.go` |
| 进度页入口与定时任务进度页 | 进度页头部新增「定时任务进度」按钮；页面展示 18 项任务的执行状态、当前进度条/耗时、周期+时间+cron、下次执行（含倒计时）、最近执行、次数统计与错误信息；每 3 秒自动刷新 | `web/src/pages/ProgressView.vue`、`new ScheduledTasksProgressView.vue`、Playwright 实测点击进入 18 项任务页面并展示数据 |

## 2026-12-28 追加：深色模式/移动端、连播入口清单、进度布局、统一弹窗、运维工具箱命令

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 深色模式白底修复 | 日志队列标签/运维工具箱按钮、设置页评论/通知渐变卡片、订阅 UP 主背景、缺省封面占位图、视频页 UP 主卡片/访问空间、收藏夹/订阅已下载/已失效开关均随深色主题压暗；无大面积亮色表面 | 全局 `web/src/css/app.css` + `button.css` 覆盖；`Image.vue` 对 `notfound.webp` 占位图深色 `filter: brightness(.16)`；Playwright 深色遍历 20 条路由检测 `luminance > 175` 背景为 0（ArtPlayer 控件除外），订阅页 6 张占位图滤镜生效 |
| 进度页布局 | 搜索栏与「视频管理」同排并位于其左侧；`已下载/总数 · 百分比` 位于「已下载」开关左侧；不新起一行 | Playwright 1440px 坐标断言：`search.x < manage.x` 且同一 top；`pct.x < switch.x` 且同一 top |
| 视频管理 / 下载队列返回 | 视频管理左上角返回按钮、右侧无「进度」「下载队列」入口；下载队列左上角返回按钮 | Playwright DOM 断言 `backButton=true`，`#main a` 不存在 `/progress`、`/download-queue` |
| 首页/订阅主页面标题 | 首页删除「收藏夹列表」「进度」；订阅主页面删除「首页-订阅」面包屑与「所有订阅」标题；订阅目录内部保留原面包屑 | Playwright 断言首页/订阅主页面 `h1,h2` 为空；`/fav/:id`、`/subscription/:id` 保留原结构 |
| 自动连播入口清单 | 进度页 `/video/:id` 右侧清单按最近下载时间倒序（仅已下载视频）；收藏夹按内部排序；订阅按内部排序；侧栏显示来源标识 | `internal/api/video_handler_test.go`（新增接口排序测试）；Playwright 三入口实测清单来源/首项与 API 顺序一致，点击下一项路由与高亮切换正常 |
| 进度连播接口 | `GET /api/progress/playlist` 返回与 `/api/fav/{id}/videos` 对齐的数组；排除未下载视频；按 `video_downloaded_at DESC`；路由总数 52 | 生效路由数 `router_routes_test.go`；Playwright 三入口验证 |
| 统一弹窗 | 页面无 `window.confirm`/`alert`/`prompt`；确认框统一 `AppDialog`，表单/删除弹窗统一 `BaseModal`；深色适配、移动端不溢出、Esc/遮罩关闭 | 全局 grep 无原生弹窗；Playwright 点击日志 `数据库 VACUUM`、订阅创建弹窗验证深色面板 `rgb(23,26,32)`、圆角 16px、390px 宽屏完整显示并可关闭 |
| 运维工具箱常用命令 | 新增媒体扫描/移动端回填/图片优化/冻结状态/无分P/按ID封面/下载诊断/评论回填/空间回收/弹幕迁移/VACUUM/孤儿清理/处理下载队列；参数校验与确认弹窗 | `internal/api/system_maintenance_cli_test.go` 新增命令参数透传与非法 ID 拒绝测试；Playwright 深色页面渲染按钮与输入框 |
| iOS / iPad 兼容 | 390×844、820×1180、1024×768 无横向溢出；iPad 竖屏切为抽屉导航；输入框/下拉框字号 ≥16px 避免自动放大；弹窗不超出视口 | Playwright 三种尺寸遍历主要内容页 `scrollWidth <= innerWidth`，输入框字体全为 16px；iPad 竖屏 `desktopNav=display:none`、菜单按钮可见且抽屉深色可展开 |

## 2026-12-28 追加：进度/系统信息预计算、连播稳定、封面兜底、下载后延迟刷新、评论超时治理、视频管理重设计

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 进度页预计算 | 生产路由启用 `ProgressCache`：启动同步预热快照（全量列表 + stat + 连播清单），`/api/progress` 分块从内存返回；到期后台刷新不阻塞；`/api/progress/playlist` 同快照缓存 | `internal/service/video_service_test.go`（`TestProgressCacheSnapshotServesChunksAndRefreshes`） |
| 系统信息预计算 | `/api/system/info` 优先读 `go_cache` 六项统计 + `stat_db_size`（不实时 `COUNT(*)` 9.4M 评论），冷缓存单飞回填；启动同步 `CalcSystemStats` 预热 | `internal/api/system_tools_ops_test.go`（`TestSystemInfoUsesCachedCountsSnapshot`）、`cmd/server/server.go` |
| 连播稳定性 | `App.vue` 播放页按入口上下文复用组件；`VideoView` 清单窗口仅当前项落出已渲染窗口时调整；点击右侧下一个视频顺序不变、高亮移动、不重复请求清单 | `web/src/App.vue`、`web/src/pages/VideoView.vue` + Playwright |
| 首页封面兜底 | 收藏夹无封面时后端 `GET /api/fav` 的 `cover` 回落收藏夹最新视频封面（不新增契约外字段）；浏览器加载失败时前端懒调 `/api/fav/{id}/videos` 取最新视频封面，再失败显示 notfound | `internal/api/fav_sub_handler_test.go`（`TestFavListFallsBackToLatestVideoCoverWhenFavoriteHasNoCover`）、`web/src/pages/Home.vue`、`web/src/components/Image.vue` |
| 下载后延迟刷新 | 所有视频/音频下载成功后 2h 入队 `pull_video_info`；订阅视频额外 1h 后入队评论（`Limit=null`、sleep=0）与分 P 弹幕；非订阅不产生额外评论/弹幕；unique_key 去重；播放量非零保留 | `internal/jobs/post_download_test.go`（`TestSchedulePostDownloadFollowUps`）、`internal/jobs/video_meta_test.go` |
| 评论超时治理 | 批量评论 `limit` 封顶 400；`FetchVideoComments` 6 分钟时间预算到点返回已抓部分并正常结束；父 ctx 取消仍返回错误 | `internal/bilibili/comment_fetch_budget_test.go`、`internal/jobs/comment_jobs.go` |
| 下载错误可读性 | yt-dlp 失败优先写 `ERROR:` 行/末行；`download_queue.error_msg` 截断保留末尾 500 字符而非前 500 字符 | `internal/jobs/post_download_test.go`（`TestSummarizeDownloadErrorExtractsErrorLine`）、`internal/queue/downloadqueue_test.go`（`TestTruncateDownloadQueueErrorKeepsTail`） |
| 视频管理重设计 | 搜索与筛选不再框套框；中性圆角统计卡片 + 状态色点；移除查看按钮，删除按钮入卡片底部；三页统一 `PageBackButton`；390px 无横向溢出 | `web/src/pages/VideoManagement.vue`、`web/src/components/PageBackButton.vue`、`DownloadQueueView.vue`、`ScheduledTasksProgressView.vue` + Playwright |
## 2026-12-28 追加：定时任务排序切换、移除高危运维按钮、播放清单初始定位、多 P 选集紧凑化

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 定时任务进度排序 | 默认按 `next_run` 升序（空值置后，同时间高频优先）；可切换「高频任务优先」按 everyMinute→weekly 排序，组内仍按 next_run 升序；切回默认顺序一致 | `web/src/pages/ScheduledTasksProgressView.vue` + Playwright 对照组核对 |
| 运维工具高危操作 | 日志/运维工具页面移除「数据库 VACUUM」「孤儿数据扫描/清理」按钮及对应脚本引用；评论空间回收不再提供 VACUUM 选项 | `web/src/pages/LogView.vue` + Playwright 页面文本/按钮断言 |
| 播放清单默认起点与切换更新 | 打开播放页时清单默认从「当前视频前 2 条」开始展示并向后延伸（如当前索引 11 则首项为索引 9，当前项位于展示区第 3 项）；手动点击下一个视频后清单重新锚定（首项变为索引 10，高亮在当前视频且立即更新），不重新拉取集合顺序 | `web/src/pages/VideoView.vue` + Playwright 实测收藏夹 22 项清单 |
| 多 P 选集紧凑化 | 多 P 视频选集保持平铺按钮列表（非下拉框），用 `max-h-28` 内滚 + 小字号紧凑行将卡片高度压到约 114px（2P），不再按播放器等高撑满侧栏；切换分 P 仍正常播放 | `web/src/pages/VideoView.vue` + Playwright 实测 2P 视频 |

## 2026-12-29 追加：自动连播下一视频预加载、失效队列清理、下载错误自愈与默认发布时间排序

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 自动连播预加载 | 开启自动连播且当前视频稳定播放 4s、未缓冲时不阻塞当前播放，低优先级 Range 预取下一视频/下一分 P 前 3MiB；暂停/缓冲/切集/关闭连播/隐藏标签页立即 abort；SaveData/2G 跳过 | `web/src/pages/VideoView.vue`、`web/src/components/Player.vue`、`web/src/api/video.ts`（vue-tsc/build 通过；实际预取受媒体可用性影响） |
| 断点续传损坏自愈 | yt-dlp 报 `HTTP Error 416/424` 时自动删除当前 savePath 对应 `*.part` 临时分片（不动最终媒体、不动其他任务 .part），下一次重试从 0 开始 | `internal/jobs/post_download_test.go`（`TestCleanupBrokenPartialsRemovesOnlyPartFiles`） |
| 失效视频队列清理 | `GET/POST` 运维命令 `download-diagnose --prune-invalid` 把失效/已删除视频的 `pending/running/failed` 队列行置为 `cancelled`；下载队列页新增「清理无效视频队列」按钮走同一命令；CLI 测试插入失效视频 failed 行并验证状态变为 cancelled | `internal/cli/cmd_diagnose.go`、`internal/cli/maint_test.go`、`web/src/pages/DownloadQueueView.vue` + Playwright 实测 |
| 视频管理默认排序 | 视频管理页默认请求 `sort=pubtime&order=desc`，新发布视频排最前；筛选重置后保持该默认排序 | `web/src/pages/VideoManagement.vue` + Playwright 实测样本库首卡=最新发布日期视频 |

## 2026-12-29 追加：移动端 B 站样式视频页、订阅两列、GitHub 按钮与长视频续传保护

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 移动端视频页布局 | <768px：播放器置顶；下方「简介 / 评论 N」切换；标题在播放器下方单行截断；UP 信息在标题上方 | Playwright 390×844：播放器 390×219.4、tab 紧随其下、h2 高度 22px（单行）、无横向溢出 |
| 简介默认折叠 | 移动端/平板简介默认 `line-clamp-2`，提供展开/收起；桌面 ≥1024 直接完整展示且隐藏切换按钮 | Playwright：390px / 820px 简介高度 45.5px、可展开至 364px；1440px 高度 341px、无展开按钮 |
| 简介/评论切换 | 简介页含标题/操作/待播放清单、不显示评论；评论页仅评论、不显示播放清单/标题 | Playwright 390px：简介页 playlist 按钮 6 个可见、评论内容隐藏；点击评论后 playlist 0 个可见、标题隐藏、评论「到底了 (共 11 条)」可见 |
| 平板端接近 PC | ≥768px 保持双栏（左播放器/简介/评论 + 右侧栏）；标题单行；简介默认折叠；移动端 tab 隐藏；播放器 16:9 | Playwright 820×1180：grid `352px 288px`、播放器 352×198.9、标题 28px、评论与播放清单均可见、tab 隐藏 |
| 返回顶部小火箭 | 移动端滚动后出现并保持可点击；不被内容遮挡 | Playwright 390px 滚动到底：按钮 50×50 可见，位于右下角 |
| 订阅移动端两列 | 移除 scoped 媒体查询覆盖后，手机 2 列、平板 3 列、桌面 4 列 | Playwright 390px：`169px 169px` 两列；卡片 304px 高；无横向溢出 |
| GitHub 按钮 | 移动端宽度自适应内容并水平/垂直居中，不再被 flex 拉伸占满整行 | Playwright 390px：按钮 152.8×36，父宽 342，文本中心与按钮中心一致（y 578） |
| 下载队列顶部 | 头部不再出现「视频管理」入口 | Playwright `/download-queue` 页面文本/链接均无「视频管理」 |
| 长视频断点续传保护 | 卡死回收阈值 3700s > 单次下载 Job 3600s，避免 10 分钟重复派发；Job 超时/停机时队列回 pending 且不消耗 retry_count，保留 `.part` 续传 | `internal/queue/downloadqueue_test.go`（阈值与 3600s 不回收、3800s 回收）；`internal/jobs/post_download_test.go`（`TestRequeueLongDownloadOnContextEnd`） |


## 2026-12-29 追加：调度重载日志降噪、图片原子落盘、空 dist 兜底与开源合规

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 调度重载日志降噪 | 首次加载打印 Info；配置指纹（启用状态/Cron/防重叠/闸门）未变时仅 Debug，不每分钟刷 Info；任务开关或 Cron 变化时再次输出 Info | `internal/queue/scheduler_test.go`（`TestSchedulerReloadLogsOnlyOnConfigChange`） |
| 图片 WebP 原子落盘 | 同目录临时文件写入 → Close → rename 覆盖；旧目标在转换期间保持原样；失败清理临时文件且不破坏已有目标；目标只读但父目录可写时可替换 | `internal/media/fsutil_test.go`（`TestImageOptimizerReplacesReadOnlyTargetAtomically`）、`internal/media/image_test.go`、`internal/media/image_failure_test.go` |
| 评论图/头像原子落盘 | 评论图/头像原图只读、父目录可写时覆盖成功且不残留临时文件 | `internal/jobs/risk_control_test.go`（`TestCommentImageReplacesReadOnlyTargetAtomically`） |
| 空 `web/dist` 构建兜底 | `dist` 仅 `.gitkeep` 时访问前端页面返回 HTTP 503 明文提示，包含 `cd web && pnpm run build`，不白屏/不 500 | `web/embed_test.go`（`TestEmptyDistReturns503WithBuildHint`） |
| 开源合规与隐私 | 新增 `NOTICE` 声明 Go 后端 MIT+No-Claude 与 `web/` 上游 MIT 归属；`web/package.json` 含 `"license": "SEE LICENSE IN LICENSE"`；仓库只读隐私扫描仅输出清单 | `NOTICE`、`web/package.json`、扫描脚本（未删除任何文档） |


## 2026-12-29 追加：Phase 3 下载队列 / 系统运维 / 任务与设置校验覆盖率补全

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 下载队列仓储（storage） | List 全量/状态过滤/优先级+ID 排序/分页/NULL JOIN 字段、Stat 五态忽略未知状态、Cancel 仅 pending、Retry 仅 failed/cancelled 并重置 retry/error/时间字段、SetPriority 存在/缺失、状态分布含未知与空状态归 Unknown | `internal/storage/download_queue_repo_test.go` |
| 下载队列服务 | 14 键 item + cover/pivot/image_url/basePath + 双时间格式 + 孤儿视频 null 字段 + 分页/Stat；协调器 dedupe、终态复用、running→pending→done、3 次重试转 failed、卡死 3700s 回收（NULL 不回收）、NextBatch/槽位排序；Service 包装 Cancel/Retry/SetPriority；UTC/Null 辅助值 | `internal/service/download_queue_service_test.go` |
| 系统仓储（storage） | 双库/单库路由切换统计（comments/emotes 分流 vs 主库回落）、软删视频排除、SQLiteVersion/LiveDatabaseSize、收藏夹/订阅下拉 Unknown 回落、go_jobs 分组与 sampled 500 封顶、EnqueueJob 校验/编码、go_cache TTL 过期与非法值 | `internal/storage/system_repo_test.go` |
| 系统服务 | GetSystemInfo 聚合/缓存/CalcSystemStats 刷新/单项缓存回填、冷缓存异步单次扫盘与防重入、超时/取消、RefreshMediaSizes 错误传播、双库/单库一致性、22 设置预设/局部写入/JSON 编码、cookies_content 二层编码、18 定时任务覆盖与非法值回落、phpTruthy/字节格式化/measureDirSize/构造默认值 | `internal/service/system_service_test.go` |
| 系统运维服务 | laravel/supervisor/未知日志路径、ReadLogTailFile 尾读/缺失/目录、ClearLogFile 截断+环形缓冲清空+缺失 404；QueueStats/维护元数据/process 入队/Telegram/Mail 测试连接/CookieSuspendUntil；Cookie 格式/SESSDATA/suspend/checker 成功未登录普通错误风控错误/HTTP 兜底四个分支；RunMaintenanceCommand 全部入队命令参数、clear-queue 白名单、非法订阅/扫描/ID/队列路径拦截、nil CLI、真实 download-diagnose | `internal/service/system_ops_service_test.go` |
| 收藏同步任务（jobs） | `update_fav_videos` 第 2 个收藏夹 412 中断：停止后续请求、熔断开启、suspend 缓存 + 恢复任务、前序落库与已有本地关联不破坏、日志产生；熔断复位/删除 suspend 后重跑补齐 3 个收藏夹且数据一致 | `internal/jobs/sync_jobs_test.go` |
| 下载任务（jobs） | 执行期 name_exclude 命中→MarkDone 不调用 yt-dlp 不写 downloaded_at；缺失 part/invalid video→failed；有效 mp4+.hash→跳过并回填路径/count；缺 .hash→重新下载并写侧车；416 清理匹配 `.part` 不误删无关分片；普通错误保留 `.part`；重试 1→2→failed(3) 与 completed_at/错误原文；并发槽位 10 上限、缺失 video/audio part 标记 failed、enqueue 异常回滚 pending | `internal/jobs/download_jobs_test.go` |
| 评论任务（jobs） | adaptiveCommentLimit/infoStat 边界；手动 download_comments 写入拆分库 comments/comment_users，不修改既有 `comments_updated_at`、`updated_at`，NULL 保持 NULL；功能关闭不访问上游/不写评论，缺失视频忽略 | `internal/jobs/comment_jobs_test.go` |
| CI 无样本库回落（testfixture） | `testdata/*_sample.sqlite` 缺失时按 `docs/refactor/schema_*.sql` 生成纯合成主库/评论库/标记（表规模与关键断言行一致：200 videos、255 parts、43 favorite_lists、23 subscriptions、249 danmaku_files 聚合 21849、11808 comments、9008 comment_users、3000 emotes）；样本存在时保持直接复制 | `internal/testfixture/fixture_test.go`（`TestSyntheticFixturesMatchContractScale`、`TestMaterializeFallsBackWhenSampleMissing`） |
| 设置校验与限流（api） | 基础合法 payload、未知/路径穿越/控制字符/畸形 JSON key 被丢弃、switch 全量合法/非法值、telegram 开启/关闭字段；6 个排除对象缺失/类型/enum/条件字段；fav_exclude bool 容错与 selected 非空；scheduled_tasks 非法频率/H:i（含 24:00、9:00）与非法值项；comment_download_config 全部字段边界（负数/零值/上限/非整数/跳过）；transcode/mail 枚举、rune 超长（255/256）、端口/邮箱边界；settingInt/bool 类型矩阵；10 MiB+1 body 拒绝；rate limiter 默认窗口、最大/负数/零并发、Retry-After 向上取整、窗口恢复、clear、200 并发突发与窗口恢复 | `internal/api/settings_validation_test.go`、`internal/api/rate_limiter_test.go` |

## 2026-12-30 追加：进度页深色封面尺寸、定时任务手动执行与单页配置整合、通知渠道统一

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 进度页明暗同尺寸 | 卡片与封面容器在浅色/深色下均为 1px 边框 + 相同 padding，切换主题时卡片宽、行高、封面图 0px 偏移 | `web/src/pages/ProgressView.vue`（`border border-transparent` + 统一 `p-3`/`rounded-xl`；进度条同理）；grep 确认进度相关组件无 dark-only padding/border |
| 定时任务手动执行接口 | 合法 key 返回 200 并同步写 running/startedAt/lastRunAt/runCount；定时关闭（enabled=false）也允许触发且不改开关；运行中重复触发返回 409；未知 key 404；调度器未注入 503 | `internal/api/scheduled_task_run_test.go`、`internal/queue/scheduler_test.go`（`TestSchedulerTriggerTaskManual`） |
| 手动执行防重入 | withoutOverlapping 任务占用 go_locks 与运行槽；无锁任务（comments_download）运行中重入返回 ErrScheduledTaskRunning；执行失败写回 failed/last_message | `internal/queue/scheduler_test.go` |
| 进度页整合配置 | 草稿（开关/频率/时间）由 /api/system/scheduled-tasks 初始化，3s 轮询仅刷新运行态绝不覆盖未保存草稿；脏行显示「待保存」，底部悬浮条保存/重置；保存仅提交 scheduled_tasks 键 | `web/src/pages/ScheduledTasksProgressView.vue`；`pnpm run typecheck` + `pnpm run build` |
| 设置页去重 | 移除定时任务 Tab/表单与 scheduled_tasks 提交键；`/settings?tab=scheduled` 重定向到 `/scheduled-tasks`；设置页与进度页均有明确入口 | `web/src/pages/SettingsView.vue`、`web/src/router.ts` |
| 通知渠道统一 | Telegram 与 Email 使用相同 L1 渠道卡片（`dark:bg-zinc-900`+细边）、相同头部（图标/名称/状态徽章/开关位对齐）、统一 `grid-cols-1 md:grid-cols-2 gap-4`、L0 内凹输入、敏感字段掩码+显示切换、统一底部测试按钮 loading 与提示；JSON key 与接口不变 | `web/src/pages/SettingsView.vue`；`pnpm run typecheck` + `pnpm run build` |
| i18n 门禁 | zh-CN/en-US key 对称、en 无中文/全角标点、占位符一致、无硬编码中文 | `cd web && corepack pnpm run check:i18n` |
| Go 静态与全量测试 | gofmt 无输出、vet/build 通过、全量 -race 通过 | `gofmt -l cmd internal`、`go vet ./...`、`go build ./...`、`CGO_ENABLED=1 go test -race -count=1 ./...` |

## 2026-12-30 追加：进度页「已下载视频 / 未下载视频」维度重构（完整缓存口径）

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 完整缓存唯一口径 | `page > 0 AND video_downloaded_num + audio_downloaded_num >= page`（与旧版 needsMoreDownloadTask 互补；不扫盘、不看 invalid/frozen） | `internal/storage/video_repo.go`（`videoDownloadedSQL` 常量） |
| 单 P 已下载 / 未下载 | 单 P 全下 → downloaded；单 P 未下 → undownloaded | `internal/storage/video_repo_test.go::TestVideoRepoDownloadedUndownloadedCriteria` |
| 多 P 部分 / 全部下载 | 多 P 仅部分下载 → undownloaded；多 P 全部下载 → downloaded | 同上 |
| 失效/冻结不影响下载维度 | invalid=1 且全部分 P 已下载 → downloaded 且保留 invalid；frozen=1 且未下载 → undownloaded 且保留 frozen | 同上 |
| 0 分 P 异常 / 音频分 P | page=0 → undownloaded；音频分 P 计入合计（legacy 语义） | 同上 |
| 统计与列表一致 | `downloaded + undownloaded == total`；status=downloaded/undownloaded 列表条数与 stat 吻合；`ListProgress.is_downloaded` 逐行汇总与 stat 吻合 | storage/service/api 三层测试（`TestVideoServiceProgress`、`TestVideoHandlerProgress`、`TestVideoHandlerDownloadedStatusFilters`） |
| API 向后兼容 | 保留 count/downloaded/invalid/valid/frozen；新增 undownloaded；/api/videos?downloaded=yes 或 no 旧参数仍有效；/api/progress 每项新增 is_downloaded 且保留 page/video_downloaded_num/audio_downloaded_num/invalid/frozen | 同上 |
| 前端 3 维筛选 | Tab 为 全部 / 已下载视频 / 未下载视频；列表使用后端 is_downloaded（缺失回落 page+计数）；移除冗余「已下载」副开关 | `web/src/pages/ProgressView.vue`；typecheck + build |
| 封面叠层保留 | 无效/冻结角标、分 P 角标、部分分 P 进度角标、播放量/时长、下载中/待下载叠层在所有 Tab 下保留且不重叠；明暗 0px 偏移 | 模板结构检查 + 深色类名检查（无 dark-only padding/border） |
| i18n | 新增 已下载视频/Downloaded、未下载视频/Undownloaded 等 zh/en 词条，保留旧 key；en 无中文、占位符一致 | `web/src/language.ts`；`pnpm run check:i18n` |

## 2026-12-30 追加：移动端评论图片放大预览点击空白区域关闭修复

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 根因定位 | 预览组件为 PhotoSwipe 5.4.4：默认 `bgClickAction: 'close'` 仅作用于鼠标 click 分支；触摸单指轻点统一走 `tapAction: 'toggle-controls'`，故移动端点空白只切控件不关闭；另 data-pswp-width/height 为 0 时 PhotoSwipe 回退为视口尺寸，导致 .pswp__img 热区撑满全屏 | 阅读 `node_modules/photoswipe/dist/photoswipe.esm.js`（TapHandler / updateContentSize）与实机 DOM 验证 |
| 图片热区收紧 | data-pswp-width/height 缺失/为 0 时由 `domItemData` 过滤器用缩略图 naturalWidth/Height（退化渲染尺寸）补齐，`.pswp__img` 盒模型紧贴画面本身 | 浏览器探针：宽图 390×219、竖图（0 尺寸属性）211×844，空白区域 `elementFromPoint` 命中 `.pswp__item` |
| 移动端触摸点空白关闭 | 窄图（竖图，左右留白）与宽图（横图，上下留白）单指轻点空白区域立即关闭（pointerUp 当帧关闭，无需等待 300ms） | 探针：触摸 PointerEvent 轻点宽图上下空白 / 竖图左右空白均 `isOpen=false, isClosing=true` |
| 点图片本体不关闭 | 触摸轻点图片保持原有「切换控件显隐」不关闭；双击图片仍缩放 | 探针：点竖图中心 `open=true` 且 `pswp--ui-visible` 切换；双击缩放逻辑保留 |
| 手势不误关闭 | 从空白区域开始的横向滑动（位移超阈值）不关闭；双指放大（pinch zoom）结束不关闭 | 探针：drag 后 `open=true`（gestures.isDragging 生效）；pinch 后 `open=true` 且 zoom 0.8→1.92 |
| 桌面端行为 | 鼠标点空白关闭；点图片缩放不关闭；左右箭头切图不关闭；Esc 关闭 | 探针 1280×800：空白 mouse.click → closing；图片 click → zoom 0.8→1 且 open；右箭头 → index 1 且 open；Escape → closing |
| i18n / 构建 / 嵌入测试 | i18n 门禁、Vite 构建、`go test -race ./web/...` 全部通过 | 见测试报告 |

## 2026-12-30 追加：设置页精简与邮件开关、定时任务 Cron 配置紧凑化、进度页底部时间对齐

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 设置页移除定时任务入口 | SettingsView 无 `/scheduled-tasks` RouterLink/跳转卡片，旧 `?tab=scheduled` 不再重定向（导航入口仅保留顶部主导航/进度页既有入口） | `web/src/pages/SettingsView.vue` 模板与脚本检查（grep 无 scheduled） |
| 邮件独立开关字段与存储 | `settings.mail_enabled` 采用与 `telegram_bot_enabled` 一致的 JSON 字符串 `"on"/"off"`；DB 值为 JSON 编码字符串；仅传该键时校验合法值（非法值 422，旧调用方缺省不报错） | `internal/api/settings_validation_test.go::TestValidateSettingsMailEnabledAndCronExpressions`、`internal/api/settings_forms_test.go`（开关 on/off 落库回读）、`internal/storage/settings_presets_test.go` |
| 存量邮件配置兼容默认 | DB 缺 `mail_enabled` 时：mail_config 有 host 且（from_address 或 to）非空 → GET 预设与发送器均默认启用；否则默认关闭；显式键值优先生效 | `internal/storage/settings_presets_test.go::TestMailEnabledPresetBackwardCompat`、`internal/queue/mail_test.go::TestMailSenderEnabledSwitchAndQueueGate` |
| 自动邮件发送门禁 | `MailSender.Queue` 与 `mail` 队列 worker `HandleSendMail` 在开关关闭时跳过发送/入队且不报错；显式 on 且配置齐备时正常入队/投递 | `internal/queue/mail_test.go`、`internal/queue/notify_test.go::TestNotifierMailEnabledGate` |
| 手动测试邮件交互 | 设置页邮件卡片头部与 Telegram 对齐（同位置同款式启用徽章+总开关）；关闭时测试按钮禁用并显示明确提示；开启且缺少 SMTP Host/收件人时保存前拦截提示 | `web/src/pages/SettingsView.vue`；`typecheck` + `build` |
| 标准 5 位 Cron 解析/调度 | 合法表达式规范化（多空白折叠）、按 Asia/Shanghai 计算下一次执行时间；4/6 位、越界、@descriptor、TZ= 前缀、空串被拒绝 | `internal/queue/schedule_test.go::TestNormalizeCronAndNextRun`、`TestSchedulerReloadCronExpressionsAndNextRun` |
| 旧频率预设透明映射 | 7 个旧常量映射到等效 5 位 Cron（daily/weekly 结合 HH:MM）；旧 DB 直接升级调度不报错；`/api/system/scheduled-tasks` 的 default/current 与进度响应均回显 cron | `internal/queue/schedule_test.go::TestLegacyPresetToCronMappingTable`、`TestResolveTaskConfigCronExpressions`、`internal/service/system_service_test.go::TestScheduledTasksCronSupport`、`internal/api/system_tools_ops_test.go` |
| 非法 Cron 拦截与回落 | 保存非法 cron 返回字段级 422；绕过校验写入的非法 cron 在调度解析时回落任务默认，不破坏整张调度表 | `internal/api/settings_validation_test.go`、`internal/queue/schedule_test.go`、`internal/service/system_service_test.go` |
| 前端 Cron 输入与草稿保护 | 移除频率下拉与时间输入；改为 font-mono 紧凑输入（placeholder `0 3 * * *`）、实时 5 位校验/红框与错误提示、非法时禁用保存；3s 轮询仅刷新运行态不覆盖编辑中的 cron/开关草稿 | `web/src/pages/ScheduledTasksProgressView.vue`；`typecheck` + `build` |
| 任务卡片紧凑化与去框套框 | 压缩卡片 padding/行高，桌面 1～2 行呈现任务名/开关/Cron/状态/上次与下次时间/手动执行按钮；开关不再有外层 border/bg 小盒子 | `web/src/pages/ScheduledTasksProgressView.vue` 模板检查 |
| 进度页底部时间对齐首页 | 发布/收藏时间按首页格式显示为左右两端（flex wrap + items-center + justify-between），`text-[11px] sm:text-xs`、`dark:text-zinc-400`、`yyyy.mm.dd`，窄屏可换行不重叠溢出；封面/卡片保持 0px 偏移 | `web/src/pages/ProgressView.vue`、`ProgressVideoRow.vue`、`ProgressVideo.vue` |
| i18n 与全量门禁 | 新增词条 zh/en 对称、无中文残留、占位符一致；i18n/build/typecheck 与 Go gofmt/vet/build/-race 全绿 | 见 test-report.md |

## 2026-12-30 追加：创建新订阅分段滑块与链接格式提示（仅前端）

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 后端真实链接格式核对 | up: `/(\d+)/upload`、`https://space\.bilibili\.com/(\d+)`；seasons/series: `/(\d+)/lists/(\d+)`；favorite: 先展开 `https://b23.tv` 短链，再匹配 `fid=(\d+)`、`/ml(\d+)` 或纯数字 media_id | 只读核对 `internal/service/fav_sub_service.go`（`CreateSubscription` / `parseFavoriteMediaID` / `parseUpMid` / 正则变量）与 `docs/refactor/api/01_favorites_subs.md §3.6`，未改 Go 代码 |
| 分段滑块视觉与位移 | 浅色 `bg-zinc-200/75 p-1 rounded-xl` + 白色滑块 `shadow-sm ring-1 ring-black/[0.06] rounded-[10px]`；深色 L0 轨道 `dark:bg-zinc-950/90 dark:border dark:border-white/[0.08]` + L2/L3 滑块 `dark:bg-zinc-800 dark:border dark:border-white/[0.14] dark:shadow-sm`；选中/未选中文字层级正确 | `web/src/pages/Subscription.vue` 模板与类名检查；typecheck + build |
| 无测量丝滑位移 | 动态等宽网格 + absolute 滑块，宽度按选项数等分，`translateX(calc(activeIndex * 100%))` + `transition-transform duration-200 ease-[cubic-bezier(0.25,0.8,0.25,1)]` + `motion-reduce:transition-none`；不依赖 DOM 像素测量；明暗 border 用透明占位避免 1px 抖动 | 模板/脚本检查 |
| 无障碍与交互 | 轨道 `role=radiogroup`，按钮 `role=radio`/`aria-checked`；左右方向键切换并移动焦点；roving tabindex；`select-none`、窄屏单行 `truncate` 不换行 | `Subscription.vue` 脚本 `onTypeKeydown/moveSubscriptionType` 与模板检查 |
| 动态 placeholder 与格式示例 | 切换 up/series/seasons/favorite 时 placeholder 与下方 `支持格式` 示例同步切换；`font-mono text-xs`、`break-all`；示例均对应后端正则支持的真实写法 | `Subscription.vue` 模板 + `web/src/language.ts` 词条检查 |
| 既有提交逻辑不变 | 仍提交 `{type, url}`（POST /api/subscription），`type=url` 校验/粘贴/创建后刷新与重置逻辑未改；仅前端 `web/` 改动，无 Go/API/DB 变更 | git diff 范围检查 + 代码核对 |
| 附带修复 | `Subscription.vue` 原有 `onUnmounted` 误置于 `</script>` 外的结构问题移入 `<script setup>`，滚动监听正常回收 | typecheck + build 通过 |
| i18n 与门禁 | 新增 `subscription.types` / `supportedFormats` / `linkFormats` / `linkPlaceholders` zh/en 对称；`check:i18n`、build、web embed Go 测试全绿 | 见 test-report.md |

## 2026-12-30 追加：创建新订阅弹窗固定高度布局（仅前端）

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 弹窗高度稳定性 | 同一视口下切换 up/series/seasons/favorite 与 zh-CN/en-US，弹窗外框高度恒定（桌面 460px、移动 520px），无上下跳动 | Playwright 实测 1280×800、375×667、320×568 全类型高度分别为 460/520/520px 恒定 |
| 头尾固定 + 中间滚动 | 标题栏与底部按钮栏 `shrink-0` 固定；表单体 `flex-1 min-h-0 overflow-y-auto` 仅在内容超高时内部滚动，不遮挡底部按钮；视口矮小（375×420）与 dvh 上限生效 | Playwright 实测 375×420：面板 388px（100dvh-2rem），body scrollable，headerTop/footerBottom 固定，按钮高度 40px |
| 最高常态内容不出现滚动条 | 桌面中英文与 375px/320px 移动端中英文四类型正常态 bodyScrollH == bodyClientH（无内部滚动），底部至少保留正常缓冲区 | Playwright 实测：桌面 body 328/328、375px 340/340、320px 340/340 |
| 格式示例最小高度稳定 | 支持格式块 `min-h sm:min-h` 预留最高示例行数；切换类型时输入框位置与示例块高度不变 | 实测 inputTop/hintH：桌面 370/80 恒定；375/320 输入框 top 与 hintH 120 恒定 |
| 底部按钮热区修复 | 移动端 flex-col-reverse 下取消 `flex-1` 纵向压缩，按钮 `h-10 w-full shrink-0` 保持 40px 热区，`sm:flex-1 sm:w-auto` 保持桌面等宽 | 实测 375/320 按钮高度 [40,40] |
| 兼容性不回归 | 分段滑块位移动画（transform/0.2s/cubic-bezier）、方向键切换与焦点、浅/深色 4 级视觉、ESC 关闭、点击遮罩关闭、body.modal-open 滚动锁定均保持；BaseModal 仅新增可选 `panelClass`，其他弹窗默认仍为 `overflow-y-auto p-5 sm:p-6` 无固定高度 | Playwright 交互探针 + 源码检查 |
| i18n / 构建 / 嵌入测试 | check:i18n、typecheck、build、`go test -race ./web/...` 全部通过 | 见 test-report.md |

## 2026-12-30 追加：进度页卡片底部时间栏贴齐卡片底部（仅前端）

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| 定位断链 | 网格默认 stretch，但卡片缺少 `flex h-full flex-col`，底部时间栏缺少 `mt-auto`；标题 `block line-clamp-2` 中 `block` 与 `line-clamp-2` 冲突导致标题未截断 | 源码检查 + Playwright 实测 `titleDisplay`/`titleClamp` |
| 纵向拉伸链 | 进度页 `article` 增加 `flex h-full min-w-0 flex-col`；时间栏 `mt-auto flex shrink-0 ... pt-2`；网格保持默认 stretch（无 `items-start`） | `web/src/pages/ProgressView.vue`；Playwright 实测桌面/移动端 |
| 单行 / 双行标题底部水平对齐 | 同一行内 1 行/2 行标题卡片等高；时间栏 bottom 均距卡片底 13px（p-3 12 + border 1）；单行标题由 mt-auto 吸收空白、双行标题 `pt-2` 保证间距 | Playwright 1280×800：行内全部 h=255.8、timeBottom=541.8；375×667：行内全部 h=215.6、timeBottom=541.6 |
| 标题两行截断 | 移除与 `line-clamp-2` 冲突的 `block`，超长标题稳定截断为 2 行，不撑高卡片 | 实测超长标题 titleLines=2 / titleH=38.5，卡片无裁切 `clipped=false` |
| 既有视觉保持 | 封面 4/3 比例不变、角标/下载/分 P 叠层位置不变、明暗边框同宽占位（未改边框类）、无卡片裁切；窄屏时间栏 flex-wrap 不溢出 | Playwright coverRatio=1.333、offset=13、clipped=false；光源/深色样式对照 |
| 遗留组件同步 | ProgressVideoRow / ProgressVideo 补齐 `h-full min-w-0 flex-col` 与时间栏 `mt-auto shrink-0 pt-2`；VirtualGroupedList 未在进度页使用 | 源码检查；typecheck + build |
| i18n / 构建 / 嵌入测试 | check:i18n、typecheck、build、`go test -race ./web/...` 全部通过 | 见 test-report.md |

## 2026-12-30 追加：v1.1.0 正式版本发布准备（CI/Release/版本号/CHANGELOG）

| 测试点 | 预期 | 用例/验证 |
| --- | --- | --- |
| Release 触发与前置门禁 | `push.tags: ['v*']` 与 `workflow_dispatch` 均可触发；`publish.needs: ci`，CI 两个 job 覆盖 hadolint、shellcheck、i18n、pnpm install、typecheck、build、go vet/build、race test，全部通过后才发布镜像 | `.github/workflows/release.yml`、`ci.yml` 静态检查 + YAML/bash 语法校验 |
| GHCR / Docker Hub 双推对齐 | GHCR `ghcr.io/p4ccu/bili-bak` 使用 `GITHUB_TOKEN` + `packages: write`；Docker Hub 在 `DOCKERHUB_USERNAME` 与 `DOCKERHUB_TOKEN` 同时配置时 `dockerhub_enabled=true`，登录并推送 `docker.io/llllalex/bili-bak`（与 README/compose 一致）；两仓库标签统一 `1.1.0` / `1.1` / `latest`（Git 标签 `v1.1.0`，无 `v` 镜像标签） | 本地模拟 `Resolve image metadata` 输出核对 tags 列表 |
| 构建参数与 OCI 标签 | `APP_VERSION=1.1.0`（去 v）、`VCS_REF=github.sha`；Dockerfile 写入 `org.opencontainers.image.title/description/version/source/revision/licenses` | workflow build-args + Dockerfile 检查 |
| GitHub Release | `contents: write`；`v*` 标签自动创建正式 Release（`draft: false`、`prerelease: false`）；从 `CHANGELOG.md` 提取 `1.1.0` 段作为 body，并附 GHCR/Docker Hub 拉取命令 | 模拟 `Prepare GitHub Release notes` 生成 release-body.md 核对 |
| 版本号同步 | `.env.example`、`docker-compose.yml` 默认值、`README.md/en`、`web/package.json`、油猴脚本 `@version`、`Dockerfile` ARG 注入链路统一 `1.1.0`；第三方依赖版本与 Go API 契约默认值不动 | `git grep` 扫描 + 构建输出显示 `mybilibili@1.1.0` |
| CHANGELOG | 根目录新增 `CHANGELOG.md`，顶部 `## [1.1.0] - 2026-12-30`，按 Added/Changed/Fixed/Performance 覆盖全部指定变更 | 文件内容 + release 提取脚本验证 |
| 本地脚本与工作区 | `build-and-push.sh` 仅修复 shellcheck 告警（行为不变），dry-run 不改 `.env`；`.env` 被 git/dockerignore 排除；无临时 .sqlite/log/调试产物 | `bash -n`、shellcheck、dry-run sha256 对比、`git status`、`find` 检查 |
| 全量门禁 | web i18n/build/typecheck、go fmt/vet/build/race、dockerfile-check/hadolint/shellcheck 全部通过；gh CLI 未安装故未执行 secrets 在线核查 | 见 test-report.md |
