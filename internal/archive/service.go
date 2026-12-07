package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/config"
	"github.com/es94111/vidora/internal/db"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/version"
)

// RegistryLimit caps the backup registry so an operator cannot fill the disk
// with abandoned rows.
const RegistryLimit = 100

// ClaimSeconds is how long a running backup may hold its advisory claim.
const ClaimSeconds = 3600

// Backup is one admin_backups row.
type Backup struct {
	ID          string   `json:"id"`
	Status      string   `json:"status"`
	CreatedAt   float64  `json:"created_at"`
	FinishedAt  *float64 `json:"finished_at"`
	SizeBytes   int64    `json:"size_bytes"`
	SHA256      string   `json:"sha256"`
	StorageMode string   `json:"storage_mode"`
	Error       string   `json:"error"`
	ClaimUntil  float64  `json:"claim_until"`
}

// MediaFile is one regular file below the media root.
type MediaFile struct {
	// Rel is the POSIX-style path relative to the media root.
	Rel string
	// Path is the absolute path on disk.
	Path string
	// Size is the file size in bytes.
	Size int64
}

// Service is the encrypted backup registry. One Service per process owns the
// coordination locks; every mutation goes through it.
type Service struct {
	Config   config.Config
	Key      []byte
	Handle   *sql.DB
	Store    *store.Store
	Locks    *Locks
	Activity *Activity

	// Now supplies the wall clock for registry rows; tests freeze it.
	Now func() time.Time
	// Mode reports the effective storage backend: "local" or "s3".
	Mode func() string
	// ErrorID persists an unexpected failure and returns its public id. PR-11c
	// wires this to admin.record_error; a nil hook only drops the id suffix.
	ErrorID func(kind, detail, owner, operation string) (string, error)
	// Redact strips known credentials from a failure detail before it is
	// recorded. A nil hook keeps the already-redacted generic text.
	Redact func(string) string
	// SyncUsers re-installs operator accounts after an online restore.
	SyncUsers func(ctx context.Context) error

	downloads atomic.Int64

	workerMu   sync.Mutex
	workerBusy bool
	workerDone chan struct{}
	workerErr  error
}

var backupIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var dailyUTCPattern = regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)

// New builds a Service that is not yet connected to a database.
func New(cfg config.Config, key []byte) *Service {
	return &Service{
		Config:   cfg,
		Key:      key,
		Locks:    NewLocks(cfg.DataDir),
		Activity: NewActivity(cfg.DataDir),
		Now:      time.Now,
		Mode:     StorageMode,
		Redact:   store.Redact,
	}
}

// StorageMode reports the deployment's storage backend, matching backups._mode.
func StorageMode() string {
	if strings.TrimSpace(os.Getenv("VIDORA_S3_BUCKET")) != "" {
		return ModeS3
	}
	return ModeLocal
}

// AppVersion mirrors vidora.app_version: the CI-injected version or the
// development fallback recorded in manifests.
func AppVersion() string {
	if value := strings.TrimSpace(os.Getenv("VIDORA_VERSION")); value != "" {
		return value
	}
	return version.Version
}

// Connect opens the writable database handle and installs the registry schema.
func Connect(ctx context.Context, cfg config.Config, key []byte) (*Service, error) {
	handle, err := db.Open(ctx, cfg.DatabasePath(), key, db.Options{})
	if err != nil {
		return nil, err
	}
	service := New(cfg, key)
	service.Handle = handle
	service.Store = store.New(handle)
	if err := service.InstallSchema(ctx); err != nil {
		handle.Close()
		return nil, err
	}
	return service, nil
}

// Close releases the database handle.
func (s *Service) Close() error {
	if s.Handle == nil {
		return nil
	}
	return s.Handle.Close()
}

// InstallSchema creates the registry tables; migrations already do this, so a
// re-run is a no-op kept for parity with backups.install_schema.
func (s *Service) InstallSchema(ctx context.Context) error {
	statements := []string{
		"CREATE TABLE IF NOT EXISTS admin_backup_settings (id INTEGER PRIMARY KEY CHECK(id=1), payload TEXT NOT NULL, last_day TEXT NOT NULL DEFAULT '')",
		"CREATE TABLE IF NOT EXISTS admin_backups (id TEXT PRIMARY KEY, status TEXT NOT NULL, created_at REAL NOT NULL, finished_at REAL, size_bytes INTEGER NOT NULL DEFAULT 0, sha256 TEXT NOT NULL DEFAULT '', storage_mode TEXT NOT NULL, error TEXT NOT NULL DEFAULT '', claim_until REAL NOT NULL DEFAULT 0)",
	}
	for _, statement := range statements {
		if _, err := s.Handle.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(Defaults)
	if err != nil {
		return err
	}
	_, err = s.Handle.ExecContext(ctx,
		"INSERT INTO admin_backup_settings(id,payload) VALUES(1,?) ON CONFLICT DO NOTHING", string(payload))
	return err
}

// MinArchiveBytes is the smallest archive limit an operator may configure.
const MinArchiveBytes = int64(1024 * 1024)

// SettingsView is the persisted settings plus the deployment-dependent
// guidance get_settings adds for the admin UI.
type SettingsView struct {
	Enabled         bool   `json:"enabled"`
	DailyUTC        string `json:"daily_utc"`
	RetainCount     int    `json:"retain_count"`
	MaxArchiveBytes int64  `json:"max_archive_bytes"`

	StorageMode  string `json:"storage_mode"`
	RestoreGuide string `json:"restore_guidance"`
	Consistency  string `json:"consistency"`
	MediaNotice  string `json:"media_notice"`
}

const restoreGuidance = "Stop server; use vidora-archive restore ARCHIVE --confirm RESTORE --acknowledge-separate-secrets. " +
	"Save encryption master key and environment/session secrets separately; missing or mismatched database keys " +
	"make the entire database/archive unrecoverable."

const consistencyNotice = "建立快照時會短暫暫停寫入，之後在背景壓縮加密，網站可照常使用（檔案系統需支援硬連結）。"

// Settings reads the persisted settings and decorates them for the API.
func (s *Service) Settings(ctx context.Context) (SettingsView, error) {
	var payload string
	if err := s.Handle.QueryRowContext(ctx,
		"SELECT payload FROM admin_backup_settings WHERE id=1").Scan(&payload); err != nil {
		return SettingsView{}, err
	}
	stored, err := decodeSettings([]byte(payload))
	if err != nil {
		return SettingsView{}, err
	}
	mode := StorageMode()
	if s.Mode != nil {
		mode = s.Mode()
	}
	view := SettingsView{
		Enabled:         stored.Enabled,
		DailyUTC:        stored.DailyUTC,
		RetainCount:     stored.RetainCount,
		MaxArchiveBytes: stored.MaxArchiveBytes,
		StorageMode:     mode,
		RestoreGuide:    restoreGuidance,
		Consistency:     consistencyNotice,
	}
	if mode == ModeS3 {
		view.MediaNotice = "S3 objects require external backup; no S3 objects are fetched."
	} else {
		view.MediaNotice = "Includes local media only."
	}
	return view, nil
}

func decodeSettings(payload []byte) (Settings, error) {
	var raw struct {
		Enabled         *bool        `json:"enabled"`
		DailyUTC        *string      `json:"daily_utc"`
		RetainCount     *json.Number `json:"retain_count"`
		MaxArchiveBytes *json.Number `json:"max_archive_bytes"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.UseNumber()
	if err := decoder.Decode(&raw); err != nil {
		return Settings{}, err
	}
	settings := Defaults
	if raw.Enabled != nil {
		settings.Enabled = *raw.Enabled
	}
	if raw.DailyUTC != nil {
		settings.DailyUTC = *raw.DailyUTC
	}
	if raw.RetainCount != nil {
		value, err := raw.RetainCount.Int64()
		if err != nil {
			return Settings{}, err
		}
		settings.RetainCount = int(value)
	}
	if raw.MaxArchiveBytes != nil {
		value, err := raw.MaxArchiveBytes.Int64()
		if err != nil {
			return Settings{}, err
		}
		settings.MaxArchiveBytes = value
	}
	return settings, nil
}

// SaveSettings merges a partial payload into the stored settings. Payload keys
// must be known and every merged value must stay inside its range, matching
// save_settings byte for byte.
func (s *Service) SaveSettings(ctx context.Context, actor string, payload map[string]any) (SettingsView, error) {
	for key := range payload {
		switch key {
		case "enabled", "daily_utc", "retain_count", "max_archive_bytes":
		default:
			return SettingsView{}, admin.New(400, "Invalid backup settings")
		}
	}
	transaction, err := s.Handle.BeginTx(ctx, nil)
	if err != nil {
		return SettingsView{}, err
	}
	defer transaction.Rollback()

	var body string
	if err := transaction.QueryRowContext(ctx,
		"SELECT payload FROM admin_backup_settings WHERE id=1").Scan(&body); err != nil {
		return SettingsView{}, err
	}
	current, err := decodeSettings([]byte(body))
	if err != nil {
		return SettingsView{}, err
	}
	if value, ok := payload["enabled"]; ok {
		flag, ok := value.(bool)
		if !ok {
			return SettingsView{}, admin.New(400, "Invalid backup settings range")
		}
		current.Enabled = flag
	}
	if value, ok := payload["daily_utc"]; ok {
		text, ok := value.(string)
		if !ok || !dailyUTCPattern.MatchString(text) {
			return SettingsView{}, admin.New(400, "Invalid backup settings range")
		}
		current.DailyUTC = text
	}
	if value, ok := payload["retain_count"]; ok {
		count, ok := integral(value)
		if !ok || count < 1 || count > 50 {
			return SettingsView{}, admin.New(400, "Invalid backup settings range")
		}
		current.RetainCount = int(count)
	}
	if value, ok := payload["max_archive_bytes"]; ok {
		limit, ok := integral(value)
		if !ok || limit < MinArchiveBytes || limit > HardBytes {
			return SettingsView{}, admin.New(400, "Invalid backup settings range")
		}
		current.MaxArchiveBytes = limit
	}
	encoded, err := json.Marshal(map[string]any{
		"enabled":           current.Enabled,
		"daily_utc":         current.DailyUTC,
		"retain_count":      current.RetainCount,
		"max_archive_bytes": current.MaxArchiveBytes,
	})
	if err != nil {
		return SettingsView{}, err
	}
	if _, err := transaction.ExecContext(ctx,
		"UPDATE admin_backup_settings SET payload=? WHERE id=1", string(encoded)); err != nil {
		return SettingsView{}, err
	}
	if err := admin.Audit(ctx, transaction, actor, "backup.settings", "backups", ""); err != nil {
		return SettingsView{}, err
	}
	if err := transaction.Commit(); err != nil {
		return SettingsView{}, err
	}
	return s.Settings(ctx)
}

// integral reads an integer from the shapes a JSON round-trip can produce.
func integral(value any) (int64, bool) {
	switch typed := value.(type) {
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	case float64:
		if typed != float64(int64(typed)) {
			return 0, false
		}
		return int64(typed), true
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

// filterInt reads an integer list filter from either JSON number shapes or the
// strings the HTTP query adapter always delivers. Settings payloads keep using
// the stricter integral.
func filterInt(value any) (int64, bool) {
	if text, ok := value.(string); ok {
		parsed, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	}
	return integral(value)
}

// Root is the directory holding registered archives.
func (s *Service) Root() (string, error) {
	path := filepath.Join(s.Config.DataDir, "admin-backups")
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("Unsafe archive directory")
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", err
	}
	return path, nil
}

// ValidID reports whether value is a canonical lowercase UUID, which is what
// backups._id accepts (str(uuid.UUID(value)) == value).
func ValidID(value string) bool { return backupIDPattern.MatchString(value) }

func checkID(value string) (string, error) {
	if !ValidID(value) {
		return "", admin.New(400, "Invalid backup ID")
	}
	return value, nil
}

// ArchivePath resolves the stored archive file for a backup id.
func (s *Service) ArchivePath(id string) (string, error) {
	checked, err := checkID(id)
	if err != nil {
		return "", err
	}
	root, err := s.Root()
	if err != nil {
		return "", err
	}
	path := filepath.Join(root, checked+".vdb")
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("Unsafe archive")
	}
	return path, nil
}

// Registered reads one registry row, or reports 404.
func (s *Service) Registered(ctx context.Context, id string) (*Backup, error) {
	checked, err := checkID(id)
	if err != nil {
		return nil, err
	}
	rows, err := s.queryBackups(ctx, " WHERE id=?", checked)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, admin.New(404, "Backup not found")
	}
	return &rows[0], nil
}

const backupColumns = "id, status, created_at, finished_at, size_bytes, sha256, storage_mode, error, claim_until"

func (s *Service) queryBackups(ctx context.Context, where string, args ...any) ([]Backup, error) {
	rows, err := s.Handle.QueryContext(ctx,
		"SELECT "+backupColumns+" FROM admin_backups"+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Backup{}
	for rows.Next() {
		var item Backup
		var finished sql.NullFloat64
		if err := rows.Scan(&item.ID, &item.Status, &item.CreatedAt, &finished, &item.SizeBytes,
			&item.SHA256, &item.StorageMode, &item.Error, &item.ClaimUntil); err != nil {
			return nil, err
		}
		if finished.Valid {
			value := finished.Float64
			item.FinishedAt = &value
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// ListResult is the paginated registry view.
type ListResult struct {
	Items    []Backup `json:"items"`
	Total    int      `json:"total"`
	Page     int      `json:"page"`
	PageSize int      `json:"page_size"`
	Limit    int      `json:"limit"`
	Offset   int      `json:"offset"`
	Running  bool     `json:"running"`
}

var backupStatuses = map[string]bool{"running": true, "complete": true, "invalid": true, "failed": true}

// ListBackups pages the registry newest first.
func (s *Service) ListBackups(ctx context.Context, filters map[string]any) (ListResult, error) {
	size := int64(25)
	if value, ok := filters["limit"]; ok {
		parsed, ok := filterInt(value)
		if !ok {
			return ListResult{}, admin.New(400, "Invalid pagination")
		}
		size = parsed
	} else if value, ok := filters["page_size"]; ok {
		parsed, ok := filterInt(value)
		if !ok {
			return ListResult{}, admin.New(400, "Invalid pagination")
		}
		size = parsed
	}
	var offset int64
	if value, ok := filters["offset"]; ok {
		parsed, ok := filterInt(value)
		if !ok {
			return ListResult{}, admin.New(400, "Invalid pagination")
		}
		offset = parsed
	} else {
		page := int64(1)
		if value, ok := filters["page"]; ok {
			parsed, ok := filterInt(value)
			if !ok {
				return ListResult{}, admin.New(400, "Invalid pagination")
			}
			page = parsed
		}
		offset = (page - 1) * size
	}
	if offset < 0 || size < 1 || size > 100 {
		return ListResult{}, admin.New(400, "Invalid pagination")
	}
	status := ""
	if value, ok := filters["status"]; ok && value != nil {
		text, ok := value.(string)
		if !ok || !backupStatuses[text] {
			return ListResult{}, admin.New(400, "Invalid backup status")
		}
		status = text
	}
	where, args := "", []any{}
	if status != "" {
		where = " WHERE status=?"
		args = append(args, status)
	}
	var total int
	if err := s.Handle.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM admin_backups"+where, args...).Scan(&total); err != nil {
		return ListResult{}, err
	}
	items, err := s.queryBackups(ctx, where+" ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?",
		append(append([]any{}, args...), size, offset)...)
	if err != nil {
		return ListResult{}, err
	}
	var present int
	running := true
	err = s.Handle.QueryRowContext(ctx,
		"SELECT 1 FROM admin_backups WHERE status='running' LIMIT 1").Scan(&present)
	if errors.Is(err, sql.ErrNoRows) {
		running = false
	} else if err != nil {
		return ListResult{}, err
	}
	return ListResult{
		Items: items, Total: total, Page: int(offset/size) + 1, PageSize: int(size),
		Limit: int(size), Offset: int(offset), Running: running,
	}, nil
}

// CheckDB opens a staged database read-only, verifies it, and returns its schema
// version plus every media key it still references.
func CheckDB(ctx context.Context, path string, key []byte, schema *int) (int, []string, error) {
	handle, err := db.Open(ctx, path, key, db.Options{ReadOnly: true})
	if err != nil {
		return 0, nil, err
	}
	defer handle.Close()
	version, err := store.CurrentVersion(ctx, handle)
	if err != nil {
		return 0, nil, err
	}
	if version < 1 || version > store.LatestVersion() || (schema != nil && version != *schema) {
		return 0, nil, errors.New("Unsupported database schema")
	}
	refs, err := references(ctx, handle, version)
	if err != nil {
		return 0, nil, err
	}
	return version, refs, nil
}

func references(ctx context.Context, handle *sql.DB, version int) ([]string, error) {
	// 兩個來源各自 keyset 分批（第 9 輪爆炸 #1）：單一 UNION 查詢會把整批
	// 結果物化在 SQLite 暫存並長時間佔住唯一連線；改為 5000 鍵/批讀取後再合流。
	seen := map[string]bool{}
	for _, query := range []string{
		"SELECT media_key FROM videos WHERE media_key IS NOT NULL AND media_key != '' " +
			"AND media_key > ? ORDER BY media_key LIMIT 5000",
		"SELECT assets.storage_key FROM media_assets AS assets JOIN videos ON videos.id = assets.video_id " +
			"WHERE assets.storage_key != '' AND assets.retired_at IS NULL AND assets.storage_key > ? " +
			"ORDER BY assets.storage_key LIMIT 5000",
	} {
		last := ""
		for {
			rows, err := handle.QueryContext(ctx, query, last)
			if err != nil {
				return nil, err
			}
			batch := 0
			for rows.Next() {
				var value string
				if err := rows.Scan(&value); err != nil {
					rows.Close()
					return nil, err
				}
				seen[value] = true
				last = value
				batch++
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return nil, err
			}
			rows.Close()
			if batch < 5000 {
				break
			}
		}
	}
	if version >= store.ReadingSpeechSchemaVersion {
		audioKeys, err := store.New(handle).ReadingSpeechMediaKeys(ctx, false)
		if err != nil {
			return nil, err
		}
		for _, key := range audioKeys {
			seen[key] = true
		}
	}
	if version >= store.AudioBackgroundSchemaVersion {
		backgroundKeys, err := store.New(handle).AudioBackgroundMediaKeys(ctx)
		if err != nil {
			return nil, err
		}
		for _, key := range backgroundKeys {
			seen[key] = true
		}
	}
	result := make([]string, 0, len(seen))
	for value := range seen {
		result = append(result, value)
	}
	sort.Strings(result)
	return result, nil
}

// MediaFiles walks the media root, refusing symlinks and non-regular files.
func MediaFiles(root string) ([]MediaFile, error) {
	info, err := os.Lstat(root)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Symlink/reparse media root")
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []MediaFile
	var walk func(directory, prefix string) error
	walk = func(directory, prefix string) error {
		entries, err := os.ReadDir(directory)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			path := filepath.Join(directory, entry.Name())
			rel := entry.Name()
			if prefix != "" {
				rel = prefix + "/" + entry.Name()
			}
			child, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if child.Mode()&os.ModeSymlink != 0 {
				return errors.New("Symlink/reparse media is forbidden")
			}
			if child.IsDir() {
				if err := walk(path, rel); err != nil {
					return err
				}
				continue
			}
			if !child.Mode().IsRegular() {
				return errors.New("Nonregular media")
			}
			result = append(result, MediaFile{Rel: rel, Path: path, Size: child.Size()})
		}
		return nil
	}
	if err := walk(root, ""); err != nil {
		return nil, err
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Rel < result[j].Rel })
	return result, nil
}

// Estimate guesses the archive size and the database's own size. ok is false
// when the database cannot be measured, in which case the producer reports the
// real failure through its normal path.
func (s *Service) Estimate(ctx context.Context, mode string) (size, databaseBytes int64, ok bool) {
	var pages, pageSize int64
	if err := s.Handle.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
		return 0, 0, false
	}
	if err := s.Handle.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
		return 0, 0, false
	}
	databaseBytes = pages * pageSize
	total := databaseBytes + 65536
	if mode == ModeLocal {
		files, err := MediaFiles(filepath.Join(s.Config.DataDir, "media"))
		if err != nil {
			return 0, 0, false
		}
		for _, file := range files {
			total += file.Size + 1536
		}
	}
	total += total / 1000
	return total, databaseBytes, true
}

// restoreIntentPath is the marker that makes job claims back off during an
// online restore.
func (s *Service) restoreIntentPath() string {
	return filepath.Join(s.Config.DataDir, ".restore-requested")
}

// RestoreIntent reports whether an online restore announced its intent.
func (s *Service) RestoreIntent() bool {
	path := s.restoreIntentPath()
	if _, err := os.Lstat(path); err == nil {
		return true
	}
	return false
}

// SetRestoreIntent announces an online restore so no new job can start.
func (s *Service) SetRestoreIntent() error {
	if err := os.MkdirAll(s.Config.DataDir, 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(s.restoreIntentPath(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return file.Close()
}

// ClearRestoreIntent removes the marker after the barrier is released.
func (s *Service) ClearRestoreIntent() {
	_ = os.Remove(s.restoreIntentPath())
}

// downloading reports whether a response is still streaming an archive.
func (s *Service) Downloading() bool { return s.downloads.Load() > 0 }
