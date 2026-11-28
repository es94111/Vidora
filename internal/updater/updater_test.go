package updater

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeEngine struct {
	lock       sync.Mutex
	containers map[string]map[string]any
	images     map[string]map[string]any
	pulled     bool
	createFail bool
	startFail  string
	stopCalls  []string
	calls      []string
	networks   [][3]string
	newID      string
	newImage   string
	latest     map[string]any
}

func newFakeEngine(t *testing.T) (*fakeEngine, map[string]any, map[string]any) {
	t.Helper()
	oldID := strings.Repeat("b", 64)
	newID := strings.Repeat("c", 64)
	oldImage := "sha256:" + strings.Repeat("1", 64)
	newImage := "sha256:" + strings.Repeat("2", 64)
	container := crossContainer()
	container["Id"] = oldID
	container["Image"] = oldImage
	asMap(container["Config"])["Image"] = "es94111/vidora:latest"
	asMap(container["Config"])["Env"] = []any{"VIDORA_DATA_DIR=/data", "VIDORA_VERSION=1.2.3"}
	asMap(container["Config"])["StopTimeout"] = 10
	current := map[string]any{
		"Id": oldImage, "Os": "linux", "Architecture": "amd64",
		"Config":   map[string]any{"Env": []any{"VIDORA_VERSION=1.2.3"}, "Labels": map[string]any{}},
		"RepoTags": []any{"es94111/vidora:latest"}, "RepoDigests": []any{},
	}
	latest := map[string]any{
		"Id": newImage, "Os": "linux", "Architecture": "amd64",
		"Config":   map[string]any{"Env": []any{"VIDORA_VERSION=2.0.0"}, "Labels": map[string]any{}},
		"RepoTags": []any{"es94111/vidora:latest"}, "RepoDigests": []any{},
	}
	engine := &fakeEngine{containers: map[string]map[string]any{}, images: map[string]map[string]any{}}
	engine.containers[oldID] = container
	engine.images["es94111/vidora:latest"] = current
	engine.images[oldImage] = current
	engine.newID = newID
	engine.newImage = newImage
	engine.latest = latest
	return engine, current, latest
}

func (f *fakeEngine) InspectContainer(identifier string) (map[string]any, error) {
	f.lock.Lock()
	defer f.lock.Unlock()
	if container, ok := f.containers[identifier]; ok {
		return deepCopy(container).(map[string]any), nil
	}
	for _, container := range f.containers {
		if asString(container["Name"]) == "/"+identifier || asString(container["Name"]) == identifier {
			return deepCopy(container).(map[string]any), nil
		}
	}
	return nil, &EngineError{Status: 404}
}

func (f *fakeEngine) InspectImage(identifier string) (map[string]any, error) {
	f.lock.Lock()
	defer f.lock.Unlock()
	if image, ok := f.images[identifier]; ok {
		return deepCopy(image).(map[string]any), nil
	}
	return nil, &EngineError{Status: 404}
}

func (f *fakeEngine) PullImage(image, platform string) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.pulled = true
	f.images[image] = deepCopy(f.latest).(map[string]any)
	return nil
}

func (f *fakeEngine) StopContainer(identifier string, timeout int) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.calls = append(f.calls, "stop:"+identifier)
	f.stopCalls = append(f.stopCalls, identifier)
	container, ok := f.containers[identifier]
	if !ok {
		return &EngineError{Status: 404}
	}
	container["State"] = map[string]any{"Running": false, "Status": "exited", "Health": map[string]any{}}
	return nil
}

func (f *fakeEngine) RenameContainer(identifier, name string) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.calls = append(f.calls, "rename:"+identifier+"->"+name)
	container, ok := f.containers[identifier]
	if !ok {
		return &EngineError{Status: 404}
	}
	container["Name"] = "/" + name
	return nil
}

func (f *fakeEngine) CreateContainer(name string, specification map[string]any, platform string) (string, error) {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.calls = append(f.calls, "create:"+name)
	if f.createFail {
		return "", errors.New("create failed")
	}
	identifier := f.newID
	if identifier == "" {
		identifier = strings.Repeat("d", 64)
	}
	container := map[string]any{
		"Id": identifier, "Name": "/" + name, "Image": specification["Image"],
		"Config":          specification,
		"HostConfig":      specification["HostConfig"],
		"Mounts":          []any{},
		"NetworkSettings": map[string]any{"Networks": map[string]any{}},
		"State":           map[string]any{"Running": false, "Status": "created"},
	}
	f.containers[identifier] = container
	return identifier, nil
}

func (f *fakeEngine) StartContainer(identifier string) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.calls = append(f.calls, "start:"+identifier)
	if f.startFail == identifier {
		return errors.New("start failed")
	}
	container, ok := f.containers[identifier]
	if !ok {
		return &EngineError{Status: 404}
	}
	container["State"] = map[string]any{"Running": true, "Status": "running", "Health": map[string]any{"Status": "healthy"}}
	return nil
}

func (f *fakeEngine) RemoveContainer(identifier string, force bool) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.calls = append(f.calls, "remove:"+identifier)
	if _, ok := f.containers[identifier]; !ok {
		return &EngineError{Status: 404}
	}
	delete(f.containers, identifier)
	return nil
}

func (f *fakeEngine) DisconnectNetwork(network, identifier string) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.networks = append(f.networks, [3]string{"disconnect", network, identifier})
	return nil
}

func (f *fakeEngine) ConnectNetwork(network, identifier string, endpoint map[string]any) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.networks = append(f.networks, [3]string{"connect", network, identifier})
	return nil
}

func (f *fakeEngine) containerByID(id string) map[string]any {
	f.lock.Lock()
	defer f.lock.Unlock()
	return f.containers[id]
}

func newTestUpdater(t *testing.T, engine Engine) *Updater {
	t.Helper()
	settings := Settings{Token: strings.Repeat("t", 32), Host: "127.0.0.1", Port: 8080,
		Target: "vidora", Image: "es94111/vidora:latest", StateDir: t.TempDir(),
		DockerSocket: "/var/run/docker.sock", SelfHostname: "host"}
	instance, err := NewUpdater(settings, engine)
	if err != nil {
		t.Fatal(err)
	}
	instance.sleep = func(_ time.Duration) {}
	return instance
}

func TestCheckReportsAvailable(t *testing.T) {
	engine, _, latest := newFakeEngine(t)
	instance := newTestUpdater(t, engine)
	if _, err := instance.BeginCheck(); err != nil {
		t.Fatal(err)
	}
	instance.wait()
	status := instance.Status()
	if status["phase"] != "available" || status["can_update"] != true {
		t.Fatalf("status = %#v", status)
	}
	if status["latest_image_id"] != latest["Id"] || status["current_version"] != "1.2.3" || status["latest_version"] != "2.0.0" {
		t.Fatalf("status = %#v", status)
	}
	if !engine.pulled {
		t.Fatal("image was not pulled")
	}
}

func TestUpdaterRejectsTargetOutsideConfiguredComposeProject(t *testing.T) {
	engine, image, _ := newFakeEngine(t)
	instance := newTestUpdater(t, engine)
	instance.settings.TargetProject = "vidora-test"
	container, err := engine.InspectContainer("vidora")
	if err != nil {
		t.Fatal(err)
	}
	labels := asMap(asMap(container["Config"])["Labels"])
	labels["com.docker.compose.project"] = "other-project"
	labels["com.docker.compose.service"] = "vidora"
	if err := instance.validateTarget(container, image); err == nil {
		t.Fatal("accepted the application container of another Compose project")
	}
	labels["com.docker.compose.project"] = "vidora-test"
	labels["com.docker.compose.service"] = "proxy"
	if err := instance.validateTarget(container, image); err == nil {
		t.Fatal("accepted a non-Vidora service in the same Compose project")
	}
	labels["com.docker.compose.service"] = "vidora"
	if err := instance.validateTarget(container, image); err != nil {
		t.Fatalf("expected to accept this project's Vidora container: %v", err)
	}
}

func TestCheckReportsCurrent(t *testing.T) {
	engine, current, _ := newFakeEngine(t)
	engine.images["es94111/vidora:latest"] = deepCopy(current).(map[string]any)
	engine.latest = deepCopy(current).(map[string]any)
	instance := newTestUpdater(t, engine)
	if _, err := instance.BeginCheck(); err != nil {
		t.Fatal(err)
	}
	instance.wait()
	status := instance.Status()
	if status["phase"] != "current" || status["can_update"] != false {
		t.Fatalf("status = %#v", status)
	}
}

func TestCheckIgnoresOlderReleaseAndOffersSameVersionRebuild(t *testing.T) {
	for _, test := range []struct {
		current string
		latest  string
		want    bool
	}{
		{"1.2.3", "v1.2.2", false},
		{"1.2.3", "1.2.3+rebuild", true},
		{"1.2.3", "1.2.3-rc.1", false},
		{"1.2.3-rc.10", "1.2.3-rc.2", false},
		{"1.2.3-rc.10", "1.2.3", true},
	} {
		t.Run(test.latest, func(t *testing.T) {
			engine, current, latest := newFakeEngine(t)
			asMap(current["Config"])["Env"] = []any{"VIDORA_VERSION=" + test.current}
			asMap(latest["Config"])["Env"] = []any{"VIDORA_VERSION=" + test.latest}
			instance := newTestUpdater(t, engine)
			if _, err := instance.BeginCheck(); err != nil {
				t.Fatal(err)
			}
			instance.wait()
			status := instance.Status()
			if status["can_update"] != test.want || status["latest_version"] != test.latest {
				t.Fatalf("status = %#v", status)
			}
			if !test.want && status["message"] != olderReleaseMessage {
				t.Fatalf("expected older release message, got %#v", status)
			}
		})
	}
}

func TestUpdateSucceedsAndRemovesBackup(t *testing.T) {
	engine, _, latest := newFakeEngine(t)
	instance := newTestUpdater(t, engine)
	if _, err := instance.BeginCheck(); err != nil {
		t.Fatal(err)
	}
	instance.wait()
	if _, err := instance.BeginUpdate(asString(latest["Id"])); err != nil {
		t.Fatal(err)
	}
	instance.wait()
	status := instance.Status()
	if status["phase"] != "succeeded" || status["current_image_id"] != latest["Id"] {
		t.Fatalf("status = %#v", status)
	}
	found := false
	engine.lock.Lock()
	total := len(engine.containers)
	for _, container := range engine.containers {
		if asString(container["Name"]) == "/vidora" {
			found = true
			labels := asMap(asMap(container["Config"])["Labels"])
			if labels[ImageRepositoryLabel] != "docker.io/es94111/vidora" {
				t.Error("replacement must identify the repository supplying the approved image")
			}
		}
	}
	createIndex, stopIndex := -1, -1
	for index, call := range engine.calls {
		if strings.HasPrefix(call, "create:") && createIndex < 0 {
			createIndex = index
		}
		if strings.HasPrefix(call, "stop:") && stopIndex < 0 {
			stopIndex = index
		}
	}
	calls := append([]string{}, engine.calls...)
	engine.lock.Unlock()
	if !found {
		t.Fatal("replacement container missing")
	}
	// Only the renamed replacement may survive: no temporary-named or backup
	// container may remain after a successful update.
	if total != 1 {
		t.Fatalf("containers after update = %d, want only the replacement", total)
	}
	// The replacement is pre-created under a temporary name while the old
	// container still serves: create must precede the hand-off stop.
	if createIndex < 0 || stopIndex < 0 || createIndex > stopIndex {
		t.Fatalf("hand-off order wrong: calls = %#v", calls)
	}
	instance.lock.Lock()
	transaction := instance.transaction
	instance.lock.Unlock()
	if transaction != nil {
		t.Fatalf("transaction = %#v", transaction)
	}
}

func TestUpdaterRecognizesReplacementAfterRegistryTagMoves(t *testing.T) {
	engine, image, _ := newFakeEngine(t)
	instance := newTestUpdater(t, engine)
	container, err := engine.InspectContainer("vidora")
	if err != nil {
		t.Fatal(err)
	}
	image["RepoTags"] = []any{}
	config := asMap(container["Config"])
	config["Image"] = image["Id"]
	labels := asMap(config["Labels"])
	labels[OperationLabel] = "11111111-2222-4333-8444-555555555555"
	labels[ImageRepositoryLabel] = "docker.io/es94111/vidora"

	if err := instance.validateTarget(container, image); err != nil {
		t.Fatalf("rejects a previously approved untagged image: %v", err)
	}
	labels[ImageRepositoryLabel] = "docker.io/example/vidora"
	if err := instance.validateTarget(container, image); err == nil {
		t.Fatal("accepted a previous update from another repository")
	}
	labels[ImageRepositoryLabel] = "docker.io/es94111/vidora"
	delete(labels, OperationLabel)
	if err := instance.validateTarget(container, image); err == nil {
		t.Fatal("accepted an untagged image with no updater operation")
	}
}

func TestUpdateRollsBackWhenStartFails(t *testing.T) {
	engine, _, latest := newFakeEngine(t)
	instance := newTestUpdater(t, engine)
	if _, err := instance.BeginCheck(); err != nil {
		t.Fatal(err)
	}
	instance.wait()
	engine.startFail = engine.newID
	if _, err := instance.BeginUpdate(asString(latest["Id"])); err != nil {
		t.Fatal(err)
	}
	instance.wait()
	status := instance.Status()
	if status["phase"] != "rolled_back" {
		t.Fatalf("status = %#v", status)
	}
	engine.lock.Lock()
	defer engine.lock.Unlock()
	names := []string{}
	for _, container := range engine.containers {
		names = append(names, asString(container["Name"]))
		if asString(container["Name"]) == "/vidora" {
			if !asBool(asMap(container["State"])["Running"]) {
				t.Fatal("original container not running")
			}
		}
	}
	// The failed replacement (including its temporary name) must be gone; only
	// the restored original may remain.
	if len(names) != 1 || names[0] != "/vidora" {
		t.Fatalf("containers after rollback = %#v", names)
	}
}

func TestUpdatePreCreateFailureLeavesServiceRunning(t *testing.T) {
	engine, _, latest := newFakeEngine(t)
	instance := newTestUpdater(t, engine)
	if _, err := instance.BeginCheck(); err != nil {
		t.Fatal(err)
	}
	instance.wait()
	engine.createFail = true
	if _, err := instance.BeginUpdate(asString(latest["Id"])); err != nil {
		t.Fatal(err)
	}
	instance.wait()
	status := instance.Status()
	if status["phase"] != "rolled_back" {
		t.Fatalf("status = %#v", status)
	}
	// A failure while pre-creating the replacement happens before the hand-off
	// stop, so the running service must be untouched: never stopped, original
	// name intact, still serving.
	if len(engine.stopCalls) != 0 {
		t.Fatalf("stopCalls = %#v", engine.stopCalls)
	}
	container, err := engine.InspectContainer("vidora")
	if err != nil || !asBool(asMap(container["State"])["Running"]) {
		t.Fatalf("original container = %#v, err = %v", container, err)
	}
}

func TestBeginRejectsConcurrentAndBlocked(t *testing.T) {
	engine, _, _ := newFakeEngine(t)
	instance := newTestUpdater(t, engine)
	instance.lock.Lock()
	instance.busy = true
	instance.lock.Unlock()
	if _, err := instance.BeginCheck(); err == nil || err.(*RequestFailure).Status != 409 {
		t.Fatalf("err = %v", err)
	}
	instance.lock.Lock()
	instance.busy = false
	instance.blocked = true
	instance.lock.Unlock()
	if _, err := instance.BeginCheck(); err == nil || err.(*RequestFailure).Status != 503 {
		t.Fatalf("err = %v", err)
	}
}

func TestRestoreCorruptJournalBlocks(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "status.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	settings := Settings{Token: strings.Repeat("t", 32), Host: "127.0.0.1", Port: 8080,
		Target: "vidora", Image: "es94111/vidora:latest", StateDir: directory, DockerSocket: "/var/run/docker.sock"}
	instance, err := NewUpdater(settings, nil)
	if err != nil {
		t.Fatal(err)
	}
	status := instance.Status()
	if status["phase"] != "failed" || status["message"] != "更新狀態無法讀取，請管理者檢查更新服務。" {
		t.Fatalf("status = %#v", status)
	}
	if _, err := instance.BeginCheck(); err == nil || err.(*RequestFailure).Status != 503 {
		t.Fatalf("err = %v", err)
	}
}

func TestRestoreBlockedJournalStaysBlocked(t *testing.T) {
	directory := t.TempDir()
	settings := Settings{Token: strings.Repeat("t", 32), Host: "127.0.0.1", Port: 8080,
		Target: "vidora", Image: "es94111/vidora:latest", StateDir: directory, DockerSocket: "/var/run/docker.sock"}
	if _, err := NewUpdater(settings, nil); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(directory, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	if err := decodeJSON(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope["recovery_required"] = true
	encoded, _ := marshalPython(envelope)
	if err := os.WriteFile(filepath.Join(directory, "status.json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := NewUpdater(settings, nil)
	if err != nil {
		t.Fatal(err)
	}
	status := restored.Status()
	if status["phase"] != "failed" || status["message"] != RecoveryMessage {
		t.Fatalf("status = %#v", status)
	}
}
