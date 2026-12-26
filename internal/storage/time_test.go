package storage

import (
	"encoding/json"
	"testing"
	"time"
)

func mustParse(t *testing.T, s string) FlexTime {
	t.Helper()
	ft, err := ParseFlexTime(s)
	if err != nil || !ft.Valid {
		t.Fatalf("ParseFlexTime(%q) = %+v, %v", s, ft, err)
	}
	return ft
}

func assertJSON(t *testing.T, v any, want string) {
	t.Helper()
	got, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal(%T) error = %v", v, err)
	}
	if string(got) != want {
		t.Errorf("json.Marshal(%T) = %s, want %s", v, got, want)
	}
}

func TestFlexTimeParseFormats(t *testing.T) {
	loc := DefaultLocation()
	if loc.String() != "Asia/Shanghai" {
		t.Fatalf("默认时区 = %s, want Asia/Shanghai", loc)
	}

	shanghai := time.FixedZone("CST", 8*3600)
	cases := []struct {
		name     string
		src      any
		valid    bool
		wantUnix int64
	}{
		{"nil", nil, false, 0},
		{"empty-string", "", false, 0},
		{"spaces", "   ", false, 0},
		{"zero-date-placeholder", "0000-00-00 00:00:00", false, 0},
		{"local-datetime", "2026-03-03 17:37:00", true, time.Date(2026, 3, 3, 17, 37, 0, 0, shanghai).Unix()},
		{"local-datetime-bytes", []byte("2026-03-03 17:37:00"), true, time.Date(2026, 3, 3, 17, 37, 0, 0, shanghai).Unix()},
		{"local-with-fraction", "2026-03-03 17:37:00.123456", true, time.Date(2026, 3, 3, 17, 37, 0, 123456000, shanghai).Unix()},
		{"rfc3339-utc", "2024-12-31T16:00:00.000000Z", true, time.Date(2024, 12, 31, 16, 0, 0, 0, time.UTC).Unix()},
		{"rfc3339-offset", "2024-12-31T16:00:00+08:00", true, time.Date(2024, 12, 31, 8, 0, 0, 0, time.UTC).Unix()},
		{"unix-seconds-string", "1735632000", true, 1735632000},
		{"unix-seconds-int", int64(1735632000), true, 1735632000},
		{"local-minute", "2026-12-25 22:20", true, time.Date(2026, 12, 25, 22, 20, 0, 0, shanghai).Unix()},
		{"date-only", "2026-12-25", true, time.Date(2026, 12, 25, 0, 0, 0, 0, shanghai).Unix()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ft, err := ParseFlexTime(tc.src)
			if err != nil {
				t.Fatalf("ParseFlexTime(%v) error = %v", tc.src, err)
			}
			if ft.Valid != tc.valid {
				t.Fatalf("Valid = %v, want %v", ft.Valid, tc.valid)
			}
			if tc.valid && ft.Time.Unix() != tc.wantUnix {
				t.Errorf("Unix() = %d, want %d", ft.Time.Unix(), tc.wantUnix)
			}
		})
	}

	if _, err := ParseFlexTime("definitely-not-a-time"); err == nil {
		t.Error("非法时间字符串应返回错误")
	}
	if _, err := ParseFlexTime(struct{}{}); err == nil {
		t.Error("不支持的类型应返回错误")
	}
}

func TestFlexTimeRespectsConfiguredZone(t *testing.T) {
	original := DefaultLocation()
	defer SetDefaultLocation(original)

	SetDefaultLocation(time.UTC)
	ft, err := ParseFlexTime("2026-01-01 00:00:00")
	if err != nil || !ft.Valid {
		t.Fatalf("parse error = %v valid=%v", err, ft.Valid)
	}
	if want := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix(); ft.Time.Unix() != want {
		t.Errorf("UTC 模式下 Unix() = %d, want %d", ft.Time.Unix(), want)
	}
	SetDefaultLocation(original)
}

func TestExplicitTimeJSONTypes(t *testing.T) {
	utcInstant := time.Date(2024, 12, 31, 16, 0, 0, 0, time.UTC)

	assertJSON(t, UnixTimeFrom(utcInstant), "1735660800")
	assertJSON(t, UnixTime{}, "null")

	utc := UTCTime{FlexTime: FlexTime{Time: utcInstant, Valid: true}}
	assertJSON(t, utc, `"2024-12-31T16:00:00.000000Z"`)
	assertJSON(t, UTCTime{}, "null")

	// 本地 2026-03-03 17:38:06（Asia/Shanghai）→ UTC 09:38:06
	assertJSON(t, UTCTime{FlexTime: mustParse(t, "2026-03-03 17:38:06")}, `"2026-03-03T09:38:06.000000Z"`)

	minute := LocalMinuteTime{FlexTime: mustParse(t, "2026-12-25 22:20:18")}
	assertJSON(t, minute, `"2026-12-25 22:20"`)
	assertJSON(t, LocalMinuteTime{}, "null")
	// UTC 时刻转换到本地时区输出
	assertJSON(t, LocalMinuteTime{FlexTime: FlexTime{Time: utcInstant, Valid: true}}, `"2025-01-01 00:00"`)

	raw := RawTime{}
	if err := raw.Scan("2026-10-17 03:00:01"); err != nil {
		t.Fatal(err)
	}
	assertJSON(t, raw, `"2026-10-17 03:00:01"`)
	assertJSON(t, RawTime{Null: true}, "null")
	if got := (RawTime{Null: true}).String(); got != "" {
		t.Errorf("null RawTime.String() = %q", got)
	}

	// UnixTime.UnmarshalJSON 兼容整数、字符串与 null
	var parsed UnixTime
	if err := json.Unmarshal([]byte("1735660800"), &parsed); err != nil || parsed.Time.Unix() != 1735660800 {
		t.Errorf("UnixTime 反序列化整数失败: %v %+v", err, parsed)
	}
	if err := json.Unmarshal([]byte(`"2026-03-03 17:37:00"`), &parsed); err != nil || !parsed.Valid {
		t.Errorf("UnixTime 反序列化字符串失败: %v %+v", err, parsed)
	}
	if err := json.Unmarshal([]byte("null"), &parsed); err != nil || parsed.Valid {
		t.Errorf("UnixTime 反序列化 null 失败: %v %+v", err, parsed)
	}

	// FlexTime.Value 写回本地 Y-m-d H:i:s
	v, err := (FlexTime{Time: utcInstant, Valid: true}).Value()
	if err != nil || v != "2025-01-01 00:00:00" {
		t.Errorf("FlexTime.Value() = %v, %v; want 2025-01-01 00:00:00", v, err)
	}
	if v, err := (FlexTime{}).Value(); err != nil || v != nil {
		t.Errorf("无效 FlexTime.Value() = %v, %v; want nil, nil", v, err)
	}
}
