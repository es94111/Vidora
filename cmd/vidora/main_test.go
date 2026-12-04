package main

import (
	"context"
	"testing"

	"github.com/es94111/vidora/internal/config"
	"github.com/es94111/vidora/internal/db"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
	"github.com/es94111/vidora/internal/tunnel"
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

// fakeTunnelSource is a static tunnel.ConfigSource for supervisor
// wiring tests in this package.
type fakeTunnelSource struct{ cfg tunnel.Config }

func (f fakeTunnelSource) Config(context.Context) (tunnel.Config, error) {
	return f.cfg, nil
}

func enabledTunnelSource() fakeTunnelSource {
	return fakeTunnelSource{cfg: tunnel.Config{Enabled: true, Token: "token"}}
}

// TestTunnelEligibilityRecordedBeforeSupervisorExists pins the
// boot-window contract (Codex P2): a role transition that lands — or
// is replayed — before the supervisor is built must decide the
// eligibility the supervisor starts with, not the boot role. A drain
// replayed during boot leaves the late-built supervisor ineligible; an
// activation replayed during boot makes a candidate-booted supervisor
// eligible.
func TestTunnelEligibilityRecordedBeforeSupervisorExists(t *testing.T) {
	ctx := context.Background()

	// Booted active, drained during boot: the supervisor built
	// afterwards must come up ineligible.
	drained := newTunnelEligibilityHolder(true)
	drained.set(false)
	drainedSup := tunnel.NewSupervisor(enabledTunnelSource(), nil)
	drained.attach(drainedSup)
	drainedSup.Tick(ctx)
	if state, _ := drainedSup.State(); state != tunnel.StateIneligible {
		t.Fatalf("drained-before-attach supervisor state = %q, want %q", state, tunnel.StateIneligible)
	}

	// Booted candidate, activated during boot: the supervisor built
	// afterwards must be eligible (one healthy tick leaves it stopped
	// at the recover threshold, not ineligible).
	activated := newTunnelEligibilityHolder(false)
	activated.set(true)
	activatedSup := tunnel.NewSupervisor(enabledTunnelSource(), nil)
	activated.attach(activatedSup)
	activatedSup.Tick(ctx)
	if state, _ := activatedSup.State(); state == tunnel.StateIneligible {
		t.Fatal("activated-before-attach supervisor is ineligible, want eligible")
	}

	// Transitions after attach still flow through immediately.
	activated.set(false)
	activatedSup.Tick(ctx)
	if state, _ := activatedSup.State(); state != tunnel.StateIneligible {
		t.Fatalf("post-attach drain state = %q, want %q", state, tunnel.StateIneligible)
	}
	if activated.current() {
		t.Fatal("holder lost the post-attach drain")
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
