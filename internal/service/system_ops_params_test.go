package service

import (
	"encoding/json"
	"testing"
)

// TestMaintenanceStringParamNumberFormat 回归：JSON 数字 124416686 曾被 fmt %v 格式化成
// "1.24416686e+08"，导致 --fav 非法（CLI 解析失败）。整数值必须还原为十进制整数。
func TestMaintenanceStringParamNumberFormat(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
	}{
		{"string", "124416686", "124416686"},
		{"json-number-int", json.Number("124416686"), "124416686"},
		{"json-number-sci", json.Number("1.24416686e+08"), "1.24416686e+08"},
		{"float-int", float64(124416686), "124416686"},
		{"float-pressure", float64(953972086), "953972086"},
		{"float-zero", float64(0), "0"},
		{"float-fraction", float64(1.5), "1.5"},
		{"float32-int", float32(100), "100"},
		{"int", int(7), "7"},
		{"int64", int64(8), "8"},
		{"bool", true, "true"},
		{"missing", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := maintenanceStringParam(map[string]any{"v": tc.in}, "v"); got != tc.want {
				t.Fatalf("maintenanceStringParam(%#v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	if got := maintenanceStringParam(map[string]any{}, "favId"); got != "" {
		t.Fatalf("缺键应返回空串，得到 %q", got)
	}
}

func TestMaintenanceBoolParamVariants(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want bool
	}{
		{"bool-true", true, true},
		{"bool-false", false, false},
		{"float-1", float64(1), true},
		{"float-0", float64(0), false},
		{"json-number-1", json.Number("1"), true},
		{"json-number-0", json.Number("0"), false},
		{"json-number-fraction", json.Number("0.5"), true},
		{"json-number-invalid", json.Number("abc"), false},
		{"int-1", int(1), true},
		{"int64-0", int64(0), false},
		{"string-true", "true", true},
		{"string-on", "ON", true},
		{"string-1", "1", true},
		{"string-0", "0", false},
		{"string-false", "false", false},
		{"string-empty", "", false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := maintenanceBoolParam(map[string]any{"v": tc.in}, "v"); got != tc.want {
				t.Fatalf("maintenanceBoolParam(%#v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestMaintenanceIntParamVariants(t *testing.T) {
	cases := []struct {
		name string
		in   any
		def  int64
		want int64
	}{
		{"float", float64(200), 0, 200},
		{"json-number", json.Number("50"), 0, 50},
		{"json-number-sci", json.Number("1.24416686e+08"), 0, 124416686},
		{"json-number-invalid", json.Number("abc"), 7, 0},
		{"int", int(3), 0, 3},
		{"int64", int64(4), 0, 4},
		{"string-int", "12", 0, 12},
		{"string-leading", "12abc", 0, 12},
		{"string-invalid", "abc", 9, 0},
		{"missing", nil, 9, 9},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]any{}
			if tc.in != nil {
				params["v"] = tc.in
			}
			if got := maintenanceIntParam(params, "v", tc.def); got != tc.want {
				t.Fatalf("maintenanceIntParam(%#v, def=%d) = %d, want %d", tc.in, tc.def, got, tc.want)
			}
		})
	}
}
