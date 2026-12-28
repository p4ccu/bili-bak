package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/p4ccu/bili-bak/internal/bilibili"
	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

// transcodeFallbackRunner 模拟：qsv 硬件转码失败；libx264 CPU 转码成功并写出目标文件。
type transcodeFallbackRunner struct {
	mu    sync.Mutex
	modes []string
}

func (r *transcodeFallbackRunner) Run(ctx context.Context, spec media.CommandSpec) (media.ProcessResult, error) {
	args := strings.Join(spec.Args, " ")
	target := spec.Args[len(spec.Args)-1]
	if strings.Contains(args, "h264_qsv") {
		r.mu.Lock()
		r.modes = append(r.modes, "qsv")
		r.mu.Unlock()
		// 模拟失败时留下半成品目标文件，验证 fallback 会清理后再用 CPU 重试
		_ = os.WriteFile(target, []byte("partial"), 0o644)
		return media.ProcessResult{ExitCode: 1, Output: "qsv encode failed"}, nil
	}
	r.mu.Lock()
	r.modes = append(r.modes, "cpu")
	r.mu.Unlock()
	if err := os.WriteFile(target, []byte("cpu-mobile-bytes"), 0o644); err != nil {
		return media.ProcessResult{}, err
	}
	return media.ProcessResult{ExitCode: 0, Output: "ok"}, nil
}

// TestTranscodeHardwareFailureFallsBackToCPU 验证自动转码在硬件编码失败时回退 CPU，
// 并回写 mobile_download_path（保证新视频 iOS 可播放）。
func TestTranscodeHardwareFailureFallsBackToCPU(t *testing.T) {
	db, _ := newTestDB(t, false)
	ctx := context.Background()
	dir := t.TempDir()
	runner := &transcodeFallbackRunner{}
	deps := testDeps(t, db, dir, nil, nil)
	deps.Settings = storage.NewSettingsRepo(db)
	if err := deps.Settings.UpsertPartial(ctx, map[string]any{
		string(storage.SettingTranscodeVideoEnabled): "on",
	}); err != nil {
		t.Fatalf("settings: %v", err)
	}
	st := newJobStore(db)
	now := st.nowLocalAt(time.Now())
	const vid = int64(660101)
	if _, err := st.saveVideo(ctx, vid, map[string]any{"title": "转码回退测试", "bvid": "BV1TRANSCODE"}, now); err != nil {
		t.Fatalf("saveVideo: %v", err)
	}
	if err := st.upsertVideoPart(ctx, vid, bilibili.VideoPart{Cid: 660102, Page: 1, Part: "P1", Duration: 10}, now); err != nil {
		t.Fatalf("upsertVideoPart: %v", err)
	}
	var partID int64
	if err := db.MainRead().QueryRowContext(ctx, `SELECT id FROM video_parts WHERE video_id = ? AND cid = ?`, vid, 660102).Scan(&partID); err != nil {
		t.Fatalf("query part: %v", err)
	}
	srcRel := fmt.Sprintf("videos/%d.part%d.mp4", vid, 660102)
	srcAbs := filepath.Join(deps.StoragePublic, srcRel)
	if err := os.MkdirAll(filepath.Dir(srcAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcAbs, []byte("source-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcAbs+media.HashFileSuffix, []byte("hash"), 0o644); err != nil {
		t.Fatal(err)
	}
	deps.Transcoder = media.NewTranscoder(media.TranscoderOptions{
		FFmpegPath: "ffmpeg", Runner: runner, PublicRoot: deps.StoragePublic, Logger: testLogger(),
	})
	d := deps.normalize(nil)

	job := &queue.Job{Type: queue.JobTranscodeVideo, Payload: []byte(fmt.Sprintf(`{"video_part_id":%d,"mode":"qsv"}`, partID))}
	if err := d.handleTranscodeVideo(ctx, job); err != nil {
		t.Fatalf("handleTranscodeVideo: %v", err)
	}
	if len(runner.modes) != 2 || runner.modes[0] != "qsv" || runner.modes[1] != "cpu" {
		t.Fatalf("转码模式序列 = %v, want [qsv cpu]", runner.modes)
	}
	var mobile string
	if err := db.MainRead().QueryRowContext(ctx, `SELECT COALESCE(mobile_download_path, '') FROM video_parts WHERE id = ?`, partID).Scan(&mobile); err != nil {
		t.Fatal(err)
	}
	wantRel := fmt.Sprintf("videos/%d.part%d_mobile.mp4", vid, 660102)
	if mobile != wantRel {
		t.Fatalf("mobile_download_path=%q want %q", mobile, wantRel)
	}
	if _, err := os.Stat(filepath.Join(deps.StoragePublic, mobile)); err != nil {
		t.Fatalf("mobile 文件未生成: %v", err)
	}
}
