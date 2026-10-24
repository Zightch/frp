package app

import (
	"fmt"

	"github.com/zightch/frp/frps/internal/settings/timeouts"
)

func (a *App) initTimeoutSettings() error {
	service, err := timeouts.NewService(a.store, timeouts.ServiceOptions{})
	if err != nil {
		return fmt.Errorf("init timeout settings: %w", err)
	}

	a.timeoutService = service
	a.timeouts = service.Provider()
	return nil
}

func (a *App) timeoutValues() timeouts.Values {
	return a.timeouts.Current()
}
