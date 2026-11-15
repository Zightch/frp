package client

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"testing"
)

// 补池失败是软错误：会话还在，池子自己退避重试。正常运行时它不能占日志，
// 只有 --debug 打开 Debug 级别后才输出阶段和池子状态。
func TestWorkPoolFailureLogsOnlyAtDebug(t *testing.T) {
	var buffer bytes.Buffer
	client := New(testConfig(), slog.New(slog.NewTextHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelInfo})), "test-client")

	client.noteWorkPoolFailure(nil, newWorkPoolHealth(), "serve", io.EOF)
	if buffer.Len() != 0 {
		t.Fatalf("expected no log at info level, got %q", buffer.String())
	}

	client.logger = slog.New(slog.NewTextHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client.noteWorkPoolFailure(nil, newWorkPoolHealth(), "serve", io.EOF)
	output := buffer.String()
	if !strings.Contains(output, "补池失败") || !strings.Contains(output, "阶段=serve") {
		t.Fatalf("expected debug detail with failure stage, got %q", output)
	}
}
