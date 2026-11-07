package deploy

import (
	"fmt"
	"strings"

	"github.com/es94111/vidora/internal/updater"
)

// asSlice normalises a decoded JSON array.
func asSlice(value any) []any {
	result, _ := value.([]any)
	return result
}

// Stager owns the container-level verbs of one update. The choreography in
// switch.go drives them; tests fake them. Signals carry the app's role
// transitions (SIGUSR1 drain, SIGUSR2 activate — cmd/vidora).
type Stager interface {
	// PrepareStandby recreates the standby colour's container from the target
	// image, preserving its configuration and network endpoints.
	PrepareStandby(name, image string) error
	// Signal delivers one role-transition signal to a colour.
	Signal(name, signal string) error
	// StopColour gracefully stops a drained colour.
	StopColour(name string) error
}

// Signals understood by cmd/vidora.
const (
	SignalDrain    = "SIGUSR1"
	SignalActivate = "SIGUSR2"
)

// DockerStager implements Stager on the Docker Engine API. It reuses the
// updater package's tested replacement-spec builder — a pure function — while
// the two update *mechanisms* stay mutually exclusive (PR-04).
type DockerStager struct {
	Engine *DockerEngine
}

// PrepareStandby rebuilds one colour from an image. The old standby is
// discarded whole (never the active), so a failed preparation leaves the
// running service untouched.
func (s *DockerStager) PrepareStandby(name, image string) error {
	if err := s.Engine.PullImage(image); err != nil {
		return fmt.Errorf("拉取映像失敗：%w", err)
	}
	container, err := s.Engine.InspectContainer(name)
	if err != nil {
		return fmt.Errorf("讀取 %s 設定失敗：%w", name, err)
	}
	latest, err := s.Engine.InspectImage(image)
	if err != nil {
		return fmt.Errorf("讀取目標映像失敗：%w", err)
	}
	imageID, _ := latest["Id"].(string)
	if imageID == "" {
		return fmt.Errorf("目標映像沒有 Id")
	}
	platform, err := updater.ImagePlatform(latest)
	if err != nil {
		return err
	}
	specification, err := updater.ReplacementSpecification(container, imageID, "deploy", latest)
	if err != nil {
		return fmt.Errorf("重建 %s 設定失敗：%w", name, err)
	}
	forceCandidateRole(specification)
	endpoints, err := updater.NetworkEndpoints(container)
	if err != nil {
		return fmt.Errorf("讀取 %s 網路失敗：%w", name, err)
	}
	if err := s.Engine.RemoveContainer(name, true); err != nil {
		return fmt.Errorf("移除舊 %s 失敗：%w", name, err)
	}
	id, err := s.Engine.CreateContainer(name, specification, platform)
	if err != nil {
		return fmt.Errorf("建立新 %s 失敗：%w", name, err)
	}
	if err := s.Engine.StartContainer(id); err != nil {
		return fmt.Errorf("啟動新 %s 失敗：%w", name, err)
	}
	for network, endpoint := range endpoints {
		if err := s.Engine.ConnectNetwork(network, id, endpoint); err != nil {
			return fmt.Errorf("接上 %s 網路 %s 失敗：%w", name, network, err)
		}
	}
	return nil
}

// forceCandidateRole rewrites the boot role of a rebuilt standby to candidate
// (review issue 1): ReplacementSpecification copies the replaced container's
// environment verbatim into the flat Docker create payload, and the first
// active's environment must never make a future standby boot as a second
// active — that would run every active-only startup side effect against the
// live instance's data.
func forceCandidateRole(specification map[string]any) {
	environment := []any{}
	for _, entry := range asSlice(specification["Env"]) {
		if text, _ := entry.(string); !strings.HasPrefix(text, "VIDORA_DEPLOY_ROLE=") {
			environment = append(environment, entry)
		}
	}
	environment = append(environment, "VIDORA_DEPLOY_ROLE=candidate")
	specification["Env"] = environment
}

// Signal delivers one role-transition signal without disturbing requests.
func (s *DockerStager) Signal(name, signal string) error {
	return s.Engine.KillSignal(name, signal)
}

// StopColour gracefully stops a drained colour.
func (s *DockerStager) StopColour(name string) error {
	return s.Engine.StopContainer(name, 60)
}
