package runtime

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

type fakeProjectionSession struct {
	id uint64
}

func (s fakeProjectionSession) SessionID() uint64 { return s.id }

func TestScopedRuntimeLoggerAddsSessionAndGroupFields(t *testing.T) {
	var buffer bytes.Buffer
	base := slog.New(slog.NewJSONHandler(&buffer, nil))

	logger := ScopedRuntimeLogger(base, fakeProjectionSession{id: 42}, GroupRuntime{ID: 7, Name: "group-a"})
	if logger == nil {
		t.Fatal("slog 基础日志器应返回作用域日志器")
	}
	logger.Info("hello")

	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buffer.Bytes()), &record); err != nil {
		t.Fatalf("解析日志 JSON 失败: %v, 原始内容 %q", err, buffer.String())
	}
	if record["msg"] != "hello" {
		t.Fatalf("日志消息错误: %#v", record)
	}
	if record["session_id"] != float64(42) {
		t.Fatalf("session_id 字段错误: %#v", record)
	}
	if record["group_id"] != float64(7) {
		t.Fatalf("group_id 字段错误: %#v", record)
	}
	if record["group_name"] != "group-a" {
		t.Fatalf("group_name 字段错误: %#v", record)
	}
}

func TestScopedRuntimeLoggerReturnsNilWithoutUsableInputs(t *testing.T) {
	base := slog.New(slog.NewTextHandler(&strings.Builder{}, nil))

	if got := ScopedRuntimeLogger(nil, fakeProjectionSession{id: 1}, GroupRuntime{ID: 1}); got != nil {
		t.Fatalf("nil 基础日志器应返回 nil, 实际 %#v", got)
	}
	if got := ScopedRuntimeLogger(base, nil, GroupRuntime{ID: 1}); got != nil {
		t.Fatalf("nil 会话应返回 nil, 实际 %#v", got)
	}
	if got := ScopedRuntimeLogger(&recordingLogger{}, fakeProjectionSession{id: 1}, GroupRuntime{ID: 1}); got != nil {
		t.Fatalf("非 slog 日志器应返回 nil, 实际 %#v", got)
	}
}
