package wiring

import (
	"crypto/subtle"
	"sync"
	"time"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	controlruntimestate "github.com/zightch/frp/frps/internal/control/runtime/state"
)

// sessionState is the root assembly wrapper around concrete session runtime state.
type sessionState struct {
	*controlruntimestate.ConcreteSessionState
	rateLimit         *sessionRateLimitState
	tcpWork           *tcpWorkConnPool
	udpAdmission      *udpSessionAdmission
	notifyUDPEviction func(uint32)

	tcpWorkMu       sync.RWMutex
	tcpWorkPoolSize uint16
	tcpWorkSecret   [32]byte
}

func newSessionState(id uint64, group controlrepo.GroupRuntime, snapshot controlrepo.ConfigSnapshot, readTimeout time.Duration) *sessionState {
	return &sessionState{
		ConcreteSessionState: controlruntimestate.NewConcreteSessionState(id, group, snapshot, readTimeout),
		rateLimit:            newSessionRateLimitState(),
		tcpWork:              newTCPWorkConnPool(),
	}
}

func (s *sessionState) SetSharedRateLimitStore(store *sharedRateLimitStore) {
	if s == nil || s.rateLimit == nil || store == nil {
		return
	}

	s.rateLimit.mu.Lock()
	s.rateLimit.shared = store
	s.rateLimit.mu.Unlock()
}

func (s *sessionState) SetTCPWorkConfig(poolSize uint16, secret [32]byte) {
	if s == nil {
		return
	}
	s.tcpWorkMu.Lock()
	s.tcpWorkPoolSize = poolSize
	s.tcpWorkSecret = secret
	s.tcpWorkMu.Unlock()
}

func (s *sessionState) TCPWorkConfig() (uint16, [32]byte) {
	if s == nil {
		return 0, [32]byte{}
	}
	s.tcpWorkMu.RLock()
	defer s.tcpWorkMu.RUnlock()
	return s.tcpWorkPoolSize, s.tcpWorkSecret
}

func (s *sessionState) MatchTCPWorkSecret(secret [32]byte) bool {
	if s == nil {
		return false
	}
	s.tcpWorkMu.RLock()
	defer s.tcpWorkMu.RUnlock()
	return subtle.ConstantTimeCompare(s.tcpWorkSecret[:], secret[:]) == 1
}

func (s *sessionState) RegisterTCPWorkConn(handle *tcpWorkConnHandle) error {
	if s == nil || s.tcpWork == nil {
		return errTCPWorkPoolClosed
	}
	return s.tcpWork.Register(handle)
}

func (s *sessionState) AcquireTCPWorkConn() (*tcpWorkConnHandle, bool) {
	if s == nil || s.tcpWork == nil {
		return nil, false
	}
	return s.tcpWork.Acquire()
}

func (s *sessionState) AcquireTCPWorkConnWait(timeout time.Duration) (*tcpWorkConnHandle, bool) {
	if s == nil || s.tcpWork == nil {
		return nil, false
	}
	return s.tcpWork.AcquireWait(timeout)
}

// ReleaseTCPWorkConn 释放一条流占用的槽位，连接继续留在池中。
func (s *sessionState) ReleaseTCPWorkConn(handle *tcpWorkConnHandle) bool {
	if s == nil || s.tcpWork == nil {
		return false
	}
	return s.tcpWork.Release(handle)
}

// RetireTCPWorkConn 摘除一条失效连接。
func (s *sessionState) RetireTCPWorkConn(handle *tcpWorkConnHandle) bool {
	if s == nil || s.tcpWork == nil {
		return false
	}
	return s.tcpWork.Remove(handle)
}

func (s *sessionState) CloseTCPWorkConns() {
	if s == nil || s.tcpWork == nil {
		return
	}
	s.tcpWork.closePool()
	s.tcpWork.CloseAll()
}

func (s *sessionState) CloseBusyTCPWorkConns() {
	if s == nil || s.tcpWork == nil {
		return
	}
	s.tcpWork.CloseBusy()
}
