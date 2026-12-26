package api

import (
	"net/http"
	"os"
	"strings"
)

// settingReadOnlyEnabled 复刻 config('services.bilibili.setting_read_only') = (bool) env('BILIBILI_SETTING_READ_ONLY')。
func settingReadOnlyEnabled() bool {
	v, ok := os.LookupEnv("BILIBILI_SETTING_READ_ONLY")
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "(false)", "null", "empty":
		return false
	default:
		return true
	}
}

// writeServerError 写出 Laravel 通用 500 JSON：{"message":"Server Error"}。
func writeServerError(w http.ResponseWriter) {
	_ = WriteJSON(w, http.StatusInternalServerError, map[string]string{"message": "Server Error"})
}
