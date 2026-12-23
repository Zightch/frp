package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultConfigIsValid(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config should be valid: %v", err)
	}
}

func TestLoadIgnoresUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := []byte(`{
		"control_listen_addr":"127.0.0.1:7000",
		"unknown":true,
		"database":{"type":"sqlite","path":"./frps.db","extra":"kept-untouched"},
		"log":{"level":"debug","format":"text","sample_rate":0.5}
	}`)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("unknown fields must be ignored: %v", err)
	}
	if cfg.ControlListenAddr != "127.0.0.1:7000" {
		t.Fatalf("unexpected control listen addr: %s", cfg.ControlListenAddr)
	}
	if cfg.Log.Level != "debug" {
		t.Fatalf("unexpected log level: %s", cfg.Log.Level)
	}
}

func TestLoadRequiresSingleJSONObject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, input := range []string{"{} {}", "{} null", "{} garbage", "null", "{} \r\n\t"} {
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(path)
		if (err == nil) != (input == "{} \r\n\t") {
			t.Errorf("Load(%q) error = %v", input, err)
		}
	}
}

func TestLoadRejectsKnownFieldsWithWrongType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := []byte(`{"control_listen_addr":10}`)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	if _, err := Load(path); err == nil {
		t.Fatal("expected type mismatch error")
	}
}

func TestLoadAppliesCustomConfig(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "config.json")
	content := []byte(`{
		"control_listen_addr":"127.0.0.1:7000",
		"management_listen_addr":"127.0.0.1:7080",
		"database":{"type":"mysql","dsn":"user:pass@tcp(127.0.0.1:3306)/frps?parseTime=true"},
		"webui":{"dist_dir":"./webui-dist","path_prefix":"frps/admin/"},
		"log":{"level":"debug","format":"json"}
	}`)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	if cfg.Log.Level != "debug" {
		t.Fatalf("unexpected log level: %s", cfg.Log.Level)
	}
	if cfg.Log.Format != "json" {
		t.Fatalf("unexpected log format: %s", cfg.Log.Format)
	}
	if cfg.Database.Type != "mysql" {
		t.Fatalf("unexpected database type: %s", cfg.Database.Type)
	}
	if cfg.Database.DSN == "" {
		t.Fatal("expected mysql dsn to be loaded")
	}
	wantDistDir := filepath.Join(tempDir, "webui-dist")
	if cfg.WebUI.DistDir != wantDistDir {
		t.Fatalf("unexpected webui dist dir: got %q want %q", cfg.WebUI.DistDir, wantDistDir)
	}
	if cfg.WebUI.PathPrefix != "/frps/admin" {
		t.Fatalf("unexpected webui path prefix: %q", cfg.WebUI.PathPrefix)
	}
}

func TestLoadRejectsInvalidDatabaseConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := []byte(`{
		"database":{"type":"mysql"}
	}`)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	if _, err := Load(path); err == nil {
		t.Fatal("expected invalid database config error")
	}
}

func TestLoadResolvesSQLitePathRelativeToConfigFile(t *testing.T) {
	rootDir := t.TempDir()
	configDir := filepath.Join(rootDir, "data")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	path := filepath.Join(configDir, "config.json")
	content := []byte(`{
		"database":{"type":"sqlite","path":"./frps.db"},
		"webui":{"dist_dir":"../webui/dist"}
	}`)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	wantDatabasePath := filepath.Clean(filepath.Join(configDir, "frps.db"))
	if cfg.Database.Path != wantDatabasePath {
		t.Fatalf("unexpected sqlite path: got %q want %q", cfg.Database.Path, wantDatabasePath)
	}

	wantDistDir := filepath.Clean(filepath.Join(rootDir, "webui", "dist"))
	if cfg.WebUI.DistDir != wantDistDir {
		t.Fatalf("unexpected webui dist dir: got %q want %q", cfg.WebUI.DistDir, wantDistDir)
	}
}

func TestNormalizeWebUIPathPrefix(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "empty", input: "", want: ""},
		{name: "slash", input: "/", want: ""},
		{name: "simple", input: "frps", want: "/frps"},
		{name: "trim and clean", input: " /ops/frps/ ", want: "/ops/frps"},
		{name: "nested", input: "/ops/frps/admin", want: "/ops/frps/admin"},
		{name: "backslash", input: `\frps`, wantErr: true},
		{name: "query", input: "/frps?x=1", wantErr: true},
		{name: "fragment", input: "/frps#part", wantErr: true},
		{name: "reserved api", input: "/api/frps", wantErr: true},
		{name: "reserved healthz", input: "/healthz/ui", wantErr: true},
	}

	for _, testCase := range testCases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			got, err := NormalizeWebUIPathPrefix(testCase.input)
			if testCase.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("normalize prefix: %v", err)
			}
			if got != testCase.want {
				t.Fatalf("unexpected normalized prefix: got %q want %q", got, testCase.want)
			}
		})
	}
}
