package deploy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The panel's update hand-off (runbook §7): the admin console writes one
// request document into the state volume and the root deploy-recover keeper
// runs it with `vidora-deploy run-pending`. The app container never needs the
// Docker socket, and the same document carries the run's terminal outcome
// back, so a failed run outlives the app process that asked for it.

// RequestFileName is the request document inside the state volume.
const RequestFileName = "deploy-request.json"

// Request states. pending → running are the live states that block the next
// trigger; failed and done are terminal and stay readable until replaced.
const (
	RequestPending = "pending"
	RequestRunning = "running"
	RequestFailed  = "failed"
	RequestDone    = "done"
)

// Request is the panel's hand-off document and the run's outcome record.
type Request struct {
	ID    string `json:"id"`
	Image string `json:"image"`
	// ImageID pins the approved content (sha256:…): the keeper installs by
	// digest then, so re-pushing the tag cannot swap the artifact (審查 B1).
	ImageID     string `json:"image_id,omitempty"`
	Actor       string `json:"actor,omitempty"`
	RequestedAt string `json:"requested_at"`
	// StartedAt lets the next tick declare a stuck run failed (審查 B8).
	StartedAt  string `json:"started_at,omitempty"`
	Status     string `json:"status"`
	Message    string `json:"message,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
}

// PullReference is what the keeper installs: the approved digest when one was
// pinned, otherwise the mutable tag.
func (r *Request) PullReference() string {
	if r.ImageID == "" {
		return r.Image
	}
	// Never deviate from the admitted reference (審查 Alert 1): a digest-form
	// Image is authoritative and is returned unchanged.
	if strings.Contains(r.Image, "@") {
		return r.Image
	}
	if at := strings.LastIndexByte(r.Image, '@'); at >= 0 {
		return r.Image[:at] + "@" + r.ImageID
	}
	if colon := strings.LastIndexByte(r.Image, ':'); colon > strings.LastIndexByte(r.Image, '/') {
		return r.Image[:colon] + "@" + r.ImageID
	}
	return r.Image + "@" + r.ImageID
}

// AdmitRequestImageID validates a pinned content digest.
func AdmitRequestImageID(id string) error {
	if id == "" {
		return nil
	}
	if !updateImageIDPattern.MatchString(id) {
		return fmt.Errorf("請求的映像識別碼格式不正確")
	}
	return nil
}

var updateImageIDPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// Live reports whether the request still blocks the next trigger.
func (r *Request) Live() bool {
	return r.Status == RequestPending || r.Status == RequestRunning
}

// SaveRequest publishes the request document with one lock-serialised write,
// so the app's queue writes and the keeper's settles never interleave across
// uids. The file itself is pre-created 0666 by EnsureSharedState, so the
// unprivileged app needs no directory write access.
func SaveRequest(stateDir string, request *Request) error {
	if request.Status == "" {
		request.Status = RequestPending
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("更新請求無法編碼：%w", err)
	}
	return writeSharedState(stateDir, RequestFileName, raw)
}

// ReadRequest reads the request document. A missing or empty file records no
// request — exactly like no file. An unreadable document is an error, never a
// guessed request.
func ReadRequest(stateDir string) (*Request, error) {
	path := filepath.Join(stateDir, RequestFileName)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("更新請求紀錄無法讀取：%w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	request := &Request{}
	if err := json.Unmarshal(raw, request); err != nil {
		return nil, fmt.Errorf("更新請求紀錄無法解析：%w", err)
	}
	return request, nil
}

// sharedWritableMode is the publication mode of the state files the
// unprivileged app writes beside the root keeper: the update request and the
// auto-update switch. The keeper pre-creates them so the app never needs
// directory write access — the state directory stays root-owned, keeping
// deploy-journal.json a root-written record the app cannot forge.
const sharedWritableMode = 0o666

// sharedStateFiles are the state documents both uids write.
var sharedStateFiles = []string{RequestFileName, "auto-update.enabled", "deploy.lock"}

// EnsureSharedState pre-creates the cross-uid writable state files and heals
// their modes. The keeper calls it every tick; until it has run once, an
// app-side write answers an error instead of creating anything.
func EnsureSharedState(stateDir string) {
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return
	}
	for _, name := range sharedStateFiles {
		path := filepath.Join(stateDir, name)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, sharedWritableMode)
		if err != nil {
			continue
		}
		_ = file.Chmod(sharedWritableMode)
		file.Close()
	}
}

// writeSharedState replaces one shared state file with a single write,
// serialised across uids by the deployment lock so the app's queue writes and
// the keeper's settles never interleave. Readers treat the brief truncate
// window as "not yet written"; every write is one small buffer.
func writeSharedState(stateDir, name string, raw []byte) error {
	release, err := NewLock(stateDir).Acquire()
	if err != nil {
		return err
	}
	defer release()
	file, err := os.OpenFile(filepath.Join(stateDir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, sharedWritableMode)
	if err != nil {
		return err
	}
	_ = file.Chmod(sharedWritableMode)
	if _, err := file.Write(raw); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// The keeper-side admission rule mirrors the schedule's (admin/deploy_release):
// a queued update may only name the pinned target exactly, or an explicitly
// tagged release of the update repository whose tag passes the allowlist —
// never an arbitrary image, so a forged request file cannot deploy one.
const (
	DefaultRequestRepository = "es94111/vidora"
	DefaultRequestAllow      = `^v[0-9]+\.[0-9]+\.[0-9]+$`
)

var requestImagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-/:@]{0,254}$`)

// AdmitRequestImage validates one queued image against the pinned target and
// the allowlist. An empty repository or allow falls back to the schedule's
// defaults.
func AdmitRequestImage(image, pinned, repository, allow string) error {
	image = strings.TrimSpace(image)
	if !requestImagePattern.MatchString(image) {
		return errors.New("更新請求的映像名稱格式不正確。")
	}
	if pinned = strings.TrimSpace(pinned); pinned != "" {
		if image == pinned {
			return nil
		}
		return errors.New("更新請求與固定目標（VIDORA_DEPLOY_TARGET_IMAGE）不符。")
	}
	if strings.Contains(image, "@") {
		return errors.New("更新請求只接受明確標籤的發行映像。")
	}
	if repository = strings.TrimSpace(repository); repository == "" {
		repository = DefaultRequestRepository
	}
	if strings.TrimSpace(allow) == "" {
		allow = DefaultRequestAllow
	}
	pattern, err := regexp.Compile(allow)
	if err != nil {
		return errors.New("VIDORA_UPDATE_ALLOW 規則無效。")
	}
	at := strings.LastIndex(image, ":")
	if at < 0 {
		return errors.New("更新請求的映像名稱格式不正確。")
	}
	name, tag := image[:at], image[at+1:]
	if name != repository {
		return fmt.Errorf("更新請求只接受 %s 儲存庫的發行映像。", repository)
	}
	if !pattern.MatchString(tag) {
		return errors.New("更新請求的標籤不在允許版本集（VIDORA_UPDATE_ALLOW）內。")
	}
	return nil
}
