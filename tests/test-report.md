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
