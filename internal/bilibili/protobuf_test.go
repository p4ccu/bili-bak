package bilibili

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protowire"
)

func appendVarintField(b []byte, num protowire.Number, v uint64) []byte {
	b = protowire.AppendTag(b, num, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func appendBytesField(b []byte, num protowire.Number, v []byte) []byte {
	b = protowire.AppendTag(b, num, protowire.BytesType)
	return protowire.AppendBytes(b, v)
}

func makeElem(id, progress uint64, mode, color uint64, content []byte, withMode, withColor bool) []byte {
	var e []byte
	e = appendVarintField(e, 1, id)
	e = appendVarintField(e, 2, progress)
	if withMode {
		e = appendVarintField(e, 3, mode)
	}
	if withColor {
		e = appendVarintField(e, 5, color)
	}
	e = appendVarintField(e, 4, 25) // fontsize（忽略）
	e = appendBytesField(e, 6, []byte("midhash"))
	e = appendBytesField(e, 7, content)
	e = appendVarintField(e, 8, 1700000000)
	e = appendVarintField(e, 9, 10)
	e = appendBytesField(e, 10, []byte("action"))
	return e
}

func makeSegReply(elems ...[]byte) []byte {
	var msg []byte
	for _, e := range elems {
		msg = appendBytesField(msg, 1, e)
	}
	// 外层未知字段：state(varint) 与未知 bytes/fixed32。
	msg = appendVarintField(msg, 2, 0)
	msg = appendBytesField(msg, 3, []byte("ai-flag"))
	msg = protowire.AppendTag(msg, 99, protowire.Fixed32Type)
	msg = protowire.AppendFixed32(msg, 12345)
	return msg
}

func TestParseDanmakuProtobufFullAndDefaults(t *testing.T) {
	full := makeElem(1234567890123, 1500, 4, 16711680, []byte("hello 世界"), true, true)
	defaults := makeElem(2, 0, 0, 0, []byte("default"), false, false)
	invalidUTF8 := makeElem(3, 2000, 1, 255, []byte{0xff, 'a', 0xc3, 0x28, 0xE4, 0xB8, 0xAD}, true, true)
	msg := makeSegReply(full, defaults, invalidUTF8)

	got, err := ParseDanmakuProtobuf(msg)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("len=%d", len(got))
	}
	if got[0] != (Danmaku{ID: 1234567890123, Progress: 1500, Mode: 4, Color: 16711680, Content: "hello 世界"}) {
		t.Fatalf("full=%+v", got[0])
	}
	if got[1].ID != 2 || got[1].Progress != 0 || got[1].Mode != 1 || got[1].Color != 16777215 || got[1].Content != "default" {
		t.Fatalf("defaults=%+v", got[1])
	}
	if got[2].Content != "\uFFFDa\uFFFD(中" {
		t.Fatalf("invalid UTF-8 content=%q", got[2].Content)
	}
	if !utf8.ValidString(got[2].Content) {
		t.Fatal("清洗后应为合法 UTF-8")
	}

	encoded, err := json.Marshal(got[0])
	if err != nil {
		t.Fatal(err)
	}
	const wantJSON = `{"id":1234567890123,"progress":1500,"mode":4,"color":16711680,"content":"hello 世界"}`
	if string(encoded) != wantJSON {
		t.Fatalf("JSON 字段不匹配:\n got=%s\nwant=%s", encoded, wantJSON)
	}
}

func TestParseDanmakuProtobufEmptyAndMalformed(t *testing.T) {
	out, err := ParseDanmakuProtobuf(nil)
	if err != nil || out == nil || len(out) != 0 {
		t.Fatalf("empty out=%#v err=%v", out, err)
	}
	// 外层 field 1 length-delimited 声明长度 5 但只有 1 字节。
	if _, err := ParseDanmakuProtobuf([]byte{0x0a, 0x05, 0x01}); err == nil {
		t.Fatal("截断消息应返回错误")
	}
	// 元素内非法 varint 截断。
	badElem := appendBytesField(nil, 1, []byte{0x08, 0x80})
	if _, err := ParseDanmakuProtobuf(badElem); err == nil {
		t.Fatal("元素截断 varint 应返回错误")
	}
}

func TestSanitizeUTF8(t *testing.T) {
	valid := "正常 emoji 😀 \uFFFD 文本"
	if got := SanitizeUTF8(valid); got != valid {
		t.Fatalf("合法 UTF-8 被改写: %q", got)
	}
	invalid := string([]byte{0xff, 0xfe, 'a', 0xE4, 0xB8}) // 两个非法字节 + a + 截断的中文
	got := SanitizeUTF8(invalid)
	if got != "\uFFFD\uFFFD"+"a"+"\uFFFD\uFFFD" {
		t.Fatalf("SanitizeUTF8=%q", got)
	}
	if strings.Count(got, "a") != 1 {
		t.Fatalf("字符丢失: %q", got)
	}
}
