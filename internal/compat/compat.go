// Package compat declares the deployment compatibility manifest: what one
// build expects from the data and from its neighbours. The deploy controller
// reads it from the image (compat.json) or from /api/compat before booting a
// candidate, so an incompatible version is refused before it touches shared
// data.
package compat

import (
	"encoding/json"
	"strings"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/version"
)

// Contract versions describe the shapes that survive a process boundary. They
// start at 1 and are bumped only when a change breaks readers of the old
// shape: APIContract covers the HTTP surface shared by mixed versions, and
// Checkpoint covers processing_jobs.checkpoint_json.
const (
	APIContractVersion = 1
	CheckpointVersion  = 1
)

// DeployInfo is the runtime deployment state. It appears only on the live
// /api/compat response — the image's build-time compat.json carries no
// deployment facts because mode and role are per-instance runtime choices.
type DeployInfo struct {
	Mode string `json:"mode"`
	Role string `json:"role"`
}

// SchemaRange is the database schema window the build supports.
type SchemaRange struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// Manifest is the compact JSON both /api/compat and the image's compat.json
// carry. The compact field shape is read by scripts, so treat it as a wire
// contract.
type Manifest struct {
	AppVersion  string      `json:"app_version"`
	Schema      SchemaRange `json:"schema"`
	APIContract int         `json:"api_contract"`
	Checkpoint  int         `json:"checkpoint"`
	Deploy      *DeployInfo `json:"deploy,omitempty"`
}

// WithDeploy attaches the runtime deployment state to a manifest.
func (m Manifest) WithDeploy(mode, role string) Manifest {
	m.Deploy = &DeployInfo{Mode: mode, Role: role}
	return m
}

// Current builds the manifest for one app version. The schema window is a
// single point today: the server migrates older schemas at startup and refuses
// newer ones, so min == max == store.LatestVersion(). Expand-contract releases
// widen the window when mixed-version reads become legal.
func Current(appVersion string) Manifest {
	if strings.TrimSpace(appVersion) == "" {
		appVersion = version.Version
	}
	latest := store.LatestVersion()
	return Manifest{
		AppVersion:  appVersion,
		Schema:      SchemaRange{Min: latest, Max: latest},
		APIContract: APIContractVersion,
		Checkpoint:  CheckpointVersion,
	}
}

// Marshal renders the manifest as compact JSON.
func (m Manifest) Marshal() ([]byte, error) {
	return json.Marshal(m)
}

// Decode reads a manifest from the compact JSON compat.json carries.
func Decode(raw []byte) (*Manifest, error) {
	manifest := &Manifest{}
	if err := json.Unmarshal(raw, manifest); err != nil {
		return nil, err
	}
	return manifest, nil
}
