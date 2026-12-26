package jobs

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/media"
	"github.com/p4ccu/bili-bak/internal/queue"
	"github.com/p4ccu/bili-bak/internal/storage"
)

func decodePayloadMap(job *queue.Job) (map[string]any, error) {
	out := map[string]any{}
	if job == nil {
		return out, nil
	}
	if err := job.Decode(&out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

func payloadInt64(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if n, ok := anyInt64(v); ok {
				return n
			}
		}
	}
	return 0
}

func payloadString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return anyString(v)
		}
	}
	return ""
}

func payloadBool(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if b, ok := anyBool(v); ok {
				return b
			}
		}
	}
	return false
}

func anyInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return int64(x), true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func anyString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		if x {
			return "1"
		}
		return ""
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

func anyBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case float64:
		return x != 0, true
	case int:
		return x != 0, true
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "1", "true", "on", "yes":
			return true, true
		case "0", "false", "off", "no", "":
			return false, true
		}
	}
	return false, false
}

func rawUnix(rt storage.RawTime) int64 {
	if rt.Null || strings.TrimSpace(rt.Raw) == "" {
		return 0
	}
	ft, err := storage.ParseFlexTime(rt.Raw)
	if err != nil || !ft.Valid {
		return 0
	}
	return ft.Time.Unix()
}

func (d *Deps) settingString(ctx context.Context, key storage.SettingKey) (string, bool, error) {
	if d.Settings == nil {
		return "", false, fmt.Errorf("jobs: SettingsRepo 未初始化")
	}
	return d.Settings.GetString(ctx, key)
}

func (d *Deps) settingBoolOn(ctx context.Context, key storage.SettingKey, defaultOn bool) bool {
	v, ok, err := d.settingString(ctx, key)
	if err != nil {
		return defaultOn
	}
	if !ok {
		return defaultOn
	}
	return strings.EqualFold(strings.TrimSpace(v), "on")
}

func (d *Deps) loadFilterEngine(ctx context.Context) (*media.FilterEngine, error) {
	if d.Settings == nil {
		return nil, fmt.Errorf("jobs: SettingsRepo 未初始化")
	}
	cfg, err := media.LoadFiltersConfig(ctx, media.StorageFilterSource{Repo: d.Settings})
	if err != nil {
		return nil, err
	}
	return media.NewFilterEngine(cfg, media.FilterEngineOptions{
		Location: storage.DefaultLocation(),
		Now:      d.now,
		Logger:   d.Logger,
	}), nil
}

func (s *jobStore) filterInput(ctx context.Context, v *videoState, part *videoPartState, sizeKnown bool, sizeBytes int64, now time.Time) (media.DownloadFilterInput, error) {
	favIDs, err := s.favoriteVideoIDs(ctx, v.ID)
	if err != nil {
		return media.DownloadFilterInput{}, err
	}
	subIDs, err := s.subscriptionIDs(ctx, v.ID)
	if err != nil {
		return media.DownloadFilterInput{}, err
	}
	in := media.DownloadFilterInput{
		Title:           v.Title,
		FavTime:         rawUnix(v.FavTime),
		PubTime:         rawUnix(v.Pubtime),
		FavoriteIDs:     favIDs,
		SubscriptionIDs: subIDs,
		TotalDuration:   int(v.Duration),
		SizeKnown:       sizeKnown,
		SizeBytes:       sizeBytes,
		Now:             now,
	}
	if part != nil {
		in.PartDuration = int(part.Duration)
		in.Page = int(part.Page)
	}
	return in, nil
}

func (d *Deps) enqueue(ctx context.Context, req queue.EnqueueRequest) (queue.EnqueueResult, error) {
	if d == nil {
		return queue.EnqueueResult{}, fmt.Errorf("jobs: Deps 为 nil")
	}
	if d.Queue != nil {
		return d.Queue.Enqueue(ctx, req)
	}
	if d.DB != nil {
		return queue.NewJobStore(d.DB).Enqueue(ctx, req)
	}
	if d.enqueuer != nil {
		return d.enqueuer.Enqueue(ctx, req)
	}
	return queue.EnqueueResult{}, fmt.Errorf("jobs: 未注入 Worker Pool，无法入队 %s", req.JobType)
}
