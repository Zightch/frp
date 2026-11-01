package app

import (
	"context"
	"fmt"

	"github.com/zightch/frp/frps/internal/settings/entrycerts"
)

func (a *App) initEntryCertificates(ctx context.Context, service *entrycerts.Service) error {
	if a == nil || service == nil {
		return nil
	}

	for _, usageType := range entrycerts.GlobalUsageTypes() {
		set, err := service.ResolveSet(ctx, usageType)
		if err != nil {
			return err
		}
		if len(set.Entries) == 0 {
			continue
		}

		switch usageType {
		case entrycerts.UsageTypeWebUIHTTPS:
			if a.api == nil {
				return fmt.Errorf("management api server is unavailable")
			}
			if err := a.api.EnableWebUIHTTPS(set.Entries); err != nil {
				return err
			}
		case entrycerts.UsageTypeFrpcTLS:
			if a.control == nil {
				return fmt.Errorf("control server is unavailable")
			}
			if err := a.control.ConfigureControlTLS(set.Entries); err != nil {
				return err
			}
		}
	}

	return nil
}
