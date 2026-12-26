package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p4ccu/bili-bak/internal/config"
)

func TestGateAPIKeyOnlyAllowsCookieAPI(t *testing.T) {
	root, _ := newStorageFixture(t)
	keyFile := filepath.Join(t.TempDir(), "api-key.txt")
	const key = "k-1234567890abcdef"
	if err := os.WriteFile(keyFile, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	apiStub := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = WriteJSON(w, http.StatusOK, map[string]string{"path": r.URL.Path})
	})
	cfg := &config.Config{
		AppKey: "test-key", SSOEnabled: true, SSOClientID: "cid", SSOBasePath: "/mybili",
		APIKeyFile: keyFile, StoragePublicPath: root,
	}
	r := NewRouter(RouterDeps{Cfg: cfg, APIHandler: apiStub})

	expectStub := func(name string, rec *httptest.ResponseRecorder, wantPath string) {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Errorf("%s 状态码 = %d, want 200", name, rec.Code)
			return
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["path"] != wantPath {
			t.Errorf("%s body = %s, want path=%q", name, rec.Body.String(), wantPath)
		}
	}

	// 1) X-API-Key 头可用
	rec := doRequest(r, http.MethodGet, "/api/cookie/exist", func(req *http.Request) {
		req.Header.Set("X-API-Key", key)
	})
	expectStub("X-API-Key /api/cookie/exist", rec, "/api/cookie/exist")

	// 2) Authorization: Bearer 可用
	rec = doRequest(r, http.MethodGet, "/api/cookie/status", func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+key)
	})
	expectStub("Bearer /api/cookie/status", rec, "/api/cookie/status")

	// 3) query apikey 可用
	rec = doRequest(r, http.MethodGet, "/api/cookie/exist?apikey="+url.QueryEscape(key), nil)
	expectStub("query apikey", rec, "/api/cookie/exist")

	// 4) 表单 apikey 可用（api/cookie* 三个接口都接受 API Key）
	formBody := "apikey=" + url.QueryEscape(key)
	rec = doRequest(r, http.MethodPost, "/api/cookie/upload", func(req *http.Request) {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Body = io.NopCloser(strings.NewReader(formBody))
		req.ContentLength = int64(len(formBody))
	})
	expectStub("form apikey", rec, "/api/cookie/upload")

	// 5) 其它 API 即使携带有效 API Key 仍须票据 → 401
	rec = doRequest(r, http.MethodGet, "/api/videos", func(req *http.Request) {
		req.Header.Set("X-API-Key", key)
	})
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("API Key 访问 /api/videos = %d, want 401", rec.Code)
	}
	rec = doRequest(r, http.MethodGet, "/api/cookie/exist", func(req *http.Request) {
		req.Header.Set("X-API-Key", "wrong-key")
	})
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("错误 API Key = %d, want 401", rec.Code)
	}
	rec = doRequest(r, http.MethodGet, "/api/cookie/exist", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("无 API Key = %d, want 401", rec.Code)
	}
}
