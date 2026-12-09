package db

import "testing"

func TestOpenPostgresProbeIsLazyAndBounded(t *testing.T) {
	const dsn = "postgres://vidora:fixture@127.0.0.1:1/vidora?sslmode=disable"
	pool, err := OpenPostgresProbe(dsn)
	if err != nil {
		t.Fatalf("opening a lazy pool must not dial: %v", err)
	}
	defer pool.Close()
	if got := pool.Stats(); got.MaxOpenConnections != 1 || got.OpenConnections != 0 {
		t.Fatalf("probe pool max/open = %d/%d, want 1/0", got.MaxOpenConnections, got.OpenConnections)
	}
}
