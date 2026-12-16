package admin

import (
	"context"
	"os/exec"
	"syscall"
	"time"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/store"
)

// Health mirrors admin.health. Checks that need deployment wiring can be
// injected; the defaults read the same environment the server process sees.
type HealthOptions struct {
	DatabaseCheck func(context.Context) store.DatabaseHealth
	LookPath      func(string) (string, error)
	DiskUsage     func(string) (total, free uint64, err error)
}

func (s *Service) dataDir() string {
	if directory := s.env("VIDORA_DATA_DIR"); directory != "" {
		return directory
	}
	return "."
}

// Health checks the application database and local resources without calling AI services.
func (s *Service) Health(ctx context.Context, options HealthOptions) (map[string]any, error) {
	lookPath := options.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	diskUsage := options.DiskUsage
	if diskUsage == nil {
		diskUsage = diskSpace
	}
	checks := []map[string]any{}
	database := s.checkDatabase(ctx, options)
	detail := "目前 PostgreSQL 資料庫連線正常。"
	if !database.Connected {
		detail = "無法連線至目前的 PostgreSQL 資料庫。"
	}
	checks = append(checks, map[string]any{
		"name": "PostgreSQL", "status": ternary(database.Connected, "ok", "error"), "detail": detail,
	})
	total, free, diskErr := diskUsage(s.dataDir())
	checks = append(checks, map[string]any{
		"name": "儲存空間", "status": ternary(free > 1024*1024*1024, "ok", "warning"),
		"detail": "資料目錄所在磁碟；不包含遠端 S3 容量。",
	})
	for _, command := range []string{"ffmpeg", "ffprobe"} {
		_, err := lookPath(command)
		name := "FFmpeg"
		if command == "ffprobe" {
			name = "FFprobe"
		}
		detail := "未安裝或不在 PATH"
		if err == nil {
			detail = "可用"
		}
		checks = append(checks, map[string]any{
			"name": name, "status": ternary(err == nil, "ok", "warning"), "detail": detail,
		})
	}
	loginOK := s.env("VIDORA_GOOGLE_CLIENT_ID") != "" && len(access.Emails("admin")) > 0
	checks = append(checks, map[string]any{
		"name": "Google 登入 / 管理員", "status": ternary(loginOK, "ok", "warning"),
		"detail": "管理員僅由 VIDORA_ADMIN_EMAILS 指定。",
	})
	_, cipherErr := s.cipher("health")
	checks = append(checks, map[string]any{
		"name": "AI 金鑰加密", "status": ternary(cipherErr == nil, "ok", "warning"),
		"detail": ternary(cipherErr == nil, "AES-256-GCM 已設定", "請設定 VIDORA_KEY_ENCRYPTION_KEY 與加密依賴"),
	})
	for _, entry := range []struct {
		name string
		kind string
	}{{"對話服務", "chat"}, {"轉錄服務", "transcription"}} {
		ready := s.providerReady(ctx, entry.kind)
		detail := "未設定、已停用或金鑰無法解密"
		if ready {
			detail = "設定可用（未連線測試）"
		}
		checks = append(checks, map[string]any{
			"name": entry.name, "status": ternary(ready, "ok", "warning"), "detail": detail,
		})
	}
	mediaDetail := "本機資料目錄"
	if s.env("VIDORA_S3_BUCKET") != "" {
		mediaDetail = "S3（僅設定，未測試連線）"
	}
	checks = append(checks, map[string]any{"name": "媒體儲存", "status": "ok", "detail": mediaDetail})

	overall := "ok"
	for _, item := range checks {
		if item["status"] == "error" {
			overall = "error"
			break
		}
		if item["status"] == "warning" {
			overall = "warning"
		}
	}
	if diskErr != nil {
		total, free = 0, 0
	}
	return map[string]any{
		"status": overall, "checks": checks,
		"storage": map[string]any{
			"total_bytes": total, "free_bytes": free, "database_bytes": database.SizeBytes.Int64,
			"database_size_available": database.SizeBytes.Valid,
		},
		"checked_at": store.FormatTimestamp(s.Now()),
	}, nil
}

func (s *Service) checkDatabase(ctx context.Context, options HealthOptions) store.DatabaseHealth {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if options.DatabaseCheck != nil {
		return options.DatabaseCheck(ctx)
	}
	return s.Store.CheckDatabase(ctx)
}

func (s *Service) providerReady(ctx context.Context, kind string) bool {
	providers, err := s.ManagedProviders(ctx, kind)
	if err != nil {
		return false
	}
	if len(providers) == 0 {
		if kind == "transcription" {
			value := ai.EnvironmentTranscriptionProvider(s.Environment)
			return ai.HasAPIKey(value)
		}
		value := ai.EnvironmentChatProvider(s.Environment)
		return ai.HasAPIKey(value)
	}
	// A keyed 備援 keeps the capability ready while the primary recovers.
	for _, provider := range providers {
		if provider.APIKey != "" {
			return true
		}
	}
	return false
}

func ternary(ok bool, yes, no string) string {
	if ok {
		return yes
	}
	return no
}

// diskSpace reads the filesystem holding the data directory. The platform
// struct fields are converted explicitly so the same code builds on Linux and
// Darwin.
func diskSpace(directory string) (uint64, uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(directory, &stat); err != nil {
		return 0, 0, err
	}
	block := uint64(stat.Bsize)
	return uint64(stat.Blocks) * block, uint64(stat.Bavail) * block, nil
}
