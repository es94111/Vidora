// Package config reads the Vidora backend configuration from flags and the
// environment. It intentionally mirrors the names used by vidora/server.py so
// both implementations can share a deployment.
package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/version"
)

const (
	// DefaultHost and DefaultPort match vidora/server.py.
	DefaultHost = "127.0.0.1"
	DefaultPort = 8000

	// DefaultStaticDir is where the TypeScript build output and the HTML shells live.
	DefaultStaticDir = "static"

	// DefaultShutdownTimeout bounds graceful shutdown.
	DefaultShutdownTimeout = 10 * time.Second

	// DefaultReadHeaderTimeout guards against slowloris connections.
	DefaultReadHeaderTimeout = 10 * time.Second
	// DefaultIdleTimeout closes idle keep-alive connections.
	DefaultIdleTimeout = 120 * time.Second
)

// DeployRole is the deployment lifecycle role of this process (VIDORA_DEPLOY_ROLE).
//
// active runs every startup side effect, like a single-container deployment.
// candidate is a proposed replacement that must not touch shared data before
// cutover: no restore recovery, no schema changes, no orphan cleanup, no user
// sync, no maintenance and no background-work claims. draining is an instance
// on its way out: it keeps serving what it already accepted but takes no new
// work, sharing candidate's data-mutation restrictions.
type DeployRole string

const (
	DeployActive    DeployRole = "active"
	DeployCandidate DeployRole = "candidate"
	DeployDraining  DeployRole = "draining"
)

// DatabaseDriver selects the backend for primary application data.
type DatabaseDriver string

const (
	DatabaseSQLite   DatabaseDriver = "sqlite"
	DatabasePostgres DatabaseDriver = "postgres"
)

// Config is the resolved, validated backend configuration.
type Config struct {
	// Listen is the host:port the server binds to.
	Listen string
	// StaticDir is the absolute path of the static asset root.
	StaticDir string
	// DataDir is the absolute data directory, or "" when the process must not
	// touch a database at all.
	DataDir string
	// DatabaseKey is the hex SQLCipher key; empty when no database is used.
	DatabaseKey    string
	DatabaseDriver DatabaseDriver
	DatabaseURL    string
	// ShutdownTimeout bounds graceful shutdown.
	ShutdownTimeout time.Duration
	// ReadHeaderTimeout and IdleTimeout configure the HTTP server.
	ReadHeaderTimeout time.Duration
	IdleTimeout       time.Duration
	// Version and Revision are substituted into static HTML shells. Revision
	// stays empty unless overridden, so the server can derive it from the
	// static bundle exactly like client_build().
	Version     string
	Revision    string
	BuildCommit string
	// DeployRole selects which startup side effects this process may perform.
	DeployRole DeployRole
}

// DatabaseEnabled reports whether this process should open a database.
func (c Config) DatabaseEnabled() bool { return c.DataDir != "" }

// DatabasePath is the SQLite file inside DataDir.
func (c Config) DatabasePath() string { return filepath.Join(c.DataDir, "vidora.sqlite3") }

// Load builds a Config from explicit values (flags) and the environment.
//
// Explicit values win over the environment. The data directory is opt-in: when
// neither the flag nor VIDORA_DATA_DIR is set the process runs without any
// database, so a freshly started development server can never read or write
// production data by accident.
func Load(listen, staticDir, dataDir string) (Config, error) {
	conf := Config{
		Version:           firstNonEmpty(os.Getenv("VIDORA_VERSION"), version.Version),
		Revision:          strings.TrimSpace(os.Getenv("VIDORA_REVISION")),
		BuildCommit:       truncate(strings.TrimSpace(os.Getenv("VIDORA_BUILD_COMMIT")), 40),
		ShutdownTimeout:   DefaultShutdownTimeout,
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
		IdleTimeout:       DefaultIdleTimeout,
	}

	role := strings.TrimSpace(os.Getenv("VIDORA_DEPLOY_ROLE"))
	switch role {
	case "", string(DeployActive):
		conf.DeployRole = DeployActive
	case string(DeployCandidate), string(DeployDraining):
		conf.DeployRole = DeployRole(role)
	default:
		return Config{}, fmt.Errorf(
			"VIDORA_DEPLOY_ROLE 必須是 active、candidate 或 draining，收到 %q", role)
	}

	host := firstNonEmpty(os.Getenv("VIDORA_HOST"), DefaultHost)
	port := DefaultPort
	if raw := strings.TrimSpace(os.Getenv("VIDORA_PORT")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 || parsed > 65535 {
			return Config{}, fmt.Errorf("VIDORA_PORT 必須是 0 到 65535 之間的整數，收到 %q", raw)
		}
		port = parsed
	}
	conf.Listen = fmt.Sprintf("%s:%d", host, port)
	if strings.TrimSpace(listen) != "" {
		if err := validateListen(listen); err != nil {
			return Config{}, err
		}
		conf.Listen = listen
	}

	if strings.TrimSpace(staticDir) == "" {
		staticDir = DefaultStaticDir
	}
	absoluteStatic, err := filepath.Abs(staticDir)
	if err != nil {
		return Config{}, fmt.Errorf("無法解析靜態檔案目錄 %q：%w", staticDir, err)
	}
	info, err := os.Stat(absoluteStatic)
	if err != nil {
		return Config{}, fmt.Errorf("找不到靜態檔案目錄 %q：%w", absoluteStatic, err)
	}
	if !info.IsDir() {
		return Config{}, fmt.Errorf("靜態檔案路徑 %q 不是目錄", absoluteStatic)
	}
	conf.StaticDir = absoluteStatic

	if strings.TrimSpace(dataDir) == "" {
		dataDir = strings.TrimSpace(os.Getenv("VIDORA_DATA_DIR"))
	}
	conf.DatabaseDriver = DatabaseDriver(firstNonEmpty(os.Getenv("VIDORA_DATABASE_DRIVER"), string(DatabaseSQLite)))
	conf.DatabaseURL = strings.TrimSpace(os.Getenv("VIDORA_DATABASE_URL"))
	switch conf.DatabaseDriver {
	case DatabaseSQLite:
		if conf.DatabaseURL != "" {
			return Config{}, fmt.Errorf("使用 VIDORA_DATABASE_URL 時請設定 VIDORA_DATABASE_DRIVER=postgres")
		}
	case DatabasePostgres:
		if dataDir == "" || conf.DatabaseURL == "" {
			return Config{}, fmt.Errorf("PostgreSQL 需要 VIDORA_DATA_DIR 和 VIDORA_DATABASE_URL")
		}
	default:
		return Config{}, fmt.Errorf("VIDORA_DATABASE_DRIVER 必須是 sqlite 或 postgres")
	}

	key := strings.TrimSpace(os.Getenv("VIDORA_DATABASE_KEY"))
	if dataDir != "" {
		absoluteData, err := filepath.Abs(dataDir)
		if err != nil {
			return Config{}, fmt.Errorf("無法解析資料目錄 %q：%w", dataDir, err)
		}
		if err := os.MkdirAll(absoluteData, 0o700); err != nil {
			return Config{}, fmt.Errorf("無法建立資料目錄 %q：%w", absoluteData, err)
		}
		if key == "" && conf.DatabaseDriver != DatabasePostgres {
			return Config{}, fmt.Errorf("設定了資料目錄 %q 但沒有提供 VIDORA_DATABASE_KEY", absoluteData)
		}
		conf.DataDir = absoluteData
		conf.DatabaseKey = key
	}
	if conf.DataDir == "" && key != "" {
		return Config{}, fmt.Errorf("提供了 VIDORA_DATABASE_KEY 但沒有設定資料目錄；若要開啟資料庫請同時指定 VIDORA_DATA_DIR")
	}
	return conf, nil
}

func validateListen(listen string) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("監聽位址 %q 格式錯誤，應為 host:port：%w", listen, err)
	}
	parsed, err := strconv.Atoi(port)
	if err != nil || parsed < 0 || parsed > 65535 {
		return fmt.Errorf("監聽位址 %q 的連接埠必須是 0 到 65535 之間的整數", listen)
	}
	_ = host
	return nil
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
