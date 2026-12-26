package media

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestDanmakuDedupeKey(t *testing.T) {
	if got := DanmakuDedupeKey(DanmakuItem{ID: int64(42), Content: "x"}); got != "i:42" {
		t.Errorf("numeric id key = %q", got)
	}
	if got := DanmakuDedupeKey(DanmakuItem{ID: "abc", Content: "x"}); got != "i:abc" {
		t.Errorf("string id key = %q", got)
	}
	sum := md5.Sum([]byte("hello|1500|1"))
	want := "s:" + hex.EncodeToString(sum[:])
	if got := DanmakuDedupeKey(DanmakuItem{Progress: 1500, Mode: 1, Content: "hello"}); got != want {
		t.Errorf("content key = %q, want %q", got, want)
	}
	// 空字符串 id 视为缺失，退回落 content 指纹
	if got := DanmakuDedupeKey(DanmakuItem{ID: "", Progress: 1500, Mode: 1, Content: "hello"}); got != want {
		t.Errorf("empty string id key = %q, want %q", got, want)
	}
}

func TestNormalizeDanmakuItem(t *testing.T) {
	it := NormalizeDanmakuItem(DanmakuItem{Content: string([]byte{0xff, 'a'})})
	if it.Mode != DanmakuDefaultMode || it.Color != DanmakuDefaultColor {
		t.Errorf("defaults missing: %+v", it)
	}
	if it.ID != nil {
		t.Errorf("nil id should stay nil, got %#v", it.ID)
	}
	if it.Content != "\uFFFDa" {
		t.Errorf("invalid UTF-8 scrub = %q, want %q", it.Content, "\uFFFDa")
	}
	if got := NormalizeDanmakuItem(DanmakuItem{ID: ""}); got.ID != nil {
		t.Errorf("empty string id should normalize to nil, got %#v", got.ID)
	}
}

func TestParseDanmakuMapDefaults(t *testing.T) {
	it := ParseDanmakuMap(map[string]any{
		"id":       float64(9001),
		"progress": "1250",
		"content":  "弹幕",
	})
	if it.ID != int64(9001) {
		t.Errorf("id = %#v, want int64(9001)", it.ID)
	}
	if it.Progress != 1250 || it.Mode != 1 || it.Color != 16777215 || it.Content != "弹幕" {
		t.Errorf("parsed item = %+v", it)
	}
	explicit := ParseDanmakuMap(map[string]any{"id": float64(1), "progress": float64(10), "mode": float64(5), "color": float64(255), "content": "x"})
	if explicit.Mode != 5 || explicit.Color != 255 {
		t.Errorf("explicit values lost: %+v", explicit)
	}
}

func TestDedupeDanmakuItemsLaterWinsKeepsFirstPosition(t *testing.T) {
	items := []DanmakuItem{
		{ID: int64(1), Content: "first", Progress: 1},
		{ID: int64(2), Content: "second", Progress: 2},
		{ID: int64(1), Content: "updated", Progress: 3},
		{Progress: 100, Mode: 1, Color: 10, Content: "same"},
		{Progress: 100, Mode: 1, Color: 20, Content: "same"},
	}
	got := DedupeDanmakuItems(items)
	if len(got) != 3 {
		t.Fatalf("deduped len = %d, want 3: %+v", len(got), got)
	}
	if got[0].ID != int64(1) || got[0].Content != "updated" || got[0].Progress != 3 {
		t.Errorf("first item = %+v, want updated content at original position", got[0])
	}
	if got[1].ID != int64(2) {
		t.Errorf("second item = %+v", got[1])
	}
	if got[2].Content != "same" || got[2].Color != 20 {
		t.Errorf("content-keyed item = %+v, want later color 20", got[2])
	}
	empty := DedupeDanmakuItems(nil)
	if empty == nil || len(empty) != 0 {
		t.Errorf("dedupe(nil) should be non-nil empty slice, got %#v", empty)
	}
}

func TestEncodeDecodeDanmakuPayload(t *testing.T) {
	items := []DanmakuItem{
		{ID: int64(7), Progress: 1000, Mode: 1, Color: 16777215, Content: "<a>&b/c"},
	}
	payload, err := encodeDanmakuJSON(items)
	if err != nil {
		t.Fatalf("encode err = %v", err)
	}
	text := string(payload)
	if strings.Contains(text, `\u003c`) || strings.Contains(text, `\/`) {
		t.Errorf("JSON should not escape HTML/slashes: %s", text)
	}
	if !strings.Contains(text, "<a>&b/c") {
		t.Errorf("content altered: %s", text)
	}

	// 固定 5 键校验
	var raw []map[string]any
	if err := json.Unmarshal(payload, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(raw) != 1 || len(raw[0]) != 5 {
		t.Fatalf("unexpected keys: %+v", raw)
	}
	for _, key := range []string{"id", "progress", "mode", "color", "content"} {
		if _, ok := raw[0][key]; !ok {
			t.Errorf("missing key %q", key)
		}
	}

	// nil 切片编码为 []
	emptyPayload, err := encodeDanmakuJSON(nil)
	if err != nil || string(emptyPayload) != "[]" {
		t.Errorf("empty encode = %q, err=%v", string(emptyPayload), err)
	}

	// 顶层对象时按值解析；非对象元素被跳过
	objectPayload := []byte(`{"k1":{"id":1,"progress":10,"content":"a"},"k2":"bad","k3":{"progress":20,"mode":5,"color":255,"content":"b"}}`)
	decoded, ok := decodeDanmakuPayload(objectPayload)
	if !ok || len(decoded) != 2 {
		t.Fatalf("object payload decode = (%+v,%v)", decoded, ok)
	}
	if decoded[1].Mode != 5 || decoded[1].Color != 255 || decoded[1].ID != nil {
		t.Errorf("decoded second = %+v", decoded[1])
	}

	if _, ok := decodeDanmakuPayload([]byte("")); ok {
		t.Error("empty payload must be corrupt")
	}
	if _, ok := decodeDanmakuPayload([]byte("not json")); ok {
		t.Error("garbage payload must be corrupt")
	}
}
