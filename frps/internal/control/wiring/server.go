package wiring

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zightch/frp/frps/internal/clock"
	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	controlauth "github.com/zightch/frp/frps/internal/control/protocol/auth"
	controlhandshake "github.com/zightch/frp/frps/internal/control/protocol/handshake"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	"github.com/zightch/frp/frps/internal/settings/timeouts"
	"github.com/zightch/frp/frps/internal/system/network"
	"github.com/zightch/frp/frps/pkg/transport"
)

type Server struct {
	options   Options
	logger    *slog.Logger
	version   string
	repo      controlrepo.Repository
	network   network.SnapshotReader
	clock     clock.Clock
	scheduler clock.Scheduler
	listeners controlbind.ListenerFactory
	frames    transport.FrameIO

	mu                  sync.Mutex
	listener            net.Listener
	controlListenerOpen bool
	activeConn          map[net.Conn]struct{}
	runtimeIssues       *controlruntime.IssueStore
	closeOnce           sync.Once
	connWG              sync.WaitGroup
	scanWG              sync.WaitGroup
	shutdownCh          chan struct{}

	authChallenges *controlauth.ChallengeService

	runtimeScanCancel   context.CancelFunc
	runtimeScanStateMu  sync.Mutex
	runtimeScanInFlight bool
	runtimeRetries      *controlruntime.TunnelRetryTracker

	nextSessionID atomic.Uint64

	controlTLS   *controlhandshake.ControlTLSStore
	sharedRate   *sharedRateLimitStore
	udpAdmission *udpSessionAdmission

	supervisor *Supervisor
}

type activeSession struct {
	mu      sync.Mutex
	conn    net.Conn
	session *sessionState
}

func NewServer(options Options, logger *slog.Logger, version string) *Server {
	if options.Repository == nil && options.Store != nil {
		options.Repository = controlrepo.NewSQLRepository(options.Store)
	}
	if options.Clock == nil {
		realClock := clock.NewRealClock()
		options.Clock = realClock
	}
	if options.Scheduler == nil {
		options.Scheduler = clock.NewRealScheduler()
	}
	if options.ListenerFactory == nil {
		options.ListenerFactory = controlbind.NewNetListenerFactory()
	}
	if options.FrameIO == nil {
		options.FrameIO = transport.RealFrameIO{}
	}

	tokenKey, err := controlauth.NewTokenKey(nil)
	if err != nil {
		panic(fmt.Sprintf("generate auth token key: %v", err))
	}

	server := &Server{
		options:        options,
		logger:         logger,
		version:        version,
		repo:           options.Repository,
		network:        options.Network,
		clock:          options.Clock,
		scheduler:      options.Scheduler,
		listeners:      options.ListenerFactory,
		frames:         options.FrameIO,
		activeConn:     make(map[net.Conn]struct{}),
		runtimeIssues:  controlruntime.NewIssueStore(),
		runtimeRetries: controlruntime.NewTunnelRetryTracker(),
		shutdownCh:     make(chan struct{}),
		authChallenges: controlauth.NewChallengeService(controlauth.ChallengeServiceOptions{
			Clock:   options.Clock,
			TTLFunc: func() time.Duration { return options.Timeouts.Current().ControlChallengeTTL },
			Key:     tokenKey,
		}),
		controlTLS:   controlhandshake.NewControlTLSStore(),
		sharedRate:   newSharedRateLimitStore(),
		udpAdmission: newUDPSessionAdmission(options.UDPLimits.Current),
	}
	server.supervisor = NewSupervisor(newServerActionExecutor(server))
	return server
}

func (s *Server) timeouts() timeouts.Values {
	return s.options.Timeouts.Current()
}
