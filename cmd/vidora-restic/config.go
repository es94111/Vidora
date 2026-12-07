package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/media"
)

type config struct {
	workDir      string
	sourceBucket string
	limitKiB     int64
}

func loadConfig(sourceRequired bool) (config, error) {
	settings := config{
		workDir:      os.Getenv("VIDORA_BACKUP_WORK_DIR"),
		sourceBucket: os.Getenv("VIDORA_BACKUP_SOURCE_BUCKET"), limitKiB: 5120,
	}
	if settings.workDir == "" {
		settings.workDir = "/work"
	}
	info, err := os.Lstat(settings.workDir)
	if err != nil || !filepath.IsAbs(settings.workDir) || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return config{}, errors.New("備份需要唯此帳號可存取的加密工作目錄，請檢查掛載點權限 0700")
	}
	settings.workDir = filepath.Clean(settings.workDir)
	rawRepository := os.Getenv("RESTIC_REPOSITORY")
	repository, err := storageURL(strings.TrimPrefix(rawRepository, "s3:"))
	if err != nil || !strings.HasPrefix(rawRepository, "s3:") || repository.Path == "" {
		return config{}, errors.New("RESTIC_REPOSITORY 必須是 s3:https://端點/備份貯體/路徑")
	}
	bucket := strings.SplitN(strings.TrimPrefix(repository.Path, "/"), "/", 2)[0]
	if bucket == "" || (sourceRequired && settings.sourceBucket == "") || strings.EqualFold(bucket, settings.sourceBucket) {
		return config{}, errors.New("備份貯體必須與 VIDORA_BACKUP_SOURCE_BUCKET 不同")
	}
	if os.Getenv("RESTIC_PASSWORD_FILE") == "" && os.Getenv("RESTIC_PASSWORD") == "" {
		return config{}, errors.New("請設定 RESTIC_PASSWORD_FILE 或 RESTIC_PASSWORD")
	}
	if raw := os.Getenv("VIDORA_BACKUP_LIMIT_KIB"); raw != "" {
		settings.limitKiB, err = strconv.ParseInt(raw, 10, 32)
		if err != nil || settings.limitKiB <= 0 {
			return config{}, errors.New("VIDORA_BACKUP_LIMIT_KIB 必須是正整數")
		}
	}
	return settings, nil
}

func storageURL(raw string) (*url.URL, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, errors.New("S3 端點網址不正確")
	}
	loopback := endpoint.Hostname() == "127.0.0.1" || endpoint.Hostname() == "::1" || endpoint.Hostname() == "localhost"
	if endpoint.Scheme != "https" && !(loopback && endpoint.Scheme == "http") {
		return nil, errors.New("S3 端點需要 HTTPS")
	}
	return endpoint, nil
}

func (c config) sourceStorage() (*media.S3Storage, error) {
	endpoint, err := storageURL(os.Getenv("VIDORA_BACKUP_SOURCE_ENDPOINT"))
	if err != nil || strings.Trim(endpoint.Path, "/") != "" {
		return nil, errors.New("VIDORA_BACKUP_SOURCE_ENDPOINT 需要完整的 S3 服務端點")
	}
	key := os.Getenv("VIDORA_BACKUP_SOURCE_ACCESS_KEY_ID")
	secret := os.Getenv("VIDORA_BACKUP_SOURCE_SECRET_ACCESS_KEY")
	region := os.Getenv("VIDORA_BACKUP_SOURCE_REGION")
	if key == "" || secret == "" || region == "" {
		return nil, errors.New("請設定正式媒體的 S3 唯讀金鑰與簽名區域")
	}
	storage, err := media.NewS3StorageWithCredentials(c.sourceBucket, region, endpoint.String(), media.Credentials{
		AccessKey: key, SecretKey: secret,
	})
	if err != nil {
		return nil, err
	}
	storage.Client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return errors.New("S3 重新導向，請核對備份來源端點")
	}
	return storage, nil
}

// postgresConfig supplies the same connection to pgx and to pg_dump. The
// password goes through libpq's environment instead of the process arguments.
func postgresConfig() (string, []string, error) {
	dsn, err := url.Parse(os.Getenv("VIDORA_BACKUP_DATABASE_URL"))
	if err != nil || (dsn.Scheme != "postgresql" && dsn.Scheme != "postgres") || dsn.Hostname() == "" ||
		dsn.User == nil || dsn.User.Username() == "" || strings.TrimPrefix(dsn.Path, "/") == "" || dsn.Fragment != "" {
		return "", nil, errors.New("VIDORA_BACKUP_DATABASE_URL 需要實際的 PostgreSQL 連線網址")
	}
	query, err := url.ParseQuery(dsn.RawQuery)
	if err != nil {
		return "", nil, errors.New("PostgreSQL 連線網址參數格式錯誤")
	}
	allowed := map[string]string{
		"sslmode": "PGSSLMODE", "sslrootcert": "PGSSLROOTCERT", "sslcert": "PGSSLCERT",
		"sslkey": "PGSSLKEY", "connect_timeout": "PGCONNECT_TIMEOUT",
	}
	if query.Get("sslmode") == "" {
		query.Set("sslmode", "verify-full")
	}
	if query.Get("connect_timeout") == "" {
		query.Set("connect_timeout", "10")
	}
	if dsn.Port() == "" {
		dsn.Host += ":5432"
	}
	password, _ := dsn.User.Password()
	env := []string{"PGHOST=" + dsn.Hostname(), "PGPORT=" + dsn.Port(),
		"PGUSER=" + dsn.User.Username(), "PGPASSWORD=" + password,
		"PGDATABASE=" + strings.TrimPrefix(dsn.Path, "/"), "PGAPPNAME=vidora-restic", "PGPASSFILE=/dev/null"}
	for name, values := range query {
		variable, ok := allowed[name]
		if !ok || len(values) != 1 {
			return "", nil, errors.New("PostgreSQL 備份網址有未支援或重複的參數，請參閱備份手冊")
		}
		env = append(env, fmt.Sprintf("%s=%s", variable, values[0]))
	}
	if query.Get("sslmode") == "verify-full" && query.Get("sslrootcert") == "" {
		env = append(env, "PGSSLROOTCERT=system")
	}
	dsn.RawQuery = query.Encode()
	return dsn.String(), env, nil
}
