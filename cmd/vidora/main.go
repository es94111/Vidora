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
	"log"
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
	"github.com/es94111/vidora/internal/logging"
	"github.com/es94111/vidora/internal/mcperrors"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/megas4"
	"github.com/es94111/vidora/internal/pricing"
	"github.com/es94111/vidora/internal/push"
	"github.com/es94111/vidora/internal/quality"
	"github.com/es94111/vidora/internal/resticcontrol"
	"github.com/es94111/vidora/internal/search"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/transport"
	"github.com/es94111/vidora/internal/tunnel"
	"github.com/es94111/vidora/internal/usage"
	"github.com/es94111/vidora/internal/web"
)

func main() {
	// 標準 log（部署信號處理、panic 復原等早期路徑）也寫 stdout 與遮蔽，與
	// slog 一致：容器日誌（docker logs／Synology Container Manager）可靠顯示
	// stdout，且 README 承諾所有字串都經全域遮蔽。
	log.SetOutput(logging.RedactWriter(os.Stdout, store.Redact))
	if err := run(); err != nil {
		// 與 run() 共用同一個 stdout logger：容器日誌（docker logs／Synology
		// Container Manager）只可靠顯示主程序 stdout/stderr，啟動失敗也必須
		// 出現在同一處。
		newLogger().Error("vidora backend 無法啟動", "error", err)
		os.Exit(1)
	}
}

// newLogger builds the process logger. It writes to stdout: container log
// viewers (docker logs, Synology Container Manager) reliably surface the
// container's stdout, while stderr-only output is easy to miss there. Every
// string attribute is masked through store.Redact (審查 B6), so third-party
// error text never leaks keys or tokens into centralized logs. Internal
// packages attach through logging.Forward.
func newLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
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
}

func run() error {
	// Register the deployment role signals before any slow startup work: an
	// unregistered SIGUSR1/2 keeps its default disposition, which terminates
	// the process, and role transitions legitimately arrive while the pool is
	// still booting (review NEW-1).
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
	oauthConfig := auth.Load()
	oauthEnabled, err := oauthConfig.Validate()
	if err != nil {
		return fmt.Errorf("登入設定無效：%w", err)
	}
	policy, err := transport.FromEnv()
	if err != nil {
		return err
	}
	if err := policy.ValidatePublicOAuth(oauthEnabled, oauthConfig.RedirectURI); err != nil {
		return err
	}
	if policy.Secure() && !conf.DatabaseEnabled() {
		return errors.New("公開部署需要設定 VIDORA_DATA_DIR 才能建立 Google 登入工作階段")
	}
	// The optional share-link secret gets the same strength bar: it MACs share
	// tokens and viewer cookies (審查 C3-4).
	if shareSecret := strings.TrimSpace(os.Getenv("VIDORA_SHARE_LINK_SECRET")); len(shareSecret) > 0 && len(shareSecret) < 32 {
		return fmt.Errorf("分享連結密鑰 VIDORA_SHARE_LINK_SECRET 過短，至少需要 32 字元")
	}
	// iPhone push is optional, but a half-configured APNs key must stop the
	// start instead of silently never notifying anyone.
	pushConfig, err := push.ConfigFromEnv(os.Getenv)
	if err != nil {
		return fmt.Errorf("推播設定無效：%w", err)
	}
	gates := gatesFor(conf.DeployRole)
	// The tunnel supervisor's role eligibility lives in this holder
	// from the start: the supervisor itself is only built once the
	// listener exists, but deploy signals (and their boot-window
	// replay) arrive before that, and their transitions must not be
	// lost for the tunnel (see tunnel_eligibility.go).
	tunnelEligibility := newTunnelEligibilityHolder(gates.tunnel)

	// 全域日誌遮罩（審查 B6）：任何 slog 字串屬性都經 store.Redact，第三方
	// 錯誤字串不得把金鑰或權杖帶進集中式日誌。輸出至 stdout，容器日誌
	// （docker logs／Synology Container Manager）才能可靠顯示。
	logger := newLogger()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// An interrupted online restore leaves a journal behind; roll it back before
	// the database is opened, like restore.recover_pending in server.py. Only the
	// active role may touch the shared data directory this way; candidate and
	// draining leave recovery to the current active instance.
	if conf.DatabaseEnabled() && gates.recoverPending && conf.DatabaseDriver != config.DatabasePostgres {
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
	var probeDB *sql.DB
	if handle != nil && db.IsPostgres(handle) {
		probeDB, err = db.OpenPostgresProbe(conf.DatabaseURL)
		if err != nil {
			return fmt.Errorf("無法設定 PostgreSQL 就緒檢查連線：%w", err)
		}
		defer probeDB.Close()
	}

	// Slow, retryable housekeeping that must not delay the moment the listener
	// accepts connections runs after Serve starts (see below). During a
	// deployment hand-off every second before the listen adds to the
	// unreachable window; only slow, retryable work belongs here (ReclaimOrphans
	// stays synchronous: tests/deploy pins the active-boot reclaim contract and
	// it is only a single-directory scan).
	var postListen func(context.Context) error

	// The Cloudflare Tunnel service and its supervisor are declared here
	// so the shutdown path below can stop cloudflared before the HTTP
	// server closes; both stay nil in skeleton mode (no database).
	var tunnelService *tunnel.Service
	var tunnelSupervisor *tunnel.Supervisor

	options := web.Options{
		StaticDir:   conf.StaticDir,
		Version:     conf.Version,
		Revision:    conf.Revision,
		BuildCommit: conf.BuildCommit,
		DB:          handle,
		ReadinessDB: probeDB,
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
		if origin := os.Getenv(resticcontrol.URLEnv); origin != "" {
			client, err := resticcontrol.NewClient(origin, os.Getenv(resticcontrol.TokenEnv))
			if err != nil {
				logger.Warn("無法啟用 Restic 管理介面", "error", err)
			}
			options.Restic = client
		}
		options.LoginLimits = auth.NewLoginLimits(storeHandle, time.Now)
		options.RateLimits = auth.NewRateLimits(storeHandle, time.Now)
		options.Pricing = pricingService
		options.Costs = costs.New(handle, pricingService)
		// 價格目錄補上價格後回補先前查無單價的估算；不接線時 unknown 列
		// 只能靠管理員手動存一筆價格才會被估計。
		pricingService.Backfill = func(ctx context.Context) (int, error) {
			result, err := options.Costs.RepriceMissing(ctx, 20000)
			return result.Estimated, err
		}
		options.Quality = &quality.Service{DB: handle}
		options.Alerts = alerts.New(handle)

		archiveService := archive.New(conf, key)
		archiveService.Handle = handle
		archiveService.Store = storeHandle
		if gates.migrateSchema && conf.DatabaseDriver != config.DatabasePostgres {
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

		if conf.DatabaseDriver != config.DatabasePostgres {
			googleAuth := auth.Load()
			options.GDrive = gdrive.New(handle, googleAuth.ClientID, googleAuth.ClientSecret,
				func(plain string) (string, error) { return adminService.SealSecret(plain, gdrive.TokenLabel) },
				func(ciphertext string) (string, error) { return adminService.OpenSecret(ciphertext, gdrive.TokenLabel) })
		}

		// MEGA S4: the connection settings live in the settings database
		// (secret key sealed with the same deployment key as the Drive
		// tokens). When enabled it takes over as the video storage backend
		// at startup; settings edits apply on the next start.
		megas4Service := megas4.New(handle,
			func(plain string) (string, error) { return adminService.SealSecret(plain, megas4.SecretLabel) },
			func(ciphertext string) (string, error) {
				return adminService.OpenSecret(ciphertext, megas4.SecretLabel)
			})
		// The migration of pre-existing videos reads the local media
		// tree (the same root BuildStorage uses for the local backend).
		megas4Service.MediaRoot = filepath.Join(conf.DataDir, "media")
		options.MegaS4 = megas4Service

		// Cloudflare Tunnel: the token lives in the settings database
		// (sealed with the same deployment key as the MEGA S4 secret).
		// The supervisor is built after the listener exists (below): its
		// health gate targets this process's own /readyz on loopback.
		tunnelService = tunnel.New(handle,
			func(plain string) (string, error) { return adminService.SealSecret(plain, tunnel.SecretLabel) },
			func(ciphertext string) (string, error) {
				return adminService.OpenSecret(ciphertext, tunnel.SecretLabel)
			})
		tunnelService.ConfigDB = probeDB
		options.Tunnel = tunnelService

		options.Backups = archiveService
		options.Shares = share.New(storeHandle)
		options.Search = search.New(adminService)
		options.Activity = activityService
		options.DataDir = conf.DataDir

		// The application surface: owner-scoped data, the media stores and the
		// sign-in machinery the /api, /auth, /media and /s routes need.
		storageConfig := media.StorageConfig{
			Bucket: os.Getenv("VIDORA_S3_BUCKET"),
			Region: os.Getenv("AWS_REGION"),
		}
		if megaStorage, wanted, err := megas4Service.Storage(ctx); err != nil {
			// An enabled-but-unusable MEGA S4 must not silently scatter
			// videos onto another backend, but it also must not brick the
			// deployment: warn loudly and keep the configured fallback so
			// an administrator can still sign in and fix the settings.
			logger.Error("MEGA S4 已啟用但無法使用，影片儲存改用既有設定", "error", err)
		} else if wanted {
			storageConfig.Override = megaStorage
			// megas4Service is the same instance the web layer receives
			// via options.MegaS4: flag that this process really runs on
			// the MEGA S4 backend, which unlocks the local-video
			// migration (it deletes verified local copies, so playback
			// must already read from the bucket).
			megas4Service.BackendActive = true
			logger.Info("影片儲存使用 MEGA S4")
		}
		storage, err := media.BuildStorage(conf.DataDir, storageConfig)
		if err != nil {
			return fmt.Errorf("無法建立媒體儲存：%w", err)
		}
		states := auth.NewStateStore(storeHandle)
		settings := environment()
		chatProvider := ai.EnvironmentChatProvider(settings)
		options.Store = storeHandle
		options.Media = storage
		options.Playback = media.NewPlaybackCache(storage, filepath.Join(conf.DataDir, "playback"))
		options.Playback.Logf = logging.Forward(logger)
		// An MP4 stored before direct playback was probed (1.88.0) is marked
		// playable when its copy is first requested, instead of being copied.
		options.Playback.OnDirectSource = func(key string) (bool, error) {
			return storeHandle.SetMediaWebPlayableByKey(context.Background(), key)
		}
		playbackBackfill := media.NewPlaybackBackfill(options.Playback, storeHandle)
		options.Storyboards = media.NewStoryboardCache(storage, filepath.Join(conf.DataDir, "storyboards"))
		options.Storyboards.Logf = logging.Forward(logger)
		options.SignIn = auth.NewSignIn(options.Sessions, storeHandle, auth.WithSignInActivity(loginActivity))
		options.States = states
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
		options.Jobs = jobs.NewService(storeHandle, 0, 0, 0, logging.Forward(logger))
		if pushConfig != nil {
			options.Push = &push.Notifier{
				Sender: push.NewClient(*pushConfig),
				Store:  storeHandle,
				Logger: logger,
			}
			logger.Info("iPhone 推播通知已啟用", "topic", pushConfig.Topic)
		}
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
			postListen = func(ctx context.Context) error {
				if err := mcpExport(ctx); err != nil {
					return fmt.Errorf("MCP 錯誤副本初次匯出：%w", err)
				}
				return nil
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
				// 結清孤兒 pending 成本列（中斷的 AI 請求留下的），並回補
				// 之後才取得價格的估算；不接線時 pending 列永遠無法結清，
				// 月報表 estimate_complete 永遠為 false。
				if options.Costs != nil {
					if _, err := options.Costs.Reconcile(ctx); err != nil {
						return err
					}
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
				if _, err := storeHandle.PruneDevices(ctx, 30); err != nil {
					return err
				}
				// Phones re-register on every launch; a month of silence means
				// the app is gone.
				_, err := storeHandle.PrunePushDevices(ctx, 30)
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
				if conf.DatabaseDriver == config.DatabasePostgres {
					return nil // Coolify manages the PostgreSQL backup schedule.
				}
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
			Playback: playbackBackfill.Tick,
		}
		if gates.maintenance {
			stopMaintenance := adminService.StartMaintenance(ctx, maintenance, time.Minute)
			defer stopMaintenance()
		}
	}

	// The refresher and the server must share one Policy so a Cloudflare range
	// update is visible to request handling without a restart.
	policy.StartCloudflareRefresh(ctx, logger)
	options.Policy = &policy

	server, err := web.New(options)
	if err != nil {
		return err
	}
	defer server.Close()
	stopLearning := server.StartAskPromptLearning(ctx, gates.claimJobs)
	defer stopLearning()
	stopReadingSpeech := server.StartReadingSpeechWorker(ctx, gates.claimJobs)
	defer stopReadingSpeech()
	stopPendingDeletions := server.StartPendingDeletionSweep(ctx, gates.claimJobs)
	defer stopPendingDeletions()

	// Handlers are registered by web.New, so the worker pool only starts once
	// every kind has somewhere to go.
	if options.Jobs != nil {
		if gates.claimJobs {
			options.Jobs.Start(ctx, true)
		} else {
			// Candidate and draining processes leave shared jobs untouched
			// until SIGUSR2 activates them and adopts the queued work.
			options.Jobs.Drain()
			options.Jobs.Start(ctx, false)
		}
		defer options.Jobs.Stop(10 * time.Second)
	}
	// Runtime role transitions ride the documented signals (see
	// docs/releases/v1.61.0.md): SIGUSR1 drains the pool (running jobs finish
	// under their lease, no new claims) and SIGUSR2 activates it and adopts
	// queued work. Without this wiring a drained or candidate pool could never
	// take work again, and jobs it accepted over HTTP stayed queued forever.
	signals.set(func() {
		server.SetAskPromptLearningActive(false)
		server.SetReadingSpeechActive(false)
		server.SetPendingDeletionsActive(false)
		if options.Jobs != nil {
			options.Jobs.Drain()
		}
		// A draining instance leaves the tunnel too: its pool takes no
		// new work, so public tunnel traffic must go to the active
		// replica. The supervisor is assigned below, after the
		// listener opens, so the transition goes through the
		// eligibility holder: recorded now, applied to the supervisor
		// the moment it is attached (and immediately once it is).
		tunnelEligibility.set(false)
		logger.Info("部署訊號：停止採納新工作（draining）")
	}, func() {
		if ctx.Err() != nil {
			// Shutdown is in flight: restarting the pool here would race the
			// deferred Stop below and abandon claimed jobs mid-run.
			return
		}
		server.SetAskPromptLearningActive(true)
		server.SetReadingSpeechActive(true)
		server.SetPendingDeletionsActive(true)
		if options.Jobs != nil {
			options.Jobs.Activate(ctx)
		}
		tunnelEligibility.set(true)
		logger.Info("部署訊號：恢復採納工作（active）")
	})
	// Un-wire the handlers before exit. The deferred Stop below runs after this
	// (LIFO), and set blocks until any in-flight transition finishes, so the
	// pool can never be restarted concurrently with — or after — its Stop.
	defer signals.set(func() {}, func() {})

	listener, err := net.Listen("tcp", conf.Listen)
	if err != nil {
		return fmt.Errorf("無法綁定 %s：%w", conf.Listen, err)
	}

	// Cloudflare Tunnel supervisor: cloudflared runs as a child of this
	// process (Pdeathsig ties it to Vidora's life on Linux) and only
	// while this instance's own /readyz passes — a sick Vidora takes
	// its tunnel replica down with it, so the edge fails over to the
	// healthy replica. A missing cloudflared binary or a bad token
	// lands the supervisor in its error state; Vidora itself never
	// crashes over the tunnel.
	if tunnelService != nil {
		readyzURL := tunnel.ReadinessURL(listener.Addr().String())
		// The probe is local by definition: a proxy-free transport keeps
		// an HTTP_PROXY from the environment from carrying it off-box.
		healthClient := &http.Client{
			Timeout:   3 * time.Second,
			Transport: &http.Transport{Proxy: nil},
		}
		tunnelSupervisor = tunnel.NewSupervisor(tunnelService, func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, readyzURL, nil)
			if err != nil {
				return err
			}
			resp, err := healthClient.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("本機 /readyz 回應 %s", resp.Status)
			}
			return nil
		})
		tunnelSupervisor.Logf = func(format string, args ...any) {
			logger.Info(fmt.Sprintf(format, args...))
		}
		// Tunnel participation follows the deployment role, like every
		// other shared side effect: the settings row is shared, but a
		// candidate or draining process — pool deliberately drained —
		// must not join the public tunnel. Attach before Start so the
		// first reconcile already honours it, and attach the holder's
		// current value — the boot gate as amended by any transition
		// replayed or received while the supervisor did not exist
		// yet — never the boot gate alone; the deploy signals above
		// keep it in step with runtime role transitions.
		tunnelEligibility.attach(tunnelSupervisor)
		tunnelService.AttachSupervisor(tunnelSupervisor)
		tunnelSupervisor.Start(ctx)
		defer tunnelSupervisor.Stop()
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

	// Deferred housekeeping runs behind the open listener; a failure only
	// logs instead of delaying or refusing the start.
	if postListen != nil {
		go func() {
			if err := postListen(ctx); err != nil {
				logger.Warn("啟動後檢查工作失敗", "error", err)
			}
		}()
	}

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
		// The tunnel replica leaves first: stop cloudflared (it
		// deregisters its connections on SIGTERM) before the HTTP
		// server stops answering, so the edge never routes to a
		// half-shut instance.
		if tunnelSupervisor != nil {
			tunnelSupervisor.Stop()
		}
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
	tunnel         bool // tunnel.Supervisor eligibility: joining the public tunnel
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
		tunnel:         active,
	}
}

// openDatabase returns nil when no data directory is configured, which keeps a
// development server from touching production data by accident.
func openDatabase(ctx context.Context, conf config.Config, logger *slog.Logger) (*sql.DB, *store.Store, []byte, error) {
	if !conf.DatabaseEnabled() {
		logger.Warn("未設定資料目錄，這次啟動不會開啟資料庫（骨架模式）")
		return nil, nil, nil, nil
	}
	// PostgreSQL is the only runtime backend; config.Load has already
	// rejected every other driver. The returned key stays nil: it only ever
	// unlocked the legacy SQLCipher file, and the archive service uses it
	// solely for .vdb file handling, which PostgreSQL deployments skip.
	dbName := "PostgreSQL"
	handle, err := db.OpenPostgres(ctx, conf.DatabaseURL)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("無法開啟資料庫 %s：%w", dbName, err)
	}

	populated, err := store.Populated(ctx, handle)
	if err != nil {
		handle.Close()
		return nil, nil, nil, fmt.Errorf("無法檢查資料庫 %s：%w", dbName, err)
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
			return nil, nil, nil, fmt.Errorf("無法讀取資料庫版本 %s：%w", dbName, err)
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
			conf.DeployRole, dbName)
	}
	// Apply creates fresh schemas step by step and brings a populated database
	// through the pending steps that are safe to replay on existing rows.
	if gates.migrateSchema {
		if _, err := store.Apply(ctx, handle); err != nil {
			handle.Close()
			return nil, nil, nil, fmt.Errorf("資料庫遷移失敗 %s：%w", dbName, err)
		}
	}
	logger.Info("已開啟資料庫", "database", dbName)
	return handle, store.New(handle), nil, nil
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
