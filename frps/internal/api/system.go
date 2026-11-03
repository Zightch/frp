package api

import (
	"net/http"
	"os"
	"time"

	"github.com/zightch/frp/frps/internal/api/httpx"
)

func (s *Server) handleSystemInfo(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		httpx.WriteMethodNotAllowed(writer)
		return
	}
	if !s.requireManagementSession(writer, request) {
		return
	}

	httpx.WriteJSON(writer, http.StatusOK, map[string]any{
		"pid":            os.Getpid(),
		"version":        s.version,
		"started_at":     s.startedAt.Format(time.RFC3339),
		"uptime_seconds": int(time.Since(s.startedAt).Seconds()),
	})
}
