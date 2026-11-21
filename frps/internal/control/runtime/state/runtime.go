package state

import (
	"net"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
)

func (s *ConcreteSessionState) HasRuntimeListenersLocked() bool {
	for _, listeners := range s.Runtime.Listeners.TCP {
		if len(listeners) > 0 {
			return true
		}
	}
	for _, listeners := range s.Runtime.Listeners.UDP {
		if len(listeners) > 0 {
			return true
		}
	}
	return false
}

func (s *ConcreteSessionState) ResetRuntimeGenerationIfIdle() {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	if s.HasRuntimeListenersLocked() {
		return
	}
	s.Runtime.Listeners.Started = false
	s.Runtime.Generation = 0
	s.Runtime.AttachedConfigVersion = 0
}

func (s *ConcreteSessionState) AttachTunnelListeners(configVersion uint64, tunnelID uint32, tcpListeners []net.Listener, udpListeners []controlbind.UDPListener) (bool, bool) {
	s.ControlMu.Lock()
	desiredVersion := s.desiredGroupLocked().Snapshot.Version
	if desiredVersion == 0 {
		desiredVersion = s.currentGroupLocked().Snapshot.Version
	}
	s.ControlMu.Unlock()

	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	if s.Runtime.Frozen {
		return false, false
	}
	if desiredVersion != 0 && desiredVersion != configVersion {
		return false, false
	}
	if s.Runtime.Generation != 0 && s.Runtime.Generation != configVersion {
		return false, false
	}
	if len(s.Runtime.Listeners.TCP[tunnelID]) > 0 || len(s.Runtime.Listeners.UDP[tunnelID]) > 0 {
		return false, false
	}

	if len(tcpListeners) > 0 {
		s.Runtime.Listeners.TCP[tunnelID] = append(s.Runtime.Listeners.TCP[tunnelID], tcpListeners...)
	}
	if len(udpListeners) > 0 {
		s.Runtime.Listeners.UDP[tunnelID] = append(s.Runtime.Listeners.UDP[tunnelID], udpListeners...)
	}

	if s.HasRuntimeListenersLocked() {
		s.Runtime.Listeners.Started = true
		s.Runtime.Generation = configVersion
		s.Runtime.AttachedConfigVersion = configVersion
	} else {
		s.Runtime.Listeners.Started = false
		s.Runtime.Generation = 0
		s.Runtime.AttachedConfigVersion = 0
	}

	startUDPCleanup := len(udpListeners) > 0 && !s.Runtime.UDP.CleanupStarted
	if startUDPCleanup {
		s.Runtime.UDP.CleanupStarted = true
	}
	return startUDPCleanup, true
}

func (s *ConcreteSessionState) AddPublicStream(streamID uint32, stream *Stream, configVersion uint64) bool {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	if s.Runtime.Frozen || !s.Runtime.Listeners.Started || s.Runtime.Generation != configVersion {
		return false
	}
	s.Runtime.Streams[streamID] = stream
	return true
}

func (s *ConcreteSessionState) CanServeRuntimeIO(configVersion uint64) bool {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	return !s.Runtime.Frozen && s.Runtime.Listeners.Started && s.Runtime.Generation == configVersion
}

func (s *ConcreteSessionState) LockRuntimeIOWrite(configVersion uint64) bool {
	s.WriteMu.Lock()
	s.RuntimeIOMu.RLock()
	if !s.CanServeRuntimeIO(configVersion) {
		s.RuntimeIOMu.RUnlock()
		s.WriteMu.Unlock()
		return false
	}
	return true
}

func (s *ConcreteSessionState) UnlockRuntimeIOWrite() {
	s.RuntimeIOMu.RUnlock()
	s.WriteMu.Unlock()
}

func (s *ConcreteSessionState) PublicStream(streamID uint32) *Stream {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	return s.Runtime.Streams[streamID]
}

func (s *ConcreteSessionState) ClosePublicStream(streamID uint32) bool {
	s.RuntimeMu.Lock()
	stream, ok := s.Runtime.Streams[streamID]
	if ok {
		delete(s.Runtime.Streams, streamID)
	}
	s.RuntimeMu.Unlock()
	if !ok {
		return false
	}

	stream.SignalReady(net.ErrClosed)
	stream.Close()
	return true
}

func (s *ConcreteSessionState) FreezeTunnelRuntime() ([]net.Listener, []controlbind.UDPListener, map[uint32]*Stream, []*UDPSession) {
	s.RuntimeIOMu.Lock()
	defer s.RuntimeIOMu.Unlock()
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()

	s.Runtime.Frozen = true
	s.Runtime.Listeners.Started = false
	s.Runtime.Generation = 0
	s.Runtime.AttachedConfigVersion = 0

	listeners := make([]net.Listener, 0, len(s.Runtime.Listeners.TCP))
	for tunnelID, tunnelListeners := range s.Runtime.Listeners.TCP {
		delete(s.Runtime.Listeners.TCP, tunnelID)
		listeners = append(listeners, tunnelListeners...)
	}
	udpListeners := make([]controlbind.UDPListener, 0, len(s.Runtime.Listeners.UDP))
	for tunnelID, tunnelListeners := range s.Runtime.Listeners.UDP {
		delete(s.Runtime.Listeners.UDP, tunnelID)
		udpListeners = append(udpListeners, tunnelListeners...)
	}
	streams := make(map[uint32]*Stream, len(s.Runtime.Streams))
	for streamID, stream := range s.Runtime.Streams {
		delete(s.Runtime.Streams, streamID)
		streams[streamID] = stream
	}
	udpSessions := make([]*UDPSession, 0, len(s.Runtime.UDP.Sessions))
	for sessionID, udpSession := range s.Runtime.UDP.Sessions {
		delete(s.Runtime.UDP.Sessions, sessionID)
		udpSessions = append(udpSessions, udpSession)
	}
	for key := range s.Runtime.UDP.Keys {
		delete(s.Runtime.UDP.Keys, key)
	}

	return listeners, udpListeners, streams, udpSessions
}

func (s *ConcreteSessionState) AllowTunnelRuntimeStart() {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	s.Runtime.Frozen = false
}

func (s *ConcreteSessionState) BindPublicUDPSession(udpSession *UDPSession, configVersion uint64) (*UDPSession, bool) {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()

	if s.Runtime.Frozen || !s.Runtime.Listeners.Started || s.Runtime.Generation != configVersion {
		return nil, false
	}

	key := udpSession.Key()
	if sessionID, exists := s.Runtime.UDP.Keys[key]; exists {
		if existing := s.Runtime.UDP.Sessions[sessionID]; existing != nil {
			return existing, false
		}
		delete(s.Runtime.UDP.Keys, key)
	}
	if _, exists := s.Runtime.UDP.Sessions[udpSession.SessionID]; exists {
		return s.Runtime.UDP.Sessions[udpSession.SessionID], false
	}
	s.Runtime.UDP.Sessions[udpSession.SessionID] = udpSession
	s.Runtime.UDP.Keys[key] = udpSession.SessionID
	return udpSession, true
}

func (s *ConcreteSessionState) PublicUDPSession(sessionID uint32) *UDPSession {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	return s.Runtime.UDP.Sessions[sessionID]
}

func (s *ConcreteSessionState) ClosePublicUDPSession(sessionID uint32) bool {
	s.RuntimeMu.Lock()
	udpSession, ok := s.Runtime.UDP.Sessions[sessionID]
	if ok {
		delete(s.Runtime.UDP.Sessions, sessionID)
		delete(s.Runtime.UDP.Keys, udpSession.Key())
	}
	s.RuntimeMu.Unlock()
	return ok
}

func (s *ConcreteSessionState) TakeIdlePublicUDPSessions(now time.Time) []*UDPSession {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()

	idleSessions := make([]*UDPSession, 0)
	for sessionID, udpSession := range s.Runtime.UDP.Sessions {
		if udpSession.ActiveTransfers.Load() != 0 {
			continue
		}
		lastActiveUnixMs := udpSession.LastActiveUnixMs.Load()
		if lastActiveUnixMs == 0 {
			continue
		}
		lastActive := time.UnixMilli(lastActiveUnixMs).UTC()
		if now.Before(lastActive) || now.Sub(lastActive) < udpSession.IdleTimeout {
			continue
		}
		delete(s.Runtime.UDP.Sessions, sessionID)
		delete(s.Runtime.UDP.Keys, udpSession.Key())
		idleSessions = append(idleSessions, udpSession)
	}
	return idleSessions
}

func (s *ConcreteSessionState) ActiveRuntimeTunnelIDs() map[uint32]struct{} {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	if s.Runtime.Frozen {
		return nil
	}
	return s.ActiveRuntimeTunnelIDsLocked()
}

func (s *ConcreteSessionState) ActiveRuntimeTunnelIDsLocked() map[uint32]struct{} {
	active := make(map[uint32]struct{})
	for tunnelID, listeners := range s.Runtime.Listeners.TCP {
		if len(listeners) == 0 {
			continue
		}
		active[tunnelID] = struct{}{}
	}
	for tunnelID, listeners := range s.Runtime.Listeners.UDP {
		if len(listeners) == 0 {
			continue
		}
		active[tunnelID] = struct{}{}
	}
	if len(active) == 0 {
		return nil
	}
	return active
}

func (s *ConcreteSessionState) HasActiveRuntimeListeners() bool {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	if s.Runtime.Frozen {
		return false
	}
	return s.HasRuntimeListenersLocked()
}

func (s *ConcreteSessionState) CanStartTunnelRuntime() bool {
	s.RuntimeMu.Lock()
	defer s.RuntimeMu.Unlock()
	return !s.Runtime.Frozen
}
