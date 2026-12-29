package jobs

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func (d *Deps) handleBilibiliSuspendResume(ctx context.Context, _ *queue.Job) error {
	// 恢复任务可能因熔断冷却顺延/指数退避而早于实际到期时间执行；仍处暂停中则继续延后。
	if until, suspended := d.suspendUntil(ctx); suspended {
		d.logInfo("jobs: B 站风控暂停尚未结束，延后恢复任务", "until", storage.FormatJobTime(until))
		return queue.DeferUntil(until, "bilibili suspend extended")
	}
	// 恢复前先整理持续暂停期间积压的任务：去重 + 错峰释放，避免一次性到期再次触发 412。
	d.prepareBilibiliResume(ctx)
	// 仅当熔断器仍处于打开状态时才重置；自然到期时保留 strikes，使连续 412 时按 2h→4h→8h 指数退避。
	if d.Bilibili != nil && d.Bilibili.Breaker() != nil && d.Bilibili.Breaker().Open() {
		d.logInfo("jobs: 重置仍处于打开状态的 B 站熔断器")
		d.Bilibili.Breaker().Reset()
	}
	if d.Cache != nil {
		_ = d.Cache.Delete(ctx, queue.CacheKeyBilibiliSuspend)
	}
	d.logInfo("jobs: B 站风控暂停已结束，suspend 缓存已清理")
	_, _ = d.enqueue(ctx, queue.EnqueueRequest{Queue: queue.QueueFast, JobType: queue.JobTriggerProcessDownloadQueue})
	return nil
}

func (d *Deps) handleQueueFlush(ctx context.Context, _ *queue.Job) error {
	_, err := d.DB.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs WHERE status = ?`, queue.JobStatusFailed)
	return err
}

func (d *Deps) handleHorizonClear(ctx context.Context, job *queue.Job) error {
	params, _ := decodePayloadMap(job)
	queueName := strings.TrimSpace(payloadString(params, "queue"))
	if queueName == "" {
		_, err := d.DB.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs WHERE status = ?`, queue.JobStatusPending)
		return err
	}
	_, err := d.DB.MainWrite().ExecContext(ctx, `DELETE FROM go_jobs WHERE status = ? AND queue = ?`, queue.JobStatusPending, queueName)
	return err
}

func (d *Deps) handleRunCLICommand(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	command := strings.TrimSpace(payloadString(params, "command"))
	if command == "" {
		return errors.New("jobs: run_cli_command 缺少 command")
	}
	if d.CommandRunner == nil {
		return errors.New("jobs: CLI CommandRunner 未配置（main 需绑定 internal/cli.Registry）")
	}
	args := make([]string, 0)
	if raw, ok := params["args"]; ok && raw != nil {
		switch list := raw.(type) {
		case []any:
			for _, item := range list {
				if item != nil {
					args = append(args, anyString(item))
				}
			}
		case []string:
			args = append(args, list...)
		}
	}
	var out io.Writer = io.Discard
	if d.Logger != nil {
		out = d.Logger.LineWriter("[CLI " + command + "] ")
	}
	return d.CommandRunner(ctx, command, args, out)
}

func (d *Deps) handleDanmakuMigrateToFiles(ctx context.Context, job *queue.Job) error {
	params, _ := decodePayloadMap(job)
	cidFilter := payloadInt64(params, "cid")
	limit := 200
	if raw, has := params["limit"]; has && raw != nil {
		limit = int(payloadInt64(params, "limit"))
	}
	dryRun := payloadBool(params, "dry_run")
	cids := make([]int64, 0)
	if cidFilter > 0 {
		var exists int
		_ = d.DB.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM danmaku WHERE cid = ?`, cidFilter).Scan(&exists)
		if exists > 0 {
			cids = append(cids, cidFilter)
		}
	} else {
		query := `SELECT DISTINCT cid FROM danmaku ORDER BY cid`
		args := []any{}
		if limit > 0 {
			query += ` LIMIT ?`
			args = append(args, limit)
		}
		rows, err := d.DB.MainRead().QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid int64
			if err := rows.Scan(&cid); err != nil {
				rows.Close()
				return err
			}
			cids = append(cids, cid)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
	}
	if dryRun {
		d.logInfo("jobs: 弹幕迁移 dry-run", "cids", len(cids))
		return nil
	}
	for _, cid := range cids {
		var videoID sql.NullInt64
		_ = d.DB.MainRead().QueryRowContext(ctx, `SELECT video_id FROM video_parts WHERE cid = ? LIMIT 1`, cid).Scan(&videoID)
		cidAttrs := d.videoLogArgsByCID(ctx, cid)
		store := media.NewDanmakuStore(media.DanmakuStoreOptions{
			BasePath: d.danmakuPath, PublicRoot: d.publicRoot,
			Index:  &media.SQLDanmakuIndex{DB: d.DB.MainWrite(), Now: d.now},
			Legacy: &media.SQLLegacyDanmaku{DB: d.DB.MainWrite()},
			Logger: d.loggerWithAttrs(cidAttrs...), Now: d.now,
		})
		var vidPtr *int64
		if videoID.Valid && videoID.Int64 > 0 {
			v := videoID.Int64
			vidPtr = &v
		}
		if _, err := store.Save(ctx, cid, vidPtr, nil); err != nil {
			d.logError("jobs: 迁移弹幕 cid 失败，保留数据库行", appendLogAttrs(cidAttrs, "cid", cid, "error", err)...)
			continue
		}
	}
	return nil
}

func (d *Deps) commentWriteConn() (*sql.DB, error) {
	return d.DB.CommentWriteDB()
}

func (d *Deps) handleCommentsBackfillUsers(ctx context.Context, job *queue.Job) error {
	params, _ := decodePayloadMap(job)
	batch := int(payloadInt64(params, "batch"))
	if batch < 50 {
		batch = 500
	}
	// 读走只读连接池、写走写连接池：避免在唯一写连接上做 9.4M 行的全表读，
	// 长时间占住写连接（阻塞评论写入并阻断 WAL checkpoint）。
	readDB, err := d.DB.CommentReadDB()
	if err != nil {
		return err
	}
	writeDB, err := d.commentWriteConn()
	if err != nil {
		return err
	}
	now := time.Now().In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	cursor := int64(0)
	for {
		rows, err := readDB.QueryContext(ctx,
			`SELECT c.mid, MAX(c.uname), MAX(c.avatar) FROM comments c
			 WHERE c.mid > ? AND NOT EXISTS (SELECT 1 FROM comment_users cu WHERE cu.mid = c.mid)
			 GROUP BY c.mid ORDER BY c.mid LIMIT ?`, cursor, batch)
		if err != nil {
			return err
		}
		type row struct {
			mid           int64
			uname, avatar sql.NullString
		}
		batchRows := make([]row, 0, batch)
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.mid, &r.uname, &r.avatar); err != nil {
				_ = rows.Close()
				return err
			}
			batchRows = append(batchRows, r)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
		if len(batchRows) == 0 {
			break
		}
		for _, r := range batchRows {
			if _, err := writeDB.ExecContext(ctx,
				`INSERT OR IGNORE INTO comment_users (mid, uname, avatar, updated_at) VALUES (?, ?, ?, ?)`,
				r.mid, r.uname.String, r.avatar.String, now); err != nil {
				return err
			}
		}
		cursor = batchRows[len(batchRows)-1].mid
	}
	return nil
}

func (d *Deps) handleCommentsReclaimSpace(ctx context.Context, job *queue.Job) error {
	if err := d.handleCommentsBackfillUsers(ctx, nil); err != nil {
		return err
	}
	params, _ := decodePayloadMap(job)
	vacuum := payloadBool(params, "vacuum")
	// 读走只读连接池、写走写连接池（同 handleCommentsBackfillUsers）。
	readDB, err := d.DB.CommentReadDB()
	if err != nil {
		return err
	}
	db, err := d.commentWriteConn()
	if err != nil {
		return err
	}
	var maxID int64
	if err := readDB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM comments`).Scan(&maxID); err != nil {
		return err
	}
	chunk := payloadInt64(params, "chunk")
	if chunk <= 0 {
		chunk = 1000
	}
	for start := int64(1); start <= maxID; start += chunk {
		end := start + chunk - 1
		if _, err := db.ExecContext(ctx,
			`UPDATE comments SET uname = '', avatar = '' WHERE id BETWEEN ? AND ? AND (uname != '' OR avatar != '')
			 AND EXISTS (SELECT 1 FROM comment_users cu WHERE cu.mid = comments.mid)`, start, end); err != nil {
			return err
		}
		rows, err := readDB.QueryContext(ctx, `SELECT id, emotes FROM comments WHERE id BETWEEN ? AND ? AND emotes LIKE '{%'`, start, end)
		if err != nil {
			return err
		}
		type emoteRow struct {
			id  int64
			raw sql.NullString
		}
		candidates := make([]emoteRow, 0)
		for rows.Next() {
			var r emoteRow
			if err := rows.Scan(&r.id, &r.raw); err != nil {
				rows.Close()
				return err
			}
			candidates = append(candidates, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		type upd struct {
			id    int64
			value string
		}
		updates := make([]upd, 0)
		for _, candidate := range candidates {
			id, raw := candidate.id, candidate.raw
			if !raw.Valid {
				continue
			}
			var obj map[string]any
			if json.Unmarshal([]byte(raw.String), &obj) != nil || len(obj) == 0 {
				continue
			}
			keys := make([]string, 0, len(obj))
			allWebP := true
			for k, v := range obj {
				keys = append(keys, k)
				m, ok := v.(map[string]any)
				if !ok || m["webp"] == nil {
					allWebP = false
					break
				}
			}
			if !allWebP {
				continue
			}
			for _, k := range keys {
				var cnt int
				if err := readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM emotes WHERE text = ?`, k).Scan(&cnt); err != nil || cnt == 0 {
					allWebP = false
					break
				}
			}
			if allWebP {
				encoded, _ := json.Marshal(keys)
				updates = append(updates, upd{id: id, value: string(encoded)})
			}
		}
		for _, u := range updates {
			if _, err := db.ExecContext(ctx, `UPDATE comments SET emotes = ? WHERE id = ?`, u.value, u.id); err != nil {
				return err
			}
		}
	}
	if vacuum {
		if _, err := db.ExecContext(ctx, `VACUUM`); err != nil {
			d.logWarn("jobs: comments.sqlite VACUUM 失败", "error", err)
		}
	}
	return nil
}

func (d *Deps) handleDatabaseMaintenance(ctx context.Context, job *queue.Job) error {
	params, _ := decodePayloadMap(job)
	if payloadBool(params, "vacuum") {
		return d.vacuumDatabase(ctx)
	}
	return d.analyzeDatabase(ctx)
}

func (d *Deps) analyzeDatabase(ctx context.Context) error {
	_, err := d.DB.MainWrite().ExecContext(ctx, `PRAGMA optimize`)
	return err
}

func (d *Deps) vacuumDatabase(ctx context.Context) error {
	// PRAGMA wal_checkpoint(TRUNCATE) 在存在活跃读事务时不会报错，而是返回 busy=1；
	// 若 busy 立即 VACUUM 会以 SQLITE_BUSY 失败/长时间等待，这里显式阻断并上报。
	var busy, logFrames, checkpointed int64
	if err := d.DB.MainWrite().QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).
		Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("jobs: WAL checkpoint 失败: %w", err)
	}
	if busy != 0 {
		return fmt.Errorf("jobs: WAL checkpoint 未完成（busy=%d, log=%d, checkpointed=%d），跳过 VACUUM", busy, logFrames, checkpointed)
	}
	if _, err := d.DB.MainWrite().ExecContext(ctx, `VACUUM`); err != nil {
		return err
	}
	_, err := d.DB.MainWrite().ExecContext(ctx, `ANALYZE`)
	return err
}

func (d *Deps) handleCleanupOrphanData(ctx context.Context, job *queue.Job) error {
	params, _ := decodePayloadMap(job)
	force := payloadBool(params, "force")
	// 主库侧孤儿（单库 SQL 可安全使用子查询）。
	mainOrphans := []string{
		`DELETE FROM video_parts WHERE video_id NOT IN (SELECT id FROM videos)`,
		`DELETE FROM audio_parts WHERE video_id NOT IN (SELECT id FROM videos)`,
		`DELETE FROM favorite_list_videos WHERE video_id NOT IN (SELECT id FROM videos) OR favorite_list_id NOT IN (SELECT id FROM favorite_lists)`,
		`DELETE FROM subscription_videos WHERE video_id NOT IN (SELECT id FROM videos) OR subscription_id NOT IN (SELECT id FROM subscriptions)`,
		`DELETE FROM coverables WHERE coverable_type = 'App\\Models\\Video' AND coverable_id NOT IN (SELECT id FROM videos)`,
	}
	// 评论库侧：先读主库 videos.id，再在评论库删除（零跨库子查询）。
	videoIDs := make(map[int64]struct{})
	rows, err := d.DB.MainRead().QueryContext(ctx, `SELECT id FROM videos`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		videoIDs[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	commentDB, err := d.commentWriteConn()
	if err != nil {
		return err
	}
	orphanVideoIDs := make([]int64, 0)
	crows, err := commentDB.QueryContext(ctx, `SELECT DISTINCT video_id FROM comments`)
	if err != nil {
		return err
	}
	for crows.Next() {
		var vid int64
		if err := crows.Scan(&vid); err != nil {
			crows.Close()
			return err
		}
		if _, ok := videoIDs[vid]; !ok {
			orphanVideoIDs = append(orphanVideoIDs, vid)
		}
	}
	if err := crows.Err(); err != nil {
		_ = crows.Close()
		return err
	}
	_ = crows.Close()
	d.logInfo("jobs: 孤儿数据扫描", "comment_orphan_videos", len(orphanVideoIDs))
	if !force {
		return nil
	}
	for _, stmt := range mainOrphans {
		if _, err := d.DB.MainWrite().ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	for _, vid := range orphanVideoIDs {
		if _, err := commentDB.ExecContext(ctx, `DELETE FROM comments WHERE video_id = ?`, vid); err != nil {
			return err
		}
	}
	return nil
}

func (d *Deps) handleFixFreezeStatus(ctx context.Context, _ *queue.Job) error {
	return d.fixFreezeStatus(ctx)
}

func (d *Deps) fixFreezeStatus(ctx context.Context) error {
	rows, err := d.DB.MainRead().QueryContext(ctx,
		`SELECT id, video_downloaded_num, audio_downloaded_num FROM videos
		 WHERE deleted_at IS NULL AND frozen = 1 AND invalid = 1 AND video_downloaded_num = 0 AND audio_downloaded_num = 0`)
	if err != nil {
		return err
	}
	type target struct{ id, vnum, anum int64 }
	targets := make([]target, 0)
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.vnum, &t.anum); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, t)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	now := time.Now().In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
	changed := false
	for _, t := range targets {
		var vcnt, acnt int64
		_ = d.DB.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM video_parts WHERE video_id = ? AND video_downloaded_at IS NOT NULL`, t.id).Scan(&vcnt)
		_ = d.DB.MainRead().QueryRowContext(ctx, `SELECT COUNT(*) FROM audio_parts WHERE video_id = ? AND audio_downloaded_at IS NOT NULL`, t.id).Scan(&acnt)
		frozen := 0
		if vcnt > 0 || acnt > 0 {
			frozen = 1
		}
		if vcnt == t.vnum && acnt == t.anum && frozen == 1 {
			continue
		}
		if _, err := d.DB.MainWrite().ExecContext(ctx,
			`UPDATE videos SET video_downloaded_num = ?, audio_downloaded_num = ?, frozen = ?, updated_at = ? WHERE id = ?`,
			vcnt, acnt, frozen, now, t.id); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		_, _ = d.enqueue(ctx, queue.EnqueueRequest{Queue: queue.QueueFast, JobType: queue.JobRebuildVideosCache, RunAt: d.now().Add(2 * time.Second)})
	}
	return nil
}

func (d *Deps) handleUpdateNoPartsValidVideo(ctx context.Context, _ *queue.Job) error {
	return d.updateNoPartsValidVideo(ctx, 0, false)
}

func (d *Deps) updateNoPartsValidVideo(ctx context.Context, id int64, force bool) error {
	if !force && d.skipScheduledBilibiliTask(ctx, "no_parts_valid") {
		return nil
	}
	query := `SELECT v.id, v.bvid FROM videos v WHERE v.deleted_at IS NULL AND v.invalid = 0 AND v.frozen = 0 AND v.video_downloaded_num = 0
	 AND NOT EXISTS (SELECT 1 FROM video_parts vp WHERE vp.video_id = v.id)`
	args := []any{}
	if id > 0 {
		query += ` AND v.id = ?`
		args = append(args, id)
	}
	rows, err := d.DB.MainRead().QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	type vrow struct {
		id   int64
		bvid string
	}
	items := make([]vrow, 0)
	for rows.Next() {
		var v vrow
		if err := rows.Scan(&v.id, &v.bvid); err != nil {
			rows.Close()
			return err
		}
		items = append(items, v)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	engine, err := d.loadFilterEngine(ctx)
	if err != nil {
		return err
	}
	for _, item := range items {
		if !force && d.Cache != nil {
			key := queue.CachePrefixUpdateNoPartsValid + strconv.FormatInt(item.id, 10)
			if ok, _ := d.Cache.SetNX(ctx, key, []byte("1"), 24*time.Hour); !ok {
				continue
			}
		}
		favIDs, _ := newJobStore(d.DB).favoriteVideoIDs(ctx, item.id)
		subIDs, _ := newJobStore(d.DB).subscriptionIDs(ctx, item.id)
		if len(favIDs) > 0 && engine.ShouldExcludeByVideo(favIDs, subIDs) {
			continue
		}
		if item.bvid == "" || d.Bilibili == nil {
			continue
		}
		parts, err := d.Bilibili.GetVideoParts(ctx, item.bvid)
		if err != nil {
			if bilibili.IsRiskControl(err) || bilibili.IsCircuitOpen(err) {
				return err
			}
			continue
		}
		now := time.Now().In(storage.DefaultLocation()).Format("2006-01-02 15:04:05")
		st := newJobStore(d.DB)
		for _, p := range parts {
			_ = st.upsertVideoPart(ctx, item.id, p, now)
		}
		if len(parts) > 0 {
			_, _ = d.DB.MainWrite().ExecContext(ctx, `UPDATE videos SET page = ?, updated_at = ? WHERE id = ?`, len(parts), now, item.id)
			// 补建分 P 后同样按旧版 VideoPartUpdated 语义入队下载与弹幕
			d.enqueuePartFollowUps(ctx, item.id, parts, d.now())
		}
	}

	// 存量补偿：已有分 P 但从未入队/下载的有效视频（旧版本只建分 P 未派发后续任务）。
	// 典型表现为进度页灰色封面且下载队列无记录；按 24h 缓存避免对过滤排除视频反复入队。
	backfillQuery := `SELECT v.id FROM videos v
		WHERE v.deleted_at IS NULL AND v.invalid = 0 AND v.frozen = 0 AND v.video_downloaded_num = 0
		  AND EXISTS (SELECT 1 FROM video_parts vp WHERE vp.video_id = v.id)
		  AND NOT EXISTS (SELECT 1 FROM video_parts vp WHERE vp.video_id = v.id AND vp.video_download_path IS NOT NULL)
		  AND NOT EXISTS (SELECT 1 FROM download_queue dq JOIN video_parts vp ON vp.id = dq.video_part_id
			WHERE vp.video_id = v.id AND dq.status IN ('pending', 'running'))`
	backfillArgs := []any{}
	if id > 0 {
		backfillQuery += ` AND v.id = ?`
		backfillArgs = append(backfillArgs, id)
	}
	backfillQuery += ` ORDER BY v.id`
	brows, err := d.DB.MainRead().QueryContext(ctx, backfillQuery, backfillArgs...)
	if err != nil {
		return err
	}
	backfillIDs := make([]int64, 0)
	for brows.Next() {
		var vid int64
		if err := brows.Scan(&vid); err != nil {
			brows.Close()
			return err
		}
		backfillIDs = append(backfillIDs, vid)
	}
	if err := brows.Err(); err != nil {
		_ = brows.Close()
		return err
	}
	_ = brows.Close()
	for _, vid := range backfillIDs {
		if !force && d.Cache != nil {
			key := queue.CachePrefixUpdateNoPartsValid + strconv.FormatInt(vid, 10)
			if ok, _ := d.Cache.SetNX(ctx, key, []byte("1"), 24*time.Hour); !ok {
				continue
			}
		}
		favIDs, _ := newJobStore(d.DB).favoriteVideoIDs(ctx, vid)
		subIDs, _ := newJobStore(d.DB).subscriptionIDs(ctx, vid)
		if len(favIDs) > 0 && engine.ShouldExcludeByVideo(favIDs, subIDs) {
			continue
		}
		if d.enqueuePartFollowUpsByVideo(ctx, vid, d.now()) {
			d.logInfo("jobs: 存量分 P 视频补派下载/弹幕任务", d.videoLogArgs(ctx, vid)...)
		}
	}
	return nil
}

func (d *Deps) handleSystemStats(ctx context.Context, _ *queue.Job) error {
	return d.calculateSystemStats(ctx)
}

func (d *Deps) calculateSystemStats(ctx context.Context) error {
	repo := storage.NewSystemRepo(d.DB)
	counts, err := repo.Counts(ctx)
	if err != nil {
		return err
	}
	dbSize, _ := repo.LiveDatabaseSize(ctx)
	videosSize := dirSize(filepath.Join(d.publicRoot, media.VideosDirName))
	imagesSize := dirSize(filepath.Join(d.publicRoot, media.ImagesDirName))
	// 计数 + DB 大小单事务批量写入（300s TTL）：在线内存缓存可据此判断「刚刷新」而免于重算。
	countValues := map[string]int64{
		queue.CacheKeyStatFavoriteLists: counts.FavoriteLists,
		queue.CacheKeyStatVideos:        counts.Videos,
		queue.CacheKeyStatVideoParts:    counts.VideoParts,
		queue.CacheKeyStatDanmaku:       counts.Danmaku,
		queue.CacheKeyStatComments:      counts.Comments,
		queue.CacheKeyStatEmotes:        counts.Emotes,
		queue.CacheKeyStatDBSize:        dbSize,
	}
	if err := repo.WriteCacheInt64BatchWithTTL(ctx, countValues, 300*time.Second); err != nil {
		return err
	}
	if err := repo.WriteCacheInt64WithTTL(ctx, queue.CacheKeyStatVideosSize, videosSize, time.Hour); err != nil {
		return err
	}
	if err := repo.WriteCacheInt64WithTTL(ctx, queue.CacheKeyStatImagesSize, imagesSize, time.Hour); err != nil {
		return err
	}
	// go_jobs 保留期清理：删除超过保留期的已结束任务（done/cancelled），
	// 避免长跑时 go_jobs 无限增长拖慢 /api/download-queue/tasks 轮询。
	nowFn := d.now
	if nowFn == nil {
		nowFn = time.Now
	}
	if purged, purgeErr := repo.PurgeFinishedGoJobs(ctx, nowFn().Add(-goJobsRetention), 1000); purgeErr != nil {
		d.logWarn("jobs: 清理过期 go_jobs 失败", "error", purgeErr)
	} else if purged > 0 {
		d.logInfo("jobs: 清理过期 go_jobs 完成", "purged", purged)
	}
	// 通知进程内统计内存缓存采用刚写入的新值（全量重算发布，免于读取方重复 COUNT(*)）。
	queue.MarkSystemStatsPublished()
	return nil
}

// goJobsRetention 是 go_jobs 已结束任务（done/cancelled）的保留期。
const goJobsRetention = 7 * 24 * time.Hour

func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			total += fi.Size()
		}
		return nil
	})
	return total
}

func (d *Deps) handleRotateSystemLogs(ctx context.Context, _ *queue.Job) error {
	return d.rotateSystemLogs(ctx)
}

func (d *Deps) rotateSystemLogs(ctx context.Context) error {
	path := filepath.Join("storage", "logs", "laravel.log")
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Size() <= 52428800 {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	const maxLines = 5000
	size := fi.Size()
	chunkSize := int64(64 * 1024)
	pos := size
	var collected []byte
	lineCount := 0
	for pos > 0 && lineCount <= maxLines {
		readSize := chunkSize
		if pos < readSize {
			readSize = pos
		}
		pos -= readSize
		buf := make([]byte, readSize)
		if _, err := f.ReadAt(buf, pos); err != nil {
			return err
		}
		collected = append(buf, collected...)
		lineCount = bytes.Count(collected, []byte{'\n'})
	}
	lines := bytes.Split(collected, []byte{'\n'})
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, bytes.Join(lines, []byte{'\n'}), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d.Logger != nil {
		d.Logger.Info("系统日志文件已成功瘦身", "path", path, "lines", len(lines))
	}
	return nil
}

func (d *Deps) handleHorizonSnapshot(ctx context.Context, _ *queue.Job) error {
	d.logInfo("jobs: 队列监控快照已记录（go_jobs）")
	return nil
}

func (d *Deps) handleStatsSend(ctx context.Context, _ *queue.Job) error {
	if !d.settingBoolOn(ctx, storage.SettingUsageAnalyticsEnabled, false) {
		return nil
	}
	d.logInfo("jobs: 使用统计上报已跳过（未接入外部统计后端）")
	return nil
}

var _ = fmt.Sprintf
var _ = errors.New
