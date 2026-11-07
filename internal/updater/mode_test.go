package updater

import (
	"strings"
	"testing"
)

// TestUpdateRefusesInBluegreenMode pins plan T10's updater side: the legacy
// stop-and-recreate flow must never run against a blue-green deployment,
// before it touches the Docker engine at all.
func TestUpdateRefusesInBluegreenMode(t *testing.T) {
	engine, _, _ := newFakeEngine(t)
	settings := Settings{Token: strings.Repeat("t", 32), Host: "127.0.0.1", Port: 8080,
		Target: "vidora", Image: "es94111/vidora:latest", StateDir: t.TempDir(),
		DockerSocket: "/var/run/docker.sock", Mode: DeployModeBluegreen}
	instance, err := NewUpdater(settings, engine)
	if err != nil {
		t.Fatalf("NewUpdater: %v", err)
	}
	err = instance.update("sha256:" + strings.Repeat("2", 64))
	if err == nil || err.Error() != BluegreenRefusal {
		t.Fatalf("refusal error = %v, want %q", err, BluegreenRefusal)
	}
	if engine.pulled || len(engine.stopCalls) != 0 {
		t.Fatalf("refusal still touched the engine: pulled=%v stops=%v", engine.pulled, engine.stopCalls)
	}
}

// TestDeployModeValidation pins the mode vocabulary and keeps the empty mode
// behaving exactly like single, so settings built before the flag keep working.
func TestDeployModeValidation(t *testing.T) {
	base := Settings{Token: strings.Repeat("t", 32), Host: "127.0.0.1", Port: 8080,
		Target: "vidora", Image: "es94111/vidora:v1", StateDir: "/state",
		DockerSocket: "/var/run/docker.sock"}
	for _, mode := range []string{"", DeployModeSingle, DeployModeBluegreen} {
		settings := base
		settings.Mode = mode
		if err := settings.Validate(); err != nil {
			t.Fatalf("mode %q rejected: %v", mode, err)
		}
	}
	single := base
	if !single.InPlaceUpdateAllowed() {
		t.Fatal("empty mode must behave like single")
	}
	bluegreen := base
	bluegreen.Mode = DeployModeBluegreen
	if bluegreen.InPlaceUpdateAllowed() {
		t.Fatal("bluegreen must refuse in-place updates")
	}
	rolling := base
	rolling.Mode = "rolling"
	if err := rolling.Validate(); err == nil || err.Error() != "invalid deploy mode" {
		t.Fatalf("rolling validation = %v", err)
	}
}
