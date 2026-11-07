package main

import (
	"testing"

	"github.com/es94111/vidora/internal/config"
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
		} {
			if got != testCase.want {
				t.Errorf("role %s: gate %s = %v, want %v", testCase.role, name, got, testCase.want)
			}
		}
	}
}
