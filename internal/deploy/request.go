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
	ID          string `json:"id"`
	Image       string `json:"image"`
	Actor       string `json:"actor,omitempty"`
	RequestedAt string `json:"requested_at"`
	Status      string `json:"status"`
	Message     string `json:"message,omitempty"`
	FinishedAt  string `json:"finished_at,omitempty"`
}

// Live reports whether the request still blocks the next trigger.
func (r *Request) Live() bool {
	return r.Status == RequestPending || r.Status == RequestRunning
}

// SaveRequest publishes the request document atomically (temp file, fsync,
// rename), so an interruption leaves either the previous or the new record.
func SaveRequest(stateDir string, request *Request) error {
	healSharedDir(stateDir)
	if request.Status == "" {
		request.Status = RequestPending
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("更新請求無法編碼：%w", err)
	}
	temp, err := os.CreateTemp(stateDir, ".deploy-request-*")
	if err != nil {
		return fmt.Errorf("更新請求無法寫入：%w", err)
	}
	tempName := temp.Name()
	// Readable across the uids that share the state volume (the root keeper
	// and the app's `vidora` user); later writers replace via rename.
	if err := temp.Chmod(sharedStateMode); err != nil {
		temp.Close()
		os.Remove(tempName)
		return err
	}
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		os.Remove(tempName)
		return err
	}
	if err := temp.Close(); err != nil {
		os.Remove(tempName)
		return err
	}
	if err := os.Rename(tempName, filepath.Join(stateDir, RequestFileName)); err != nil {
		os.Remove(tempName)
		return err
	}
	syncDir(stateDir)
	return nil
}

// ReadRequest reads the request document. A missing or empty file records no
// request — exactly like no file. An unreadable document is an error, never a
// guessed request.
func ReadRequest(stateDir string) (*Request, error) {
	path := filepath.Join(stateDir, RequestFileName)
	healSharedMode(path)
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
