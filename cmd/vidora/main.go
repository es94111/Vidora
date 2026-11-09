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
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/activity"
	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/alerts"
	"github.com/es94111/vidora/internal/archive"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/config"
	"github.com/es94111/vidora/internal/costs"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/gdrive"
	"github.com/es94111/vidora/internal/geoip"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/limits"
	"github.com/es94111/vidora/internal/mcperrors"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/pricing"
	"github.com/es94111/vidora/internal/quality"
	"github.com/es94111/vidora/internal/search"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/transport"
	"github.com/es94111/vidora/internal/usage"
	"github.com/es94111/vidora/internal/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("vidora backend 無法啟動", "error", err)
		os.Exit(1)
	}
}

func run() error {
	// Register the deployment role signals before any slow startup work: an
	// unregistered SIGUSR1/2 would terminate the process, and deploy-recover
	// legitimately signals colours while they are still booting (review NEW-1).
	signals := newDeploySignalTarget()

	listen := flag.String("listen", "", "監聽位址（host:port）；預設讀取 VIDORA_HOST / VIDORA_PORT")
	staticDir := flag.String("static", "", "靜態檔案目錄；預設為 static")
	dataDir := flag.String("data-dir", "", "資料目錄；未設定時不開啟資料庫，預設不讀寫正式資料")
	flag.Parse()

	conf, err := config.Load(*listen, *staticDir, *dataDir)
	if err != nil {
		return err
	}
	// Refuse to start on weak sign-in material: a brute-forceable session
	// secret lets anyone mint an admin cookie (README 承諾啟動時會拒絕不完整的
	// OAuth 設定，此處兌現；完全未設定登入仍是合法的本機模式）。
	if _, err := auth.Load().Validate(); err != nil {
		return fmt.Errorf("登入設定無效：%w", err)
	}
	// The optional share-link secret gets the same strength bar: it MACs share
	// tokens and viewer cookies (審查 C3-4).
	if shareSecret := strings.TrimSpace(os.Getenv("VIDORA_SHARE_LINK_SECRET")); len(shareSecret) > 0 && len(shareSecret) < 32 {
		return fmt.Errorf("分享連結密鑰 VIDORA_SHARE_LINK_SECRET 過短，至少需要 32 字元")
	}
	gates := gatesFor(conf.DeployRole)
	var deployDrain, deployActivate func()

	// 全域日誌遮罩（審查 B6）：任何 slog 字串屬性都經 store.Redact，第三方
	// 錯誤字串不得把金鑰或權杖帶進集中式日誌。
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
		ReplaceAttr: func(groups []string, attr slog.Attr) slog.Attr {
			switch attr.Value.Kind() {
			case slog.KindString:
				attr.Value = slog.StringValue(store.Redact(attr.Value.String()))
			case slog.KindAny, slog.KindTime:
				// "error", err 之類的 KindAny 也可能是敏感字串（審查 B2）。
				attr.Value = slog.StringValue(store.Redact(fmt.Sprint(attr.Value.Any())))
			}
			return attr
		},
	}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// An interrupted online restore leaves a journal behind; roll it back before
	// the database is opened, like restore.recover_pending in server.py. Only the
	// active role may touch the shared data directory this way; candidate and
	// draining leave recovery to the current active instance.
	if conf.DatabaseEnabled() && gates.recoverPending {
		key, err := db.KeyBytes(conf.DatabaseKey)
		if err != nil {
			return err
		}
		recovered, err := archive.New(conf, key).RecoverPending(ctx, "server-startup")
		if err != nil {
			logger.Error("無法復原中斷的還原", "error", err)
		} else if recovered.Recovered {
			logger.Info("已復原中斷的還原", "restored", strings.Join(recovered.Restored, ", "))
		}
	}

	handle, storeHandle, key, err := openDatabase(ctx, conf, logger)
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
		if gates.cleanupOrphans {
			media.ReclaimOrphans(ctx, storeHandle, conf.DataDir)
		}
		uploads := media.NewRegistryFromEnv(storeHandle)
		options.Uploads = uploads
		pricingService := &pricing.Service{DB: handle, Store: storeHandle}
		adminService := admin.NewService(storeHandle, nil)
		limitsCatalog := limits.New(limits.DefaultPath(os.Getenv, conf.DataDir))
		if err := limitsCatalog.Ensure(); err != nil {
			logger.Warn("無法建立 AI 限額目錄檔案（服務將沿用各自的 RPM／TPM／RPD）", "error", err)
		}
		adminService.Limits = limitsCatalog
		if gates.syncUsers {
			if err := adminService.SyncUsers(ctx); err != nil {
				return fmt.Errorf("無法同步管理員帳號：%w", err)
			}
		}
		options.Sessions = auth.NewManager(storeHandle)
		options.Admin = adminService
		options.LoginLimits = auth.NewLoginLimits(storeHandle, time.Now)
		options.RateLimits = auth.NewRateLimits(storeHandle, time.Now)
		options.Pricing = pricingService
		options.Costs = costs.New(handle, pricingService)
		options.Quality = &quality.Service{DB: handle}
		options.Alerts = alerts.New(handle)

		archiveService := archive.New(conf, key)
		archiveService.Handle = handle
		archiveService.Store = storeHandle
		if gates.migrateSchema {
			if err := archiveService.InstallSchema(ctx); err != nil {
				return fmt.Errorf("無法建立備份資料表：%w", err)
			}
		}
		archiveService.ErrorID = func(kind, detail, owner, operation string) (string, error) {
			return admin.RecordError(context.Background(), handle, kind, detail,
				admin.ServiceError{Owner: owner, Operation: operation})
		}
		archiveService.SyncUsers = adminService.SyncUsers
		archiveService.Redact = adminService.CredentialRedactor(ctx)

		activityService := activity.New(adminService)
		locator := geoip.New(geoip.Options{DB: handle, Provider: os.Getenv("VIDORA_GEOIP_PROVIDER")})
		// The device fingerprint HMAC key derives from the session secret: no
		// extra configuration, and rotating the secret rotates every fingerprint.
		loginActivity := account.NewActivity(storeHandle, locator, time.Now,
			store.DevicePepper(auth.Load().SessionSecret))

		// Google Drive backup reuses the deployment's Google sign-in OAuth
		// project; the token bundle is sealed with the AI key encryption key
		// and never leaves the server in a response.
		googleAuth := auth.Load()
		options.GDrive = gdrive.New(handle, googleAuth.ClientID, googleAuth.ClientSecret,
			func(plain string) (string, error) { return adminService.SealSecret(plain, gdrive.TokenLabel) },
			func(ciphertext string) (string, error) { return adminService.OpenSecret(ciphertext, gdrive.TokenLabel) })

		options.Backups = archiveService
		options.Shares = share.New(storeHandle)
		options.Search = search.New(adminService)
		options.Activity = activityService
		options.DataDir = conf.DataDir

		// The application surface: owner-scoped data, the media stores and the
		// sign-in machinery the /api, /auth, /media and /s routes need.
		storage, err := media.BuildStorage(conf.DataDir, media.StorageConfig{
			Bucket: os.Getenv("VIDORA_S3_BUCKET"),
			Region: os.Getenv("AWS_REGION"),
		})
		if err != nil {
			return fmt.Errorf("無法建立媒體儲存：%w", err)
		}
		states := auth.NewStateStore(storeHandle)
		settings := environment()
		chatProvider := ai.EnvironmentChatProvider(settings)
		options.Store = storeHandle
		options.Media = storage
		options.Playback = media.NewPlaybackCache(storage, filepath.Join(conf.DataDir, "playback"))
		options.Storyboards = media.NewStoryboardCache(storage, filepath.Join(conf.DataDir, "storyboards"))
		options.SignIn = auth.NewSignIn(options.Sessions, storeHandle, auth.WithSignInActivity(loginActivity))
		options.States = states
		options.DeployMode = string(conf.DeployMode)
		options.DeployRole = string(conf.DeployRole)
		options.Turnstile = auth.NewVerifier(states, func() (auth.TurnstileConfig, error) {
			return auth.TurnstileConfigFromEnv(auth.Load())
		})
		options.LoginActivity = loginActivity
		options.GeoIP = locator
		options.Usage = usage.New(handle, options.Shares, options.Costs)
		options.Environment = settings
		wiredUsage := options.Usage
		adminService.Complete = func(ctx context.Context, owner, operation string,
			messages []map[string]any, provider ai.Provider) (string, error) {
			converted := make([]ai.Message, 0, len(messages))
			for _, message := range messages {
				converted = append(converted, ai.Message{
					Role:    fmt.Sprint(message["role"]),
					Content: message["content"],
				})
			}
			callback := func() (any, error) {
				client := &http.Client{Timeout: admin.TestCompletionTimeout}
				chat := ai.ChatClient{Client: client}
				return chat.Complete(ctx, provider, converted, false)
			}
			response, failure := wiredUsage.Call(ctx, &usage.Context{Owner: owner, Operation: operation},
				web.UsageProvider(provider), "chat", callback)
			if failure != nil {
				return "", failure
			}
			decoded, ok := response.(map[string]any)
			if !ok {
				return "", fmt.Errorf("AI 服務沒有傳回任何回答")
			}
			return ai.ChatReply(decoded)
		}
		adminService.Transcribe = func(ctx context.Context, owner, operation, audioPath string,
			provider ai.Provider) (map[string]any, error) {
			callback := func() (any, error) {
				client := &http.Client{Timeout: ai.ChatTimeoutSeconds * time.Second}
				return ai.TranscribeAudio(ctx, client, provider, audioPath, "")
			}
			response, failure := wiredUsage.Call(ctx, &usage.Context{Owner: owner, Operation: operation},
				web.UsageProvider(provider), "transcription", callback)
			if failure != nil {
				return nil, failure
			}
			decoded, ok := response.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("轉錄服務沒有回傳任何結果")
			}
			return decoded, nil
		}
		options.Jobs = jobs.NewService(storeHandle, 0, 0, 0, func(message string) {
			logger.Info(message)
		})
		options.AIAvailable = ai.HasAPIKey(chatProvider)
		options.VisionAvailable = ai.VisionAvailable(chatProvider, settings)
		options.TranscriptionAvailable = ai.HasAPIKey(ai.EnvironmentTranscriptionProvider(settings))
		// Share playback events are authorized through the share service.
		activityService.Shares = options.Shares

		// C3-2：VIDORA_MCP_DATABASE_KEY 拆出時，維護一份去識別化的
		// service_errors 副本給 MCP 工具，讓外流的 MCP 金鑰只能讀到這些列，
		// 而不是整座資料庫。
		mcpExport := func(context.Context) error { return nil }
		if raw := strings.TrimSpace(os.Getenv("VIDORA_MCP_DATABASE_KEY")); raw != "" {
			exportKey, keyErr := db.KeyBytes(raw)
			if keyErr != nil {
				return fmt.Errorf("VIDORA_MCP_DATABASE_KEY：%w", keyErr)
			}
			exportHandle, openErr := db.Open(ctx,
				filepath.Join(conf.DataDir, mcperrors.ExportFileName), exportKey, db.Options{})
			if openErr != nil {
				return fmt.Errorf("無法建立 MCP 錯誤副本：%w", openErr)
			}
			var exportMu sync.Mutex
			lastExport := time.Time{}
			mcpExport = func(ctx context.Context) error {
				// 每小時最多整份匯出一次即可（審查 B3）：副本是輔助資料，
				// 每分鐘重掃只會白佔唯一的資料庫連線。
				exportMu.Lock()
				defer exportMu.Unlock()
				if time.Since(lastExport) < time.Hour {
					return nil
				}
				if err := mcperrors.ExportServiceErrors(ctx, handle, exportHandle); err != nil {
					return err
				}
				lastExport = time.Now()
				return nil
			}
			if err := mcpExport(ctx); err != nil {
				return fmt.Errorf("MCP 錯誤副本初次匯出：%w", err)
			}
		}

		maintenance := admin.MaintenanceSteps{
			Retention: func(ctx context.Context) error {
				// The periodic maintenance steps must keep running even when the MCP
				// sidecar export fails (審查 B3): run it last and never fail the step.
				// 修復程序中斷遺留的 "running" 用量列。
				if err := wiredUsage.RepairStale(ctx); err != nil {
					return err
				}
				_, err := adminService.Cleanup(ctx, "system", false)
				if err != nil {
					return err
				}
				if exportErr := mcpExport(ctx); exportErr != nil {
					logger.Warn("MCP 錯誤副本匯出失敗", "error", exportErr)
				}
				return nil
			},
			Activity: func(ctx context.Context) error {
				_, err := activityService.Prune(ctx)
				return err
			},
			Alerts: func(ctx context.Context) error {
				_, err := options.Alerts.Tick(ctx)
				return err
			},
			RateLimits: func(ctx context.Context) error {
				_, err := options.RateLimits.Prune(ctx, 30)
				return err
			},
			UserSessions: func(ctx context.Context) error {
				_, err := storeHandle.PruneDevices(ctx, 30)
				return err
			},
			LoginActivity: func(ctx context.Context) error {
				_, err := loginActivity.Prune(ctx, account.ActivityRetentionDays)
				return err
			},
			GeoIP: func(ctx context.Context) error {
				_, err := locator.Prune(ctx, 2)
				return err
			},
			Backups: func(ctx context.Context) error {
				_, err := archiveService.Tick(ctx)
				return err
			},
			AuthEphemeral: func(ctx context.Context) error {
				return states.Prune(ctx)
			},
			Uploads: func(context.Context) error {
				uploads.Cleanup()
				return nil
			},
			Pricing: func(ctx context.Context) error {
				pricingService.Tick(ctx)
				return nil
			},
		}
		// deployDuties owns the runtime "active" duties beyond the job pool:
		// the maintenance loop and account sync follow the role too, so a
		// cutover hands them over instead of leaving them with the retired
		// colour (review issue 2).
		var stopMaintenance func()
		duties := &deployDuties{
			startWork: func() {
				stopMaintenance = adminService.StartMaintenance(ctx, maintenance, time.Minute)
			},
			stopWork: func() {
				if stopMaintenance != nil {
					stopMaintenance()
					stopMaintenance = nil
				}
			},
		}
		if gates.maintenance {
			duties.start()
		}
		defer duties.stop()
		deployDrain = func() {
			options.Jobs.Drain()
			duties.stop()
			logger.Info("部署訊號：停止採納新工作（draining）")
		}
		deployActivate = func() {
			options.Jobs.Activate(ctx)
			duties.start()
			_ = adminService.SyncUsers(ctx)
			logger.Info("部署訊號：恢復採納工作（active）")
		}
	}

	// The refresher and the server must share one Policy so a Cloudflare range
	// update is visible to request handling without a restart.
	policy, err := transport.FromEnv()
	if err != nil {
		return err
	}
	policy.StartCloudflareRefresh(ctx, logger)
	options.Policy = &policy

	server, err := web.New(options)
	if err != nil {
		return err
	}
	defer server.Close()

	// Handlers are registered by web.New, so the worker pool only starts once
	// every kind has somewhere to go.
	if options.Jobs != nil {
		if gates.claimJobs {
			options.Jobs.Start(ctx, true)
		} else {
			// candidate and draining run the pool drained: no adoption, no new
			// claims. Activate (the cutover transition) reopens it.
			options.Jobs.Drain()
			options.Jobs.Start(ctx, false)
		}
		defer options.Jobs.Stop(10 * time.Second)
	}
	// Wire the role handlers once the pool and duties exist; a transition that
	// arrived during boot is replayed here instead of being lost.
	signals.set(deployDrain, deployActivate)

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
	go func() {
		// A panic inside Serve must surface as a serve error, not end the
		// process (審查 B12).
		defer func() {
			if recovered := recover(); recovered != nil {
				serveErr <- fmt.Errorf("HTTP 伺服器發生未預期錯誤：%v", recovered)
			}
		}()
		serveErr <- httpServer.Serve(listener)
	}()

	// Tests parse this exact line to discover the ephemeral port.
	fmt.Printf("vidora backend listening on http://%s\n", listener.Addr().String())
	logger.Info("vidora backend 已啟動",
		"addr", listener.Addr().String(),
		"static", conf.StaticDir,
		"database", databaseState(conf),
		"role", string(conf.DeployRole),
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

// deployDuties serialises the runtime "active" duties so repeated role
// signals stay idempotent: start runs the work once, stop tears it down once.
type deployDuties struct {
	mu        sync.Mutex
	started   bool
	startWork func()
	stopWork  func()
}

func (d *deployDuties) start() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.started {
		return
	}
	d.startWork()
	d.started = true
}

func (d *deployDuties) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.started {
		return
	}
	d.stopWork()
	d.started = false
}

// startupGates lists the startup side effects a deployment role may perform.
// Every side effect gets its own gate so tests can pin each one per role: only
// active mutates shared data or takes work at startup; candidate and draining
// start read-only with a drained worker pool (see gatesFor).
type startupGates struct {
	recoverPending bool // archive.RecoverPending: rolls interrupted restores back
	migrateSchema  bool // store.Apply + archive.InstallSchema: schema writes
	syncUsers      bool // admin.SyncUsers: account rows
	cleanupOrphans bool // media.ReclaimOrphans: deletes unowned/expired upload temp files
	maintenance    bool // admin.StartMaintenance: prune/backup/alerts ticks
	claimJobs      bool // jobs adoption and claims
}

func gatesFor(role config.DeployRole) startupGates {
	active := role == config.DeployActive
	return startupGates{
		recoverPending: active,
		migrateSchema:  active,
		syncUsers:      active,
		cleanupOrphans: active,
		maintenance:    active,
		claimJobs:      active,
	}
}

// openDatabase returns nil when no data directory is configured, which keeps a
// development server from touching production data by accident.
func openDatabase(ctx context.Context, conf config.Config, logger *slog.Logger) (*sql.DB, *store.Store, []byte, error) {
	if !conf.DatabaseEnabled() {
		logger.Warn("未設定資料目錄，這次啟動不會開啟資料庫（骨架模式）")
		return nil, nil, nil, nil
	}
	key, err := db.KeyBytes(conf.DatabaseKey)
	if err != nil {
		return nil, nil, nil, err
	}
	handle, err := db.Open(ctx, conf.DatabasePath(), key, db.Options{})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("無法開啟資料庫 %s：%w", conf.DatabasePath(), err)
	}
	if err := db.Verify(ctx, handle); err != nil {
		handle.Close()
		return nil, nil, nil, fmt.Errorf("資料庫驗證失敗 %s：%w", conf.DatabasePath(), err)
	}
	populated, err := store.Populated(ctx, handle)
	if err != nil {
		handle.Close()
		return nil, nil, nil, fmt.Errorf("無法檢查資料庫 %s：%w", conf.DatabasePath(), err)
	}
	manifest, err := store.LoadManifest()
	if err != nil {
		handle.Close()
		return nil, nil, nil, err
	}
	gates := gatesFor(conf.DeployRole)
	if populated {
		version, err := store.CurrentVersion(ctx, handle)
		if err != nil {
			handle.Close()
			return nil, nil, nil, fmt.Errorf("無法讀取資料庫版本 %s：%w", conf.DatabasePath(), err)
		}
		if version > manifest.LatestVersion {
			handle.Close()
			return nil, nil, nil, fmt.Errorf(
				"資料庫版本 v%d 比程式支援的 v%d 新，請先升級 Vidora", version, manifest.LatestVersion)
		}
		if !gates.migrateSchema && version < manifest.LatestVersion {
			// candidate and draining never migrate shared data: a candidate that
			// upgraded the schema before cutover would strand the active instance
			// on rollback, so refuse to start instead.
			handle.Close()
			return nil, nil, nil, fmt.Errorf(
				"部署角色 %s 不執行資料庫遷移（v%d → v%d），請由 active 角色或維護流程完成升級",
				conf.DeployRole, version, manifest.LatestVersion)
		}
	} else if !gates.migrateSchema {
		handle.Close()
		return nil, nil, nil, fmt.Errorf(
			"部署角色 %s 不建立新資料庫：資料目錄 %s 沒有既有資料，請確認資料掛載與現役狀態",
			conf.DeployRole, conf.DatabasePath())
	}
	// Apply creates fresh schemas step by step and brings a populated database
	// through the pending steps that are safe to replay on existing rows.
	if gates.migrateSchema {
		if _, err := store.Apply(ctx, handle); err != nil {
			handle.Close()
			return nil, nil, nil, fmt.Errorf("資料庫遷移失敗 %s：%w", conf.DatabasePath(), err)
		}
	}
	logger.Info("已開啟加密資料庫", "path", conf.DatabasePath())
	return handle, store.New(handle), key, nil
}

// environment reads the process environment into the map the provider
// resolution expects.
func environment() map[string]string {
	settings := map[string]string{}
	for _, entry := range os.Environ() {
		name, value, found := strings.Cut(entry, "=")
		if found {
			settings[name] = value
		}
	}
	return settings
}

func databaseState(conf config.Config) string {
	if conf.DatabaseEnabled() {
		return "enabled"
	}
	return "disabled"
}
