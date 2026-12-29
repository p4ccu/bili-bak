package jobs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// processDownloadQueue 复刻 ProcessDownloadQueue：回收卡死 → 熔断跳过 → 按并发槽位派发 go_jobs。
func (d *Deps) processDownloadQueue(ctx context.Context) error {
	if d.DownloadQueue == nil {
		return errors.New("jobs: DownloadQueueCoordinator 未初始化")
	}
	if _, err := d.DownloadQueue.ResetStuckTasks(ctx); err != nil {
		return err
	}
	if d.Bilibili != nil && d.Bilibili.Breaker() != nil && d.Bilibili.Breaker().Open() {
		d.logInfo("jobs: B 站风控熔断中，跳过 download_queue 处理")
		return nil
	}
	if d.Cache != nil {
		if _, ok, _ := d.Cache.Get(ctx, queue.CacheKeyBilibiliSuspend); ok {
			d.logInfo("jobs: 处于 suspend 状态，跳过 download_queue 处理")
			return nil
		}
	}
	running, err := d.DownloadQueue.RunningCount(ctx)
	if err != nil {
		return err
	}
	concurrency := int64(10)
	slots := concurrency - running
	if slots <= 0 {
		return nil
	}
	tasks, err := d.DownloadQueue.NextBatch(ctx, int(slots))
	if err != nil {
		return err
	}
	for _, task := range tasks {
		switch task.Type {
		case queue.DownloadQueueTypeAudio:
			part, ok, err := newJobStore(d.DB).getAudioPartByVideoID(ctx, task.VideoID)
			if err != nil {
				return err
			}
			if !ok {
				_, _ = d.DownloadQueue.MarkFailed(ctx, task.ID, "AudioPart not found")
				continue
			}
			if _, err := d.DownloadQueue.MarkRunning(ctx, task.ID); err != nil {
				return err
			}
			if _, err := d.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobDownloadAudio,
				Payload: downloadAudioPayload{VideoID: task.VideoID, DownloadQueueID: task.ID},
			}); err != nil {
				_, _ = d.DownloadQueue.MarkPending(ctx, task.ID)
				return err
			}
			_ = part
		default:
			part, ok, err := newJobStore(d.DB).getVideoPart(ctx, task.VideoPartID)
			if err != nil {
				return err
			}
			if !ok {
				_, _ = d.DownloadQueue.MarkFailed(ctx, task.ID, "VideoPart not found")
				continue
			}
			if _, err := d.DownloadQueue.MarkRunning(ctx, task.ID); err != nil {
				return err
			}
			if _, err := d.enqueue(ctx, queue.EnqueueRequest{
				Queue: queue.QueueDefault, JobType: queue.JobDownloadVideo,
				Payload: downloadVideoPayload{VideoPartID: part.ID, DownloadQueueID: task.ID},
			}); err != nil {
				_, _ = d.DownloadQueue.MarkPending(ctx, task.ID)
				return err
			}
		}
	}
	return nil
}

func (d *Deps) handleTriggerProcessDownloadQueue(ctx context.Context, _ *queue.Job) error {
	if d.Locks != nil {
		lock, ok, err := d.Locks.Acquire(ctx, queue.LockKeyProcessDownloadQ, 5*time.Second)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		defer func() { _, _ = lock.Release(context.WithoutCancel(ctx)) }()
	}
	return d.processDownloadQueue(ctx)
}

func (d *Deps) markDownloadQueueFailed(ctx context.Context, dqID int64, msg string) {
	if dqID > 0 && d.DownloadQueue != nil {
		_, _ = d.DownloadQueue.MarkFailed(ctx, dqID, msg)
	}
}

func (d *Deps) markDownloadQueueRetryOrFailed(ctx context.Context, dqID int64, msg string) {
	if dqID > 0 && d.DownloadQueue != nil {
		_, _, _ = d.DownloadQueue.MarkRetryOrFailed(ctx, dqID, msg)
	}
}

func (d *Deps) resolveDownloadQueueID(ctx context.Context, dqID int64, uniqueKey string) int64 {
	if dqID > 0 || d.DB == nil || uniqueKey == "" {
		return dqID
	}
	var id int64
	if err := d.DB.MainRead().QueryRowContext(ctx, `SELECT id FROM download_queue WHERE unique_key = ? ORDER BY id DESC LIMIT 1`, uniqueKey).Scan(&id); err == nil {
		return id
	}
	return 0
}

func (d *Deps) handleDownloadVideo(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	partID := payloadInt64(params, "video_part_id")
	dqID := payloadInt64(params, "download_queue_id")
	dqID = d.resolveDownloadQueueID(ctx, dqID, queue.VideoQueueUniqueKey(partID))
	if dqID > 0 && d.DownloadQueue != nil {
		_, _ = d.DownloadQueue.MarkRunning(ctx, dqID)
	}
	st := newJobStore(d.DB)
	part, ok, err := st.getVideoPart(ctx, partID)
	if err != nil {
		return err
	}
	if !ok {
		d.markDownloadQueueFailed(ctx, dqID, "VideoPart not found")
		return nil
	}
	video, ok, err := st.getVideoState(ctx, part.VideoID)
	if err != nil {
		return err
	}
	if !ok {
		d.markDownloadQueueFailed(ctx, dqID, "video deleted")
		return nil
	}
	if !video.DeletedAt.Null {
		d.markDownloadQueueFailed(ctx, dqID, "video deleted")
		return nil
	}
	if video.Invalid > 0 {
		d.markDownloadQueueFailed(ctx, dqID, "video invalid")
		return nil
	}
	if video.Duration <= 0 && part.Duration > 0 {
		// 视频总时长未知时以分 P 时长兜底用于过滤判定。
	}
	engine, err := d.loadFilterEngine(ctx)
	if err != nil {
		return err
	}
	rel := media.VideoPartRelativePath(video.ID, part.Cid)
	if part.Cid <= 0 {
		rel = media.VideoPageRelativePath(video.ID, part.Page)
	}
	abs := media.AbsoluteFromRelative(d.publicRoot, rel)
	var existingSize int64
	sizeKnown := false
	if fi, statErr := os.Stat(abs); statErr == nil && fi.Mode().IsRegular() {
		existingSize = fi.Size()
		sizeKnown = true
	}
	input, err := st.filterInput(ctx, video, part, sizeKnown, existingSize, d.now())
	if err != nil {
		return err
	}
	multiSetting, _, _ := d.settingString(ctx, storage.SettingMultiPartitionDownloadEnabled)
	input.MultiPartitionSetting = multiSetting
	attrs := videoLogArgsForState(video)
	if decision := engine.CheckExecution(input); decision.Excluded {
		d.logInfo("jobs: 下载执行期过滤命中，跳过", appendLogAttrs(attrs, "video_part_id", part.ID, "reason", decision.Reason)...)
		if d.DownloadQueue != nil && dqID > 0 {
			_, _ = d.DownloadQueue.MarkDone(ctx, dqID)
		}
		return nil
	}
	if existingAbs, valid := media.ResolveValidVideoPartFile(d.publicRoot, video.ID, part.Cid, part.Page); valid {
		relExisting := media.RelativeFromAbsolute(d.publicRoot, existingAbs)
		now := st.nowLocalAt(d.now())
		_, _ = d.DB.MainWrite().ExecContext(ctx,
			`UPDATE video_parts SET video_download_path = ?, video_downloaded_at = ?, updated_at = ? WHERE id = ?`,
			relExisting, now, now, part.ID)
		d.recomputeVideoDownloadedNums(ctx, st, video.ID, now)
		if d.DownloadQueue != nil && dqID > 0 {
			_, _ = d.DownloadQueue.MarkDone(ctx, dqID)
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	idType := strings.ToLower(strings.TrimSpace(os.Getenv("BILIBILI_ID_TYPE")))
	if idType == "" {
		idType = "bv"
	}
	url := media.BuildVideoPageURL(idType, video.Bvid, video.ID)
	cookiesContent := ""
	ignoreCookies := envTruthy("BILIBILI_IGNORE_COOKIES")
	if !ignoreCookies && d.Settings != nil {
		cookiesContent, _, _ = d.Settings.GetCookiesContent(ctx)
	}
	if d.YTDLP == nil {
		return errors.New("jobs: YTDLP 下载器未初始化")
	}
	_, dlErr := d.YTDLP.Download(ctx, media.DownloadRequest{
		Kind: media.DownloadKindVideo, URL: url, SavePath: abs, Page: int(part.Page),
		CookiesContent: cookiesContent, TrackKey: part.ID, LogAttrs: attrs,
	})
	if dlErr != nil {
		var de *media.DownloadError
		suspended := errors.As(dlErr, &de) && de.Suspended
		if suspended || bilibili.IsRiskControl(dlErr) || bilibili.IsCircuitOpen(dlErr) {
			reason := "下载触发风控"
			if suspended {
				reason = "yt-dlp 412"
			}
			return d.deferDownloadOnRisk(ctx, dqID, dlErr, reason, "download_video", attrs...)
		}
		if d.requeueLongDownloadOnContextEnd(ctx, dqID, dlErr, appendLogAttrs(attrs, "video_part_id", part.ID)...) {
			return nil
		}
		if errors.As(dlErr, &de) && media.IsVideoInaccessibleError(de.Output) {
			// 视频不可访问（UP 主设为仅自己可见/已删除/仅特定用户可见等，B 站返回 62012，
			// yt-dlp 表现为 KeyError('bvid')）：重试无意义，直接标记失败并给出可读原因。
			cleanupBrokenPartials(abs)
			d.logWarn("jobs: 视频不可访问，标记下载失败（不重试）",
				appendLogAttrs(attrs, "video_part_id", part.ID, "ytdlp_error", summarizeDownloadError(dlErr))...)
			d.markDownloadQueueFailed(ctx, dqID, media.DescribeVideoInaccessibleError(de.Output))
			return nil
		}
		summary := summarizeDownloadError(dlErr)
		if shouldCleanupBrokenPartials(summary) {
			cleanupBrokenPartials(abs)
		}
		d.logWarn("jobs: 视频下载失败", appendLogAttrs(attrs, "video_part_id", part.ID, "error", summary)...)
		d.markDownloadQueueRetryOrFailed(ctx, dqID, summary)
		return nil
	}
	if fi, statErr := os.Stat(abs); statErr == nil && fi.Size() > 0 {
		sizeKnown = true
		existingSize = fi.Size()
		input.SizeKnown, input.SizeBytes = true, fi.Size()
		if decision := engine.CheckExecution(input); decision.Excluded && decision.Reason == media.FilterReasonSize {
			d.logInfo("jobs: 下载文件大小命中 size_exclude，清理并跳过", appendLogAttrs(attrs, "video_part_id", part.ID, "size", fi.Size())...)
			_ = os.Remove(abs)
			_ = os.Remove(abs + media.HashFileSuffix)
			if d.DownloadQueue != nil && dqID > 0 {
				_, _ = d.DownloadQueue.MarkDone(ctx, dqID)
			}
			return nil
		}
		_ = writeSHA256Sidecar(abs)
	}
	nowTime := d.now()
	now := st.nowLocalAt(nowTime)
	_, err = d.DB.MainWrite().ExecContext(ctx,
		`UPDATE video_parts SET video_download_path = ?, video_downloaded_at = ?, updated_at = ? WHERE id = ?`,
		rel, now, now, part.ID)
	if err != nil {
		return err
	}
	_, _ = d.DB.MainWrite().ExecContext(ctx, `UPDATE videos SET video_downloaded_at = ?, updated_at = ? WHERE id = ?`, now, now, video.ID)
	d.recomputeVideoDownloadedNums(ctx, st, video.ID, now)
	if sizeKnown && d.Cache != nil {
		_, _ = d.Cache.Increment(ctx, queue.CacheKeyStatVideosSize, existingSize, 0)
	}
	if d.DownloadQueue != nil && dqID > 0 {
		_, _ = d.DownloadQueue.MarkDone(ctx, dqID)
	}
	// 成功后派发转码/评论/标签/通知，并延迟 1s 触发队列再处理。
	_, _ = d.enqueue(ctx, queue.EnqueueRequest{Queue: queue.QueueTranscode, JobType: queue.JobTranscodeVideo, Payload: transcodeVideoPayload{VideoPartID: part.ID}})
	_, _ = d.enqueue(ctx, queue.EnqueueRequest{Queue: queue.QueueComments, JobType: queue.JobDownloadComments, Payload: downloadCommentsPayload{VideoID: video.ID, Limit: nil, Sleep: 3, QueueName: queue.QueueComments}})
	_, _ = d.enqueue(ctx, queue.EnqueueRequest{Queue: queue.QueueDefault, JobType: queue.JobDownloadVideoTags, Payload: downloadVideoTagsPayload{VideoID: video.ID}})
	if d.Notifier != nil {
		_, _ = d.Notifier.EnqueueVideoDownloaded(ctx, video.ID, part.ID)
	}
	_, _ = d.enqueue(ctx, queue.EnqueueRequest{Queue: queue.QueueFast, JobType: queue.JobTriggerProcessDownloadQueue, RunAt: nowTime.Add(time.Second)})
	d.schedulePostDownloadFollowUps(ctx, video.ID, part.ID, nowTime)
	return nil
}

func (d *Deps) handleDownloadAudio(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	videoID := payloadInt64(params, "video_id")
	dqID := payloadInt64(params, "download_queue_id")
	dqID = d.resolveDownloadQueueID(ctx, dqID, queue.AudioQueueUniqueKey(videoID))
	if dqID > 0 && d.DownloadQueue != nil {
		_, _ = d.DownloadQueue.MarkRunning(ctx, dqID)
	}
	st := newJobStore(d.DB)
	video, ok, err := st.getVideoState(ctx, videoID)
	if err != nil {
		return err
	}
	if !ok || !video.DeletedAt.Null {
		d.markDownloadQueueFailed(ctx, dqID, "video deleted")
		return nil
	}
	audioAttrs := videoLogArgsForState(video)
	audio, ok, err := st.getAudioPartByVideoID(ctx, videoID)
	if err != nil {
		return err
	}
	if !ok {
		d.markDownloadQueueFailed(ctx, dqID, "AudioPart not found")
		return nil
	}
	engine, err := d.loadFilterEngine(ctx)
	if err != nil {
		return err
	}
	rel := media.AudioRelativePath(audio.Sid)
	abs := media.AbsoluteFromRelative(d.publicRoot, rel)
	var existingSize int64
	sizeKnown := false
	if fi, statErr := os.Stat(abs); statErr == nil && fi.Mode().IsRegular() {
		existingSize = fi.Size()
		sizeKnown = true
	}
	input, err := st.filterInput(ctx, video, nil, sizeKnown, existingSize, d.now())
	if err != nil {
		return err
	}
	if decision := engine.CheckExecution(input); decision.Excluded {
		d.logInfo("jobs: 音频下载执行期过滤命中，跳过", appendLogAttrs(audioAttrs, "reason", decision.Reason)...)
		if d.DownloadQueue != nil && dqID > 0 {
			_, _ = d.DownloadQueue.MarkDone(ctx, dqID)
		}
		return nil
	}
	if media.RegularFileExists(abs) && media.RegularFileExists(abs+media.HashFileSuffix) {
		now := st.nowLocalAt(d.now())
		_, _ = d.DB.MainWrite().ExecContext(ctx,
			`UPDATE audio_parts SET audio_download_path = ?, audio_downloaded_at = ?, updated_at = ? WHERE id = ?`, rel, now, now, audio.ID)
		_, _ = d.DB.MainWrite().ExecContext(ctx, `UPDATE videos SET audio_downloaded_num = 1, updated_at = ? WHERE id = ?`, now, video.ID)
		if d.DownloadQueue != nil && dqID > 0 {
			_, _ = d.DownloadQueue.MarkDone(ctx, dqID)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	cookiesContent := ""
	if !envTruthy("BILIBILI_IGNORE_COOKIES") && d.Settings != nil {
		cookiesContent, _, _ = d.Settings.GetCookiesContent(ctx)
	}
	if d.YTDLP == nil {
		return errors.New("jobs: YTDLP 下载器未初始化")
	}
	_, dlErr := d.YTDLP.DownloadAudio(ctx, media.BuildAudioURL(audio.Sid), abs, cookiesContent, audioAttrs...)
	if dlErr != nil {
		var de *media.DownloadError
		suspended := errors.As(dlErr, &de) && de.Suspended
		if suspended || bilibili.IsRiskControl(dlErr) || bilibili.IsCircuitOpen(dlErr) {
			reason := "下载触发风控"
			if suspended {
				reason = "yt-dlp 412"
			}
			return d.deferDownloadOnRisk(ctx, dqID, dlErr, reason, "download_audio", audioAttrs...)
		}
		if d.requeueLongDownloadOnContextEnd(ctx, dqID, dlErr, audioAttrs...) {
			return nil
		}
		if errors.As(dlErr, &de) && media.IsVideoInaccessibleError(de.Output) {
			cleanupBrokenPartials(abs)
			d.logWarn("jobs: 视频不可访问，音频下载标记失败（不重试）",
				appendLogAttrs(audioAttrs, "ytdlp_error", summarizeDownloadError(dlErr))...)
			d.markDownloadQueueFailed(ctx, dqID, media.DescribeVideoInaccessibleError(de.Output))
			return nil
		}
		summary := summarizeDownloadError(dlErr)
		if shouldCleanupBrokenPartials(summary) {
			cleanupBrokenPartials(abs)
		}
		d.logWarn("jobs: 音频下载失败", appendLogAttrs(audioAttrs, "error", summary)...)
		d.markDownloadQueueRetryOrFailed(ctx, dqID, summary)
		return nil
	}
	if fi, statErr := os.Stat(abs); statErr == nil && fi.Size() > 0 {
		_ = writeSHA256Sidecar(abs)
		if sizeKnown && d.Cache != nil {
			_, _ = d.Cache.Increment(ctx, queue.CacheKeyStatVideosSize, fi.Size(), 0)
		}
	}
	nowTime := d.now()
	now := st.nowLocalAt(nowTime)
	_, err = d.DB.MainWrite().ExecContext(ctx,
		`UPDATE audio_parts SET audio_download_path = ?, audio_downloaded_at = ?, updated_at = ? WHERE id = ?`, rel, now, now, audio.ID)
	if err != nil {
		return err
	}
	_, _ = d.DB.MainWrite().ExecContext(ctx, `UPDATE videos SET audio_downloaded_num = 1, updated_at = ? WHERE id = ?`, now, video.ID)
	if d.DownloadQueue != nil && dqID > 0 {
		_, _ = d.DownloadQueue.MarkDone(ctx, dqID)
	}
	_, _ = d.enqueue(ctx, queue.EnqueueRequest{Queue: queue.QueueFast, JobType: queue.JobTriggerProcessDownloadQueue, RunAt: nowTime.Add(time.Second)})
	d.schedulePostDownloadFollowUps(ctx, video.ID, 0, nowTime)
	return nil
}

func (d *Deps) recomputeVideoDownloadedNums(ctx context.Context, st *jobStore, videoID int64, now string) {
	var videoCount, audioCount int64
	_ = d.DB.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM video_parts WHERE video_id = ? AND video_downloaded_at IS NOT NULL`, videoID).Scan(&videoCount)
	_ = d.DB.MainRead().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM audio_parts WHERE video_id = ? AND audio_downloaded_at IS NOT NULL`, videoID).Scan(&audioCount)
	_, _ = d.DB.MainWrite().ExecContext(ctx,
		`UPDATE videos SET video_downloaded_num = ?, audio_downloaded_num = ?, updated_at = ? WHERE id = ?`,
		videoCount, audioCount, now, videoID)
}

// deferDownloadOnRisk 处理 yt-dlp / 上游 412 风控：
//   - 触发共享熔断器（持久化 suspend 缓存并安排恢复任务）；
//   - download_queue 行归还为 pending（不计失败次数，避免耗尽 retry_count 变 failed）；
//   - 当前任务干净退出（对应旧版 BaseScheduledRateLimitedJob「有 DB 槽位的下载 Job 归还槽位后退出，
//     不消耗 attempts」）；风控结束后由恢复任务触发 ProcessDownloadQueue 重新派发。
func (d *Deps) deferDownloadOnRisk(ctx context.Context, dqID int64, err error, tripReason, tripSource string, logAttrs ...any) error {
	if d.Bilibili != nil && d.Bilibili.Breaker() != nil && tripReason != "" {
		d.Bilibili.Breaker().Trip(tripReason, tripSource)
	}
	if dqID > 0 && d.DownloadQueue != nil {
		_, _ = d.DownloadQueue.MarkPending(ctx, dqID)
	}
	if err != nil {
		d.logWarn("jobs: 命中 412 风控，下载槽位已归还 pending，等待风控结束后重试", appendLogAttrs(logAttrs, "error", err)...)
	}
	return nil
}

// summarizeDownloadError 从 yt-dlp 输出中提取真正错误行（ERROR: / 最后非空行），
// 避免把大段进度日志写进 download_queue（之前截断前 500 字导致错误原因丢失）。
func summarizeDownloadError(err error) string {
	if err == nil {
		return ""
	}
	var de *media.DownloadError
	if !errors.As(err, &de) || strings.TrimSpace(de.Output) == "" {
		return err.Error()
	}
	lines := strings.Split(strings.ReplaceAll(de.Output, "\r", "\n"), "\n")
	errorLines := make([]string, 0, 2)
	lastNonEmpty := ""
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		lastNonEmpty = line
		upper := strings.ToUpper(line)
		if strings.HasPrefix(upper, "ERROR:") || strings.Contains(upper, "ERROR:") {
			errorLines = append(errorLines, line)
		}
	}
	if len(errorLines) > 0 {
		// 保留最后一条及前一条错误（部分 yt-dlp 错误会分两行给出原因）
		start := len(errorLines) - 2
		if start < 0 {
			start = 0
		}
		return strings.Join(errorLines[start:], "\n")
	}
	if lastNonEmpty != "" {
		return lastNonEmpty
	}
	return de.Error()
}

// requeueLongDownloadOnContextEnd 处理长视频单次下载超时/服务停机导致的上下文结束：
// 不消耗 download_queue retry_count，直接把任务归还 pending，让 yt-dlp 下次从 .part 断点续传。
func (d *Deps) requeueLongDownloadOnContextEnd(ctx context.Context, dqID int64, err error, logAttrs ...any) bool {
	if ctx == nil || ctx.Err() == nil || err == nil {
		return false
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if dqID > 0 && d.DownloadQueue != nil {
		_, _ = d.DownloadQueue.MarkPending(bg, dqID)
	}
	d.logWarn("jobs: 长视频单次下载超时/中断，已归还下载槽位并保留分片等待断点续传", logAttrs...)
	return true
}

// shouldCleanupBrokenPartials 判断是否应清理损坏的断点续传临时文件：
// HTTP 416/424 通常是旧 .part 与远端文件不一致，继续续传必然重复失败，删掉可让下一次重试从 0 开始。
func shouldCleanupBrokenPartials(summary string) bool {
	return strings.Contains(summary, "HTTP Error 416") || strings.Contains(summary, "HTTP Error 424")
}

// cleanupBrokenPartials 删除 savePath 对应的 yt-dlp 未完成临时分片（仅 .part 后缀，不动最终媒体）。
func cleanupBrokenPartials(savePath string) {
	savePath = strings.TrimSpace(savePath)
	if savePath == "" {
		return
	}
	dir := filepath.Dir(savePath)
	base := strings.TrimSuffix(filepath.Base(savePath), filepath.Ext(savePath))
	if base == "" {
		return
	}
	patterns := []string{
		filepath.Join(dir, base+"*.part"),
		savePath + ".part",
	}
	seen := make(map[string]struct{})
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		for _, match := range matches {
			if _, dup := seen[match]; dup {
				continue
			}
			seen[match] = struct{}{}
			if !strings.HasSuffix(strings.ToLower(match), ".part") {
				continue
			}
			_ = os.Remove(match)
		}
	}
}

func writeSHA256Sidecar(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	return media.WriteFileAtomic(path+media.HashFileSuffix, []byte(hex.EncodeToString(sum[:])), 0o644)
}

func (d *Deps) handleScanVideoLocalFile(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	partID := payloadInt64(params, "video_part_id")
	tryDownload := payloadBool(params, "download")
	st := newJobStore(d.DB)
	part, ok, err := st.getVideoPart(ctx, partID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	video, exists, err := st.getVideoState(ctx, part.VideoID)
	if err != nil {
		return err
	}
	if !exists || !video.DeletedAt.Null {
		return nil
	}
	scanAttrs := videoLogArgsForState(video)
	engine, err := d.loadFilterEngine(ctx)
	if err != nil {
		return err
	}
	// 判断本地文件（新 cid/旧 page 路径；先看是否已存在有效文件）。
	validAbs, valid := media.ResolveValidVideoPartFile(d.publicRoot, video.ID, part.Cid, part.Page)
	var existingCandidate string
	var existingSize int64
	sizeKnown := false
	for _, relCandidate := range media.VideoPartCandidateRelativePaths(video.ID, part.Cid, part.Page) {
		abs := media.AbsoluteFromRelative(d.publicRoot, relCandidate)
		if fi, statErr := os.Stat(abs); statErr == nil && fi.Mode().IsRegular() {
			existingCandidate = abs
			existingSize = fi.Size()
			sizeKnown = true
			break
		}
	}
	input, err := st.filterInput(ctx, video, part, sizeKnown, existingSize, d.now())
	if err != nil {
		return err
	}
	if valid {
		if engine.ShouldExcludeBySize(fileSize(validAbs)) {
			return nil
		}
		now := st.nowLocalAt(d.now())
		rel := media.RelativeFromAbsolute(d.publicRoot, validAbs)
		_, _ = d.DB.MainWrite().ExecContext(ctx,
			`UPDATE video_parts SET video_download_path = ?, video_downloaded_at = ?, updated_at = ? WHERE id = ?`, rel, now, now, part.ID)
		d.recomputeVideoDownloadedNums(ctx, st, video.ID, now)
		return nil
	}
	if decision := engine.CheckPreEnqueue(input); decision.Excluded {
		d.logInfo("jobs: 下载入队前过滤命中，跳过", appendLogAttrs(scanAttrs, "video_part_id", part.ID, "reason", decision.Reason)...)
		return nil
	}
	if !tryDownload {
		if existingCandidate != "" {
			now := st.nowLocalAt(d.now())
			rel := media.RelativeFromAbsolute(d.publicRoot, existingCandidate)
			_, _ = d.DB.MainWrite().ExecContext(ctx,
				`UPDATE video_parts SET video_download_path = ?, video_downloaded_at = ?, updated_at = ? WHERE id = ?`, rel, now, now, part.ID)
			d.recomputeVideoDownloadedNums(ctx, st, video.ID, now)
		}
		return nil
	}
	if video.Invalid > 0 {
		return nil
	}
	if !d.settingBoolOn(ctx, storage.SettingVideoDownloadEnabled, true) {
		d.logInfo("jobs: 视频下载功能未开启，跳过入队", scanAttrs...)
		return nil
	}
	if d.DownloadQueue == nil {
		return errors.New("jobs: DownloadQueueCoordinator 未初始化")
	}
	if _, _, err := d.DownloadQueue.Enqueue(ctx, queue.DownloadQueueRequest{
		Type: queue.DownloadQueueTypeVideo, VideoID: video.ID, VideoPartID: part.ID,
	}); err != nil {
		return err
	}
	return nil
}

func fileSize(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.Size()
}

func (d *Deps) handleTranscodeVideo(ctx context.Context, job *queue.Job) error {
	params, err := decodePayloadMap(job)
	if err != nil {
		return err
	}
	partID := payloadInt64(params, "video_part_id")
	st := newJobStore(d.DB)
	part, ok, err := st.getVideoPart(ctx, partID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	video, exists, err := st.getVideoState(ctx, part.VideoID)
	if err != nil {
		return err
	}
	if !exists || !video.DeletedAt.Null {
		return nil
	}
	transcodeAttrs := videoLogArgsForState(video)
	if !d.settingBoolOn(ctx, storage.SettingTranscodeVideoEnabled, false) {
		return nil
	}
	source, valid := media.ResolveValidVideoPartFile(d.publicRoot, video.ID, part.Cid, part.Page)
	if !valid {
		return nil
	}
	if d.Locks != nil {
		lock, ok, err := d.Locks.Acquire(ctx, queue.TranscodeLockKey(part.Cid), time.Hour)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		defer func() { _, _ = lock.Release(context.WithoutCancel(ctx)) }()
	}
	cfg := media.DefaultTranscodeConfig()
	if d.Settings != nil {
		if raw, ok, err := d.Settings.Get(ctx, storage.SettingTranscodeConfig); err == nil && ok {
			if m, okMap := raw.(map[string]any); okMap {
				cfg = media.ParseTranscodeConfig(m)
			}
		}
	}
	mode := strings.TrimSpace(payloadString(params, "mode"))
	if mode == "" {
		mode = strings.TrimSpace(cfg.Hwaccel)
		if mode == "" || mode == media.HWAccelAuto {
			mode = media.DefaultDeviceProbe().DetectMode()
		} else if mode == media.HWAccelCUDA {
			mode = media.TranscodeModeNVENC
		}
	}
	if d.Transcoder == nil {
		return errors.New("jobs: Transcoder 未初始化")
	}
	res := d.Transcoder.TranscodeMobile(ctx, source, mode, cfg, transcodeAttrs...)
	// 硬件转码（auto 探测到 qsv/nvenc）失败时回退 CPU 重试一次，避免个别源编码导致移动端副本缺失。
	if res.Status == media.TranscodeStatusFailed && mode != media.TranscodeModeCPU {
		errMsg := ""
		if res.Err != nil {
			errMsg = res.Err.Error()
		} else {
			errMsg = strings.TrimSpace(res.Output)
		}
		d.logWarn("jobs: 硬件转码失败，回退 CPU 重试",
			appendLogAttrs(transcodeAttrs, "mode", mode, "fallback", media.TranscodeModeCPU, "error", errMsg)...)
		if res.TargetPath != "" {
			_ = os.Remove(res.TargetPath)
		}
		res = d.Transcoder.TranscodeMobile(ctx, source, media.TranscodeModeCPU, cfg, transcodeAttrs...)
	}
	if res.Status == media.TranscodeStatusOK || res.Status == media.TranscodeStatusSkippedTargetExists {
		if res.TargetRelativePath != "" {
			now := st.nowLocalAt(d.now())
			_, _ = d.DB.MainWrite().ExecContext(ctx,
				`UPDATE video_parts SET mobile_download_path = ?, updated_at = ? WHERE id = ?`, res.TargetRelativePath, now, part.ID)
		}
	}
	return nil
}

var _ = sql.ErrNoRows
