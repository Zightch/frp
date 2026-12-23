package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/zightch/frp/frps/internal/api"
	"github.com/zightch/frp/frps/internal/auth"
	"github.com/zightch/frp/frps/internal/certassets"
	"github.com/zightch/frp/frps/internal/config"
	"github.com/zightch/frp/frps/internal/control/wiring"
	"github.com/zightch/frp/frps/internal/diagnostics"
	"github.com/zightch/frp/frps/internal/settings/entrycerts"
	"github.com/zightch/frp/frps/internal/settings/timeouts"
	"github.com/zightch/frp/frps/internal/settings/udplimits"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system/network"
)

type App struct {
	config         config.Config
	logger         *slog.Logger
	version        string
	api            *api.Server
	auth           *auth.Manager
	control        *wiring.Server
	diagnostics    *diagnostics.Service
	network        *network.NetworkSnapshotService
	store          *storage.SQL
	certs          *certassets.Runtime
	timeoutService *timeouts.Service
	timeouts       *timeouts.Provider
	certificates   certificateRevalidator
}

func New(cfg config.Config, logger *slog.Logger, version string) *App {
	return &App{
		config:  cfg,
		logger:  logger,
		version: version,
	}
}

func (a *App) Run(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	if err := a.initAuth(); err != nil {
		return err
	}

	if err := a.initDatabase(ctx); err != nil {
		a.closeAuth()
		return err
	}
	if err := a.initTimeoutSettings(); err != nil {
		a.closeDatabase()
		a.closeAuth()
		return err
	}
	udpLimits, err := udplimits.New(ctx, a.store)
	if err != nil {
		a.closeDatabase()
		a.closeAuth()
		return fmt.Errorf("init UDP session limits: %w", err)
	}
	if err := a.initCertificateAssets(ctx); err != nil {
		a.closeDatabase()
		a.closeAuth()
		return err
	}
	if err := a.initLocalNetwork(ctx); err != nil {
		a.closeCertificateAssets()
		a.closeDatabase()
		a.closeAuth()
		return err
	}

	a.control = wiring.NewServer(
		wiring.Options{
			UDPLimits: udpLimits,
			Addr:      a.config.ControlListenAddr,
			Store:     a.store,
			Network:   a.network,
			Timeouts:  a.timeouts,
		},
		a.logger.With("subsystem", "control"),
		a.version,
	)
	a.diagnostics = diagnostics.NewService(diagnostics.Options{
		Runtime:    a.control,
		Store:      a.store,
		CaptureDir: a.config.Capture.Dir,
		Logger:     a.logger.With("subsystem", "diagnostics"),
	})
	apiServer, err := api.NewServer(
		api.Options{
			UDPLimits:         udpLimits,
			Addr:              a.config.ManagementListenAddr,
			Timeouts:          a.timeouts,
			Store:             a.store,
			Network:           a.network,
			RuntimeRefresher:  a.control,
			RuntimeStatus:     a.control,
			Auth:              a.auth,
			WebUIDistDir:      a.config.WebUI.DistDir,
			WebUIPathPrefix:   a.config.WebUI.PathPrefix,
			ControlTLSRuntime: a.control,
			TimeoutSettings:   a.timeoutService,
			Diagnostics:       a.diagnostics,
		},
		a.logger.With("subsystem", "api"),
		a.version,
	)
	if err != nil {
		_ = a.closeLocalNetwork(context.Background())
		a.closeCertificateAssets()
		a.closeDatabase()
		a.closeAuth()
		return fmt.Errorf("init management api: %w", err)
	}
	a.api = apiServer
	a.certificates = apiServer
	if err := a.initEntryCertificates(ctx, entrycerts.NewService(a.store, entrycerts.ServiceOptions{})); err != nil {
		_ = a.closeLocalNetwork(context.Background())
		a.closeCertificateAssets()
		a.closeDatabase()
		a.closeAuth()
		return fmt.Errorf("init entry certificates: %w", err)
	}

	errCh := make(chan error, 2)

	go a.runCertificateRefresh(ctx)

	if err := a.diagnostics.Start(ctx); err != nil {
		_ = a.closeLocalNetwork(context.Background())
		a.closeCertificateAssets()
		a.closeDatabase()
		a.closeAuth()
		return fmt.Errorf("init diagnostics: %w", err)
	}

	go func() {
		if err := a.api.ListenAndServe(); err != nil {
			errCh <- fmt.Errorf("management api: %w", err)
		}
	}()

	go func() {
		if err := a.control.ListenAndServe(ctx); err != nil {
			errCh <- fmt.Errorf("control listener: %w", err)
		}
	}()

	a.logger.Info(
		"frps started",
		"control_addr", a.config.ControlListenAddr,
		"management_addr", a.config.ManagementListenAddr,
		"webui_dist_dir", a.config.WebUI.DistDir,
		"webui_path_prefix", a.config.WebUI.PathPrefix,
		"version", a.version,
	)

	select {
	case <-ctx.Done():
		a.logger.Info("frps shutdown requested")
		return a.shutdown()
	case err := <-errCh:
		cancel()
		shutdownErr := a.shutdown()
		if shutdownErr != nil {
			return errors.Join(err, shutdownErr)
		}
		return err
	}
}

func (a *App) shutdown() error {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), a.timeoutValues().Shutdown)
	defer cancel()

	var errs []error

	if a.api != nil {
		if err := a.api.Shutdown(shutdownCtx); err != nil {
			errs = append(errs, fmt.Errorf("shutdown management api: %w", err))
		}
	}

	if a.diagnostics != nil {
		if err := a.diagnostics.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.Canceled) {
			errs = append(errs, fmt.Errorf("shutdown diagnostics: %w", err))
		}
	}

	if a.control != nil {
		if err := a.control.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.Canceled) {
			errs = append(errs, fmt.Errorf("shutdown control listener: %w", err))
		}
	}

	if err := a.closeLocalNetwork(shutdownCtx); err != nil && !errors.Is(err, context.Canceled) {
		errs = append(errs, fmt.Errorf("shutdown local network snapshot: %w", err))
	}

	a.closeCertificateAssets()
	a.closeDatabase()
	a.closeAuth()

	if len(errs) == 0 {
		a.logger.Info("frps shutdown completed")
		return nil
	}

	return errors.Join(errs...)
}

func (a *App) closeAuth() {
	if a.auth == nil {
		return
	}
	_ = a.auth.Close()
	a.auth = nil
}
