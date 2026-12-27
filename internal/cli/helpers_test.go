package cli

import (
	"flag"
	"strings"
	"testing"
)

// TestParseInt64Loose 回归生产故障：
// --fav 非法: 非法整数: "1.24416686e+08"（JSON 数字经 float64 科学计数法字符串化）。
func TestParseInt64Loose(t *testing.T) {
	cases := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"124416686", 124416686, false},
		{"  124416686  ", 124416686, false},
		{"+42", 42, false},
		{"-42", -42, false},
		{"1.24416686e+08", 124416686, false},
		{"9.53972086E+08", 953972086, false},
		{"124416686.0", 124416686, false},
		{"0", 0, false},
		{"1.5", 0, true},    // 非整数不静默截断
		{"abc", 0, true},    // 非数字
		{"12abc", 0, true},  // 数字+尾巴
		{"", 0, true},       // 空串
		{"1e300", 0, true},  // 超出 float64 精确整数范围
		{"NaN", 0, true},    // 非有限值
		{"Inf", 0, true},    // 非有限值
		{"0x1f", 0, true},   // 十六进制不接受
		{"9.3e18", 0, true}, // 超出 2^53
	}
	for _, tc := range cases {
		got, err := parseInt64Loose(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseInt64Loose(%q) = %d, want error", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseInt64Loose(%q) 失败: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseInt64Loose(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseOptionalInt64(t *testing.T) {
	if got, err := parseOptionalInt64("  "); err != nil || got != 0 {
		t.Errorf("空串应返回 0（表示未指定）: got=%d err=%v", got, err)
	}
	if got, err := parseOptionalInt64("1.24416686e+08"); err != nil || got != 124416686 {
		t.Errorf("科学计数法整数: got=%d err=%v", got, err)
	}
	_, err := parseOptionalInt64("abc")
	if err == nil || !strings.Contains(err.Error(), `非法整数: "abc"`) {
		t.Errorf(`错误信息应保持「非法整数: "abc"」形态: %v`, err)
	}
}

func TestOptionalPositionalInt64(t *testing.T) {
	newFS := func(args ...string) *flag.FlagSet {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		_ = fs.Parse(args)
		return fs
	}

	if _, _, err := optionalPositionalInt64(newFS(), "video_id"); err != nil {
		t.Errorf("无位置参数不应报错: %v", err)
	}
	n, ok, err := optionalPositionalInt64(newFS("124416686"), "video_id")
	if err != nil || !ok || n != 124416686 {
		t.Errorf("正常位置参数: n=%d ok=%v err=%v", n, ok, err)
	}
	if n, ok, err := optionalPositionalInt64(newFS("1.24416686e+08"), "video_id"); err != nil || !ok || n != 124416686 {
		t.Errorf("科学计数法位置参数应可解析: n=%d ok=%v err=%v", n, ok, err)
	}
	if _, _, err := optionalPositionalInt64(newFS("0"), "video_id"); err == nil {
		t.Errorf("0 不是正整数，应报错")
	}
	if _, _, err := optionalPositionalInt64(newFS("abc"), "video_id"); err == nil {
		t.Errorf("非数字应报错")
	}
	if _, _, err := optionalPositionalInt64(newFS("1", "2"), "video_id"); err == nil {
		t.Errorf("多余位置参数应报错")
	}
}
