// Package testpg supplies isolated real PostgreSQL databases to opt-in tests.
package testpg

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/jackc/pgx/v5"
)

func URL(t testing.TB) string {
	t.Helper()
	url, _ := URLWithDisconnect(t)
	return url
}

// URLWithDisconnect returns an isolated database and a function that blocks
// new connections and terminates existing sessions to that database only.
func URLWithDisconnect(t testing.TB) (string, func()) {
	t.Helper()
	base := os.Getenv("VIDORA_TEST_POSTGRES_URL")
	if base == "" {
		t.Skip("set VIDORA_TEST_POSTGRES_URL to run real PostgreSQL tests")
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		t.Fatal("invalid VIDORA_TEST_POSTGRES_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	admin, err := db.ConnectPostgres(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	var token [8]byte
	if _, err := rand.Read(token[:]); err != nil {
		t.Fatal(err)
	}
	name := "vidora_test_" + hex.EncodeToString(token[:])
	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quoted); err != nil {
		admin.Close(ctx)
		t.Fatal(db.PostgresError(err))
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		defer admin.Close(ctx)
		if _, err := admin.Exec(ctx, "DROP DATABASE "+quoted+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", db.PostgresError(err))
		}
	})
	baseURL.Path = "/" + name
	return baseURL.String(), func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "ALTER DATABASE "+quoted+" ALLOW_CONNECTIONS false"); err != nil {
			t.Fatal(db.PostgresError(err))
		}
		// A session that ends by itself in the meantime cannot be terminated, but it is gone
		// too. What counts is that none is left.
		for left := 1; left > 0; {
			if _, err := admin.Exec(ctx, "SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity WHERE datname = $1", name); err != nil {
				t.Fatal(db.PostgresError(err))
			}
			if err := admin.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = $1", name).Scan(&left); err != nil {
				t.Fatal(db.PostgresError(err))
			}
		}
	}
}

// OpenForParity runs an existing behavioral fixture against SQLite by default
// or PostgreSQL during the cross-engine CI job.
func OpenForParity(t testing.TB, ctx context.Context, path string, key []byte) (*sql.DB, error) {
	t.Helper()
	if os.Getenv("VIDORA_TEST_POSTGRES_URL") == "" {
		return db.Open(ctx, path, key, db.Options{})
	}
	return db.OpenPostgres(ctx, URL(t))
}
