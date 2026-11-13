package app

import (
	"context"

	"github.com/zightch/frp/frps/internal/testhooks"
)

// initCertificateAssets 记录当前库中的证书资产数量。
// 入口证书在启动时由 initEntryCertificates 解析，这里只做启动观测。
func (a *App) initCertificateAssets(ctx context.Context) error {
	testhooks.Point("startup.certificate_assets.before_prepare")

	assetCount := a.countCertificateAssets(ctx)

	testhooks.Point(
		"startup.certificate_assets.after_prepare",
		testhooks.F("asset_count", assetCount),
	)

	if a.logger != nil {
		a.logger.Info("certificate assets ready", "asset_count", assetCount)
	}
	return nil
}

func (a *App) countCertificateAssets(ctx context.Context) int {
	if a == nil || a.store == nil {
		return 0
	}
	result, err := a.store.QueryContext(ctx, `SELECT COUNT(*) AS asset_count FROM certificate_assets`)
	if err != nil {
		if a.logger != nil {
			a.logger.Warn("count certificate assets failed", "error", err)
		}
		return 0
	}
	if len(result.Rows) == 0 {
		return 0
	}

	switch value := result.Rows[0]["asset_count"].(type) {
	case int64:
		return int(value)
	case int:
		return value
	default:
		return 0
	}
}

func (a *App) closeCertificateAssets() {
	a.certs = nil
}
