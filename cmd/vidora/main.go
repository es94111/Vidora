// Command vidora is the Go backend server.
//
// PR-02 scope: a minimal, production-shaped HTTP skeleton that can start, serve
// /healthz and the static shells, and shut down cleanly. Business API routes are
// ported in later pull requests; anything not ported answers the same JSON
// error envelope as vidora/server.py.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/alerts"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/config"
	"github.com/es94111/vidora/internal/costs"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/pricing"
	"github.com/es94111/vidora/internal/quality"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("vidora backend 無法啟動", "error", err)
		os.Exit(1)
	}
}

func run() error {
	listen := flag.String("listen", "", "監聽位址（host:port）；預設讀取 VIDORA_HOST / VIDORA_PORT")
	staticDir := flag.String("static", "", "靜態檔案目錄；預設為 static")
	dataDir := flag.String("data-dir", "", "資料目錄；未設定時不開啟資料庫，預設不讀寫正式資料")
	flag.Parse()

	conf, err := config.Load(*listen, *staticDir, *dataDir)
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	handle, storeHandle, err := openDatabase(ctx, conf, logger)
	if err != nil {
		return err
	}
	if handle != nil {
		defer handle.Close()
	}

	options := web.Options{
		StaticDir:   conf.StaticDir,
		Version:     conf.Version,
		Revision:    conf.Revision,
		BuildCommit: conf.BuildCommit,
		DB:          handle,
		Logger:      logger,
	}
	if storeHandle != nil {
		pricingService := &pricing.Service{DB: handle, Store: storeHandle}
		options.Sessions = auth.NewManager(storeHandle)
		options.Admin = admin.NewService(storeHandle, nil)
		options.LoginLimits = auth.NewLoginLimits(storeHandle, time.Now)
		options.RateLimits = auth.NewRateLimits(storeHandle, time.Now)
		options.Pricing = pricingService
		options.Costs = costs.New(handle, pricingService)
		options.Quality = &quality.Service{DB: handle}
		options.Alerts = alerts.New(handle)
	}
	server, err := web.New(options)
	if err != nil {
		return err
	}
	defer server.Close()

	listener, err := net.Listen("tcp", conf.Listen)
	if err != nil {
		return fmt.Errorf("無法綁定 %s：%w", conf.Listen, err)
	}

	httpServer := &http.Server{
		Handler:           server.Handler(),
		ReadHeaderTimeout: conf.ReadHeaderTimeout,
		IdleTimeout:       conf.IdleTimeout,
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- httpServer.Serve(listener) }()

	// Tests parse this exact line to discover the ephemeral port.
	fmt.Printf("vidora backend listening on http://%s\n", listener.Addr().String())
	logger.Info("vidora backend 已啟動",
		"addr", listener.Addr().String(),
		"static", conf.StaticDir,
		"database", databaseState(conf),
	)

	select {
	case <-ctx.Done():
		logger.Info("收到結束訊號，開始關閉")
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP 服務異常結束：%w", err)
		}
		return nil
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), conf.ShutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		_ = httpServer.Close()
		return fmt.Errorf("關閉 HTTP 服務逾時：%w", err)
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("HTTP 服務異常結束：%w", err)
	}
	logger.Info("vidora backend 已關閉")
	return nil
}

// openDatabase returns nil when no data directory is configured, which keeps a
// development server from touching production data by accident.
func openDatabase(ctx context.Context, conf config.Config, logger *slog.Logger) (*sql.DB, *store.Store, error) {
	if !conf.DatabaseEnabled() {
		logger.Warn("未設定資料目錄，這次啟動不會開啟資料庫（骨架模式）")
		return nil, nil, nil
	}
	key, err := db.KeyBytes(conf.DatabaseKey)
	if err != nil {
		return nil, nil, err
	}
	handle, err := db.Open(ctx, conf.DatabasePath(), key, db.Options{})
	if err != nil {
		return nil, nil, fmt.Errorf("無法開啟資料庫 %s：%w", conf.DatabasePath(), err)
	}
	if err := db.Verify(ctx, handle); err != nil {
		handle.Close()
		return nil, nil, fmt.Errorf("資料庫驗證失敗 %s：%w", conf.DatabasePath(), err)
	}
	populated, err := store.Populated(ctx, handle)
	if err != nil {
		handle.Close()
		return nil, nil, fmt.Errorf("無法檢查資料庫 %s：%w", conf.DatabasePath(), err)
	}
	if populated {
		version, err := store.CurrentVersion(ctx, handle)
		if err != nil {
			handle.Close()
			return nil, nil, fmt.Errorf("無法讀取資料庫版本 %s：%w", conf.DatabasePath(), err)
		}
		manifest, err := store.LoadManifest()
		if err != nil {
			handle.Close()
			return nil, nil, err
		}
		if version > manifest.LatestVersion {
			handle.Close()
			return nil, nil, fmt.Errorf(
				"資料庫版本 v%d 比程式支援的 v%d 新，請先升級 Vidora", version, manifest.LatestVersion)
		}
		if version < manifest.LatestVersion {
			// Until PR-13 the Python upgrader remains the supported path for
			// existing installations, so the Go server only opens them.
			logger.Warn("資料庫已存在但版本較舊，需先以 Python 版 Vidora 升級",
				"version", version, "supported", manifest.LatestVersion)
		}
	} else if _, err := store.Apply(ctx, handle); err != nil {
		handle.Close()
		return nil, nil, fmt.Errorf("資料庫遷移失敗 %s：%w", conf.DatabasePath(), err)
	}
	logger.Info("已開啟加密資料庫", "path", conf.DatabasePath())
	return handle, store.New(handle), nil
}

func databaseState(conf config.Config) string {
	if conf.DatabaseEnabled() {
		return "enabled"
	}
	return "disabled"
}
