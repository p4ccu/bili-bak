package queue

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestAllJobTypesAre21CoreTypes(t *testing.T) {
	got := AllJobTypes()
	if len(got) != 21 {
		t.Fatalf("AllJobTypes() 长度 = %d, want 21", len(got))
	}
	want := []string{
		"download_video", "download_audio", "download_comments", "download_danmaku",
		"download_video_tags", "pull_video_info", "transcode_video",
		"update_fav_list", "update_fav_videos", "update_subscription", "fix_invalid_fav_videos",
		"download_cover_image", "rebuild_videos_cache", "optimize_images", "scan_video_local_file",
		"trigger_process_download_queue", "notify_cookie_expired", "notify_video_frozen",
		"notify_video_downloaded", "send_mail", "bilibili_suspend_resume",
	}
	for i, name := range want {
		if got[i] != name {
			t.Errorf("AllJobTypes()[%d] = %q, want %q", i, got[i], name)
		}
	}
	// 每个核心类型都必须有默认 spec。
	for _, jobType := range got {
		spec, ok := SpecFor(jobType)
		if !ok {
			t.Fatalf("核心任务类型 %q 缺少默认 spec", jobType)
		}
		if spec.Queue == "" || spec.MaxAttempts < 1 || spec.Timeout <= 0 {
			t.Errorf("任务 %q spec 非法: %+v", jobType, spec)
		}
	}
}

func TestDefaultJobSpecsContract(t *testing.T) {
	cases := []struct {
		jobType     string
		queue       string
		maxAttempts int
		timeout     time.Duration
		backoff     []time.Duration
	}{
		{JobDownloadVideo, QueueDefault, 1, 3600 * time.Second, nil},
		{JobDownloadAudio, QueueDefault, 1, 3600 * time.Second, nil},
		{JobDownloadComments, QueueComments, 3, 1800 * time.Second,
			[]time.Duration{60 * time.Second, 300 * time.Second, 600 * time.Second}},
		{JobDownloadDanmaku, QueueSlow, 3, 1800 * time.Second,
			[]time.Duration{60 * time.Second, 300 * time.Second, 600 * time.Second}},
		{JobDownloadVideoTags, QueueDefault, 3, DefaultTimeout, nil},
		{JobPullVideoInfo, QueueDefault, 3, 120 * time.Second, nil},
		{JobTranscodeVideo, QueueTranscode, 1, 3600 * time.Second, nil},
		{JobUpdateFavList, QueueDefault, 3, 600 * time.Second, nil},
		{JobUpdateFavVideos, QueueDefault, 3, 600 * time.Second,
			[]time.Duration{60 * time.Second, 120 * time.Second}},
		{JobUpdateSubscription, QueueDefault, 3, 600 * time.Second,
			[]time.Duration{60 * time.Second, 120 * time.Second}},
		{JobFixInvalidFavVideos, QueueDefault, 3, 600 * time.Second, nil},
		{JobDownloadCoverImage, QueueDefault, 3, DefaultTimeout,
			[]time.Duration{60 * time.Second, 300 * time.Second, 600 * time.Second}},
		{JobRebuildVideosCache, QueueFast, 1, DefaultTimeout, nil},
		{JobOptimizeImages, QueueSlow, 3, 120 * time.Second, nil},
		{JobScanVideoLocalFile, QueueSlow, 2, DefaultTimeout, nil},
		{JobTriggerProcessDownloadQueue, QueueFast, 1, DefaultTimeout, nil},
		{JobNotifyCookieExpired, QueueFast, 1, DefaultTimeout, nil},
		{JobNotifyVideoFrozen, QueueFast, 1, DefaultTimeout, nil},
		{JobNotifyVideoDownloaded, QueueFast, 1, DefaultTimeout, nil},
		{JobSendMail, QueueMail, 3, MailTimeout,
			[]time.Duration{10 * time.Second, 60 * time.Second}},
		{JobBilibiliSuspendResume, QueueDefault, 3, DefaultTimeout,
			[]time.Duration{60 * time.Second, 120 * time.Second}},
	}
	for _, tc := range cases {
		spec, ok := SpecFor(tc.jobType)
		if !ok {
			t.Fatalf("缺少 spec: %s", tc.jobType)
		}
		if spec.Queue != tc.queue {
			t.Errorf("%s queue = %q, want %q", tc.jobType, spec.Queue, tc.queue)
		}
		if spec.MaxAttempts != tc.maxAttempts {
			t.Errorf("%s maxAttempts = %d, want %d", tc.jobType, spec.MaxAttempts, tc.maxAttempts)
		}
		if spec.Timeout != tc.timeout {
			t.Errorf("%s timeout = %s, want %s", tc.jobType, spec.Timeout, tc.timeout)
		}
		if len(spec.Backoff) != len(tc.backoff) {
			t.Errorf("%s backoff = %v, want %v", tc.jobType, spec.Backoff, tc.backoff)
			continue
		}
		for i := range tc.backoff {
			if spec.Backoff[i] != tc.backoff[i] {
				t.Errorf("%s backoff[%d] = %s, want %s", tc.jobType, i, spec.Backoff[i], tc.backoff[i])
			}
		}
	}
	// 运维辅助任务也必须有默认 spec。
	for _, jobType := range OpsJobTypes() {
		if _, ok := SpecFor(jobType); !ok {
			t.Errorf("运维辅助任务 %q 缺少默认 spec", jobType)
		}
	}
}

func TestDefaultJobSpecsReturnsCopy(t *testing.T) {
	specs := DefaultJobSpecs()
	specs[JobDownloadComments].Backoff[0] = time.Hour
	specs[JobDownloadVideo] = JobSpec{Queue: "hacked"}

	fresh, _ := SpecFor(JobDownloadComments)
	if fresh.Backoff[0] != 60*time.Second {
		t.Errorf("全局 spec 被副本修改污染: %v", fresh.Backoff)
	}
	if v, _ := SpecFor(JobDownloadVideo); v.Queue != QueueDefault {
		t.Errorf("全局 spec queue 被副本修改污染: %q", v.Queue)
	}
}

func TestBackoffDelayExplicitAndExponential(t *testing.T) {
	explicit := JobSpec{Backoff: []time.Duration{60 * time.Second, 300 * time.Second, 600 * time.Second}}
	if got := BackoffDelay(explicit, 1); got != 60*time.Second {
		t.Errorf("BackoffDelay(1) = %s, want 60s", got)
	}
	if got := BackoffDelay(explicit, 2); got != 300*time.Second {
		t.Errorf("BackoffDelay(2) = %s, want 300s", got)
	}
	if got := BackoffDelay(explicit, 3); got != 600*time.Second {
		t.Errorf("BackoffDelay(3) = %s, want 600s", got)
	}
	if got := BackoffDelay(explicit, 9); got != 600*time.Second {
		t.Errorf("BackoffDelay(9) = %s, want 600s（取最后一项）", got)
	}

	exp := JobSpec{}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
		16 * time.Second, 32 * time.Second, 60 * time.Second, 60 * time.Second}
	for i, w := range want {
		if got := BackoffDelay(exp, i+1); got != w {
			t.Errorf("指数退避 attempt=%d = %s, want %s", i+1, got, w)
		}
	}
	if got := BackoffDelay(exp, 0); got != time.Second {
		t.Errorf("BackoffDelay(0) = %s, want 1s", got)
	}
}

func TestBackoffDelayJitterBounds(t *testing.T) {
	spec := JobSpec{Backoff: []time.Duration{60 * time.Second}}
	// 抖动为 [0, 15s]（25%）。
	got := BackoffDelayJitter(spec, 1, func(max int64) int64 { return max - 1 })
	if got < 60*time.Second || got > 75*time.Second {
		t.Errorf("BackoffDelayJitter 上界 = %s, want [60s,75s]", got)
	}
	got = BackoffDelayJitter(spec, 1, func(max int64) int64 { return 0 })
	if got != 60*time.Second {
		t.Errorf("BackoffDelayJitter 零抖动 = %s, want 60s", got)
	}
	got = BackoffDelayJitter(spec, 1, func(max int64) int64 { return max * 10 })
	if got != 75*time.Second {
		t.Errorf("BackoffDelayJitter 越界裁剪 = %s, want 75s", got)
	}
	for i := 0; i < 20; i++ {
		got = BackoffDelayJitter(spec, 1, nil)
		if got < 60*time.Second || got > 75*time.Second {
			t.Fatalf("BackoffDelayJitter(nil) = %s, 越界", got)
		}
	}
}

func TestRegistryRegisterAndSpecLookup(t *testing.T) {
	reg := NewRegistry()
	calls := 0
	reg.Register(JobPullVideoInfo, func(ctx context.Context, job *Job) error {
		calls++
		return nil
	})
	fn, ok := reg.Handler(JobPullVideoInfo)
	if !ok || fn == nil {
		t.Fatal("Register 后未取到处理器")
	}
	if err := fn(context.Background(), &Job{}); err != nil {
		t.Fatalf("处理器返回错误: %v", err)
	}
	if calls != 1 {
		t.Errorf("处理器调用次数 = %d, want 1", calls)
	}
	if _, ok := reg.Handler(JobSendMail); ok {
		t.Error("未注册的任务不应返回处理器")
	}
	if got := reg.Handlers(); len(got) != 1 || got[0] != JobPullVideoInfo {
		t.Errorf("Handlers() = %v, want [pull_video_info]", got)
	}

	// 空 jobType / nil fn 为空操作。
	reg.Register("", fn)
	reg.Register(JobSendMail, nil)
	if _, ok := reg.Handler(JobSendMail); ok {
		t.Error("nil fn 不应注册处理器")
	}

	// 未知类型回落默认 spec。
	spec := reg.SpecOr("custom_job", JobSpec{})
	if spec.Queue != QueueDefault || spec.MaxAttempts != 1 || spec.Timeout != DefaultTimeout {
		t.Errorf("未知类型默认 spec = %+v", spec)
	}

	reg.RegisterSpec("custom_job", JobSpec{Queue: QueueSlow, MaxAttempts: 2, Timeout: 5 * time.Second}, fn)
	spec, ok = reg.Spec("custom_job")
	if !ok || spec.Queue != QueueSlow || spec.MaxAttempts != 2 || spec.Timeout != 5*time.Second {
		t.Errorf("RegisterSpec 后 spec = %+v (ok=%v)", spec, ok)
	}
}

func TestJobDecode(t *testing.T) {
	job := &Job{ID: 7, Type: JobUpdateSubscription, Payload: json.RawMessage(`{"subscription_id":42,"pull_all":true}`)}
	var payload UpdateSubscriptionPayload
	if err := job.Decode(&payload); err != nil {
		t.Fatalf("Decode 失败: %v", err)
	}
	if payload.SubscriptionID != 42 || !payload.PullAll {
		t.Errorf("payload = %+v", payload)
	}

	empty := &Job{ID: 8, Payload: json.RawMessage("")}
	if err := empty.Decode(&payload); err != nil {
		t.Fatalf("空 payload 应按 {} 解析: %v", err)
	}

	bad := &Job{ID: 9, Payload: json.RawMessage("{oops")}
	if err := bad.Decode(&payload); err == nil {
		t.Error("非法 payload 应返回错误")
	}
	var nilJob *Job
	if err := nilJob.Decode(&payload); err == nil {
		t.Error("nil job 应返回错误")
	}
}
