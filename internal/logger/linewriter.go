package logger

import (
	"bytes"
	"io"
	"sync"
)

// lineWriter 将写入的字节按行拆分为日志条目（每条调用 log.Info），
// 供 CLI 命令在 Web 维护工具箱/后台任务中把标准输出实时写入环形缓冲与 SSE。
type lineWriter struct {
	log    *Logger
	prefix string
	mu     sync.Mutex
	buf    bytes.Buffer
}

// LineWriter 返回按行写入 Logger 的 io.Writer：以 \n 分隔，非空行以 prefix 前缀记为 Info。
// 末尾未带换行的残留内容在下一次写入包含换行时或 Close 时落盘；调用方可忽略 Close。
func (l *Logger) LineWriter(prefix string) io.Writer {
	if l == nil {
		return io.Discard
	}
	return &lineWriter{log: l, prefix: prefix}
}

func (w *lineWriter) Write(p []byte) (int, error) {
	if w == nil || w.log == nil {
		return len(p), nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	for {
		line, err := w.buf.ReadString('\n')
		if err != nil {
			// 没有完整换行：把已读内容写回缓冲。
			if line != "" {
				rest := append([]byte(line), w.buf.Bytes()...)
				w.buf.Reset()
				w.buf.Write(rest)
			}
			break
		}
		w.emit(line[:len(line)-1])
	}
	return len(p), nil
}

func (w *lineWriter) emit(line string) {
	line = trimLine(line)
	if line == "" {
		return
	}
	w.log.Info(w.prefix + line)
}

func trimLine(s string) string {
	// 去掉行尾 CR。
	if n := len(s); n > 0 && s[n-1] == '\r' {
		s = s[:n-1]
	}
	return s
}

// Flush 输出尚未以换行结尾的残留内容（可重复调用）。
func (w *lineWriter) Flush() {
	if w == nil || w.log == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if rest := w.buf.String(); rest != "" {
		w.emit(rest)
		w.buf.Reset()
	}
}
