package config

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	defaultControlListenAddr    = "0.0.0.0:7000"
	defaultManagementListenAddr = "127.0.0.1:7080"
	defaultLogLevel             = "info"
	defaultLogFormat            = "text"
	defaultDatabaseType         = "sqlite"
	defaultDatabasePath         = "./frps.db"
	defaultWebUIDistDir         = "../webui/dist"
	defaultCaptureDir           = "./capture"
)

type Config struct {
	ControlListenAddr    string         `json:"control_listen_addr"`
	ManagementListenAddr string         `json:"management_listen_addr"`
	Database             DatabaseConfig `json:"database"`
	WebUI                WebUIConfig    `json:"webui"`
	Capture              CaptureConfig  `json:"capture"`
	Log                  LogConfig      `json:"log"`
}

type CaptureConfig struct {
	Dir string `json:"dir"`
}

type LogConfig struct {
	Level  string `json:"level"`
	Format string `json:"format"`
}

type DatabaseConfig struct {
	Type string `json:"type"`
	DSN  string `json:"dsn"`
	Path string `json:"path"`
}

type WebUIConfig struct {
	DistDir    string `json:"dist_dir"`
	PathPrefix string `json:"path_prefix"`
}

func Default() Config {
	return Config{
		ControlListenAddr:    defaultControlListenAddr,
		ManagementListenAddr: defaultManagementListenAddr,
		Database: DatabaseConfig{
			Type: defaultDatabaseType,
			Path: defaultDatabasePath,
		},
		WebUI: WebUIConfig{
			DistDir: defaultWebUIDistDir,
		},
		Capture: CaptureConfig{
			Dir: defaultCaptureDir,
		},
		Log: LogConfig{
			Level:  defaultLogLevel,
			Format: defaultLogFormat,
		},
	}
}

func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, cfg.Validate()
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return Config{}, fmt.Errorf("resolve config file path: %w", err)
	}

	data, err := os.ReadFile(absPath)
	if err != nil {
		return Config{}, fmt.Errorf("read config file: %w", err)
	}

	target := &cfg
	if err := json.Unmarshal(data, &target); err != nil {
		return Config{}, fmt.Errorf("decode config file: %w", err)
	}
	if target == nil {
		return Config{}, fmt.Errorf("decode config file: expected a JSON object")
	}

	cfg.resolveRelativePaths(filepath.Dir(absPath))

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func (c *Config) Validate() error {
	c.ControlListenAddr = strings.TrimSpace(c.ControlListenAddr)
	c.ManagementListenAddr = strings.TrimSpace(c.ManagementListenAddr)
	c.Database.Type = strings.ToLower(strings.TrimSpace(c.Database.Type))
	c.Database.DSN = strings.TrimSpace(c.Database.DSN)
	c.Database.Path = strings.TrimSpace(c.Database.Path)
	c.WebUI.DistDir = strings.TrimSpace(c.WebUI.DistDir)
	c.WebUI.PathPrefix = strings.TrimSpace(c.WebUI.PathPrefix)
	c.Capture.Dir = strings.TrimSpace(c.Capture.Dir)
	c.Log.Level = strings.ToLower(strings.TrimSpace(c.Log.Level))
	c.Log.Format = strings.ToLower(strings.TrimSpace(c.Log.Format))

	if c.ControlListenAddr == "" {
		return fmt.Errorf("control_listen_addr is required")
	}
	if c.ManagementListenAddr == "" {
		return fmt.Errorf("management_listen_addr is required")
	}
	if err := validateListenAddr(c.ControlListenAddr); err != nil {
		return fmt.Errorf("control_listen_addr: %w", err)
	}
	if err := validateListenAddr(c.ManagementListenAddr); err != nil {
		return fmt.Errorf("management_listen_addr: %w", err)
	}
	if err := c.Database.Validate(); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if c.WebUI.DistDir == "" {
		return fmt.Errorf("webui.dist_dir is required")
	}
	if c.Capture.Dir == "" {
		return fmt.Errorf("capture.dir is required")
	}
	pathPrefix, err := NormalizeWebUIPathPrefix(c.WebUI.PathPrefix)
	if err != nil {
		return fmt.Errorf("webui.path_prefix: %w", err)
	}
	c.WebUI.PathPrefix = pathPrefix
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("log.level must be one of debug, info, warn, error")
	}
	switch c.Log.Format {
	case "text", "json":
	default:
		return fmt.Errorf("log.format must be one of text, json")
	}

	return nil
}

func (c *Config) resolveRelativePaths(baseDir string) {
	if strings.ToLower(strings.TrimSpace(c.Database.Type)) != "mysql" {
		c.Database.Path = resolveRelativePath(baseDir, c.Database.Path)
	}
	c.WebUI.DistDir = resolveRelativePath(baseDir, c.WebUI.DistDir)
	c.Capture.Dir = resolveRelativePath(baseDir, c.Capture.Dir)
}

func resolveRelativePath(baseDir, value string) string {
	value = strings.TrimSpace(value)
	if value == "" || filepath.IsAbs(value) {
		return value
	}
	return filepath.Clean(filepath.Join(baseDir, value))
}

func NormalizeWebUIPathPrefix(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || value == "/" {
		return "", nil
	}
	if strings.Contains(value, `\`) {
		return "", fmt.Errorf("must use URL path separators '/'")
	}
	if strings.ContainsAny(value, "?#") {
		return "", fmt.Errorf("must not contain query or fragment")
	}

	normalized := value
	if !strings.HasPrefix(normalized, "/") {
		normalized = "/" + normalized
	}
	normalized = path.Clean(normalized)
	if normalized == "." || normalized == "/" {
		return "", nil
	}
	if strings.HasPrefix(normalized, "/../") || normalized == "/.." {
		return "", fmt.Errorf("must stay within the URL root")
	}
	if strings.Contains(normalized, "//") {
		return "", fmt.Errorf("must not contain empty path segments")
	}
	switch {
	case normalized == "/api" || strings.HasPrefix(normalized, "/api/"):
		return "", fmt.Errorf("must not overlap reserved management api paths")
	case normalized == "/healthz" || strings.HasPrefix(normalized, "/healthz/"):
		return "", fmt.Errorf("must not overlap reserved health check paths")
	case normalized == "/readyz" || strings.HasPrefix(normalized, "/readyz/"):
		return "", fmt.Errorf("must not overlap reserved health check paths")
	}
	return normalized, nil
}

func (c *DatabaseConfig) Validate() error {
	switch c.Type {
	case "sqlite":
		if c.Path == "" && c.DSN == "" {
			return fmt.Errorf("type sqlite requires path or dsn")
		}
		if c.Path != "" && c.DSN != "" {
			return fmt.Errorf("type sqlite cannot set both path and dsn")
		}
	case "mysql":
		if c.DSN == "" {
			return fmt.Errorf("type mysql requires dsn")
		}
		if c.Path != "" && c.Path != defaultDatabasePath {
			return fmt.Errorf("type mysql cannot set path")
		}
		c.Path = ""
	case "":
		return fmt.Errorf("type is required")
	default:
		return fmt.Errorf("type must be one of sqlite, mysql")
	}

	return nil
}

func validateListenAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	if port == "" {
		return fmt.Errorf("missing port")
	}
	if host == "" {
		return fmt.Errorf("missing host")
	}
	return nil
}
