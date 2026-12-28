package queue

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// go_jobs 时间列（run_at/locked_at/created_at/updated_at）统一用 storage.FormatJobTime
// 写入（应用时区 Y-m-d H:i:s），读取用 storage.FlexTime 兼容解析。

const (
	jobColumns          = `id, queue, job_type, payload, unique_key, status, attempts, max_attempts, run_at, locked_at, last_error, created_at, updated_at`
	jobErrorMaxRunes    = 1000
	payloadDefaultEmpty = "{}"
)

// ErrJobNotFound 表示按 id 未找到 go_jobs 行。
var ErrJobNotFound = errors.New("queue: go_jobs 任务不存在")

// Job 是 go_jobs 表的一行（规则 04 §1.4 表结构）。
type Job struct {
	ID          int64
	Queue       string
	Type        string
	Payload     json.RawMessage
	UniqueKey   string
	Status      string
	Attempts    int // 抢占时已 +1，表示本次是第几次尝试
	MaxAttempts int
	RunAt       time.Time
	LockedAt    time.Time
	LastError   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Decode 将任务 payload 解析到 v（空 payload 视作 `{}`）。
func (j *Job) Decode(v any) error {
	if j == nil {
		return errors.New("queue: job 为空")
	}
	payload := bytes.TrimSpace(j.Payload)
	if len(payload) == 0 {
		payload = []byte(payloadDefaultEmpty)
	}
	if err := json.Unmarshal(payload, v); err != nil {
		return fmt.Errorf("queue: 解析任务 %d(%s) payload 失败: %w", j.ID, j.Type, err)
	}
	return nil
}

// EnqueueRequest 是入队参数（Queue/MaxAttempts 为空/0 时按任务类型默认 spec 补齐）。
type EnqueueRequest struct {
	Queue       string
	JobType     string
	Payload     any
	UniqueKey   string
	MaxAttempts int
	RunAt       time.Time
}

// EnqueueResult 是入队结果；Deduplicated=true 表示命中活动任务（unique_key）返回既有 id。
type EnqueueResult struct {
	ID           int64
	Deduplicated bool
}

// JobFilter 是 go_jobs 查询过滤条件（诊断/测试用途）。
type JobFilter struct {
	Queue  string
	Type   string
	Status string
	Limit  int
}

// JobStore 封装 go_jobs 表读写（始终主库 database.sqlite；表由 EnsureOperationalTables 创建）。
type JobStore struct {
	db  *storage.DBManager
	now func() time.Time
}

// NewJobStore 构造 go_jobs 仓库。
func NewJobStore(db *storage.DBManager) *JobStore {
	return &JobStore{db: db, now: time.Now}
}

// SetClock 注入时钟（测试用）。
func (s *JobStore) SetClock(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

func (s *JobStore) nowTime() time.Time { return s.now() }

// Enqueue 写入一条 pending 任务。
//   - Queue 为空 → 按任务类型默认 spec 的队列（未知类型回落 default）；
//   - MaxAttempts < 1 → 按任务类型默认 spec 的 MaxAttempts（兜底 1）；
//   - RunAt 为零值 → 立即执行；
//   - UniqueKey 非空且存在同名 pending/running 任务 → 返回既有 id 且 Deduplicated=true。
func (s *JobStore) Enqueue(ctx context.Context, req EnqueueRequest) (EnqueueResult, error) {
	jobType := strings.TrimSpace(req.JobType)
	if jobType == "" {
		return EnqueueResult{}, errors.New("queue: job_type 不能为空")
	}
	spec, hasSpec := SpecFor(jobType)

	queueName := strings.TrimSpace(req.Queue)
	if queueName == "" {
		if hasSpec && spec.Queue != "" {
			queueName = spec.Queue
		} else {
			queueName = QueueDefault
		}
	}
	maxAttempts := req.MaxAttempts
	if maxAttempts < 1 {
		if hasSpec && spec.MaxAttempts > 0 {
			maxAttempts = spec.MaxAttempts
		} else {
			maxAttempts = 1
		}
	}
	payload, err := encodeJobPayload(req.Payload)
	if err != nil {
		return EnqueueResult{}, err
	}
	now := s.nowTime()
	runAt := req.RunAt
	if runAt.IsZero() {
		runAt = now
	}
	ts := storage.FormatJobTime(now)
	runAtText := storage.FormatJobTime(runAt)
	uniqueKey := strings.TrimSpace(req.UniqueKey)

	tx, err := s.db.MainWrite().BeginTx(ctx, nil)
	if err != nil {
		return EnqueueResult{}, fmt.Errorf("queue: 开启入队事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if uniqueKey != "" {
		var existing int64
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM go_jobs WHERE unique_key = ? AND status IN (?, ?) ORDER BY id LIMIT 1`,
			uniqueKey, JobStatusPending, JobStatusRunning).Scan(&existing)
		if err == nil {
			return EnqueueResult{ID: existing, Deduplicated: true}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return EnqueueResult{}, fmt.Errorf("queue: 查询唯一任务失败: %w", err)
		}
	}

	var uniqueArg any
	if uniqueKey != "" {
		uniqueArg = uniqueKey
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO go_jobs
			(queue, job_type, payload, unique_key, status, attempts, max_attempts, run_at, locked_at, last_error, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, 0, ?, ?, NULL, NULL, ?, ?)`,
		queueName, jobType, payload, uniqueArg, JobStatusPending, maxAttempts, runAtText, ts, ts)
	if err != nil {
		return EnqueueResult{}, fmt.Errorf("queue: 写入 go_jobs 失败: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return EnqueueResult{}, fmt.Errorf("queue: 读取 go_jobs 自增 id 失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return EnqueueResult{}, fmt.Errorf("queue: 提交入队事务失败: %w", err)
	}
	return EnqueueResult{ID: id}, nil
}

// encodeJobPayload 序列化任务载荷（nil → `{}`；json.RawMessage/[]byte 原样透传）。
func encodeJobPayload(payload any) (string, error) {
	switch v := payload.(type) {
	case nil:
		return payloadDefaultEmpty, nil
	case json.RawMessage:
		return encodeRawJobPayload(v)
	case []byte:
		return encodeRawJobPayload(v)
	default:
		encoded, err := json.Marshal(payload)
		if err != nil {
			return "", fmt.Errorf("queue: 编码任务 payload 失败: %w", err)
		}
		return string(encoded), nil
	}
}

func encodeRawJobPayload(raw []byte) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return payloadDefaultEmpty, nil
	}
	if !json.Valid(trimmed) {
		return "", errors.New("queue: payload 不是合法 JSON")
	}
	return string(trimmed), nil
}

// Claim 原子抢占一个到期任务：按 queues 优先级顺序（前 → 后）取最早 run_at/id 的 pending 任务，
// 置为 running、attempts+1、locked_at=now。无任务时返回 (nil, nil)。
func (s *JobStore) Claim(ctx context.Context, queues []string, now time.Time) (*Job, error) {
	cleaned := make([]string, 0, len(queues))
	for _, q := range queues {
		if q = strings.TrimSpace(q); q != "" {
			cleaned = append(cleaned, q)
		}
	}
	if len(cleaned) == 0 {
		return nil, nil
	}
	nowText := storage.FormatJobTime(now)
	return s.claimOnce(ctx, cleaned, nowText)
}

func (s *JobStore) claimOnce(ctx context.Context, queues []string, nowText string) (*Job, error) {
	tx, err := s.db.MainWrite().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("queue: 开启抢占事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(queues)), ",")
	caseBuilder := strings.Builder{}
	caseBuilder.WriteString("CASE queue")
	caseArgs := make([]any, 0, len(queues))
	for i, q := range queues {
		caseBuilder.WriteString(fmt.Sprintf(" WHEN ? THEN %d", i))
		caseArgs = append(caseArgs, q)
	}
	caseBuilder.WriteString(fmt.Sprintf(" ELSE %d END", len(queues)))

	query := `SELECT id FROM go_jobs
		WHERE status = ? AND run_at <= ? AND queue IN (` + placeholders + `)
		ORDER BY ` + caseBuilder.String() + `, run_at ASC, id ASC
		LIMIT 1`
	args := make([]any, 0, 2+len(queues)+len(caseArgs))
	args = append(args, JobStatusPending, nowText)
	for _, q := range queues {
		args = append(args, q)
	}
	args = append(args, caseArgs...)

	var id int64
	err = tx.QueryRowContext(ctx, query, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("queue: 查询待执行任务失败: %w", err)
	}

	lockedAt := storage.FormatJobTime(s.nowTime())
	res, err := tx.ExecContext(ctx,
		`UPDATE go_jobs SET status = ?, attempts = attempts + 1, locked_at = ?, updated_at = ?
		 WHERE id = ? AND status = ?`,
		JobStatusRunning, lockedAt, lockedAt, id, JobStatusPending)
	if err != nil {
		return nil, fmt.Errorf("queue: 抢占任务失败: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, nil
	}
	job, err := loadJobTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("queue: 提交抢占事务失败: %w", err)
	}
	return job, nil
}

func loadJobTx(ctx context.Context, tx *sql.Tx, id int64) (*Job, error) {
	row := tx.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM go_jobs WHERE id = ?`, id)
	return scanJob(row)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanJob(scanner rowScanner) (*Job, error) {
	var (
		job       Job
		payload   string
		uniqueKey sql.NullString
		lastError sql.NullString
		runAt     storage.FlexTime
		lockedAt  storage.FlexTime
		createdAt storage.FlexTime
		updatedAt storage.FlexTime
	)
	err := scanner.Scan(
		&job.ID, &job.Queue, &job.Type, &payload, &uniqueKey, &job.Status,
		&job.Attempts, &job.MaxAttempts, &runAt, &lockedAt, &lastError, &createdAt, &updatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrJobNotFound
		}
		return nil, fmt.Errorf("queue: 扫描 go_jobs 失败: %w", err)
	}
	job.Payload = json.RawMessage(payload)
	if uniqueKey.Valid {
		job.UniqueKey = uniqueKey.String
	}
	if lastError.Valid {
		job.LastError = lastError.String
	}
	if runAt.Valid {
		job.RunAt = runAt.Time
	}
	if lockedAt.Valid {
		job.LockedAt = lockedAt.Time
	}
	if createdAt.Valid {
		job.CreatedAt = createdAt.Time
	}
	if updatedAt.Valid {
		job.UpdatedAt = updatedAt.Time
	}
	return &job, nil
}

// Complete 标记任务成功结束（status=done、清空 locked_at/last_error）。
func (s *JobStore) Complete(ctx context.Context, jobID int64) error {
	ts := storage.FormatJobTime(s.nowTime())
	_, err := s.db.MainWrite().ExecContext(ctx,
		`UPDATE go_jobs SET status = ?, locked_at = NULL, last_error = NULL, updated_at = ? WHERE id = ?`,
		JobStatusDone, ts, jobID)
	if err != nil {
		return fmt.Errorf("queue: 标记任务 %d 完成失败: %w", jobID, err)
	}
	return nil
}

// RetryLater 将任务退回 pending 并延迟到 runAt 再执行（locked_at 清空、记录 last_error）。
func (s *JobStore) RetryLater(ctx context.Context, jobID int64, errMsg string, runAt time.Time) error {
	ts := storage.FormatJobTime(s.nowTime())
	_, err := s.db.MainWrite().ExecContext(ctx,
		`UPDATE go_jobs SET status = ?, locked_at = NULL, last_error = ?, run_at = ?, updated_at = ? WHERE id = ?`,
		JobStatusPending, truncateJobError(errMsg), storage.FormatJobTime(runAt), ts, jobID)
	if err != nil {
		return fmt.Errorf("queue: 重置任务 %d 重试失败: %w", jobID, err)
	}
	return nil
}

// Defer 将任务退回 pending 并延迟到 runAt 再执行，且回退本次 Claim 的 attempts 计数
// （与 RetryLater 不同：不消耗尝试次数，用于风控暂停期间延后任务而非判定失败）。
func (s *JobStore) Defer(ctx context.Context, jobID int64, runAt time.Time, reason string) error {
	ts := storage.FormatJobTime(s.nowTime())
	var lastErr any
	if reason != "" {
		lastErr = truncateJobError(reason)
	}
	_, err := s.db.MainWrite().ExecContext(ctx,
		`UPDATE go_jobs SET status = ?, locked_at = NULL,
			attempts = CASE WHEN attempts > 0 THEN attempts - 1 ELSE 0 END,
			last_error = ?, run_at = ?, updated_at = ?
		 WHERE id = ?`,
		JobStatusPending, lastErr, storage.FormatJobTime(runAt), ts, jobID)
	if err != nil {
		return fmt.Errorf("queue: 延后任务 %d 失败: %w", jobID, err)
	}
	return nil
}

// FailFinal 标记任务最终失败（status=failed、记录 last_error，保留 run_at 供排查）。
func (s *JobStore) FailFinal(ctx context.Context, jobID int64, errMsg string) error {
	ts := storage.FormatJobTime(s.nowTime())
	_, err := s.db.MainWrite().ExecContext(ctx,
		`UPDATE go_jobs SET status = ?, locked_at = NULL, last_error = ?, updated_at = ? WHERE id = ?`,
		JobStatusFailed, truncateJobError(errMsg), ts, jobID)
	if err != nil {
		return fmt.Errorf("queue: 标记任务 %d 失败失败: %w", jobID, err)
	}
	return nil
}

// Cancel 仅取消 pending 任务（返回是否命中）。
func (s *JobStore) Cancel(ctx context.Context, jobID int64) (bool, error) {
	ts := storage.FormatJobTime(s.nowTime())
	res, err := s.db.MainWrite().ExecContext(ctx,
		`UPDATE go_jobs SET status = ?, locked_at = NULL, updated_at = ? WHERE id = ? AND status = ?`,
		JobStatusCancelled, ts, jobID, JobStatusPending)
	if err != nil {
		return false, fmt.Errorf("queue: 取消任务 %d 失败: %w", jobID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Get 按 id 读取任务（不存在返回 ErrJobNotFound）。
func (s *JobStore) Get(ctx context.Context, jobID int64) (*Job, error) {
	row := s.db.MainRead().QueryRowContext(ctx, `SELECT `+jobColumns+` FROM go_jobs WHERE id = ?`, jobID)
	return scanJob(row)
}

// List 按过滤条件列出任务（id 升序，默认最多 100 条）。
func (s *JobStore) List(ctx context.Context, filter JobFilter) ([]Job, error) {
	var (
		where []string
		args  []any
	)
	if q := strings.TrimSpace(filter.Queue); q != "" {
		where = append(where, "queue = ?")
		args = append(args, q)
	}
	if t := strings.TrimSpace(filter.Type); t != "" {
		where = append(where, "job_type = ?")
		args = append(args, t)
	}
	if st := strings.TrimSpace(filter.Status); st != "" {
		where = append(where, "status = ?")
		args = append(args, st)
	}
	limit := filter.Limit
	if limit < 1 {
		limit = 100
	}
	query := `SELECT ` + jobColumns + ` FROM go_jobs`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id ASC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.MainRead().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("queue: 查询 go_jobs 列表失败: %w", err)
	}
	defer rows.Close()

	out := make([]Job, 0)
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("queue: 遍历 go_jobs 失败: %w", err)
	}
	return out, nil
}

// CountByStatus 统计指定队列（空串表示全部队列）在给定状态下的任务数。
func (s *JobStore) CountByStatus(ctx context.Context, queueName, status string) (int64, error) {
	query := `SELECT COUNT(*) FROM go_jobs WHERE status = ?`
	args := []any{status}
	if q := strings.TrimSpace(queueName); q != "" {
		query += " AND queue = ?"
		args = append(args, q)
	}
	var count int64
	if err := s.db.MainRead().QueryRowContext(ctx, query, args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("queue: 统计 go_jobs 失败: %w", err)
	}
	return count, nil
}

// ReclaimResult 是一次卡死任务回收的结果。
type ReclaimResult struct {
	Requeued int
	Failed   int
}

// ReclaimStuck 回收卡死的 running 任务：locked_at 距今超过该任务类型 timeout+grace 视为超时。
//   - attempts >= max_attempts → failed（last_error 记录超时）；
//   - 否则 → 退回 pending（run_at=now、locked_at 清空、last_error 记录超时），由 Worker 重新抢占。
//
// timeoutFor 返回任务类型的单次超时（<=0 视为 DefaultTimeout）；grace 为额外宽限（<0 视为 0）。
func (s *JobStore) ReclaimStuck(ctx context.Context, timeoutFor func(jobType string) time.Duration, grace time.Duration, now time.Time) (ReclaimResult, error) {
	if timeoutFor == nil {
		timeoutFor = func(string) time.Duration { return 0 }
	}
	if grace < 0 {
		grace = 0
	}
	rows, err := s.db.MainRead().QueryContext(ctx,
		`SELECT id, job_type, attempts, max_attempts, locked_at FROM go_jobs WHERE status = ? ORDER BY id ASC`,
		JobStatusRunning)
	if err != nil {
		return ReclaimResult{}, fmt.Errorf("queue: 查询 running 任务失败: %w", err)
	}
	type candidate struct {
		id          int64
		jobType     string
		attempts    int
		maxAttempts int
		lockedAt    storage.FlexTime
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.jobType, &c.attempts, &c.maxAttempts, &c.lockedAt); err != nil {
			rows.Close()
			return ReclaimResult{}, fmt.Errorf("queue: 扫描 running 任务失败: %w", err)
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return ReclaimResult{}, fmt.Errorf("queue: 遍历 running 任务失败: %w", err)
	}
	rows.Close()

	var result ReclaimResult
	nowText := storage.FormatJobTime(now)
	for _, c := range candidates {
		timeout := timeoutFor(c.jobType)
		if timeout <= 0 {
			timeout = DefaultTimeout
		}
		// locked_at 缺失/不可解析的 running 记录视为卡死。
		expired := !c.lockedAt.Valid || now.Sub(c.lockedAt.Time) > timeout+grace
		if !expired {
			continue
		}
		msg := fmt.Sprintf("queue: 任务超过 %s 未完成，已由回收器重置", timeout)
		if c.maxAttempts <= 0 {
			c.maxAttempts = 1
		}
		if c.attempts >= c.maxAttempts {
			if _, err := s.db.MainWrite().ExecContext(ctx,
				`UPDATE go_jobs SET status = ?, locked_at = NULL, last_error = ?, updated_at = ? WHERE id = ? AND status = ?`,
				JobStatusFailed, truncateJobError(msg), nowText, c.id, JobStatusRunning); err != nil {
				return result, fmt.Errorf("queue: 回收卡死任务 %d 失败: %w", c.id, err)
			}
			result.Failed++
			continue
		}
		if _, err := s.db.MainWrite().ExecContext(ctx,
			`UPDATE go_jobs SET status = ?, locked_at = NULL, last_error = ?, run_at = ?, updated_at = ? WHERE id = ? AND status = ?`,
			JobStatusPending, truncateJobError(msg), nowText, nowText, c.id, JobStatusRunning); err != nil {
			return result, fmt.Errorf("queue: 重置卡死任务 %d 失败: %w", c.id, err)
		}
		result.Requeued++
	}
	return result, nil
}

// truncateJobError 截断错误信息到 jobErrorMaxRunes 个字符（按 rune，避免切断 UTF-8）。
func truncateJobError(msg string) string {
	runes := []rune(msg)
	if len(runes) <= jobErrorMaxRunes {
		return msg
	}
	return string(runes[:jobErrorMaxRunes])
}
