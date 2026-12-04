package main

import (
	"context"
	"testing"

	"github.com/es94111/vidora/internal/config"
	"github.com/es94111/vidora/internal/db"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

// TestStartupGatesPerDeployRole pins every startup side effect per role: active
// runs all of them, candidate and draining run none. PR-00's contract is that a
// candidate boot leaves the shared data directory untouched.
func TestStartupGatesPerDeployRole(t *testing.T) {
	cases := []struct {
		role config.DeployRole
		want bool
	}{
		{config.DeployActive, true},
		{config.DeployCandidate, false},
		{config.DeployDraining, false},
	}
	for _, testCase := range cases {
		gates := gatesFor(testCase.role)
		for name, got := range map[string]bool{
			"recoverPending": gates.recoverPending,
			"migrateSchema":  gates.migrateSchema,
			"syncUsers":      gates.syncUsers,
			"cleanupOrphans": gates.cleanupOrphans,
			"maintenance":    gates.maintenance,
			"claimJobs":      gates.claimJobs,
			"tunnel":         gates.tunnel,
		} {
			if got != testCase.want {
				t.Errorf("role %s: gate %s = %v, want %v", testCase.role, name, got, testCase.want)
			}
		}
	}
}

func TestPostgresStartupMigrationsUseActiveRole(t *testing.T) {
	ctx := context.Background()
	conf := config.Config{
		DataDir: t.TempDir(), DatabaseDriver: config.DatabasePostgres,
		DatabaseURL: testpg.URL(t), DeployRole: config.DeployCandidate,
	}
	if handle, _, _, err := openDatabase(ctx, conf, newLogger()); err == nil {
		handle.Close()
		t.Fatal("candidate initialized an empty PostgreSQL database")
	}
	uninitialized, err := db.OpenPostgres(ctx, conf.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	current, err := store.CurrentVersion(ctx, uninitialized)
	uninitialized.Close()
	if err != nil || current != 0 {
		t.Fatalf("candidate left schema v%d: %v", current, err)
	}
	conf.DeployRole = config.DeployActive
	handle, _, _, err := openDatabase(ctx, conf, newLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if current, err := store.CurrentVersion(ctx, handle); err != nil || current != store.LatestVersion() {
		t.Fatalf("active role left schema v%d: %v", current, err)
	}
}
