package deploy

import (
	"errors"
	"testing"

	"github.com/es94111/vidora/internal/compat"
)

func manifest(schemaMin, schemaMax, apiContract, checkpoint int) *compat.Manifest {
	current := compat.Current("9.9.9")
	current.Schema = compat.SchemaRange{Min: schemaMin, Max: schemaMax}
	current.APIContract = apiContract
	current.Checkpoint = checkpoint
	return &current
}

// TestCheckRefusesIncompatibleVersions pins plan T8's gate: an incompatible
// target is refused with a reason, before anything touches shared data.
func TestCheckRefusesIncompatibleVersions(t *testing.T) {
	current := manifest(49, 49, 1, 1)

	if verdict := Check(current, manifest(49, 49, 1, 1)); !verdict.OK {
		t.Fatalf("identical manifests refused: %+v", verdict)
	}
	for name, target := range map[string]*compat.Manifest{
		"missing manifest": nil,
		"schema widened":   manifest(48, 49, 1, 1),
		"schema jumped":    manifest(50, 50, 1, 1),
		"api contract":     manifest(49, 49, 2, 1),
		"checkpoint":       manifest(49, 49, 1, 2),
	} {
		verdict := Check(current, target)
		if verdict.OK || verdict.Note == "" {
			t.Fatalf("%s accepted: %+v", name, verdict)
		}
	}
	if verdict := Check(nil, current); verdict.OK {
		t.Fatal("unknown current manifest must refuse")
	}
}

// TestLoadManifestReadsImageCompat pins the pre-boot read: the controller
// judges an image's compat.json without ever starting it.
func TestLoadManifestReadsImageCompat(t *testing.T) {
	engine := &fakeEngine{files: map[string][]byte{}}
	current := manifest(49, 49, 1, 1)
	encoded, err := current.Marshal()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	engine.files["img-target"] = encoded

	loaded, err := LoadManifest(engine, "img-target")
	if err != nil || loaded.Schema != current.Schema {
		t.Fatalf("loaded = %+v, %v", loaded, err)
	}
	if _, err := LoadManifest(engine, "img-missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing image = %v, want ErrNotFound", err)
	}
}
