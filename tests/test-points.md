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
