package cli_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoNetworkMaintenanceCommands(t *testing.T) {
	env := newCLIEnv(t)
	ctx := context.Background()

	// 1) calculate-system-stats 写入全部统计缓存
	out := env.mustRun("app:calculate-system-stats")
	if !strings.Contains(out, "系统统计缓存已刷新") {
		t.Errorf("calculate-system-stats 输出 = %q", out)
	}
	expected := map[string]string{
		"stat_favorite_lists": "43",
		"stat_videos":         "200",
		"stat_video_parts":    "255",
		"stat_comments":       "11808",
		"stat_emotes":         "3000",
		"stat_danmaku":        "21849",
		"stat_videos_size":    "1024",
		"stat_images_size":    "2048",
	}
	for key, want := range expected {
		if got := env.text(`SELECT value FROM go_cache WHERE key = ?`, key); got != want {
			t.Errorf("go_cache[%s] = %q, want %q", key, got, want)
		}
	}

	// 2) database-maintenance --init --analyze
	env.mustRun("app:database-maintenance", "--init", "--analyze")

	// 3) download-diagnose（只读 + 修复选项，prune-invalid 含 failed 队列项）
	var invalidID int64
	if err := env.db.MainRead().QueryRow(`SELECT id FROM videos WHERE invalid = 1 LIMIT 1`).Scan(&invalidID); err != nil {
		t.Fatalf("查询样本失效视频失败: %v", err)
	}
	ins, err := env.db.MainWrite().Exec(
		`INSERT INTO download_queue (type, video_id, status, priority, error_msg, unique_key, created_at, updated_at)
		 VALUES ('video', ?, 'failed', 0, 'video invalid', 'test:invalid-failed', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
		invalidID)
	if err != nil {
		t.Fatalf("插入失效视频 failed 队列项失败: %v", err)
	}
	invalidQueueID, _ := ins.LastInsertId()
	out = env.mustRun("app:download-diagnose")
	if !strings.Contains(out, "下载诊断报告") {
		t.Errorf("download-diagnose 输出 = %q", out)
	}
	out = env.mustRun("app:download-diagnose", "--prune-invalid", "--reset-stale", "--stale-hours=6")
	if !strings.Contains(out, "已取消失效视频残留队列行") || !strings.Contains(out, "已重置滞留 running 队列行") {
		t.Errorf("download-diagnose 修复输出 = %q", out)
	}
	var prunedStatus string
	if err := env.db.MainRead().QueryRow(`SELECT status FROM download_queue WHERE id = ?`, invalidQueueID).Scan(&prunedStatus); err != nil {
		t.Fatalf("读取失效视频队列项失败: %v", err)
	}
	if prunedStatus != "cancelled" {
		t.Errorf("失效视频 failed 队列项状态 = %q, want cancelled", prunedStatus)
	}

	// 4) sync-mobile-videos / fix-freeze-status
	out = env.mustRun("app:sync-mobile-videos")
	if !strings.Contains(out, "移动端副本回填完成") {
		t.Errorf("sync-mobile-videos 输出 = %q", out)
	}
	env.mustRun("app:fix-freeze-status")

	// 5) danmaku-migrate-to-files dry-run（遗留表为空）
	out = env.mustRun("app:danmaku-migrate-to-files", "--limit=0", "--dry-run")
	if !strings.Contains(out, "dry-run") {
		t.Errorf("danmaku-migrate dry-run 输出 = %q", out)
	}

	// 6) comments-backfill-users：删除 3 个用户的 comment_users 行后回填
	commentWrite, err := env.db.CommentWriteDB()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := commentWrite.QueryContext(ctx,
		`SELECT DISTINCT mid FROM comments WHERE mid > 0 LIMIT 3`)
	if err != nil {
		t.Fatal(err)
	}
	mids := make([]int64, 0, 3)
	for rows.Next() {
		var mid int64
		if err := rows.Scan(&mid); err != nil {
			t.Fatal(err)
		}
		mids = append(mids, mid)
	}
	rows.Close()
	if len(mids) != 3 {
		t.Fatalf("样本评论 mid 数量 = %d, want 3", len(mids))
	}
	for _, mid := range mids {
		if _, err := commentWrite.ExecContext(ctx, `DELETE FROM comment_users WHERE mid = ?`, mid); err != nil {
			t.Fatal(err)
		}
	}
	env.mustRun("app:comments-backfill-users", "--batch=100")
	for _, mid := range mids {
		var n int64
		if err := commentWrite.QueryRowContext(ctx, `SELECT COUNT(*) FROM comment_users WHERE mid = ?`, mid).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("mid=%d 回填后 comment_users 行数 = %d, want 1", mid, n)
		}
	}

	// 7) comments-reclaim-space（不 VACUUM）
	out = env.mustRun("app:comments-reclaim-space", "--chunk=1000000")
	if !strings.Contains(out, "评论空间回收完成") {
		t.Errorf("comments-reclaim-space 输出 = %q", out)
	}

	// 8) cleanup-orphan-data 默认只报告
	out = env.mustRun("app:cleanup-orphan-data")
	if !strings.Contains(out, "仅报告") {
		t.Errorf("cleanup-orphan-data 输出 = %q", out)
	}

	// 9) make-human-readable-names（先清零下载数，避免硬链缺失文件报错）
	if _, err := env.db.MainWrite().Exec(`UPDATE videos SET video_downloaded_num = 0`); err != nil {
		t.Fatal(err)
	}
	out = env.mustRun("app:make-human-readable-names")
	if !strings.Contains(out, "重建完成") {
		t.Errorf("make-human-readable-names 输出 = %q", out)
	}

	// 10) optimize-images（清空评论/封面以快速验证派发统计）
	if _, err := commentWrite.ExecContext(ctx, `DELETE FROM comments`); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.MainWrite().Exec(`DELETE FROM covers`); err != nil {
		t.Fatal(err)
	}
	out = env.mustRun("app:optimize-images")
	if !strings.Contains(out, "评论 0 个、封面 0 个") {
		t.Errorf("optimize-images 输出 = %q", out)
	}
	_ = filepath.Join(env.dir, "unused")
}
