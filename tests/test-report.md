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
