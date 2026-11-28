package updater

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Engine is the subset of the Docker Engine API the updater needs.
type Engine interface {
	InspectContainer(identifier string) (map[string]any, error)
	InspectImage(identifier string) (map[string]any, error)
	PullImage(image, platform string) error
	StopContainer(identifier string, timeout int) error
	RenameContainer(identifier, name string) error
	CreateContainer(name string, specification map[string]any, platform string) (string, error)
	StartContainer(identifier string) error
	RemoveContainer(identifier string, force bool) error
	DisconnectNetwork(network, identifier string) error
	ConnectNetwork(network, identifier string, endpoint map[string]any) error
}

var (
	uuidPattern   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	digestPattern = regexp.MustCompile(`[0-9a-f]{64}$`)
)

var phases = map[string]bool{
	"idle": true, "checking": true, "current": true, "available": true,
	"updating": true, "restarting": true, "succeeded": true,
	"rolled_back": true, "failed": true,
}

var activePhases = map[string]bool{"checking": true, "updating": true, "restarting": true}

func emptyStatus() map[string]any {
	return map[string]any{
		"phase": "idle", "message": "尚未檢查 Docker 更新。",
		"current_image_id": nil, "latest_image_id": nil,
		"current_version": nil, "latest_version": nil,
		"checked_at": nil, "started_at": nil, "finished_at": nil,
		"operation_id": "", "can_update": false,
	}
}

// Updater owns the durable update journal. Every mutation is serialised
// through the lock and persisted before a Docker change is attempted.
type Updater struct {
	settings Settings
	engine   Engine

	lock        sync.Mutex
	status      map[string]any
	checked     map[string]any
	transaction map[string]any
	busy        bool
	blocked     bool

	statePath string
	monotonic func() float64
	sleep     func(time.Duration)
	done      chan struct{}
}

func NewUpdater(settings Settings, engine Engine) (*Updater, error) {
	if engine == nil {
		engine = NewDockerEngine(settings.DockerSocket)
	}
	updater := &Updater{
		settings: settings, engine: engine, status: emptyStatus(),
		statePath: filepath.Join(settings.StateDir, "status.json"),
		monotonic: func() float64 { return float64(time.Now().UnixNano()) / 1e9 },
		sleep:     time.Sleep,
	}
	if err := os.MkdirAll(settings.StateDir, 0o700); err != nil {
		return nil, err
	}
	if err := updater.restore(); err != nil {
		return nil, err
	}
	return updater, nil
}

// Status returns a copy so callers cannot mutate the journal.
func (u *Updater) Status() map[string]any {
	u.lock.Lock()
	defer u.lock.Unlock()
	return deepCopy(u.status).(map[string]any)
}

func (u *Updater) save() error {
	envelope := map[string]any{
		"schema": 1, "status": u.status, "checked": u.checked,
		"transaction": u.transaction, "recovery_required": u.blocked,
	}
	data, err := marshalUnicode(envelope)
	if err != nil {
		return err
	}
	scratch := filepath.Join(u.settings.StateDir, ".status-"+randomHex(16)+".json")
	handle, err := os.OpenFile(scratch, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	cleanup := func() { _ = os.Remove(scratch) }
	if _, err := handle.Write(data); err != nil {
		handle.Close()
		cleanup()
		return err
	}
	if err := handle.Sync(); err != nil {
		handle.Close()
		cleanup()
		return err
	}
	if err := handle.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(scratch, u.statePath); err != nil {
		cleanup()
		return err
	}
	directory, err := os.Open(u.settings.StateDir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func randomHex(size int) string {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buffer)
}

func randomUUID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "00000000-0000-4000-8000-" + randomHex(6)
	}
	buffer[6] = (buffer[6] & 0x0f) | 0x40
	buffer[8] = (buffer[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buffer[0:4], buffer[4:6], buffer[6:8], buffer[8:10], buffer[10:16])
}

func (u *Updater) restore() error {
	handle, err := os.OpenFile(u.statePath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return u.save()
		}
		return u.corruptState()
	}
	raw, readErr := io.ReadAll(io.LimitReader(handle, MaxResponse+1))
	closeErr := handle.Close()
	if readErr != nil || closeErr != nil || len(raw) > MaxResponse {
		return u.corruptState()
	}
	_ = os.Chmod(u.statePath, 0o600)
	if err := u.restoreSaved(raw); err != nil {
		return u.corruptState()
	}
	if u.blocked {
		u.status["phase"] = "failed"
		u.status["message"] = RecoveryMessage
		u.status["can_update"] = false
		return u.save()
	}
	if u.transaction != nil {
		u.busy = true
		u.status["phase"] = "restarting"
		u.status["message"] = "更新服務已重新啟動，正在恢復容器狀態。"
		u.status["can_update"] = false
		if err := u.save(); err != nil {
			return err
		}
		// The named method is u.recover; the builtin recovery below keeps a
		// panic in it from ending the process and leaves the phase failed.
		go func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					u.finish("failed",
						fmt.Sprintf("更新恢復程序發生未預期錯誤（%v）；請重新檢查更新。", recovered), nil)
				}
			}()
			u.recover()
		}()
		return nil
	}
	if activePhases[asString(u.status["phase"])] {
		u.checked = nil
		u.status["phase"] = "failed"
		u.status["message"] = "更新服務曾中斷，原有容器未進入替換；請重新檢查更新。"
		u.status["can_update"] = false
		u.status["finished_at"] = utcNow()
		return u.save()
	}
	return nil
}

func (u *Updater) corruptState() error {
	u.status = emptyStatus()
	u.status["phase"] = "failed"
	u.status["message"] = "更新狀態無法讀取，請管理者檢查更新服務。"
	u.status["finished_at"] = utcNow()
	u.checked = nil
	u.transaction = nil
	u.blocked = true
	return u.save()
}

func (u *Updater) restoreSaved(raw []byte) error {
	var saved map[string]any
	if err := decodeJSON(raw, &saved); err != nil {
		return err
	}
	status, ok := saved["status"].(map[string]any)
	if !ok || saved["schema"] != json.Number("1") {
		return fmt.Errorf("invalid state")
	}
	empty := emptyStatus()
	if len(status) != len(empty) {
		return fmt.Errorf("invalid state")
	}
	for key := range empty {
		if _, found := status[key]; !found {
			return fmt.Errorf("invalid state")
		}
	}
	if !phases[asString(status["phase"])] {
		return fmt.Errorf("invalid state")
	}
	for _, key := range []string{"current_image_id", "latest_image_id"} {
		if value := status[key]; value != nil {
			text, ok := value.(string)
			if !ok || !imageIDPattern.MatchString(text) {
				return fmt.Errorf("invalid state")
			}
		}
	}
	message, ok := status["message"].(string)
	if !ok || len([]rune(message)) > 512 {
		return fmt.Errorf("invalid state")
	}
	if _, ok := status["can_update"].(bool); !ok {
		return fmt.Errorf("invalid state")
	}
	for _, key := range []string{"current_version", "latest_version"} {
		if value := status[key]; value != nil {
			text, ok := value.(string)
			if !ok || !versionPattern.MatchString(text) {
				return fmt.Errorf("invalid state")
			}
		}
	}
	for _, key := range []string{"checked_at", "started_at", "finished_at"} {
		if value := status[key]; value != nil {
			text, ok := value.(string)
			if !ok || !validTimestamp(text) {
				return fmt.Errorf("invalid state")
			}
		}
	}
	if operation := asString(status["operation_id"]); operation != "" && !uuidPattern.MatchString(operation) {
		return fmt.Errorf("invalid state")
	}
	var checked map[string]any
	if rawChecked := saved["checked"]; rawChecked != nil {
		checked, ok = rawChecked.(map[string]any)
		if !ok || len(checked) != 5 {
			return fmt.Errorf("invalid state")
		}
		for _, key := range []string{"container_id", "current_image_id", "latest_image_id", "fingerprint", "platform"} {
			if _, found := checked[key]; !found {
				return fmt.Errorf("invalid state")
			}
		}
		if !containerIDPattern.MatchString(asString(checked["container_id"])) ||
			!regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(asString(checked["fingerprint"])) {
			return fmt.Errorf("invalid state")
		}
		for _, key := range []string{"current_image_id", "latest_image_id"} {
			if !imageIDPattern.MatchString(asString(checked[key])) || checked[key] != status[key] {
				return fmt.Errorf("invalid state")
			}
		}
		if !platformPattern.MatchString(asString(checked["platform"])) {
			return fmt.Errorf("invalid state")
		}
	}
	if asBool(status["can_update"]) {
		if checked == nil || status["phase"] != "available" || checked["current_image_id"] == checked["latest_image_id"] {
			return fmt.Errorf("invalid state")
		}
	}
	u.status = status
	u.checked = checked
	if rawTransaction := saved["transaction"]; rawTransaction != nil {
		transaction, ok := rawTransaction.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid state")
		}
		if err := u.validateTransaction(transaction); err != nil {
			return err
		}
		u.transaction = transaction
	}
	u.blocked = truthy(saved["recovery_required"])
	return nil
}

func validTimestamp(text string) bool {
	_, err := time.Parse(time.RFC3339Nano, text)
	return err == nil
}

func utcNow() string {
	now := time.Now().UTC()
	if now.Nanosecond()/1000 != 0 {
		return now.Format("2006-01-02T15:04:05.000000Z")
	}
	return now.Format("2006-01-02T15:04:05Z")
}

func (u *Updater) validateTransaction(transaction map[string]any) error {
	operation := asString(transaction["operation_id"])
	if !uuidPattern.MatchString(operation) || operation != asString(u.status["operation_id"]) {
		return fmt.Errorf("invalid transaction")
	}
	if asString(transaction["original_name"]) != u.settings.Target {
		return fmt.Errorf("invalid transaction")
	}
	if asString(transaction["backup_name"]) != backupNameFor(u.settings.Target, operation) {
		return fmt.Errorf("invalid transaction")
	}
	if !containerIDPattern.MatchString(asString(transaction["old_id"])) ||
		!imageIDPattern.MatchString(asString(transaction["old_image_id"])) ||
		!imageIDPattern.MatchString(asString(transaction["image_id"])) {
		return fmt.Errorf("invalid transaction")
	}
	if newID, present := transaction["new_id"]; present && newID != nil && !containerIDPattern.MatchString(asString(newID)) {
		return fmt.Errorf("invalid transaction")
	}
	if _, ok := transaction["endpoints"].(map[string]any); !ok {
		return fmt.Errorf("invalid transaction")
	}
	return nil
}

func (u *Updater) publish(updates map[string]any) error {
	u.lock.Lock()
	defer u.lock.Unlock()
	for key, value := range updates {
		u.status[key] = value
	}
	return u.save()
}

func (u *Updater) finish(phase, message string, updates map[string]any) {
	u.lock.Lock()
	defer u.lock.Unlock()
	u.status["phase"] = phase
	u.status["message"] = message
	u.status["can_update"] = false
	u.status["finished_at"] = utcNow()
	for key, value := range updates {
		u.status[key] = value
	}
	if err := u.save(); err != nil {
		u.blocked = true
		u.status["phase"] = "failed"
		u.status["message"] = "無法儲存更新狀態，請管理者檢查更新服務。"
		u.status["can_update"] = false
	}
}

func (u *Updater) BeginCheck() (map[string]any, error) {
	return u.begin("check", "")
}

func (u *Updater) BeginUpdate(expectedImageID string) (map[string]any, error) {
	return u.begin("update", expectedImageID)
}

func (u *Updater) begin(operation, expectedImageID string) (map[string]any, error) {
	u.lock.Lock()
	if u.busy {
		u.lock.Unlock()
		return nil, &RequestFailure{Status: 409, Message: "已有 Docker 更新作業正在執行。"}
	}
	if u.blocked {
		u.lock.Unlock()
		return nil, &RequestFailure{Status: 503, Message: RecoveryMessage}
	}
	if operation == "update" {
		if u.checked == nil || !asBool(u.status["can_update"]) ||
			expectedImageID != asString(u.checked["latest_image_id"]) ||
			!imageIDPattern.MatchString(expectedImageID) ||
			expectedImageID == asString(u.checked["current_image_id"]) {
			u.lock.Unlock()
			return nil, &RequestFailure{Status: 409, Message: "更新確認已失效，請重新檢查最新版本。"}
		}
	}
	if operation == "check" {
		u.checked = nil
	}
	u.busy = true
	u.status["phase"] = "checking"
	u.status["message"] = "正在下載並檢查最新映像檔。"
	if operation == "update" {
		u.status["phase"] = "updating"
		u.status["message"] = "正在準備安全更新。"
	}
	u.status["operation_id"] = randomUUID()
	u.status["started_at"] = utcNow()
	u.status["finished_at"] = nil
	u.status["can_update"] = false
	if err := u.save(); err != nil {
		u.busy = false
		u.blocked = true
		u.lock.Unlock()
		u.finish("failed", "無法啟動更新作業，請管理者檢查更新服務。", nil)
		return nil, &RequestFailure{Status: 503, Message: "無法啟動 Docker 更新作業。"}
	}
	response := deepCopy(u.status).(map[string]any)
	u.lock.Unlock()
	// A panic inside the run must land in the failed phase through finish()
	// (which takes the lock) instead of ending the updater process (審查 B9).
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				u.finish("failed",
					fmt.Sprintf("更新作業發生未預期錯誤（%v）；請重新檢查更新。", recovered), nil)
			}
		}()
		u.run(operation, expectedImageID)
	}()
	return response, nil
}

// RunSync performs an operation on the calling goroutine; tests use it to
// avoid racing the background worker.
func (u *Updater) RunSync(operation, expectedImageID string) {
	u.run(operation, expectedImageID)
}

func (u *Updater) run(operation, expectedImageID string) {
	defer func() {
		u.lock.Lock()
		u.busy = false
		u.lock.Unlock()
	}()
	var err error
	if operation == "check" {
		err = u.check()
	} else {
		err = u.update(expectedImageID)
	}
	if err == nil {
		return
	}
	var safe *SafeFailure
	if asSafeFailure(err, &safe) {
		u.finish("failed", safe.Message, nil)
		return
	}
	var engineError *EngineError
	if asEngineError(err, &engineError) {
		u.finish("failed", engineError.Error(), nil)
		return
	}
	var unsupported *UnsupportedEngine
	if errors.As(err, &unsupported) {
		u.finish("failed", unsupported.Error(), nil)
		return
	}
	var pathError *os.PathError
	if errors.As(err, &pathError) {
		u.blocked = true
		u.finish("failed", "無法儲存更新狀態，請管理者檢查更新服務。", nil)
		return
	}
	u.finish("failed", "Docker 更新作業失敗，原有服務未變更；請稍後重新檢查。", nil)
}

func asSafeFailure(err error, target **SafeFailure) bool {
	for err != nil {
		if typed, ok := err.(*SafeFailure); ok {
			*target = typed
			return true
		}
		type unwrapper interface{ Unwrap() error }
		wrapped, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = wrapped.Unwrap()
	}
	return false
}

func (u *Updater) validateTarget(container, image map[string]any) error {
	identifier := asString(container["Id"])
	if !containerIDPattern.MatchString(identifier) || asString(container["Name"]) != "/"+u.settings.Target {
		return safeFailure("指定的應用程式容器不符合設定，原有服務未變更。")
	}
	config := asMap(container["Config"])
	labels := asMap(config["Labels"])
	if u.settings.TargetProject != "" &&
		(asString(labels["com.docker.compose.project"]) != u.settings.TargetProject ||
			asString(labels["com.docker.compose.service"]) != "vidora") {
		return safeFailure("指定容器不是此 Compose 專案的 Vidora 主站。請確認 VIDORA_CONTAINER_NAME。")
	}
	command := append(append([]any{}, asList(config["Entrypoint"])...), asList(config["Cmd"])...)
	hostname := u.settings.SelfHostname
	if hostname != "" && strings.HasPrefix(identifier, hostname) {
		return safeFailure("更新服務不可更新自身容器。")
	}
	for _, argument := range command {
		if marker := fmt.Sprint(argument); strings.Contains(marker, "vidora.docker_updater") ||
			strings.Contains(marker, "vidora-updater") {
			return safeFailure("更新服務不可更新自身容器。")
		}
	}
	state := asMap(container["State"])
	if !asBool(state["Running"]) || asBool(state["Paused"]) || asBool(state["Restarting"]) ||
		asBool(state["Dead"]) || asString(state["Status"]) != "running" {
		return safeFailure("應用程式容器必須正常執行，原有服務未變更。")
	}
	if asString(asMap(state["Health"])["Status"]) != "healthy" {
		return safeFailure("原有容器尚未通過健康檢查，請先恢復服務。")
	}
	if asString(image["Id"]) != asString(container["Image"]) || !imageIDPattern.MatchString(asString(image["Id"])) {
		return safeFailure("無法確認目前映像檔，原有服務未變更。")
	}
	repository, _, err := SplitImage(u.settings.Image)
	if err != nil {
		return &EngineError{}
	}
	expectedRepository := CanonicalRepository(repository)
	matchedDigest := false
	for _, raw := range asList(image["RepoDigests"]) {
		digest := asString(raw)
		digestRepository, checksum, found := strings.Cut(digest, "@")
		if found && imageIDPattern.MatchString(checksum) && CanonicalRepository(digestRepository) == expectedRepository {
			matchedDigest = true
			break
		}
	}
	if !matchedDigest {
		references := append([]any{config["Image"]}, asList(image["RepoTags"])...)
		// An updater-created container still runs the approved local image ID
		// after a newer pull moves the last registry reference off that image.
		matched := asString(config["Image"]) == asString(image["Id"]) &&
			asString(labels[ImageRepositoryLabel]) == expectedRepository &&
			uuidPattern.MatchString(asString(labels[OperationLabel]))
		for _, raw := range references {
			referenceRepository, _, splitErr := SplitImage(asString(raw))
			if splitErr == nil && CanonicalRepository(referenceRepository) == expectedRepository {
				matched = true
				break
			}
		}
		if !matched {
			return safeFailure("目標容器不是設定的 Vidora 映像檔，已拒絕更新。")
		}
	}
	_, err = ReplacementSpecification(container, asString(image["Id"]), asString(u.status["operation_id"]), nil)
	return err
}

func (u *Updater) current() (map[string]any, map[string]any, error) {
	container, err := u.engine.InspectContainer(u.settings.Target)
	if err != nil {
		return nil, nil, err
	}
	image, err := u.engine.InspectImage(asString(container["Image"]))
	if err != nil {
		return nil, nil, err
	}
	if err := u.validateTarget(container, image); err != nil {
		return nil, nil, err
	}
	return container, image, nil
}

func (u *Updater) check() error {
	container, current, err := u.current()
	if err != nil {
		return err
	}
	currentVersion := ImageVersion(current)
	if err := u.publish(map[string]any{
		"current_image_id": asString(current["Id"]), "current_version": currentVersion,
		"latest_image_id": nil, "latest_version": nil,
	}); err != nil {
		return err
	}
	platform, err := ImagePlatform(current)
	if err != nil {
		return err
	}
	if err := u.engine.PullImage(u.settings.Image, platform); err != nil {
		return safeFailure("無法下載最新映像檔，原有服務未變更；請稍後重新檢查。")
	}
	latest, err := u.engine.InspectImage(u.settings.Image)
	if err != nil {
		return safeFailure("無法下載最新映像檔，原有服務未變更；請稍後重新檢查。")
	}
	latestID := asString(latest["Id"])
	latestPlatform, err := ImagePlatform(latest)
	if err != nil {
		return err
	}
	if !imageIDPattern.MatchString(latestID) || latestPlatform != platform {
		return safeFailure("最新映像檔平台與原有容器不符，原有服務未變更。")
	}
	after, err := u.engine.InspectContainer(u.settings.Target)
	if err != nil {
		return err
	}
	beforeFingerprint, err := TargetFingerprint(container)
	if err != nil {
		return err
	}
	afterFingerprint, err := TargetFingerprint(after)
	if err != nil {
		return err
	}
	if asString(after["Id"]) != asString(container["Id"]) || asString(after["Image"]) != asString(current["Id"]) ||
		afterFingerprint != beforeFingerprint {
		return safeFailure("檢查期間容器設定已變更，請重新檢查更新。")
	}
	latestVersion := ImageVersion(latest)
	older := olderRelease(asString(latestVersion), asString(currentVersion))
	available := !older && asString(current["Id"]) != latestID
	phase, message := "current", "目前已是最新 Docker 映像檔。"
	if older {
		message = olderReleaseMessage
	}
	if available {
		u.lock.Lock()
		u.checked = map[string]any{
			"container_id": asString(container["Id"]), "current_image_id": asString(current["Id"]),
			"latest_image_id": latestID, "fingerprint": asString(beforeFingerprint), "platform": platform,
		}
		u.lock.Unlock()
		phase, message = "available", "已有新版 Docker 映像檔可供更新。"
	}
	u.finish(phase, message, map[string]any{
		"latest_image_id": latestID, "latest_version": latestVersion,
		"checked_at": utcNow(), "can_update": available,
	})
	return nil
}

func (u *Updater) stage(stage string) error {
	u.lock.Lock()
	defer u.lock.Unlock()
	u.transaction["stage"] = stage
	return u.save()
}

const olderReleaseMessage = "更新來源的映像版本低於目前版本。請確認部署的更新來源。"

func (u *Updater) update(expectedImageID string) error {
	container, current, err := u.current()
	if err != nil {
		return err
	}
	u.lock.Lock()
	checked := u.checked
	u.lock.Unlock()
	if checked == nil {
		return safeFailure("映像檔或容器已變更，原有服務未變更；請重新檢查更新。")
	}
	latest, err := u.engine.InspectImage(u.settings.Image)
	if err != nil {
		return err
	}
	latestPlatform, err := ImagePlatform(latest)
	if err != nil {
		return err
	}
	currentPlatform, err := ImagePlatform(current)
	if err != nil {
		return err
	}
	fingerprint, err := TargetFingerprint(container)
	if err != nil {
		return err
	}
	if asString(latest["Id"]) != expectedImageID ||
		asString(container["Id"]) != asString(checked["container_id"]) ||
		asString(current["Id"]) != asString(checked["current_image_id"]) ||
		fingerprint != asString(checked["fingerprint"]) ||
		latestPlatform != asString(checked["platform"]) || currentPlatform != asString(checked["platform"]) {
		return safeFailure("映像檔或容器已變更，原有服務未變更；請重新檢查更新。")
	}
	if olderRelease(asString(ImageVersion(latest)), asString(ImageVersion(current))) {
		return safeFailure(olderReleaseMessage)
	}
	operation := asString(u.status["operation_id"])
	specification, err := ReplacementSpecification(container, expectedImageID, operation, latest)
	if err != nil {
		return err
	}
	repository, _, _ := SplitImage(u.settings.Image)
	asMap(specification["Labels"])[ImageRepositoryLabel] = CanonicalRepository(repository)
	endpoints, err := NetworkEndpoints(container)
	if err != nil {
		return err
	}
	if mode := asString(asMap(container["HostConfig"])["NetworkMode"]); mode == "host" || mode == "none" {
		endpoints = map[string]map[string]any{}
	}
	primary, err := PrimaryNetwork(container, endpoints)
	if err != nil {
		return err
	}
	transaction := map[string]any{
		"operation_id": operation, "old_id": asString(container["Id"]),
		"old_image_id": asString(current["Id"]), "image_id": expectedImageID,
		"original_name": u.settings.Target,
		"backup_name":   backupNameFor(u.settings.Target, operation),
		"new_id":        nil, "endpoints": endpointsMap(endpoints), "stage": "prepared",
	}
	final, err := u.engine.InspectContainer(u.settings.Target)
	if err != nil {
		return err
	}
	finalFingerprint, err := TargetFingerprint(final)
	if err != nil {
		return err
	}
	if asString(final["Id"]) != asString(container["Id"]) || asString(final["Image"]) != asString(current["Id"]) ||
		finalFingerprint != asString(checked["fingerprint"]) {
		return safeFailure("容器設定已變更，請重新檢查更新。")
	}
	recheck, err := u.engine.InspectImage(u.settings.Image)
	if err != nil {
		return err
	}
	if asString(recheck["Id"]) != expectedImageID {
		return safeFailure("最新映像檔已變更，請重新檢查更新。")
	}
	u.lock.Lock()
	u.transaction = transaction
	err = u.save()
	u.lock.Unlock()
	if err != nil {
		return err
	}

	stopTimeout := 30
	if raw, found := asMap(container["Config"])["StopTimeout"]; found {
		if number, ok := raw.(json.Number); ok {
			if parsed, convErr := strconv.Atoi(number.String()); convErr == nil && parsed >= 0 && parsed <= 600 {
				stopTimeout = parsed
			}
		}
	}
	if err := u.performUpdate(transaction, specification, endpoints, primary, checked, stopTimeout); err != nil {
		u.restorePrevious()
		return nil
	}
	u.completeUpdate(transaction, ImageVersion(latest))
	return nil
}

func endpointsMap(endpoints map[string]map[string]any) map[string]any {
	result := map[string]any{}
	for name, endpoint := range endpoints {
		result[name] = endpoint
	}
	return result
}

// performUpdate swaps in the replacement container with a minimal hand-off
// window. The replacement is created first, under a temporary name, while the
// old container keeps serving: Docker only reserves a published port when a
// container starts, so the same port specification does not collide yet. Any
// failure before the stop below leaves the running service untouched.
func (u *Updater) performUpdate(transaction, specification map[string]any, endpoints map[string]map[string]any, primary string, checked map[string]any, stopTimeout int) error {
	oldID := asString(transaction["old_id"])
	names := sortedKeys(endpoints)
	// Endpoint settings for the primary network ride along in the create
	// payload: the engine only records them at create and claims addresses at
	// start, so the old container may hold its static IP across the pre-create
	// (verified against the engine). Secondary endpoints attach through
	// ConnectNetwork after the old container detached — and only networks
	// without a pending (NetworkMode) endpoint may be connected that way, or
	// the engine silently drops their IPAMConfig/Aliases. The primary is
	// resolved (never guessed) by PrimaryNetwork before any container changes.
	if primary != "" {
		specification["NetworkingConfig"] = map[string]any{
			"EndpointsConfig": map[string]any{primary: endpoints[primary]},
		}
	} else {
		delete(specification, "NetworkingConfig")
	}
	newID, err := u.engine.CreateContainer(
		nextNameFor(u.settings.Target, asString(transaction["operation_id"])),
		specification, asString(checked["platform"]))
	if err != nil {
		return err
	}
	transaction["new_id"] = newID
	if err := u.stage("created"); err != nil {
		return err
	}

	// Hand-off: the old container stops serving here. Everything from the stop
	// to StartContainer below is local engine work measured in milliseconds.
	if err := u.engine.StopContainer(oldID, stopTimeout); err != nil {
		return err
	}
	if err := u.stage("stopped"); err != nil {
		return err
	}
	if err := u.engine.RenameContainer(oldID, asString(transaction["backup_name"])); err != nil {
		return err
	}
	if err := u.engine.RenameContainer(newID, u.settings.Target); err != nil {
		return err
	}
	if err := u.stage("renamed"); err != nil {
		return err
	}
	for _, network := range names {
		if err := u.engine.DisconnectNetwork(network, oldID); err != nil {
			return err
		}
	}
	if err := u.stage("detached"); err != nil {
		return err
	}
	for _, network := range names {
		if network == primary {
			continue
		}
		if err := u.engine.ConnectNetwork(network, newID, endpoints[network]); err != nil {
			return err
		}
	}
	if err := u.stage("connected"); err != nil {
		return err
	}
	if err := u.publish(map[string]any{"phase": "restarting", "message": "正在啟動新版容器並等待健康檢查。"}); err != nil {
		return err
	}
	if err := u.engine.StartContainer(newID); err != nil {
		return err
	}
	if err := u.stage("started"); err != nil {
		return err
	}
	healthy, err := u.waitHealthy(newID)
	if err != nil {
		return err
	}
	if asString(healthy["Name"]) != "/"+u.settings.Target || asString(healthy["Image"]) != asString(transaction["image_id"]) {
		return safeFailure("新版容器設定在更新期間遭到變更。")
	}
	return u.stage("healthy")
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (u *Updater) completeUpdate(transaction map[string]any, version any) {
	message := "Docker 更新完成，新版容器已通過健康檢查；是否重新整理頁面由使用者決定。"
	old, err := u.findContainer(asString(transaction["old_id"]))
	if err != nil {
		message = "新版容器已通過健康檢查；舊備份容器清理未確認，請管理者檢查，勿刪除資料卷。頁面不會自動重新整理。"
	} else if old != nil {
		if asString(old["Image"]) != asString(transaction["old_image_id"]) ||
			asString(old["Name"]) != "/"+asString(transaction["backup_name"]) ||
			asBool(asMap(old["State"])["Running"]) {
			message = "新版容器已通過健康檢查；舊備份容器清理未確認，請管理者檢查，勿刪除資料卷。頁面不會自動重新整理。"
		} else if err := u.engine.RemoveContainer(asString(old["Id"]), false); err != nil {
			message = "新版容器已通過健康檢查；舊備份容器清理未確認，請管理者檢查，勿刪除資料卷。頁面不會自動重新整理。"
		}
	}
	u.lock.Lock()
	u.transaction = nil
	u.checked = nil
	u.lock.Unlock()
	u.finish("succeeded", message, map[string]any{
		"current_image_id": asString(transaction["image_id"]), "current_version": version,
	})
}

func (u *Updater) waitHealthy(identifier string) (map[string]any, error) {
	deadline := u.monotonic() + HealthTimeout
	for {
		container, err := u.engine.InspectContainer(identifier)
		if err != nil {
			return nil, err
		}
		state := asMap(container["State"])
		health := asString(asMap(state["Health"])["Status"])
		status := asString(state["Status"])
		if !asBool(state["Running"]) || asBool(state["Dead"]) || asBool(state["Paused"]) ||
			status == "exited" || status == "dead" || status == "removing" || health == "unhealthy" {
			return nil, safeFailure("容器未通過健康檢查。")
		}
		if health == "healthy" && !asBool(state["Restarting"]) {
			return container, nil
		}
		if u.monotonic() >= deadline {
			return nil, safeFailure("等待容器健康檢查逾時。")
		}
		u.sleep(HealthInterval * time.Second)
	}
}

func (u *Updater) findContainer(identifier string) (map[string]any, error) {
	container, err := u.engine.InspectContainer(identifier)
	if err != nil {
		var engineError *EngineError
		if asEngineError(err, &engineError) && engineError.Status == 404 {
			return nil, nil
		}
		return nil, err
	}
	return container, nil
}

func asEngineError(err error, target **EngineError) bool {
	for err != nil {
		if typed, ok := err.(*EngineError); ok {
			*target = typed
			return true
		}
		type unwrapper interface{ Unwrap() error }
		wrapped, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = wrapped.Unwrap()
	}
	return false
}

// nextNameFor derives the temporary container name the replacement is created
// under before the hand-off, mirroring the backup name derivation.
func nextNameFor(target, operation string) string {
	return target + "-vidora-next-" + strings.ReplaceAll(operation, "-", "")
}

// backupNameFor derives the name the retired container takes during the
// hand-off. The same derivation validates journaled transactions.
func backupNameFor(target, operation string) string {
	return target + "-vidora-backup-" + strings.ReplaceAll(operation, "-", "")
}

func (u *Updater) replacement(transaction map[string]any) (map[string]any, error) {
	identifier := asString(transaction["new_id"])
	if identifier == "" {
		// The journal can lag the engine: a crash between CreateContainer and
		// the first stage write leaves the replacement under its temporary
		// name. Journals from older versions created it under the original
		// name directly, so fall back to that lookup too.
		staged, err := u.findContainer(nextNameFor(u.settings.Target, asString(transaction["operation_id"])))
		if err != nil {
			return nil, err
		}
		if staged != nil {
			identifier = asString(staged["Id"])
		} else {
			identifier = asString(transaction["original_name"])
		}
	}
	candidate, err := u.findContainer(identifier)
	if err != nil {
		return nil, err
	}
	if candidate == nil || asString(candidate["Id"]) == asString(transaction["old_id"]) {
		return nil, nil
	}
	labels := asMap(asMap(candidate["Config"])["Labels"])
	if asString(candidate["Image"]) != asString(transaction["image_id"]) ||
		asString(labels[OperationLabel]) != asString(transaction["operation_id"]) {
		return nil, safeFailure(RecoveryMessage)
	}
	return candidate, nil
}

func (u *Updater) rollback(transaction map[string]any) error {
	old, err := u.findContainer(asString(transaction["old_id"]))
	if err != nil {
		return err
	}
	if old == nil || asString(old["Image"]) != asString(transaction["old_image_id"]) ||
		(asString(old["Name"]) != "/"+asString(transaction["original_name"]) &&
			asString(old["Name"]) != "/"+asString(transaction["backup_name"])) {
		return safeFailure(RecoveryMessage)
	}
	replacement, err := u.replacement(transaction)
	if err != nil {
		return err
	}
	if replacement != nil {
		if asBool(asMap(replacement["State"])["Running"]) {
			_ = u.engine.StopContainer(asString(replacement["Id"]), 10)
		}
		if err := u.engine.RemoveContainer(asString(replacement["Id"]), true); err != nil {
			return err
		}
	}
	occupied, err := u.findContainer(asString(transaction["original_name"]))
	if err != nil {
		return err
	}
	if occupied != nil && asString(occupied["Id"]) != asString(old["Id"]) {
		return safeFailure(RecoveryMessage)
	}
	if asString(old["Name"]) != "/"+asString(transaction["original_name"]) {
		if err := u.engine.RenameContainer(asString(old["Id"]), asString(transaction["original_name"])); err != nil {
			return err
		}
	}
	attached := asMap(asMap(old["NetworkSettings"])["Networks"])
	for _, network := range sortedKeys(asMap(transaction["endpoints"])) {
		if _, found := attached[network]; !found {
			if err := u.engine.ConnectNetwork(network, asString(old["Id"]), asMap(asMap(transaction["endpoints"])[network])); err != nil {
				return err
			}
		}
	}
	if !asBool(asMap(old["State"])["Running"]) {
		if err := u.engine.StartContainer(asString(old["Id"])); err != nil {
			return err
		}
	}
	healthy, err := u.waitHealthy(asString(old["Id"]))
	if err != nil {
		return err
	}
	if asString(healthy["Name"]) != "/"+asString(transaction["original_name"]) ||
		asString(healthy["Image"]) != asString(transaction["old_image_id"]) {
		return safeFailure(RecoveryMessage)
	}
	return nil
}

func (u *Updater) restorePrevious() {
	transaction := u.transaction
	if transaction == nil {
		u.blocked = true
		u.finish("failed", RecoveryMessage, nil)
		return
	}
	_ = u.publish(map[string]any{"phase": "restarting", "message": "新版容器啟動失敗，正在還原原有容器。"})
	if err := u.rollback(transaction); err != nil {
		u.blocked = true
		u.finish("failed", RecoveryMessage, nil)
		return
	}
	u.lock.Lock()
	u.transaction = nil
	u.checked = nil
	u.lock.Unlock()
	u.finish("rolled_back", "更新未完成，已還原原有容器並通過健康檢查。", map[string]any{
		"current_image_id": asString(transaction["old_image_id"]),
	})
}

func (u *Updater) recover() {
	defer func() {
		u.lock.Lock()
		u.busy = false
		u.lock.Unlock()
	}()
	transaction := u.transaction
	if transaction != nil && asString(transaction["stage"]) == "healthy" {
		replacement, err := u.replacement(transaction)
		if err != nil {
			u.blocked = true
			u.finish("failed", RecoveryMessage, nil)
			return
		}
		if replacement != nil && asString(replacement["Name"]) == "/"+asString(transaction["original_name"]) {
			healthy, err := u.waitHealthy(asString(replacement["Id"]))
			if err == nil && asString(healthy["Name"]) == "/"+asString(transaction["original_name"]) {
				u.completeUpdate(transaction, u.status["latest_version"])
				return
			}
			u.restorePrevious()
			return
		}
	}
	u.restorePrevious()
}

func (u *Updater) wait() {
	u.lock.Lock()
	busy := u.busy
	u.lock.Unlock()
	for busy {
		time.Sleep(5 * time.Millisecond)
		u.lock.Lock()
		busy = u.busy
		u.lock.Unlock()
	}
}
