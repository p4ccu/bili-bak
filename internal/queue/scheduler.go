package queue

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/p4ccu/bili-bak/internal/logger"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// TaskFunc 是定时任务执行器：Phase 3.5 通过 Scheduler.Handle(taskKey, fn) 注入业务动作。
// 返回 error 仅记录日志（不重试；重试由任务内部入队的 go_jobs 任务负责）。
type TaskFunc func(ctx context.Context, task TaskDef) error

// 调度器默认参数。
const (
	// DefaultSchedulePollInterval 是 settings.scheduled_tasks 轮询兜底间隔
	// （等价 Laravel 每分钟 schedule:run 重新加载 routes/console.php）。
	DefaultSchedulePollInterval = time.Minute
	// DefaultOverlapTTL 是 withoutOverlapping 锁的默认租期（Laravel 默认 1440 分钟）。
	DefaultOverlapTTL = 1440 * time.Minute
)

// SchedulerOptions 是 Scheduler 构造参数。
type SchedulerOptions struct {
	// Settings 必填：读取 scheduled_tasks 与任务闸门开关。
	Settings *storage.SettingsRepo
	// Locks 必填：withoutOverlapping 互斥锁（go_locks）。
	Locks  *LockStore
	Logger *logger.Logger
	Now    func() time.Time
	// PollInterval 是配置轮询兜底间隔（默认 60s；<0 表示禁用轮询）。
	PollInterval time.Duration
	// OverlapTTL 是 withoutOverlapping 锁租期（默认 1440min）。
	OverlapTTL time.Duration
	// TaskTimeout 是单次任务执行超时（<=0 表示仅受调度器 ctx 限制）。
	TaskTimeout time.Duration
}

// 定时任务运行/最近执行状态（TaskState.LastStatus）。
const (
	TaskStatusIdle             = "idle"
	TaskStatusRunning          = "running"
	TaskStatusSuccess          = "success"
	TaskStatusFailed           = "failed"
	TaskStatusSkippedDisabled  = "skipped_disabled"
	TaskStatusSkippedGate      = "skipped_gate"
	TaskStatusSkippedGateError = "skipped_gate_error"
	TaskStatusSkippedOverlap   = "skipped_overlap"
	TaskStatusSkippedNoHandler = "skipped_no_handler"
)

// TaskState 是任务当前状态快照（诊断/测试/运维展示）。
type TaskState struct {
	Key                string
	Name               string
	Description        string
	Enabled            bool
	Frequency          string
	Time               string
	Cron               string
	WithoutOverlapping bool
	GateSetting        string
	Running            bool
	NextRun            time.Time
	StartedAt          time.Time
	LastStatus         string
	LastMessage        string
	LastRunAt          time.Time
	LastFinishedAt     time.Time
	LastDuration       time.Duration
	RunCount           int64
	SuccessCount       int64
	FailureCount       int64
}

type taskRuntimeState struct {
	startedAt      time.Time
	lastStatus     string
	lastMessage    string
	lastRunAt      time.Time
	lastFinishedAt time.Time
	lastDuration   time.Duration
	runCount       int64
	successCount   int64
	failureCount   int64
}

// Scheduler 是 18 项动态 scheduled_tasks 调度器（robfig/cron/v3，时区锁定 Asia/Shanghai）。
//   - Reload 读取 settings.scheduled_tasks 并无损热重载整张调度表（不产生重复条目）；
//   - Start 后按 cron 触发，并由轮询兜底定期 Reload（设置更新后 1 分钟内生效）；
//   - 任务级双重闸门：enabled=false 直接跳过 + 运行时设置闸门（favorite_sync_enabled 等）；
//   - withoutOverlapping 任务执行期间持有 go_locks `schedule:{taskKey}`。
type Scheduler struct {
	settings     *storage.SettingsRepo
	locks        *LockStore
	log          *logger.Logger
	now          func() time.Time
	pollInterval time.Duration
	overlapTTL   time.Duration
	taskTimeout  time.Duration

	cron   *cron.Cron
	parser cron.Parser

	cronMu sync.Mutex // 串行化 cron 的 Start/Stop/AddFunc/Remove（robfig 通道发送会阻塞）
	mu     sync.RWMutex

	entries  map[string]cron.EntryID
	configs  map[string]TaskConfig
	handlers map[string]TaskFunc
	running  map[string]bool
	runtime  map[string]*taskRuntimeState

	started  bool
	stopped  bool
	baseCtx  context.Context
	cancel   context.CancelFunc
	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	// reloadLogged / lastReloadFingerprint 用于抑制轮询热重载的重复 Info 日志：
	// 仅首次加载或有效调度配置（启用状态/Cron/防重叠/闸门）发生变化时打印 Info。
	reloadLogged          bool
	lastReloadFingerprint string
}

// NewScheduler 构造调度器（尚未启动，需调用 Start；可先调用 Reload 检查配置）。
func NewScheduler(opts SchedulerOptions) (*Scheduler, error) {
	if opts.Settings == nil {
		return nil, errors.New("queue: NewScheduler 需要 SettingsRepo")
	}
	if opts.Locks == nil {
		return nil, errors.New("queue: NewScheduler 需要 LockStore")
	}
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	loc := storage.DefaultLocation()
	if loc == nil {
		loc = time.Local
	}
	s := &Scheduler{
		settings:     opts.Settings,
		locks:        opts.Locks,
		log:          opts.Logger,
		now:          opts.Now,
		pollInterval: opts.PollInterval,
		overlapTTL:   opts.OverlapTTL,
		taskTimeout:  opts.TaskTimeout,
		cron:         cron.New(cron.WithLocation(loc), cron.WithParser(parser)),
		parser:       parser,
		entries:      make(map[string]cron.EntryID),
		configs:      make(map[string]TaskConfig),
		handlers:     make(map[string]TaskFunc),
		running:      make(map[string]bool),
		runtime:      make(map[string]*taskRuntimeState),
		stopCh:       make(chan struct{}),
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.pollInterval == 0 {
		s.pollInterval = DefaultSchedulePollInterval
	}
	if s.overlapTTL <= 0 {
		s.overlapTTL = DefaultOverlapTTL
	}
	for _, def := range ScheduledTasks {
		s.configs[def.Key] = ResolveTaskConfig(nil, def)
	}
	return s, nil
}

// Handle 注册任务执行器（按任务键）。
func (s *Scheduler) Handle(taskKey string, fn TaskFunc) {
	taskKey = strings.TrimSpace(taskKey)
	if taskKey == "" || fn == nil {
		return
	}
	s.mu.Lock()
	s.handlers[taskKey] = fn
	s.mu.Unlock()
}

// Handlers 返回已注册执行器的任务键（字典序）。
func (s *Scheduler) Handlers() []string {
	s.mu.RLock()
	out := make([]string, 0, len(s.handlers))
	for k := range s.handlers {
		out = append(out, k)
	}
	s.mu.RUnlock()
	sort.Strings(out)
	return out
}

// Reload 读取 settings.scheduled_tasks 并热重载整张调度表：
//   - 先移除全部旧 cron 条目再按最新配置注册，绝不产生重复条目；
//   - 非法 frequency/time/JSON 按原规则回落默认值（不中断调度）；
//   - 配置读取失败时仍以默认值重载，并返回该错误供调用方记录。
func (s *Scheduler) Reload(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	configured, cfgErr := s.loadConfigured(ctx)
	newConfigs := make(map[string]TaskConfig, len(ScheduledTasks))
	for _, def := range ScheduledTasks {
		newConfigs[def.Key] = ResolveTaskConfig(configured, def)
	}

	s.cronMu.Lock()
	defer s.cronMu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		s.configs = newConfigs
		return cfgErr
	}
	for key, id := range s.entries {
		s.cron.Remove(id)
		delete(s.entries, key)
	}
	s.configs = newConfigs
	enabled := 0
	for _, def := range ScheduledTasks {
		cfg := newConfigs[def.Key]
		if cfg.Enabled {
			enabled++
		}
		id, err := s.cron.AddFunc(cfg.Cron, s.makeCronFunc(def.Key))
		if err != nil {
			s.logWarn("queue: 注册定时任务失败", "task", def.Key, "cron", cfg.Cron, "error", err)
			continue
		}
		s.entries[def.Key] = id
	}
	fingerprint := scheduleConfigFingerprint(newConfigs)
	reloadAttrs := []any{"tasks", len(newConfigs), "enabled", enabled}
	if !s.reloadLogged || fingerprint != s.lastReloadFingerprint {
		s.logInfo("queue: 定时调度表已重载", reloadAttrs...)
		s.reloadLogged = true
		s.lastReloadFingerprint = fingerprint
	} else {
		s.logDebug("queue: 定时调度表未变化，跳过重载日志", reloadAttrs...)
	}
	return cfgErr
}

// scheduleConfigFingerprint 计算有效调度配置指纹：
// 按注册表固定顺序串接任务键、启用状态、Cron 表达式、防重叠开关与运行时闸门设置。
// Frequency/Time 最终都折叠进 Cron（非法值已由 ResolveTaskConfig 回落默认值）。
func scheduleConfigFingerprint(configs map[string]TaskConfig) string {
	var b strings.Builder
	for _, def := range ScheduledTasks {
		cfg, ok := configs[def.Key]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "%s|%t|%s|%t|%s\n",
			def.Key, cfg.Enabled, cfg.Cron, cfg.WithoutOverlapping, cfg.GateSetting)
	}
	return b.String()
}

// loadConfigured 读取 settings.scheduled_tasks（缺失/空数组/非对象 → 空 map）。
func (s *Scheduler) loadConfigured(ctx context.Context) (map[string]any, error) {
	value, ok, err := s.settings.Get(ctx, storage.SettingScheduledTasks)
	if err != nil {
		s.logWarn("queue: 读取 scheduled_tasks 失败，使用默认配置", "error", err)
		return map[string]any{}, err
	}
	if !ok {
		return map[string]any{}, nil
	}
	configured, okMap := value.(map[string]any)
	if !okMap {
		return map[string]any{}, nil
	}
	return configured, nil
}

// Start 加载调度表并启动 cron 与配置轮询兜底。
func (s *Scheduler) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("queue: Scheduler 已启动")
	}
	s.started = true
	s.baseCtx, s.cancel = context.WithCancel(ctx)
	s.mu.Unlock()

	if err := s.Reload(ctx); err != nil {
		s.logWarn("queue: 初始化定时调度表时读取配置失败，已按默认值启动", "error", err)
	}

	s.cronMu.Lock()
	s.mu.RLock()
	stopped := s.stopped
	s.mu.RUnlock()
	if !stopped {
		s.cron.Start()
	}
	s.cronMu.Unlock()

	if s.pollInterval > 0 {
		s.wg.Add(1)
		go s.pollLoop()
	}
	return nil
}

// Shutdown 停止 cron 并等待在飞任务结束；ctx 超时返回 ctx.Err()（任务 context 会被取消）。
func (s *Scheduler) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.stopOnce.Do(func() { close(s.stopCh) })

	s.cronMu.Lock()
	s.mu.Lock()
	s.stopped = true
	s.mu.Unlock()
	stopCtx := s.cron.Stop()
	s.cronMu.Unlock()

	done := make(chan struct{})
	go func() {
		<-stopCtx.Done()
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		if s.cancel != nil {
			s.cancel()
		}
		return nil
	case <-ctx.Done():
		if s.cancel != nil {
			s.cancel()
		}
		return ctx.Err()
	}
}

// pollLoop 定期重读 settings.scheduled_tasks（设置更新后无需重启即可生效）。
func (s *Scheduler) pollLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-s.context().Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.WithoutCancel(s.context()), 10*time.Second)
			_ = s.Reload(ctx)
			cancel()
		}
	}
}

func (s *Scheduler) context() context.Context {
	s.mu.RLock()
	ctx := s.baseCtx
	s.mu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// makeCronFunc 生成 cron 回调：panic 隔离 + 触发 + 日志。
func (s *Scheduler) makeCronFunc(taskKey string) func() {
	return func() {
		defer func() {
			if r := recover(); r != nil {
				s.logError("queue: 定时任务 panic", "task", taskKey, "panic", fmt.Sprint(r))
			}
		}()
		ctx := s.context()
		executed, err := s.runTask(ctx, taskKey)
		if err != nil {
			s.logError("queue: 定时任务执行失败", "task", taskKey, "error", err)
			return
		}
		if executed {
			s.logInfo("queue: 定时任务已触发", "task", taskKey)
		}
	}
}

// RunTask 立即执行指定任务（与 cron 触发走同一闸门/防重叠/处理器链路）；
// executed=false 表示被跳过（未知任务、已禁用、闸门关闭、上次执行未结束、未注册执行器）。
func (s *Scheduler) RunTask(ctx context.Context, taskKey string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return s.runTask(ctx, strings.TrimSpace(taskKey))
}

// 手动触发错误（供 HTTP 层映射状态码）：
//   - ErrUnknownScheduledTask：key 不在 18 项注册表中；
//   - ErrScheduledTaskRunning：任务正在运行（运行槽或 withoutOverlapping 互斥锁被占用）；
//   - ErrScheduledTaskNoHandler：任务未注册执行器。
var (
	ErrUnknownScheduledTask   = errors.New("queue: 未知定时任务")
	ErrScheduledTaskRunning   = errors.New("queue: 定时任务正在运行中")
	ErrScheduledTaskNoHandler = errors.New("queue: 定时任务执行器未注册")
)

// TriggerTask 手动单次触发指定定时任务（供定时任务进度页“手动执行”按钮使用）：
//   - 校验 key 属于 18 项注册任务（否则 ErrUnknownScheduledTask）；
//   - 忽略该任务的定时启用开关与运行时闸门，支持“定时关闭”时单次立即触发，且不修改任何配置；
//   - 复用并发互斥/防重入：本进程运行槽与 withoutOverlapping 的 go_locks 租约锁占用时返回
//     ErrScheduledTaskRunning，不重复并行拉起；
//   - 同步写入 running/startedAt/lastRunAt/runCount（进度页轮询即可看到运行态），
//     实际执行在后台 goroutine 完成并回写最近执行结果。
func (s *Scheduler) TriggerTask(ctx context.Context, taskKey string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	taskKey = strings.TrimSpace(taskKey)
	def, ok := TaskDefByKey(taskKey)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownScheduledTask, taskKey)
	}

	s.mu.RLock()
	alreadyRunning := s.running[taskKey]
	fn, hasHandler := s.handlers[taskKey]
	cfg, hasCfg := s.configs[taskKey]
	s.mu.RUnlock()
	if alreadyRunning {
		return fmt.Errorf("%w: %s", ErrScheduledTaskRunning, taskKey)
	}
	if !hasHandler || fn == nil {
		return fmt.Errorf("%w: %s", ErrScheduledTaskNoHandler, taskKey)
	}
	if !hasCfg {
		cfg = ResolveTaskConfig(nil, def)
	}

	// withoutOverlapping：与 cron 触发共用 go_locks `schedule:{taskKey}` 租约锁。
	var held *Lock
	if cfg.WithoutOverlapping {
		lock, acquired, err := s.locks.Acquire(ctx, ScheduleLockKey(taskKey), s.overlapTTL)
		if err != nil {
			return fmt.Errorf("queue: 手动触发 %s 获取互斥锁失败: %w", taskKey, err)
		}
		if !acquired {
			s.mu.RLock()
			localRunning := s.running[taskKey]
			s.mu.RUnlock()
			if !localRunning {
				s.recordSkip(taskKey, TaskStatusSkippedOverlap, "上次执行尚未结束")
			}
			s.logInfo("queue: 定时任务上次执行尚未结束，跳过手动触发", "task", taskKey)
			return fmt.Errorf("%w: %s", ErrScheduledTaskRunning, taskKey)
		}
		held = lock
	}

	// 原子占用运行槽：与并发的手动触发/cron 触发互斥，占不到则释放刚获取的锁。
	s.mu.Lock()
	if s.running[taskKey] {
		s.mu.Unlock()
		if held != nil {
			_, _ = held.Release(context.WithoutCancel(ctx))
		}
		return fmt.Errorf("%w: %s", ErrScheduledTaskRunning, taskKey)
	}
	now := s.now()
	s.running[taskKey] = true
	rt := s.runtimeStateLocked(taskKey)
	rt.startedAt = now
	rt.lastStatus = TaskStatusRunning
	rt.lastMessage = ""
	rt.lastRunAt = now
	rt.runCount++
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		runCtx := s.context()
		if s.taskTimeout > 0 {
			var cancel context.CancelFunc
			runCtx, cancel = context.WithTimeout(runCtx, s.taskTimeout)
			defer cancel()
		}
		runErr := invokeTask(runCtx, fn, def)
		if held != nil {
			_, _ = held.Release(context.WithoutCancel(runCtx))
		}
		s.finishRun(taskKey, runErr)
		if runErr != nil {
			s.logError("queue: 手动执行定时任务失败", "task", taskKey, "error", runErr)
			return
		}
		s.logInfo("queue: 手动执行定时任务完成", "task", taskKey)
	}()
	return nil
}

func (s *Scheduler) runTask(ctx context.Context, taskKey string) (bool, error) {
	def, ok := TaskDefByKey(taskKey)
	if !ok {
		return false, fmt.Errorf("queue: 未知定时任务 %q", taskKey)
	}
	cfg, hasCfg := s.TaskConfig(taskKey)
	if !hasCfg {
		configured, _ := s.loadConfigured(ctx)
		cfg = ResolveTaskConfig(configured, def)
	}

	// 双重闸门之一：enabled=false 直接跳过（即使 cron 命中）。
	if !cfg.Enabled {
		s.recordSkip(taskKey, TaskStatusSkippedDisabled, "任务已禁用")
		s.logDebug("queue: 定时任务已禁用，跳过本次调度", "task", taskKey)
		return false, nil
	}
	// 双重闸门之二：任务级运行时设置闸门。
	if cfg.GateSetting != "" {
		on, err := s.gateEnabled(ctx, cfg.GateSetting)
		if err != nil {
			s.recordSkip(taskKey, TaskStatusSkippedGateError, fmt.Sprintf("读取任务开关 %s 失败: %v", cfg.GateSetting, err))
			s.logWarn("queue: 读取任务闸门配置失败，跳过本次调度",
				"task", taskKey, "setting", string(cfg.GateSetting), "error", err)
			return false, nil
		}
		if !on {
			s.recordSkip(taskKey, TaskStatusSkippedGate, fmt.Sprintf("运行时开关 %s 未开启", cfg.GateSetting))
			s.logDebug("queue: 任务闸门未开启，跳过本次调度",
				"task", taskKey, "setting", string(cfg.GateSetting))
			return false, nil
		}
	}
	// withoutOverlapping：执行期间持有 go_locks schedule:{taskKey}。
	if cfg.WithoutOverlapping {
		lock, acquired, err := s.locks.Acquire(ctx, ScheduleLockKey(taskKey), s.overlapTTL)
		if err != nil {
			return false, err
		}
		if !acquired {
			s.mu.RLock()
			localRunning := s.running[taskKey]
			s.mu.RUnlock()
			if !localRunning {
				s.recordSkip(taskKey, TaskStatusSkippedOverlap, "上次执行尚未结束")
			}
			s.logInfo("queue: 定时任务上次执行尚未结束，跳过本次调度", "task", taskKey)
			return false, nil
		}
		defer func() { _, _ = lock.Release(context.WithoutCancel(ctx)) }()
	}

	s.mu.RLock()
	fn, hasHandler := s.handlers[taskKey]
	s.mu.RUnlock()
	if !hasHandler {
		s.recordSkip(taskKey, TaskStatusSkippedNoHandler, "执行器未注册")
		s.logWarn("queue: 定时任务执行器未注册，跳过本次调度", "task", taskKey)
		return false, nil
	}

	s.startRun(taskKey)

	runCtx := ctx
	if s.taskTimeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, s.taskTimeout)
		defer cancel()
	}
	runErr := invokeTask(runCtx, fn, def)
	s.finishRun(taskKey, runErr)
	if runErr != nil {
		s.logError("queue: 定时任务执行失败", "task", taskKey, "error", runErr)
		return true, runErr
	}
	return true, nil
}

// invokeTask 执行任务执行器并隔离 panic。
func invokeTask(ctx context.Context, fn TaskFunc, def TaskDef) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("queue: 定时任务 %s panic: %v", def.Key, r)
		}
	}()
	return fn(ctx, def)
}

// gateEnabled 读取任务闸门开关：值 == "on" 为真；缺失键按 API 预设默认值回落（红线 4）。
func (s *Scheduler) gateEnabled(ctx context.Context, key storage.SettingKey) (bool, error) {
	value, ok, err := s.settings.GetString(ctx, key)
	if err != nil {
		return false, err
	}
	if !ok {
		presets := storage.DefaultPresets()
		if def, exists := presets[string(key)]; exists {
			if str, isStr := def.(string); isStr {
				return str == "on", nil
			}
		}
		return false, nil
	}
	return value == "on", nil
}

func (s *Scheduler) runtimeStateLocked(taskKey string) *taskRuntimeState {
	rt := s.runtime[taskKey]
	if rt == nil {
		rt = &taskRuntimeState{}
		s.runtime[taskKey] = rt
	}
	return rt
}

func (s *Scheduler) startRun(taskKey string) {
	now := s.now()
	s.mu.Lock()
	s.running[taskKey] = true
	rt := s.runtimeStateLocked(taskKey)
	rt.startedAt = now
	rt.lastStatus = TaskStatusRunning
	rt.lastMessage = ""
	rt.lastRunAt = now
	rt.runCount++
	s.mu.Unlock()
}

func (s *Scheduler) finishRun(taskKey string, runErr error) {
	now := s.now()
	s.mu.Lock()
	delete(s.running, taskKey)
	rt := s.runtimeStateLocked(taskKey)
	rt.lastFinishedAt = now
	if !rt.startedAt.IsZero() {
		rt.lastDuration = now.Sub(rt.startedAt)
	}
	if runErr != nil {
		rt.lastStatus = TaskStatusFailed
		rt.lastMessage = runErr.Error()
		rt.failureCount++
	} else {
		rt.lastStatus = TaskStatusSuccess
		rt.lastMessage = ""
		rt.successCount++
	}
	s.mu.Unlock()
}

func (s *Scheduler) recordSkip(taskKey, status, message string) {
	now := s.now()
	s.mu.Lock()
	rt := s.runtimeStateLocked(taskKey)
	rt.lastStatus = status
	rt.lastMessage = message
	rt.lastFinishedAt = now
	s.mu.Unlock()
}

// TaskConfig 返回任务当前生效配置（已 Reload 或初始化默认值）。
func (s *Scheduler) TaskConfig(taskKey string) (TaskConfig, bool) {
	s.mu.RLock()
	cfg, ok := s.configs[strings.TrimSpace(taskKey)]
	s.mu.RUnlock()
	return cfg, ok
}

// Snapshot 返回 18 项任务的当前配置、Cron 表达式与下次触发时间（时区为 Asia/Shanghai）。
func (s *Scheduler) Snapshot() []TaskState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TaskState, 0, len(ScheduledTasks))
	for _, def := range ScheduledTasks {
		cfg, ok := s.configs[def.Key]
		if !ok {
			cfg = ResolveTaskConfig(nil, def)
		}
		state := TaskState{
			Key:                def.Key,
			Name:               def.Name,
			Description:        def.Description,
			Enabled:            cfg.Enabled,
			Frequency:          cfg.Frequency,
			Time:               cfg.Time,
			Cron:               cfg.Cron,
			WithoutOverlapping: cfg.WithoutOverlapping,
			GateSetting:        string(cfg.GateSetting),
			Running:            s.running[def.Key],
			LastStatus:         TaskStatusIdle,
		}
		if rt := s.runtime[def.Key]; rt != nil {
			state.StartedAt = rt.startedAt
			state.LastStatus = rt.lastStatus
			if state.LastStatus == "" {
				state.LastStatus = TaskStatusIdle
			}
			state.LastMessage = rt.lastMessage
			state.LastRunAt = rt.lastRunAt
			state.LastFinishedAt = rt.lastFinishedAt
			state.LastDuration = rt.lastDuration
			state.RunCount = rt.runCount
			state.SuccessCount = rt.successCount
			state.FailureCount = rt.failureCount
		}
		if id, hasEntry := s.entries[def.Key]; hasEntry {
			if entry := s.cron.Entry(id); !entry.Next.IsZero() {
				state.NextRun = entry.Next
			}
		}
		out = append(out, state)
	}
	return out
}

func (s *Scheduler) logDebug(msg string, args ...any) {
	if s.log != nil {
		s.log.Debug(msg, args...)
	}
}

func (s *Scheduler) logInfo(msg string, args ...any) {
	if s.log != nil {
		s.log.Info(msg, args...)
	}
}

func (s *Scheduler) logWarn(msg string, args ...any) {
	if s.log != nil {
		s.log.Warn(msg, args...)
	}
}

func (s *Scheduler) logError(msg string, args ...any) {
	if s.log != nil {
		s.log.Error(msg, args...)
	}
}
