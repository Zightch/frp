package wiring

import (
	"github.com/zightch/frp/frps/internal/clock"
	"github.com/zightch/frp/frps/internal/settings/timeouts"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/pkg/transport"
)

type Options struct {
	Addr            string
	Store           *storage.SQL
	Repository      Repository
	Network         system.SnapshotReader
	Timeouts        *timeouts.Provider
	Clock           clock.Clock
	Scheduler       clock.Scheduler
	ListenerFactory ListenerFactory
	FrameIO         transport.FrameIO
}
