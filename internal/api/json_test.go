package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type subPayload struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

func TestDecodeJSONBodyToleratesAnyContentType(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        string
		wantType    string
	}{
		{"application-json", "application/json", `{"type":"up","url":"https://example.com"}`, "up"},
		{"text-plain", "text/plain;charset=UTF-8", `{"type":"fav","url":"https://example.com/fav"}`, "fav"},
		{"no-content-type", "", `{"type":"series","url":"https://example.com/s"}`, "series"},
		{"utf8-bom", "text/plain", "\xEF\xBB\xBF" + `{"type":"seasons","url":"https://example.com/x"}`, "seasons"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/subscription", strings.NewReader(tc.body))
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			} else {
				req.Header.Del("Content-Type")
			}
			var dst subPayload
			if err := DecodeJSONBody(req, &dst); err != nil {
				t.Fatalf("DecodeJSONBody 失败: %v", err)
			}
			if dst.Type != tc.wantType || dst.URL == "" {
				t.Errorf("解析结果 = %+v", dst)
			}
		})
	}
}

func TestDecodeJSONBodyEmptyAndInvalid(t *testing.T) {
	var dst subPayload

	// 空体/空白/BOM-only 视为无 body（如 update-danmaku 无 body）
	for _, body := range []string{"", "   \n\t ", "\xEF\xBB\xBF"} {
		req := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(body))
		if err := DecodeJSONBody(req, &dst); err != nil {
			t.Errorf("空 body %q 应无错误: %v", body, err)
		}
		if dst.Type != "" {
			t.Errorf("空 body 不应修改 dst: %+v", dst)
		}
	}
	if err := DecodeJSONBody(nil, &dst); err != nil {
		t.Errorf("nil request 应无错误: %v", err)
	}

	// 非法 JSON
	for _, body := range []string{"{bad", `{"type":"up"}{"x":1}`, `[1,2]`} {
		req := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(body))
		err := DecodeJSONBody(req, &subPayload{})
		if err == nil {
			t.Errorf("非法 body %q 应返回错误", body)
			continue
		}
		if !errors.Is(err, ErrInvalidJSON) {
			t.Errorf("错误应包装 ErrInvalidJSON: %v", err)
		}
	}

	// dst 为 nil 且 body 非空：容错直接返回 nil
	req := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(`{"a":1}`))
	if err := DecodeJSONBody(req, nil); err != nil {
		t.Errorf("dst=nil 应容错: %v", err)
	}
}

func TestWriteJSONNoHTMLEscapeAndNoTrailingNewline(t *testing.T) {
	rec := httptest.NewRecorder()
	payload := map[string]string{"message": "<script>&中文/路径"}

	if err := WriteJSON(rec, http.StatusUnprocessableEntity, payload); err != nil {
		t.Fatalf("WriteJSON 失败: %v", err)
	}
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want 422", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	body := rec.Body.String()
	// 禁用 HTML 转义：不得出现 \u003c/\u003e/\u0026
	for _, escaped := range []string{`\u003c`, `\u003e`, `\u0026`} {
		if strings.Contains(body, escaped) {
			t.Errorf("WriteJSON 不应 HTML 转义 %s: %s", escaped, body)
		}
	}
	if !strings.Contains(body, "<script>&中文/路径") {
		t.Errorf("body 未保持 UTF-8 原样: %s", body)
	}
	if strings.HasSuffix(body, "\n") {
		t.Errorf("WriteJSON 不应追加尾部换行: %q", body)
	}
	var back map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &back); err != nil || back["message"] != payload["message"] {
		t.Errorf("响应不是合法 JSON: %v %v", err, back)
	}
}
