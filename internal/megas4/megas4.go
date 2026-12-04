// Package megas4 backs the MEGA S4 integration: one S3-compatible bucket
// that can take over as the video storage backend and additionally
// receives copies of the local backup archives.
//
// The shape mirrors the Google Drive integration (internal/gdrive):
//   - Connection settings live in one settings row (megas4_settings,
//     id = 1, JSON payload) written only through updateSettings under a
//     mutex, so a backup result can never clobber a settings edit.
//   - The secret access key is a secret. It is sealed with the deployment
//     key before it touches the database and never leaves the server in a
//     response; reads report only whether one is stored.
//   - The bucket client is the existing media.S3Storage — MEGA S4 speaks
//     SigV4 path-style S3, so no second S3 implementation exists.
package megas4

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/media"
)

const (
	// SecretLabel names the sealed secret blob for the cipher binding.
	SecretLabel = "megas4-secret"
	// DefaultRegion is MEGA S4's signing region when none is configured:
	// MEGA S4 endpoints sign in us-east-1 regardless of the bucket's
	// physical region.
	DefaultRegion = "us-east-1"
	// backupPrefix is the bucket folder backup archives land in.
	backupPrefix = "backups/"
	// testTimeout bounds one connection probe.
	testTimeout = 20 * time.Second
)

// InvalidError reports a settings value the administrator must fix; the
// admin routes map it to a 400.
type InvalidError struct{ Message string }

func (e *InvalidError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &InvalidError{Message: fmt.Sprintf(format, args...)}
}

// settings is the megas4_settings payload. SecretKey holds the sealed
// secret access key, never the plaintext.
type settings struct {
	Enabled     bool   `json:"enabled"`
	Endpoint    string `json:"endpoint"`
	Bucket      string `json:"bucket"`
	Region      string `json:"region"`
	AccessKeyID string `json:"access_key_id"`
	SecretKey   string `json:"secret_key"`
	// LastBackup* records the most recent backup upload attempt's
	// outcome, shown on the settings panel.
	LastBackupAt    string `json:"last_backup_at"`
	LastBackupKey   string `json:"last_backup_key"`
	LastBackupError string `json:"last_backup_error,omitempty"`
	// Migrate* records the most recent local-to-bucket migration run
	// (see migrate.go). Status is one of idle/running/completed/
	// partial/failed as written by the worker; a payload left at
	// "running" by a process exit is reported as interrupted by Get.
	MigrateStatus     string   `json:"migrate_status,omitempty"`
	MigrateTotal      int      `json:"migrate_total"`
	MigrateDone       int      `json:"migrate_done"`
	MigrateSkipped    int      `json:"migrate_skipped"`
	MigrateMissing    int      `json:"migrate_missing"`
	MigrateFailed     int      `json:"migrate_failed"`
	MigrateBytes      int64    `json:"migrate_bytes"`
	MigrateStartedAt  string   `json:"migrate_started_at,omitempty"`
	MigrateFinishedAt string   `json:"migrate_finished_at,omitempty"`
	MigrateError      string   `json:"migrate_error,omitempty"`
	MigrateFailedKeys []string `json:"migrate_failed_keys,omitempty"`
	UpdatedAt         string   `json:"updated_at"`
}

// EndpointRegion extracts the region id from a MEGA S4 endpoint: the
// first DNS label of an https://<region>.megas4.com host (for example
// "ap-tokyo-1"). It is the bucket's physical region — the value the
// settings panel shows so the administrator can judge how close the
// bucket sits to the viewers — and deliberately separate from the
// signing Region, which MEGA S4 keeps at us-east-1. Anything that does
// not parse as a MEGA S4 host yields "".
func EndpointRegion(endpoint string) string {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Host == "" {
		return ""
	}
	host := parsed.Hostname()
	const suffix = ".megas4.com"
	if !strings.HasSuffix(host, suffix) {
		return ""
	}
	return strings.TrimSuffix(host, suffix)
}

// Status is what GET /api/admin/megas4 reports. It deliberately has no
// secret field: HasSecret is the only trace of the stored key.
type Status struct {
	Enabled         bool   `json:"enabled"`
	Endpoint        string `json:"endpoint"`
	EndpointRegion  string `json:"endpoint_region"`
	Bucket          string `json:"bucket"`
	Region          string `json:"region"`
	AccessKeyID     string `json:"access_key_id"`
	HasSecret       bool   `json:"has_secret"`
	Configured      bool   `json:"configured"`
	UpdatedAt       string `json:"updated_at"`
	LastBackupAt    string `json:"last_backup_at"`
	LastBackupKey   string `json:"last_backup_key"`
	LastBackupError string `json:"last_backup_error"`
	// Migrate* mirrors the last migration run's bookkeeping (see
	// migrate.go); MigrateStatus is "" before the first run.
	MigrateStatus     string   `json:"migrate_status"`
	MigrateTotal      int      `json:"migrate_total"`
	MigrateDone       int      `json:"migrate_done"`
	MigrateSkipped    int      `json:"migrate_skipped"`
	MigrateMissing    int      `json:"migrate_missing"`
	MigrateFailed     int      `json:"migrate_failed"`
	MigrateBytes      int64    `json:"migrate_bytes"`
	MigrateStartedAt  string   `json:"migrate_started_at"`
	MigrateFinishedAt string   `json:"migrate_finished_at"`
	MigrateError      string   `json:"migrate_error"`
	MigrateFailedKeys []string `json:"migrate_failed_keys"`
	// MigrateBackendActive mirrors Service.BackendActive: whether this
	// process already runs with MEGA S4 as its storage backend, the
	// precondition the migration gate enforces (see migrate.go).
	MigrateBackendActive bool `json:"migrate_backend_active"`
	// MigrateDestinationChanged reports whether the stored endpoint,
	// bucket or access key no longer matches the destination this
	// process booted with; the migration refuses to run until a
	// restart applies the stored destination (see migrate.go).
	MigrateDestinationChanged bool `json:"migrate_destination_changed"`
}

// Update is one settings edit. An empty SecretKey keeps the stored key;
// every other field replaces what is stored.
type Update struct {
	Enabled     bool
	Endpoint    string
	Bucket      string
	Region      string
	AccessKeyID string
	SecretKey   string
}

// Service owns the MEGA S4 settings row and the bucket clients built from it.
type Service struct {
	Handle *sql.DB
	// Seal and Open encrypt the secret access key with the deployment key.
	// Both are required: the key is stored sealed or not at all.
	Seal func(plain string) (string, error)
	Open func(ciphertext string) (string, error)
	Now  func() time.Time

	// MediaRoot is the local media directory (<data dir>/media) the
	// migration reads pre-existing videos from. main.go injects it after
	// New; the migration refuses to start while it is unset or missing.
	MediaRoot string

	// BackendActive reports whether this process actually started with
	// MEGA S4 as its video storage backend (the Storage() override was
	// applied in main.go). The migration deletes each local file once
	// its bucket copy verifies, so it may only run when playback
	// already reads from the bucket; main.go sets this on the same
	// instance it hands to the web layer, and the migration refuses to
	// start while it is false.
	BackendActive bool

	// bootDestination is the destinationID of the settings row that
	// Storage() successfully built this process's backend client from
	// at startup; it stays empty when MEGA S4 never became this
	// process's backend. The migration compares it against the
	// currently stored settings: an administrator who edits the
	// endpoint, bucket or access key after startup (without
	// restarting) must not redirect the migration's uploads — and its
	// local-file deletions — to a bucket this process does not read
	// from.
	bootDestination string

	// settingsMu 保證每一輪 read-modify-write 都是臨界區（比照 gdrive）：
	// 所有寫入者都要經 updateSettings，避免以過期的整列快照回寫。
	settingsMu sync.Mutex

	// migrateMu guards migrateRunning, the one-migration-at-a-time flag.
	migrateMu      sync.Mutex
	migrateRunning bool
}

// New builds a service over the management database.
func New(handle *sql.DB, seal, open func(string) (string, error)) *Service {
	return &Service{Handle: handle, Seal: seal, Open: open, Now: time.Now}
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now().UTC()
}

// readSettings reads the single settings row, or an empty payload before
// the first save.
func (s *Service) readSettings(ctx context.Context) (settings, error) {
	var payload string
	err := s.Handle.QueryRowContext(ctx,
		"SELECT payload FROM megas4_settings WHERE id = 1").Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return settings{}, nil
	}
	if err != nil {
		return settings{}, err
	}
	var stored settings
	if err := json.Unmarshal([]byte(payload), &stored); err != nil {
		return settings{}, err
	}
	return stored, nil
}

func (s *Service) saveSettings(ctx context.Context, stored settings) error {
	encoded, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	_, err = s.Handle.ExecContext(ctx,
		"INSERT INTO megas4_settings(id, payload, updated_at) VALUES(1, ?, ?) "+
			"ON CONFLICT(id) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at",
		string(encoded), s.now().Format(time.RFC3339))
	return err
}

// updateSettings runs one read-modify-write cycle on the single settings
// row under settingsMu and applies only the fields mutate touches. A
// mutate error aborts the cycle before anything is written, so a caller
// can validate against the stored row (for example the effective secret)
// without a rejected edit leaking into the database.
func (s *Service) updateSettings(ctx context.Context, mutate func(*settings) error) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	stored, err := s.readSettings(ctx)
	if err != nil {
		return err
	}
	if err := mutate(&stored); err != nil {
		return err
	}
	return s.saveSettings(ctx, stored)
}

func regionOrDefault(region string) string {
	if strings.TrimSpace(region) == "" {
		return DefaultRegion
	}
	return strings.TrimSpace(region)
}

// complete reports whether the row carries everything a bucket client
// needs, and names the first missing piece when it does not.
func (st settings) complete() (bool, string) {
	switch {
	case strings.TrimSpace(st.Endpoint) == "":
		return false, "endpoint"
	case strings.TrimSpace(st.Bucket) == "":
		return false, "bucket"
	case strings.TrimSpace(st.AccessKeyID) == "":
		return false, "access key"
	case st.SecretKey == "":
		return false, "secret key"
	}
	return true, ""
}

// destinationID identifies the place a settings row points at: the
// endpoint, bucket and access key, in a stable comparable form. The
// secret is deliberately NOT part of the identity: rotating the secret
// for the same bucket keeps the destination, and a migration uploading
// with the fresh secret still lands in the bucket this process reads
// from. Only an endpoint, bucket or access-key change can move the
// destination out from under a running process, so only those three
// are compared.
func (st settings) destinationID() string {
	return strings.TrimSpace(st.Endpoint) + "\n" +
		strings.TrimSpace(st.Bucket) + "\n" +
		strings.TrimSpace(st.AccessKeyID)
}

// validateEndpoint enforces the https rule for a non-empty endpoint.
func validateEndpoint(endpoint string) error {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return invalid("MEGA S4 endpoint 必須是完整的 https 網址（例如 https://ap-tokyo-1.megas4.com）。")
	}
	return nil
}

// Get renders the stored settings for the admin API.
func (s *Service) Get(ctx context.Context) (Status, error) {
	stored, err := s.readSettings(ctx)
	if err != nil {
		return Status{}, err
	}
	configured, _ := stored.complete()
	migrate := migrateStateOf(stored)
	if migrate.Status == "running" && !s.migrateActive() {
		// The payload says a run is in flight but this process has no
		// worker: the previous process exited mid-run. Report it as
		// interrupted (the stored row is left untouched; a new run
		// overwrites it) instead of claiming progress that never comes.
		migrate.Status = "interrupted"
	}
	failedKeys := migrate.FailedKeys
	if failedKeys == nil {
		failedKeys = []string{}
	}
	destinationChanged := s.bootDestination != "" && stored.destinationID() != s.bootDestination
	return Status{
		Enabled:                   stored.Enabled,
		Endpoint:                  stored.Endpoint,
		EndpointRegion:            EndpointRegion(stored.Endpoint),
		Bucket:                    stored.Bucket,
		Region:                    regionOrDefault(stored.Region),
		AccessKeyID:               stored.AccessKeyID,
		HasSecret:                 stored.SecretKey != "",
		Configured:                configured,
		UpdatedAt:                 stored.UpdatedAt,
		LastBackupAt:              stored.LastBackupAt,
		LastBackupKey:             stored.LastBackupKey,
		LastBackupError:           stored.LastBackupError,
		MigrateStatus:             migrate.Status,
		MigrateTotal:              migrate.Total,
		MigrateDone:               migrate.Done,
		MigrateSkipped:            migrate.Skipped,
		MigrateMissing:            migrate.Missing,
		MigrateFailed:             migrate.Failed,
		MigrateBytes:              migrate.Bytes,
		MigrateStartedAt:          migrate.StartedAt,
		MigrateFinishedAt:         migrate.FinishedAt,
		MigrateError:              migrate.Error,
		MigrateFailedKeys:         failedKeys,
		MigrateBackendActive:      s.BackendActive,
		MigrateDestinationChanged: destinationChanged,
	}, nil
}

// Update validates and stores one settings edit, sealing a newly supplied
// secret key before it is written. The change takes effect as the video
// storage backend after a restart; the connection test and backup upload
// use the saved values immediately.
func (s *Service) Update(ctx context.Context, input Update) (Status, error) {
	endpoint := strings.TrimSpace(input.Endpoint)
	if endpoint != "" {
		if err := validateEndpoint(endpoint); err != nil {
			return Status{}, err
		}
		endpoint = strings.TrimRight(endpoint, "/")
	}
	bucket := strings.TrimSpace(input.Bucket)
	if input.Enabled {
		if endpoint == "" {
			return Status{}, invalid("啟用 MEGA S4 前請先填寫 endpoint。")
		}
		if bucket == "" {
			return Status{}, invalid("啟用 MEGA S4 前請先填寫 bucket。")
		}
		if strings.TrimSpace(input.AccessKeyID) == "" {
			return Status{}, invalid("啟用 MEGA S4 前請先填寫 access key。")
		}
	}
	sealed := ""
	if strings.TrimSpace(input.SecretKey) != "" {
		if s.Seal == nil {
			return Status{}, errors.New("megas4: seal function is not configured")
		}
		var err error
		sealed, err = s.Seal(strings.TrimSpace(input.SecretKey))
		if err != nil {
			return Status{}, err
		}
	}
	// The secret check has to happen inside the read-modify-write cycle,
	// before the write: the effective secret is the newly supplied one
	// when given, otherwise the stored one, and an enabled backend
	// without either must be rejected with the row left untouched —
	// otherwise a refused edit would still flip Enabled on disk and the
	// next start would try to use an incomplete backend.
	err := s.updateSettings(ctx, func(st *settings) error {
		effective := st.SecretKey
		if sealed != "" {
			effective = sealed
		}
		if input.Enabled && effective == "" {
			return invalid("啟用 MEGA S4 前請先填寫 secret key。")
		}
		st.Enabled = input.Enabled
		st.Endpoint = endpoint
		st.Bucket = bucket
		st.Region = strings.TrimSpace(input.Region)
		st.AccessKeyID = strings.TrimSpace(input.AccessKeyID)
		st.SecretKey = effective
		st.UpdatedAt = s.now().Format(time.RFC3339)
		return nil
	})
	if err != nil {
		return Status{}, err
	}
	return s.Get(ctx)
}

// storageFrom builds the bucket client for one settings row, opening the
// sealed secret. The row must be complete.
func (s *Service) storageFrom(stored settings) (*media.S3Storage, error) {
	if complete, _ := stored.complete(); !complete {
		return nil, invalid("MEGA S4 設定不完整，請先在管理介面補齊 endpoint、bucket 與金鑰。")
	}
	if s.Open == nil {
		return nil, errors.New("megas4: open function is not configured")
	}
	secret, err := s.Open(stored.SecretKey)
	if err != nil {
		return nil, fmt.Errorf("無法解密 MEGA S4 secret key：%w", err)
	}
	return media.NewS3StorageWithCredentials(
		stored.Bucket, regionOrDefault(stored.Region), stored.Endpoint,
		media.Credentials{AccessKey: stored.AccessKeyID, SecretKey: secret})
}

// Storage returns the bucket client for the video storage backend when
// MEGA S4 is enabled: (storage, true, nil) when it should take over,
// (nil, false, nil) when it is disabled, and an error when it is enabled
// but unusable — the caller decides whether that is fatal.
func (s *Service) Storage(ctx context.Context) (media.Storage, bool, error) {
	stored, err := s.readSettings(ctx)
	if err != nil {
		return nil, false, err
	}
	if !stored.Enabled {
		s.bootDestination = ""
		return nil, false, nil
	}
	storage, err := s.storageFrom(stored)
	if err != nil {
		return nil, true, err
	}
	// This process now serves from the stored destination; remember
	// which one, so the migration can refuse to run if the settings
	// are later edited towards a different destination (see
	// migrate.go). Storage()'s only production caller is the main.go
	// startup path; the other callers are tests exercising that path.
	s.bootDestination = stored.destinationID()
	return storage, true, nil
}

// Test probes the bucket with the stored settings, or with the candidate
// values from the settings form when override is given (an empty secret
// in the override keeps the stored one, exactly like Update). Nothing is
// written either way. The returned duration is the probe's round-trip
// time, which the settings panel shows as a rough "how far away is this
// region" signal for the administrator.
func (s *Service) Test(ctx context.Context, override *Update) (time.Duration, error) {
	started := time.Now()
	if err := s.test(ctx, override); err != nil {
		return 0, err
	}
	return time.Since(started), nil
}

func (s *Service) test(ctx context.Context, override *Update) error {
	stored, err := s.readSettings(ctx)
	if err != nil {
		return err
	}
	candidate := stored
	var storage *media.S3Storage
	if override == nil {
		storage, err = s.storageFrom(candidate)
		if err != nil {
			return err
		}
	} else {
		if endpoint := strings.TrimSpace(override.Endpoint); endpoint != "" {
			if err := validateEndpoint(endpoint); err != nil {
				return err
			}
			candidate.Endpoint = strings.TrimRight(endpoint, "/")
		}
		if value := strings.TrimSpace(override.Bucket); value != "" {
			candidate.Bucket = value
		}
		if value := strings.TrimSpace(override.Region); value != "" {
			candidate.Region = value
		}
		if value := strings.TrimSpace(override.AccessKeyID); value != "" {
			candidate.AccessKeyID = value
		}
		secret := strings.TrimSpace(override.SecretKey)
		if secret == "" {
			if complete, missing := candidate.complete(); !complete {
				return invalid("MEGA S4 設定不完整，缺少 %s。", missing)
			}
			if s.Open == nil {
				return errors.New("megas4: open function is not configured")
			}
			secret, err = s.Open(candidate.SecretKey)
			if err != nil {
				return fmt.Errorf("無法解密 MEGA S4 secret key：%w", err)
			}
		} else {
			// A form-supplied secret covers the stored one, but the rest
			// of the candidate still has to be complete.
			probe := candidate
			probe.SecretKey = secret
			if complete, missing := probe.complete(); !complete {
				return invalid("MEGA S4 設定不完整，缺少 %s。", missing)
			}
		}
		storage, err = media.NewS3StorageWithCredentials(
			candidate.Bucket, regionOrDefault(candidate.Region), candidate.Endpoint,
			media.Credentials{AccessKey: candidate.AccessKeyID, SecretKey: secret})
		if err != nil {
			return err
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	if err := storage.CheckBucket(probeCtx); err != nil {
		// A failed probe is the administrator's to fix (wrong endpoint,
		// bucket or keys), so report it as a validation error carrying
		// the S3 cause: the route then answers 400 with the real reason
		// instead of a generic 500 that swallows it.
		return invalid("連線測試失敗：%s", err)
	}
	return nil
}

// BackupResult reports one uploaded backup archive.
type BackupResult struct {
	Key        string `json:"key"`
	SizeBytes  int64  `json:"size_bytes"`
	UploadedAt string `json:"uploaded_at"`
}

// UploadBackup streams one local backup archive to backups/<檔名> in the
// bucket and records the outcome (time, key, error) on the settings row.
// The local file is never modified or removed.
func (s *Service) UploadBackup(ctx context.Context, sourcePath string) (BackupResult, error) {
	stored, err := s.readSettings(ctx)
	if err != nil {
		return BackupResult{}, err
	}
	storage, err := s.storageFrom(stored)
	if err != nil {
		return BackupResult{}, err
	}
	info, err := os.Stat(sourcePath)
	if err != nil {
		return BackupResult{}, err
	}
	key := backupPrefix + filepath.Base(sourcePath)
	file, err := os.Open(sourcePath)
	if err != nil {
		return BackupResult{}, err
	}
	defer file.Close()
	uploadErr := storage.Upload(ctx, key, file, info.Size(), "application/octet-stream")
	result := BackupResult{Key: key, SizeBytes: info.Size(), UploadedAt: s.now().Format(time.RFC3339)}
	recordErr := s.updateSettings(ctx, func(st *settings) error {
		if uploadErr == nil {
			st.LastBackupAt = result.UploadedAt
			st.LastBackupKey = key
			st.LastBackupError = ""
		} else {
			st.LastBackupError = uploadErr.Error()
		}
		return nil
	})
	if recordErr != nil {
		return BackupResult{}, recordErr
	}
	if uploadErr != nil {
		return BackupResult{}, uploadErr
	}
	return result, nil
}
