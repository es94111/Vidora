package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/version"
)

func clearEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"VIDORA_HOST", "VIDORA_PORT", "VIDORA_DATA_DIR", "VIDORA_DATABASE_KEY",
		"VIDORA_DATABASE_DRIVER", "VIDORA_DATABASE_URL",
		"VIDORA_VERSION", "VIDORA_REVISION", "VIDORA_BUILD_COMMIT", "VIDORA_DEPLOY_ROLE",
	} {
		t.Setenv(name, "")
	}
}

func staticDir(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "home.html"), []byte("home"), 0o644); err != nil {
		t.Fatal(err)
	}
	return directory
}

func TestDefaultsMatchPythonServer(t *testing.T) {
	clearEnvironment(t)
	conf, err := Load("", staticDir(t), "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if conf.Listen != "127.0.0.1:8000" {
		t.Fatalf("listen = %q", conf.Listen)
	}
	if conf.DatabaseEnabled() {
		t.Fatal("database must stay disabled unless a data directory is configured")
	}
	if conf.Version != version.Version {
		t.Fatalf("version = %q, want %q", conf.Version, version.Version)
	}
	if conf.Revision != "" || conf.BuildCommit != "" {
		t.Fatalf("revision/build commit = %q/%q, want empty", conf.Revision, conf.BuildCommit)
	}
}

func TestDeployRoleDefaultsToActive(t *testing.T) {
	clearEnvironment(t)
	conf, err := Load("", staticDir(t), "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if conf.DeployRole != DeployActive {
		t.Fatalf("deploy role = %q, want %q", conf.DeployRole, DeployActive)
	}
}

func TestDeployRoleComesFromTheEnvironment(t *testing.T) {
	for _, value := range []string{"candidate", "draining", " active "} {
		clearEnvironment(t)
		t.Setenv("VIDORA_DEPLOY_ROLE", value)
		conf, err := Load("", staticDir(t), "")
		if err != nil {
			t.Fatalf("Load(%q): %v", value, err)
		}
		want := DeployRole(trimSpaceRole(value))
		if conf.DeployRole != want {
			t.Fatalf("deploy role = %q, want %q", conf.DeployRole, want)
		}
	}
}

func TestDeployRoleRejectsUnknownValues(t *testing.T) {
	clearEnvironment(t)
	t.Setenv("VIDORA_DEPLOY_ROLE", "canary")
	if _, err := Load("", staticDir(t), ""); err == nil ||
		!strings.Contains(err.Error(), "VIDORA_DEPLOY_ROLE") {
		t.Fatalf("Load error = %v, want VIDORA_DEPLOY_ROLE complaint", err)
	}
}

func trimSpaceRole(value string) string {
	return strings.TrimSpace(value)
}

func TestBuildIdentityComesFromTheEnvironment(t *testing.T) {
	clearEnvironment(t)
	t.Setenv("VIDORA_VERSION", "1.2.3")
	t.Setenv("VIDORA_REVISION", "deadbeef")
	t.Setenv("VIDORA_BUILD_COMMIT", strings.Repeat("a", 50))

	conf, err := Load("", staticDir(t), "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if conf.Version != "1.2.3" || conf.Revision != "deadbeef" {
		t.Fatalf("version/revision = %q/%q", conf.Version, conf.Revision)
	}
	if len(conf.BuildCommit) != 40 || strings.Trim(conf.BuildCommit, "a") != "" {
		t.Fatalf("build commit = %q", conf.BuildCommit)
	}
}

func TestEnvironmentOverridesHostAndPort(t *testing.T) {
	clearEnvironment(t)
	t.Setenv("VIDORA_HOST", "0.0.0.0")
	t.Setenv("VIDORA_PORT", "9123")

	conf, err := Load("", staticDir(t), "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if conf.Listen != "0.0.0.0:9123" {
		t.Fatalf("listen = %q", conf.Listen)
	}
}

func TestListenFlagWinsOverEnvironment(t *testing.T) {
	clearEnvironment(t)
	t.Setenv("VIDORA_PORT", "9123")

	conf, err := Load("127.0.0.1:0", staticDir(t), "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if conf.Listen != "127.0.0.1:0" {
		t.Fatalf("listen = %q", conf.Listen)
	}
}

func TestInvalidInputIsRejected(t *testing.T) {
	cases := map[string]struct {
		port    string
		listen  string
		dataDir string
		key     string
	}{
		"port is not a number":          {port: "http"},
		"port out of range":             {port: "70000"},
		"listen without port":           {listen: "127.0.0.1"},
		"data dir without database URL": {dataDir: "data"},
		"key without data dir":          {key: "aa" + "bb"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			clearEnvironment(t)
			t.Setenv("VIDORA_PORT", tc.port)
			key := tc.key
			if key == "" && tc.dataDir != "" {
				t.Setenv("VIDORA_DATABASE_KEY", "")
			}
			if key != "" {
				t.Setenv("VIDORA_DATABASE_KEY", key)
			}
			dataDir := tc.dataDir
			if dataDir != "" {
				dataDir = filepath.Join(t.TempDir(), "data")
			}
			if _, err := Load(tc.listen, staticDir(t), dataDir); err == nil {
				t.Fatalf("expected an error for %s", name)
			}
		})
	}
}

func TestDataDirectoryIsCreatedAndResolved(t *testing.T) {
	clearEnvironment(t)
	// PostgreSQL is the only backend and the primary database no longer
	// needs VIDORA_DATABASE_KEY: a data directory plus a database URL is
	// enough to enable the database.
	t.Setenv("VIDORA_DATABASE_URL", "postgresql://vidora:secret@db.internal:5432/vidora?sslmode=verify-full")
	dataDir := filepath.Join(t.TempDir(), "nested", "data")

	conf, err := Load("", staticDir(t), dataDir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !conf.DatabaseEnabled() {
		t.Fatal("database should be enabled")
	}
	if conf.DatabaseDriver != DatabasePostgres {
		t.Fatalf("database driver = %q, want postgres", conf.DatabaseDriver)
	}
	if info, err := os.Stat(conf.DataDir); err != nil || !info.IsDir() {
		t.Fatalf("data dir was not created: %v", err)
	}
	// DatabasePath remains for the offline archive tooling (.vdb files).
	if filepath.Base(conf.DatabasePath()) != "vidora.sqlite3" {
		t.Fatalf("database path = %q", conf.DatabasePath())
	}
	if conf.DataDir != mustAbs(t, dataDir) {
		t.Fatalf("data dir = %q, want absolute", conf.DataDir)
	}
}

func TestDatabaseDriverDefaultsToPostgres(t *testing.T) {
	clearEnvironment(t)
	conf, err := Load("", staticDir(t), "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if conf.DatabaseDriver != DatabasePostgres {
		t.Fatalf("database driver = %q, want postgres by default", conf.DatabaseDriver)
	}
}

func TestSQLiteDriverIsRejectedWithMigrationGuidance(t *testing.T) {
	clearEnvironment(t)
	t.Setenv("VIDORA_DATABASE_DRIVER", "sqlite")
	_, err := Load("", staticDir(t), "")
	if err == nil {
		t.Fatal("expected the removed sqlite driver to be rejected")
	}
	for _, want := range []string{"SQLite", "PostgreSQL", "vidora-db-migrate"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
}

func TestUnknownDatabaseDriverIsRejected(t *testing.T) {
	clearEnvironment(t)
	t.Setenv("VIDORA_DATABASE_DRIVER", "mysql")
	if _, err := Load("", staticDir(t), ""); err == nil ||
		!strings.Contains(err.Error(), "VIDORA_DATABASE_DRIVER") {
		t.Fatalf("Load error = %v, want VIDORA_DATABASE_DRIVER complaint", err)
	}
}

func TestPostgresDataDirectoryWithoutURLIsRejected(t *testing.T) {
	clearEnvironment(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	if _, err := Load("", staticDir(t), dataDir); err == nil ||
		!strings.Contains(err.Error(), "VIDORA_DATABASE_URL") {
		t.Fatalf("Load error = %v, want VIDORA_DATABASE_URL complaint", err)
	}
}

func TestMissingStaticDirectoryIsRejected(t *testing.T) {
	clearEnvironment(t)
	if _, err := Load("", filepath.Join(t.TempDir(), "missing"), ""); err == nil {
		t.Fatal("expected an error for a missing static directory")
	}
}

func mustAbs(t *testing.T, value string) string {
	t.Helper()
	absolute, err := filepath.Abs(value)
	if err != nil {
		t.Fatal(err)
	}
	return absolute
}
