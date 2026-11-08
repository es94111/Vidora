package admin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// Health mirrors admin.health. Checks that need deployment wiring can be
// injected; the defaults read the same environment the server process sees.
type HealthOptions struct {
	DatabaseCheck func(context.Context) error
	LookPath      func(string) (string, error)
	DiskUsage     func(string) (total, free uint64, err error)
	DatabaseBytes func() (int64, error)
}

func (s *Service) dbPath() string {
	if path := s.env("VIDORA_DATABASE_PATH"); path != "" {
		return path
	}
	if directory := s.env("VIDORA_DATA_DIR"); directory != "" {
		return filepath.Join(directory, "vidora.sqlite3")
	}
	return ""
}

func (s *Service) dataDir() string {
	if directory := s.env("VIDORA_DATA_DIR"); directory != "" {
		return directory
	}
	return "."
}

// Health reports operator-facing readiness without touching the network.
func (s *Service) Health(ctx context.Context, options HealthOptions) (map[string]any, error) {
	check := options.DatabaseCheck
	if check == nil {
		check = func(ctx context.Context) error { return db.Verify(ctx, s.Store.DB()) }
	}
	lookPath := options.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	diskUsage := options.DiskUsage
	if diskUsage == nil {
		diskUsage = diskSpace
	}
	checks := []map[string]any{}
	databaseOK := check(ctx) == nil
	checks = append(checks, map[string]any{
		"name": "SQLite", "status": status(databaseOK, "error"),
		"detail": "SQLCipher 整體加密、快速完整性與頁面認證檢查",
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
	databaseBytes := int64(0)
	if options.DatabaseBytes != nil {
		databaseBytes, _ = options.DatabaseBytes()
	} else if path := s.dbPath(); path != "" {
		if info, err := os.Stat(path); err == nil {
			databaseBytes = info.Size()
		}
	}
	if diskErr != nil {
		total, free = 0, 0
	}
	return map[string]any{
		"status": overall, "checks": checks,
		"storage": map[string]any{
			"total_bytes": total, "free_bytes": free, "database_bytes": databaseBytes,
		},
		"checked_at": store.FormatTimestamp(s.Now()),
	}, nil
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

func status(ok bool, failure string) string {
	if ok {
		return "ok"
	}
	return failure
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
