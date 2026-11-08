package diagnostics

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/zightch/frp/frps/internal/api/httpx"
	"github.com/zightch/frp/frps/internal/diagnostics"
)

const basePath = "/api/v1/diagnostics"

type Handler struct {
	service        *diagnostics.Service
	requireSession func(http.ResponseWriter, *http.Request) bool
}

func NewHandler(service *diagnostics.Service, requireSession func(http.ResponseWriter, *http.Request) bool) *Handler {
	return &Handler{service: service, requireSession: requireSession}
}

func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc(basePath+"/", h.handle)
}

func (h *Handler) handle(writer http.ResponseWriter, request *http.Request) {
	if h == nil || h.service == nil {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusServiceUnavailable, Message: "diagnostics service is unavailable"})
		return
	}
	if h.requireSession != nil && !h.requireSession(writer, request) {
		return
	}

	relative := strings.Trim(strings.TrimPrefix(request.URL.Path, basePath), "/")
	parts := strings.Split(relative, "/")
	if relative == "" {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"})
		return
	}

	switch parts[0] {
	case "system":
		h.handleSystem(writer, request, parts)
	case "groups":
		h.handleGroups(writer, request, parts)
	case "connections":
		h.handleConnection(writer, request, parts)
	case "captures":
		h.handleCaptures(writer, request, parts)
	default:
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"})
	}
}

func (h *Handler) handleSystem(writer http.ResponseWriter, request *http.Request, parts []string) {
	if len(parts) != 1 {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"})
		return
	}
	if request.Method != http.MethodGet {
		httpx.WriteMethodNotAllowed(writer)
		return
	}
	httpx.WriteJSON(writer, http.StatusOK, newSystemView(h.service.SystemView()))
}

func (h *Handler) handleGroups(writer http.ResponseWriter, request *http.Request, parts []string) {
	if len(parts) == 1 {
		if request.Method != http.MethodGet {
			httpx.WriteMethodNotAllowed(writer)
			return
		}
		items, err := h.service.Groups(request.Context())
		if err != nil {
			httpx.WriteError(writer, err)
			return
		}
		views := make([]groupView, 0, len(items))
		for _, item := range items {
			views = append(views, newGroupView(item))
		}
		httpx.WriteJSON(writer, http.StatusOK, map[string]any{"items": views})
		return
	}

	if len(parts) != 3 || parts[2] != "connections" {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"})
		return
	}
	if request.Method != http.MethodGet {
		httpx.WriteMethodNotAllowed(writer)
		return
	}

	groupID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || groupID <= 0 {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusBadRequest, Message: "group id is invalid"})
		return
	}
	view, err := h.service.Connections(request.Context(), groupID)
	if err != nil {
		httpx.WriteError(writer, err)
		return
	}
	httpx.WriteJSON(writer, http.StatusOK, newGroupConnectionsView(view))
}

func (h *Handler) handleConnection(writer http.ResponseWriter, request *http.Request, parts []string) {
	if len(parts) != 3 {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"})
		return
	}

	groupID, kind, connectionID, err := diagnostics.ParseConnectionKey(parts[1])
	if err != nil {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusBadRequest, Message: err.Error()})
		return
	}

	switch parts[2] {
	case "close":
		if request.Method != http.MethodPost {
			httpx.WriteMethodNotAllowed(writer)
			return
		}
		if err := h.service.CloseConnection(groupID, kind, connectionID); err != nil {
			httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: err.Error()})
			return
		}
		httpx.WriteJSON(writer, http.StatusOK, map[string]any{"closed": true})
	case "captures":
		if request.Method != http.MethodPost {
			httpx.WriteMethodNotAllowed(writer)
			return
		}
		record, err := h.service.StartCapture(request.Context(), groupID, kind, connectionID)
		if err != nil {
			httpx.WriteError(writer, &httpx.Error{Status: http.StatusConflict, Message: err.Error()})
			return
		}
		httpx.WriteJSON(writer, http.StatusCreated, map[string]any{"item": newCaptureView(record)})
	default:
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"})
	}
}

func (h *Handler) handleCaptures(writer http.ResponseWriter, request *http.Request, parts []string) {
	if len(parts) == 1 {
		if request.Method != http.MethodGet {
			httpx.WriteMethodNotAllowed(writer)
			return
		}
		records, err := h.service.Captures(request.Context())
		if err != nil {
			httpx.WriteError(writer, err)
			return
		}
		views := make([]captureView, 0, len(records))
		for _, record := range records {
			views = append(views, newCaptureView(record))
		}
		httpx.WriteJSON(writer, http.StatusOK, map[string]any{"items": views})
		return
	}

	captureID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || captureID <= 0 {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusBadRequest, Message: "capture id is invalid"})
		return
	}

	if len(parts) == 2 {
		switch request.Method {
		case http.MethodDelete:
			if err := h.service.DeleteCapture(request.Context(), captureID); err != nil {
				httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: err.Error()})
				return
			}
			httpx.WriteJSON(writer, http.StatusOK, map[string]any{"deleted": true})
		default:
			httpx.WriteMethodNotAllowed(writer)
		}
		return
	}

	if len(parts) != 3 {
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"})
		return
	}

	switch parts[2] {
	case "stop":
		if request.Method != http.MethodPost {
			httpx.WriteMethodNotAllowed(writer)
			return
		}
		record, err := h.service.StopCapture(request.Context(), captureID)
		if err != nil {
			httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: err.Error()})
			return
		}
		httpx.WriteJSON(writer, http.StatusOK, map[string]any{"item": newCaptureView(record)})
	case "download":
		if request.Method != http.MethodGet {
			httpx.WriteMethodNotAllowed(writer)
			return
		}
		record, file, err := h.service.OpenCapture(request.Context(), captureID)
		if err != nil {
			httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: err.Error()})
			return
		}
		defer file.Close()

		info, err := file.Stat()
		if err != nil {
			httpx.WriteError(writer, err)
			return
		}
		writer.Header().Set("Content-Type", "application/gzip")
		writer.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", record.FileName))
		http.ServeContent(writer, request, record.FileName, info.ModTime(), file)
	default:
		httpx.WriteError(writer, &httpx.Error{Status: http.StatusNotFound, Message: "resource not found"})
	}
}
