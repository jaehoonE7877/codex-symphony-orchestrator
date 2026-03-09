package observability

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Logger prints operator-facing structured log lines.
type Logger struct {
	mu  sync.Mutex
	out io.Writer
}

func NewLogger(out io.Writer) *Logger {
	if out == nil {
		out = os.Stderr
	}
	return &Logger{out: out}
}

func (l *Logger) Info(message string, kv ...any) {
	l.log("INFO", message, kv...)
}

func (l *Logger) Warn(message string, kv ...any) {
	l.log("WARN", message, kv...)
}

func (l *Logger) Error(message string, kv ...any) {
	l.log("ERROR", message, kv...)
}

func (l *Logger) log(level, message string, kv ...any) {
	if l == nil {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	parts := []string{
		"time=" + time.Now().UTC().Format(time.RFC3339),
		"level=" + level,
		"msg=" + quoteKV(message),
	}

	for i := 0; i+1 < len(kv); i += 2 {
		key := strings.TrimSpace(fmt.Sprint(kv[i]))
		if key == "" {
			key = "field"
		}
		parts = append(parts, key+"="+quoteKV(kv[i+1]))
	}

	if len(kv)%2 == 1 {
		parts = append(parts, "extra="+quoteKV(kv[len(kv)-1]))
	}

	fmt.Fprintln(l.out, strings.Join(parts, " "))
}

func quoteKV(v any) string {
	switch value := v.(type) {
	case string:
		return strconv.Quote(value)
	case fmt.Stringer:
		return strconv.Quote(value.String())
	case error:
		return strconv.Quote(value.Error())
	case bool:
		if value {
			return "true"
		}
		return "false"
	default:
		return strconv.Quote(fmt.Sprint(v))
	}
}
