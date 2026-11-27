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
	return baseURL.String()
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
