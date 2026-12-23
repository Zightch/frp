package settings

import (
	"net/http"

	"github.com/zightch/frp/frps/internal/api/httpx"
	"github.com/zightch/frp/frps/internal/settings/udplimits"
)

const UDPLimitsPath = "/api/v1/settings/udp-sessions"

type udpLimitsView struct {
	MaxUDPSessions uint32 `json:"max_udp_sessions"`
	DefaultGlobal  uint32 `json:"default_global"`
	DefaultTunnel  uint32 `json:"default_tunnel"`
}

func RegisterUDPLimits(mux *http.ServeMux, service *udplimits.Service, guard httpx.SessionGuard) {
	mux.HandleFunc(UDPLimitsPath, func(w http.ResponseWriter, r *http.Request) {
		if !guard(w, r) {
			return
		}
		if service == nil {
			httpx.WriteError(w, &httpx.Error{Status: http.StatusServiceUnavailable, Message: "UDP session settings are unavailable"})
			return
		}
		switch r.Method {
		case http.MethodGet:
		case http.MethodPut:
			var payload struct {
				MaxUDPSessions uint32 `json:"max_udp_sessions"`
			}
			if err := httpx.DecodeJSONBody(r, &payload); err != nil {
				httpx.WriteError(w, err)
				return
			}
			if err := service.Update(r.Context(), payload.MaxUDPSessions); err != nil {
				if err == udplimits.ErrInvalid {
					err = &httpx.Error{Status: 400, Message: err.Error()}
				}
				httpx.WriteError(w, err)
				return
			}
		default:
			httpx.WriteMethodNotAllowed(w)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, udpLimitsView{MaxUDPSessions: service.Current(), DefaultGlobal: udplimits.DefaultGlobal, DefaultTunnel: udplimits.DefaultTunnel})
	})
}
