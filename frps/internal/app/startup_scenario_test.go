package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/certassets"
	"github.com/zightch/frp/frps/internal/config"
	"github.com/zightch/frp/frps/internal/dbschema"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/testhooks"
	scenariotest "github.com/zightch/frp/frps/internal/testsupport"
	sharedtestsupport "github.com/zightch/frp/frps/pkg/testsupport"
)

type startupScenarioCertificateSpec struct {
	CommonName string
	NotBefore  time.Time
	NotAfter   time.Time
}

type startupScenarioIssuedCertificate struct {
	CertPEM string
	KeyPEM  string
}

func TestAppStartupScenarioPublishesControlBeforeManagementVisibility(t *testing.T) {
	controller := testhooks.NewController()
	controller.AddBarrier("startup.control_listener.before_open", 1)
	controller.AddBarrier("startup.management_api.before_open", 1)
	t.Cleanup(testhooks.Install(controller))

	application := startStartupScenarioApp(t, nil)
	controlAddr := application.config.ControlListenAddr
	managementAddr := application.config.ManagementListenAddr

	ctx, timeoutCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer timeoutCancel()

	runner := &scenariotest.Runner{
		Hooks:   controller,
		Observe: application.ObserveState,
	}
	result, err := runner.Run(ctx, scenariotest.Scenario{
		Name: "startup-control-before-management",
		Steps: []scenariotest.ScenarioStep{
			{
				Name:  "wait-both-open-points",
				Actor: "frps",
				WaitFor: []scenariotest.BarrierRef{
					{Point: "startup.control_listener.before_open", HitIndex: 1},
					{Point: "startup.management_api.before_open", HitIndex: 1},
				},
				Do: func(context.Context) error {
					if err := expectTCPClosed(controlAddr); err != nil {
						return err
					}
					if err := expectTCPClosed(managementAddr); err != nil {
						return err
					}
					return nil
				},
				Observe: "before-open",
				Assert: []scenariotest.InvariantFunc{
					expectAppState(sharedtestsupport.AppObservedState{
						ControlListenerOpen:  false,
						ManagementAPIVisible: false,
					}),
				},
			},
			{
				Name:    "release-control-open",
				Actor:   "test",
				Release: []scenariotest.BarrierRef{{Point: "startup.control_listener.before_open", HitIndex: 1}},
			},
			{
				Name:    "observe-control-open",
				Actor:   "frps",
				WaitFor: []scenariotest.BarrierRef{{Point: "startup.control_listener.after_open", HitIndex: 1}},
				Do: func(context.Context) error {
					if err := expectTCPOpen(controlAddr); err != nil {
						return err
					}
					if err := expectTCPClosed(managementAddr); err != nil {
						return err
					}
					return nil
				},
				Observe: "control-open-only",
				Assert: []scenariotest.InvariantFunc{
					expectAppState(sharedtestsupport.AppObservedState{
						ControlListenerOpen:  true,
						ManagementAPIVisible: false,
					}),
				},
			},
			{
				Name:    "release-management-open",
				Actor:   "test",
				Release: []scenariotest.BarrierRef{{Point: "startup.management_api.before_open", HitIndex: 1}},
			},
			{
				Name:    "observe-management-open",
				Actor:   "frps",
				WaitFor: []scenariotest.BarrierRef{{Point: "startup.management_api.after_open", HitIndex: 1}},
				Do: func(context.Context) error {
					if err := expectTCPOpen(controlAddr); err != nil {
						return err
					}
					if err := expectTCPOpen(managementAddr); err != nil {
						return err
					}
					return nil
				},
				Observe: "management-open",
				Assert: []scenariotest.InvariantFunc{
					expectAppState(sharedtestsupport.AppObservedState{
						ControlListenerOpen:  true,
						ManagementAPIVisible: true,
					}),
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("run startup ordering scenario: %v", err)
	}

	if got := result.Observations["control-open-only"].App.ManagementAPIVisible; got {
		t.Fatal("expected management api to remain hidden when only control listener has been released")
	}
}

func TestAppStartupIgnoresUnreferencedExpiredCertificateAssets(t *testing.T) {
	application := startStartupScenarioApp(t, func(dbPath string) {
		insertExpiredCertificateAsset(t, dbPath, "staticplant.top", false)
	})
	waitForListeningPort(t, application.config.ControlListenAddr)
	waitForListeningPort(t, application.config.ManagementListenAddr)
}

func TestAppStartupAllowsExpiredCertificateAssetWhenEnabledForEntryUsage(t *testing.T) {
	application := startStartupScenarioApp(t, func(dbPath string) {
		expiredID := insertExpiredCertificateAsset(t, dbPath, "expired-entry.example.com", true)
		bindGlobalEntryCertificateUsage(t, dbPath, "frpc_tls", expiredID)
	})
	waitForListeningPort(t, application.config.ControlListenAddr)
	waitForListeningPort(t, application.config.ManagementListenAddr)
}

func startStartupScenarioApp(t *testing.T, prepare func(string)) *App {
	t.Helper()
	workdir := t.TempDir()
	t.Chdir(workdir)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	controlPort := freeTCPPort(t)
	managementPort := freeTCPPortExcept(t, controlPort)
	dbPath := filepath.Join(workdir, "frps.sqlite")

	seedStartupScenarioDatabase(t, dbPath, freeTCPPortExcept(t, controlPort, managementPort))
	if prepare != nil {
		prepare(dbPath)
	}

	application := New(config.Config{
		ControlListenAddr:    net.JoinHostPort("127.0.0.1", strconv.Itoa(controlPort)),
		ManagementListenAddr: net.JoinHostPort("127.0.0.1", strconv.Itoa(managementPort)),
		Database: config.DatabaseConfig{
			Type: "sqlite",
			Path: dbPath,
		},
		WebUI: config.WebUIConfig{
			DistDir: filepath.Join(workdir, "missing-webui"),
		},
	}, logger, "test-server")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- application.Run(ctx)
	}()

	t.Cleanup(func() {
		cancel()
		waitForAppRunExit(t, done)
	})
	return application
}

func expectAppState(expected sharedtestsupport.AppObservedState) scenariotest.InvariantFunc {
	return func(input sharedtestsupport.InvariantCheckInput) []sharedtestsupport.InvariantViolation {
		if input.After == nil {
			return []sharedtestsupport.InvariantViolation{{
				Rule:     "app.state.available",
				Summary:  "缺少应用状态观测",
				Expected: "ObservedState.After != nil",
				Actual:   "ObservedState.After == nil",
				Fields:   []string{"app"},
			}}
		}

		actual := input.After.App
		if actual == expected {
			return nil
		}

		return []sharedtestsupport.InvariantViolation{{
			Rule:     "app.state.matches_expected",
			Summary:  "应用启动阶段状态与预期不一致",
			Expected: fmt.Sprintf("%+v", expected),
			Actual:   fmt.Sprintf("%+v", actual),
			Fields: []string{
				"app.control_listener_open",
				"app.management_api_visible",
			},
		}}
	}
}

func expectTCPClosed(addr string) error {
	conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		return fmt.Errorf("expected %s to remain closed", addr)
	}
	return nil
}

func expectTCPOpen(addr string) error {
	deadline := time.Now().Add(time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("expected %s to be open: %w", addr, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForAppRunExit(t *testing.T, done <-chan error) {
	t.Helper()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("app run returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("app run did not exit")
	}
}

func seedStartupScenarioDatabase(t *testing.T, dbPath string, blockedPort int) {
	t.Helper()

	db, err := openDatabase(context.Background(), config.DatabaseConfig{
		Type: "sqlite",
		Path: dbPath,
	})
	if err != nil {
		t.Fatalf("open startup scenario database: %v", err)
	}
	defer db.Close()

	store := storage.NewSQL(appStoreObjectID)
	if err := store.SetConn(db); err != nil {
		t.Fatalf("attach startup scenario store: %v", err)
	}
	defer store.Close()

	if err := dbschema.Ensure(context.Background(), store, "sqlite"); err != nil {
		t.Fatalf("ensure startup scenario schema: %v", err)
	}

	clientID := hex.EncodeToString([]byte("startup-scan-token-id-1234567890"))[:32]
	tokenHash := sha256.Sum256([]byte("startup-scan-token-secret"))
	now := time.Now().UTC().Format("2006-01-02 15:04:05.000000")

	if _, err := store.Exec(
		`INSERT INTO proxy_groups (id, name, client_id, client_secret_hash, effective_ip, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		1,
		"group-a",
		clientID,
		hex.EncodeToString(tokenHash[:]),
		"127.0.0.1",
		1,
		now,
		now,
	); err != nil {
		t.Fatalf("insert startup scenario proxy group: %v", err)
	}

	if _, err := store.Exec(
		`INSERT INTO tunnels (id, group_id, name, protocol, remote_type, remote_start, remote_end, local_host, local_start, local_end, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		7,
		1,
		"blocked-tunnel",
		"tcp",
		"single",
		blockedPort,
		blockedPort,
		"127.0.0.1",
		8080,
		8080,
		1,
		now,
		now,
	); err != nil {
		t.Fatalf("insert startup scenario tunnel: %v", err)
	}
}

func insertExpiredCertificateAsset(t *testing.T, dbPath string, commonName string, withKey bool) int64 {
	t.Helper()

	db, err := openDatabase(context.Background(), config.DatabaseConfig{
		Type: "sqlite",
		Path: dbPath,
	})
	if err != nil {
		t.Fatalf("open startup scenario database for expired asset: %v", err)
	}
	defer db.Close()

	store := storage.NewSQL(appStoreObjectID)
	if err := store.SetConn(db); err != nil {
		t.Fatalf("attach startup scenario store for expired asset: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	issued := issueStartupScenarioCertificate(t, startupScenarioCertificateSpec{
		CommonName: commonName,
		NotBefore:  now.Add(-48 * time.Hour),
		NotAfter:   now.Add(-12 * time.Hour),
	})
	crtHash, err := computeStartupScenarioCRTHash(issued.CertPEM)
	if err != nil {
		t.Fatalf("compute startup scenario crt hash: %v", err)
	}

	keyPEM := ""
	if withKey {
		keyPEM = issued.KeyPEM
	}

	result, err := store.Exec(
		`INSERT INTO certificate_assets (name, remark, source, asset_type, format_type, crt, crt_hash, `+"`key`"+`, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		commonName,
		"",
		"upload",
		"certificate",
		"pem",
		issued.CertPEM,
		crtHash,
		keyPEM,
		now.Format("2006-01-02 15:04:05.000000"),
		now.Format("2006-01-02 15:04:05.000000"),
	)
	if err != nil {
		t.Fatalf("insert expired certificate asset: %v", err)
	}
	return result.LastInsertID
}

func bindGlobalEntryCertificateUsage(t *testing.T, dbPath string, usageType string, assetID int64) {
	t.Helper()

	db, err := openDatabase(context.Background(), config.DatabaseConfig{
		Type: "sqlite",
		Path: dbPath,
	})
	if err != nil {
		t.Fatalf("open startup scenario database for certificate usage: %v", err)
	}
	defer db.Close()

	store := storage.NewSQL(appStoreObjectID)
	if err := store.SetConn(db); err != nil {
		t.Fatalf("attach startup scenario store for certificate usage: %v", err)
	}
	defer store.Close()

	nowText := time.Now().UTC().Format("2006-01-02 15:04:05.000000")
	if _, err := store.Exec(
		`INSERT INTO certificate_asset_usages (usage_type, asset_id, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		usageType,
		assetID,
		nowText,
		nowText,
	); err != nil {
		t.Fatalf("insert startup scenario certificate usage: %v", err)
	}
}

func issueStartupScenarioCertificate(t *testing.T, spec startupScenarioCertificateSpec) startupScenarioIssuedCertificate {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate startup scenario key: %v", err)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatalf("generate startup scenario serial: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: spec.CommonName,
		},
		NotBefore:             spec.NotBefore.UTC(),
		NotAfter:              spec.NotAfter.UTC(),
		BasicConstraintsValid: true,
		DNSNames:              []string{spec.CommonName},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
			x509.ExtKeyUsageClientAuth,
		},
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatalf("create startup scenario certificate: %v", err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal startup scenario private key: %v", err)
	}

	return startupScenarioIssuedCertificate{
		CertPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		KeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
	}
}

func computeStartupScenarioCRTHash(crt string) (string, error) {
	return certassets.ComputeCRTHash(crt)
}
