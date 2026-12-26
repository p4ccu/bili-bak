package storage

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"
)

func TestFlexTimeScansSampleDatabase(t *testing.T) {
	env := prepareSample(t, true)
	m := openTestManager(t, env)
	ctx := context.Background()

	// videos: pubtime / fav_time（Unix 秒）+ comments_updated_at（原始字符串）
	var pubtime, favTime UnixTime
	var commentsUpdated RawTime
	err := m.MainRead().QueryRowContext(ctx,
		`SELECT pubtime, fav_time, comments_updated_at FROM videos WHERE deleted_at IS NULL ORDER BY id LIMIT 1`).
		Scan(&pubtime, &favTime, &commentsUpdated)
	if err != nil {
		t.Fatalf("扫描 videos 时间列失败: %v", err)
	}
	if !pubtime.Valid || !favTime.Valid || pubtime.Time.Unix() <= 0 {
		t.Errorf("videos 时间解析失败: pubtime=%+v fav=%+v", pubtime, favTime)
	}
	if !commentsUpdated.Null && commentsUpdated.Raw == "" {
		t.Error("comments_updated_at 应保留原始字符串")
	}

	// subscriptions.last_check_at → LocalMinuteTime（Y-m-d H:i）
	var lastCheck LocalMinuteTime
	if err := m.MainRead().QueryRowContext(ctx,
		`SELECT last_check_at FROM subscriptions WHERE last_check_at IS NOT NULL LIMIT 1`).Scan(&lastCheck); err != nil {
		t.Fatalf("扫描 subscriptions.last_check_at 失败: %v", err)
	}
	if !lastCheck.Valid {
		t.Fatal("last_check_at 应有效")
	}
	assertJSON(t, lastCheck, `"`+lastCheck.Time.In(DefaultLocation()).Format("2006-01-02 15:04")+`"`)

	// favorite_lists.ctime → UnixTime（timestamp cast）
	var ctime UnixTime
	if err := m.MainRead().QueryRowContext(ctx,
		`SELECT ctime FROM favorite_lists ORDER BY id LIMIT 1`).Scan(&ctime); err != nil {
		t.Fatalf("扫描 favorite_lists.ctime 失败: %v", err)
	}
	if !ctime.Valid || ctime.Time.Unix() <= 0 {
		t.Errorf("favorite_lists.ctime 无效: %+v", ctime)
	}

	// comments.sqlite: ctime / created_at / updated_at → UTCTime（UTC ISO 微秒）
	commentDB, err := m.CommentReadDB()
	if err != nil {
		t.Fatal(err)
	}
	var commentCtime, commentCreated, commentUpdated UTCTime
	if err := commentDB.QueryRowContext(ctx,
		`SELECT ctime, created_at, updated_at FROM comments WHERE ctime IS NOT NULL ORDER BY id LIMIT 1`).
		Scan(&commentCtime, &commentCreated, &commentUpdated); err != nil {
		t.Fatalf("扫描 comments 时间列失败: %v", err)
	}
	isoRe := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{6}Z$`)
	for name, tv := range map[string]UTCTime{"ctime": commentCtime, "created_at": commentCreated, "updated_at": commentUpdated} {
		if !tv.Valid {
			t.Errorf("comments.%s 应有效", name)
			continue
		}
		js, err := json.Marshal(tv)
		if err != nil {
			t.Errorf("marshal comments.%s: %v", name, err)
			continue
		}
		got := string(js)
		if !isoRe.MatchString(trimQuotes(got)) {
			t.Errorf("comments.%s JSON = %s, want UTC ISO 微秒格式", name, got)
		}
	}

	// 非 NULL 的 comments_updated_at 原样字符串输出
	var raw RawTime
	err = m.MainRead().QueryRowContext(ctx,
		`SELECT comments_updated_at FROM videos WHERE comments_updated_at IS NOT NULL ORDER BY id LIMIT 1`).Scan(&raw)
	if err == nil {
		if raw.Null || raw.Raw == "" {
			t.Errorf("comments_updated_at 原始字符串丢失: %+v", raw)
		}
		js, _ := json.Marshal(raw)
		if string(js) != `"`+raw.Raw+`"` {
			t.Errorf("RawTime JSON = %s, want quoted raw %q", js, raw.Raw)
		}
	}
}

func trimQuotes(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}
