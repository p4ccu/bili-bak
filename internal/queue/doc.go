// Package queue 实现 Phase 3 引擎 3：基于 SQLite go_jobs/go_locks/go_cache 的
// 持久化任务队列与多队列 Worker Pool、18 项动态 scheduled_tasks 热重载调度器，
// 以及 Telegram 与 SMTP 邮件通知发送器。
//
// 契约来源：docs/refactor/rules/04_jobs_cron_ops.md
//   - §1.2 Horizon 队列拓扑 → pool.go（DefaultQueueConfigs）
//   - §1.3 download_queue 状态机 → downloadqueue.go
//   - §1.4 go_jobs 映射与 Redis 替代 → jobtypes.go / store.go / pool.go / locks.go / cache.go
//   - §2   18 项动态定时与频率枚举 → schedule.go / scheduler.go
//   - §4.3 Telegram 与 Mail 通知 → telegram.go / mail.go / notify.go
//
// 边界：本包只读写 Go 自有运维表（go_jobs/go_locks/go_cache）与 download_queue 的
// 状态机字段；绝不执行 AutoMigrate/ALTER/DROP，绝不触碰存量 26+3 张业务表的 DDL。
// 业务动作（下载/转码/同步/维护）由 Phase 3.5 通过 Registry.Register 与
// Scheduler.Handle 注入，本包不实现具体业务逻辑。
//
// 典型装配（main / Phase 3.5）：
//
//	db, err := storage.NewDBManager(storage.DBConfig{MainPath: cfg.DBPath})
//	if err != nil { ... }
//	// 幂等创建 go_jobs / go_cache / go_locks（不触碰业务表）。
//	_ = db.EnsureOperationalTables(ctx)
//
//	settings := storage.NewSettingsRepo(db)
//	locks := queue.NewLockStore(db)
//	cache := queue.NewCacheStore(db)
//
//	// 1) Worker Pool：21 种核心 Job Type 的处理器由 Phase 3.5 注入。
//	reg := queue.NewRegistry()
//	reg.Register(queue.JobDownloadVideoTags, myTagsHandler)
//	pool, err := queue.NewPool(db, reg, queue.PoolOptions{Logger: log})
//	_ = pool.Start(ctx)
//
//	// 2) 18 项动态定时调度器（Asia/Shanghai）。
//	sched, err := queue.NewScheduler(queue.SchedulerOptions{Settings: settings, Locks: locks, Logger: log})
//	sched.Handle("download_queue", func(ctx context.Context, task queue.TaskDef) error { ... })
//	_ = sched.Start(ctx)
//	// 设置更新后调用 sched.Reload(ctx) 立即热重载（另有轮询兜底）。
//
//	// 3) 通知：Cookie 过期 / 分 P 下载完成 / 视频冻结（含邮件入队）。
//	notifier := queue.NewNotifier(queue.NotifierDeps{
//		Settings: settings, Logger: log, Cache: cache, Enqueuer: pool,
//	})
//	notifier.Register(reg)
//
// 行为约定：
//   - Worker 抢占任务后 attempts+1；失败且 attempts < max_attempts 时按退避（显式 Backoff
//     或指数 1s→2s→4s…上限 60s）+ 25% jitter 退回 pending，耗尽转 failed（绝不死循环）；
//   - go_jobs.run_at 为秒级文本，重试时间向上取整到整秒，避免亚秒退避被“同秒立即重试”；
//   - 未注册处理器的任务会被标记 failed（last_error=未注册任务处理器），不会空转；
//   - 卡死 running 任务由回收循环按「任务类型 timeout + grace」重置回 pending 或转 failed；
//   - 调度器为双重闸门（enabled=false 直接跳过 + 任务级设置闸门），withoutOverlapping 任务
//     执行期间持有 go_locks `schedule:{taskKey}`；
//   - Telegram / 邮件未启用或未配置时只记日志跳过（不报错、不发请求），错误信息与日志均不含
//     bot token / 密码等敏感值。
package queue
