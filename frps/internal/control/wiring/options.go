package wiring

import (
	"github.com/zightch/frp/frps/internal/clock"
	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/internal/settings/timeouts"
	"github.com/zightch/frp/frps/internal/settings/udplimits"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system/network"
	"github.com/zightch/frp/frps/pkg/transport"
)

type Options struct {
	UDPLimits       *udplimits.Service
	Addr            string
	Store           *storage.SQL
	Repository      controlrepo.Repository
	Network         network.SnapshotReader
	Timeouts        *timeouts.Provider
	Clock           clock.Clock
	Scheduler       clock.Scheduler
	ListenerFactory controlbind.ListenerFactory
	FrameIO         transport.FrameIO
}
