package cli_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/storage"
)

const transcodeTestVideoID = 117547215097912

func (e *cliEnv) lastJobPayload(jobType string) map[string]any {
	e.t.Helper()
	var raw string
	err := e.db.MainRead().QueryRow(
		`SELECT payload FROM go_jobs WHERE job_type = ? ORDER BY id DESC LIMIT 1`, jobType).Scan(&raw)
	if err != nil {
		e.t.Fatalf("读取 %s payload 失败: %v", jobType, err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		e.t.Fatalf("解析 payload %q 失败: %v", raw, err)
	}
	return out
}

func TestTranscodeAllDefaultCPUAndAuto(t *testing.T) {
	env := newCLIEnv(t)
	ctx := context.Background()
	res, err := env.db.MainWrite().Exec(
		`UPDATE video_parts SET video_download_path = ?, mobile_download_path = NULL WHERE video_id = ?`,
		"videos/117547215097912.mp4", transcodeTestVideoID)
	if err != nil {
		t.Fatalf("准备测试分 P 失败: %v", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("测试视频分 P 更新行数 = %d, want 1", n)
	}
	settings := storage.NewSettingsRepo(env.db)
	if err := settings.UpsertPartial(ctx, map[string]any{
		"transcode_video_enabled": "on",
		"transcode_config":        map[string]any{"hwaccel": "qsv", "quality": 24, "preset": "fast"},
	}); err != nil {
		t.Fatalf("写入转码设置失败: %v", err)
	}

	// 1) 默认 --hwaccel=cpu：即使 transcode_config.hwaccel=qsv 也必须走 cpu。
	env.clearJobs()
	out := env.mustRun("app:transcode-all", "117547215097912")
	if !strings.Contains(out, "mode=cpu") {
		t.Errorf("默认 transcode-all 输出 = %q, want mode=cpu", out)
	}
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'transcode_video' AND queue = 'transcode'`); got != 1 {
		t.Fatalf("默认 transcode 任务数 = %d, want 1", got)
	}
	if mode := env.lastJobPayload("transcode_video")["mode"]; mode != "cpu" {
		t.Errorf("默认转码 payload.mode = %v, want cpu", mode)
	}

	// 2) 显式 --hwaccel=auto 才读取 transcode_config（读取到 qsv）。
	env.clearJobs()
	out = env.mustRun("app:transcode-all", "--hwaccel=auto", "117547215097912")
	if !strings.Contains(out, "mode=qsv") {
		t.Errorf("auto transcode-all 输出 = %q, want mode=qsv", out)
	}
	if mode := env.lastJobPayload("transcode_video")["mode"]; mode != "qsv" {
		t.Errorf("auto 转码 payload.mode = %v, want qsv", mode)
	}

	// 3) 显式 --hwaccel=qsv
	env.clearJobs()
	env.mustRun("app:transcode-all", "--hwaccel=qsv", "117547215097912")
	if mode := env.lastJobPayload("transcode_video")["mode"]; mode != "qsv" {
		t.Errorf("qsv transcode payload.mode = %v, want qsv", mode)
	}

	// 4) cuda 属于可选 flag 但在模式校验阶段被拒绝（对齐 PHP in: cpu,qsv,nvenc）。
	env.clearJobs()
	if _, err := env.run("app:transcode-all", "--hwaccel=cuda", "117547215097912"); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Errorf("--hwaccel=cuda 期望模式不支持错误，得到 %v", err)
	}
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'transcode_video'`); got != 0 {
		t.Errorf("cuda 失败后不应有任务入队，实际 %d", got)
	}

	// 5) --status 仅统计不入队
	env.clearJobs()
	out = env.mustRun("app:transcode-all", "--status", "117547215097912")
	if !strings.Contains(out, "移动端转码统计") {
		t.Errorf("--status 输出 = %q", out)
	}
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'transcode_video'`); got != 0 {
		t.Errorf("--status 不应入队，实际 %d", got)
	}

	// 6) 开关非 on 跳过
	if err := settings.UpsertPartial(ctx, map[string]any{"transcode_video_enabled": "off"}); err != nil {
		t.Fatal(err)
	}
	env.clearJobs()
	out = env.mustRun("app:transcode-all", "117547215097912")
	if !strings.Contains(out, "跳过") {
		t.Errorf("关闭开关时输出 = %q, want 跳过", out)
	}
	if got := env.count(`SELECT COUNT(*) FROM go_jobs WHERE job_type = 'transcode_video'`); got != 0 {
		t.Errorf("关闭开关时不应入队，实际 %d", got)
	}
}
