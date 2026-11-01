package app

import (
	"context"
	"time"

	"github.com/zightch/frp/frps/internal/settings/timeouts"
)

type certificateRevalidator interface {
	RevalidateEntryCertificates(ctx context.Context) error
}

// runCertificateRefresh revalidates the global entry certificate sets on the
// configured interval so certificates that expire while frps is running stop
// being preferred by TLS selection. A timeout settings change re-arms the timer
// immediately instead of waiting out the previous interval.
func (a *App) runCertificateRefresh(ctx context.Context) {
	if a == nil || a.certificates == nil {
		return
	}

	interval := func() time.Duration {
		value := a.timeouts.Current().CertValidatePoll
		if value <= 0 {
			return timeouts.Defaults().CertValidatePoll
		}
		return value
	}

	timer := time.NewTimer(interval())
	defer timer.Stop()

	updates := a.timeouts.Updates()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if err := a.certificates.RevalidateEntryCertificates(ctx); err != nil {
				a.logger.Debug("entry certificate revalidation skipped", "reason", err)
			}
			timer.Reset(interval())
		case <-updates:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(interval())
		}
	}
}
