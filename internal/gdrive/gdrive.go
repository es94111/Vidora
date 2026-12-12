// Package gdrive backs the Google Drive integration: one connected Google
// account whose Drive folder receives local media originals and subtitle files.
//
// Three contracts shape the code:
//   - The OAuth tokens are secrets. They are sealed with the deployment key
//     before they touch the database and never leave the server in a response.
//   - Uploads use the resumable protocol, because video originals are large and
//     a single multipart request would restart from zero on any hiccup.
//   - The Drive folder is append-only from our side during backup: a sync
//     never deletes a file the operator may still need, even when the local
//     source is gone. The one exception is an explicit user deletion of the
//     video itself, which propagates to the backup copy (DeleteFile) so
//     "delete" does not silently leave the original and subtitles behind;
//     failures there are retried from the pending-deletion outbox, never
//     by the sync.
package gdrive

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Endpoints lets tests point the client at stub servers.
type Endpoints struct {
	Auth     string
	Token    string
	API      string
	Upload   string
	UserInfo string
}

// DefaultEndpoints returns the production Google endpoints.
func DefaultEndpoints() Endpoints {
	return Endpoints{
		Auth:     "https://accounts.google.com/o/oauth2/v2/auth",
		Token:    "https://oauth2.googleapis.com/token",
		API:      "https://www.googleapis.com/drive/v3",
		Upload:   "https://www.googleapis.com/upload/drive/v3",
		UserInfo: "https://openidconnect.googleapis.com/v1/userinfo",
	}
}

const (
	// Scope limits the grant to files this app creates or the user opens with
	// it, plus the account address for the status line. Importing arbitrary
	// private files would need drive.readonly, which this app never requests.
	Scope = "openid email https://www.googleapis.com/auth/drive.file"
	// FolderMime is Drive's folder type.
	FolderMime = "application/vnd.google-apps.folder"
	// DefaultFolderName is created in the connected account's My Drive.
	DefaultFolderName = "Vidora 影片備份"
	// TokenLabel names the sealed token blob for the cipher binding.
	TokenLabel = "gdrive-oauth"
	// stateTTL bounds the one-time connect state.
	stateTTL = 10 * time.Minute
	// defaultChunk is the resumable upload chunk (8 MiB).
	defaultChunk = 8 << 20
)

// ErrNotConnected reports that no Google account is linked yet.
var ErrNotConnected = errors.New("尚未連接 Google 帳號")

// ErrSyncRunning reports that a backup run already owns the registry flag.
var ErrSyncRunning = errors.New("備份已在進行中，請稍候再試。")

// ErrReauthRequired reports that Google rejected the stored grant: only an
// administrator re-authorization can restore the backup.
var ErrReauthRequired = errors.New("Google 授權已失效，請重新授權 Google 帳號。")

// ErrTokenUnreachable marks a token-endpoint transport failure: auth cannot
// refresh, so every later call in the run would fail the same way.
var ErrTokenUnreachable = errors.New("Google 授權服務目前無法連線")

// Tokens is the OAuth token bundle held for the connected account.
type Tokens struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// settings is the gdrive_settings payload.
type settings struct {
	Tokens string `json:"tokens"`
	// NeedsReauth marks a grant Google rejected: tokens are dropped, the
	// account and backup folder stay remembered for the re-authorization.
	NeedsReauth bool         `json:"needs_reauth,omitempty"`
	Email       string       `json:"email"`
	FolderID    string       `json:"folder_id"`
	ConnectKey  string       `json:"connect_key"`
	ConnectDue  time.Time    `json:"connect_due"`
	LastSyncAt  string       `json:"last_sync_at"`
	LastSync    string       `json:"last_sync"`
	Syncing     bool         `json:"syncing"`
	Progress    SyncProgress `json:"progress"`
}

// Status is what GET /api/admin/gdrive reports.
type Status struct {
	Connected bool `json:"connected"`
	// ReauthRequired reports a rejected grant awaiting 重新授權.
	ReauthRequired bool         `json:"reauth_required"`
	Email          string       `json:"email"`
	FolderID       string       `json:"folder_id"`
	FolderName     string       `json:"folder_name"`
	LastSyncAt     string       `json:"last_sync_at"`
	LastSync       string       `json:"last_sync"`
	Syncing        bool         `json:"syncing"`
	Progress       SyncProgress `json:"progress"`
	FileCount      int          `json:"file_count"`
}

// SyncProgress describes completed files and the resumable upload currently in flight.
type SyncProgress struct {
	Total            int    `json:"total"`
	Completed        int    `json:"completed"`
	Uploaded         int    `json:"uploaded"`
	Skipped          int    `json:"skipped"`
	Failed           int    `json:"failed"`
	CurrentFile      string `json:"current_file"`
	CurrentBytes     int64  `json:"current_bytes"`
	CurrentFileBytes int64  `json:"current_file_bytes"`
}

// SyncFile is one local media original or generated subtitle queued for Drive.
type SyncFile struct {
	MediaKey    string
	VideoID     string
	FolderName  string
	Name        string
	Path        string
	Content     []byte
	ContentType string
	Checksum    string
	Size        int64
}

// SyncReport summarises one backup run.
type SyncReport struct {
	Total    int          `json:"total"`
	Uploaded int          `json:"uploaded"`
	Skipped  int          `json:"skipped"`
	Failed   int          `json:"failed"`
	Errors   []string     `json:"errors"`
	Progress SyncProgress `json:"progress"`
}

// Summary renders the report the status line shows.
func (r SyncReport) Summary() string {
	text := fmt.Sprintf("共 %d 個檔案：新增 %d、已備份 %d、失敗 %d", r.Total, r.Uploaded, r.Skipped, r.Failed)
	if len(r.Errors) > 0 {
		text += "；" + r.Errors[0]
	}
	return text
}

// Service owns the OAuth tokens, the Drive folder and the sync registry.
type Service struct {
	Handle       *sql.DB
	ClientID     string
	ClientSecret string
	// Seal and Open encrypt the token bundle with the deployment key. Both are
	// required: tokens are stored sealed or not at all.
	Seal       func(plain string) (string, error)
	Open       func(ciphertext string) (string, error)
	HTTP       *http.Client
	Endpoints  Endpoints
	Now        func() time.Time
	ChunkBytes int64

	// settingsMu 保證每一輪 read-modify-write 都是臨界區：所有寫入者都要
	// 經 updateSettings（或直接持有本鎖），避免以過期的整列快照回寫、
	// 覆蓋並行儲存的 progress／Syncing／Tokens。
	settingsMu sync.Mutex
}

// New builds a service over the management database.
func New(handle *sql.DB, clientID, clientSecret string, seal, open func(string) (string, error)) *Service {
	return &Service{
		Handle: handle, ClientID: clientID, ClientSecret: clientSecret,
		Seal: seal, Open: open,
		HTTP:       &http.Client{Timeout: 30 * time.Minute},
		Endpoints:  DefaultEndpoints(),
		Now:        time.Now,
		ChunkBytes: defaultChunk,
	}
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now().UTC()
}

// readSettings reads the single settings row, or an empty payload before the
// first connect.
func (s *Service) readSettings(ctx context.Context) (settings, error) {
	var payload string
	err := s.Handle.QueryRowContext(ctx,
		"SELECT payload FROM gdrive_settings WHERE id = 1").Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return settings{}, nil
	}
	if err != nil {
		return settings{}, err
	}
	var stored settings
	if err := json.Unmarshal([]byte(payload), &stored); err != nil {
		return settings{}, err
	}
	return stored, nil
}

func (s *Service) saveSettings(ctx context.Context, stored settings) error {
	encoded, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	_, err = s.Handle.ExecContext(ctx,
		"INSERT INTO gdrive_settings(id, payload, updated_at) VALUES(1, ?, ?) "+
			"ON CONFLICT(id) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at",
		string(encoded), s.now().Format(time.RFC3339))
	return err
}

// updateSettings runs one read-modify-write cycle on the single settings row
// under settingsMu and applies only the fields mutate touches. Every writer
// goes through here (or holds settingsMu directly): a stale whole-row
// snapshot saved outside the lock could revert a concurrently persisted
// progress, flag or token change.
func (s *Service) updateSettings(ctx context.Context, mutate func(*settings)) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	stored, err := s.readSettings(ctx)
	if err != nil {
		return err
	}
	mutate(&stored)
	return s.saveSettings(ctx, stored)
}

// rememberFolderID persists just the resolved backup folder id during a sync
// run, without clobbering progress or token fields written meanwhile.
func (s *Service) rememberFolderID(ctx context.Context, folderID string) error {
	return s.updateSettings(ctx, func(st *settings) { st.FolderID = folderID })
}

// requireReauth records that Google rejected the grant. The dead tokens are
// dropped while the account and backup folder stay remembered, so a
// re-authorization resumes where the last run stopped. sealed is the bundle the
// caller found; a concurrently connected fresh grant is never marked, and the
// result reports whether the marking landed.
func (s *Service) requireReauth(ctx context.Context, sealed string) (bool, error) {
	marked := false
	err := s.updateSettings(ctx, func(st *settings) {
		if st.Tokens != sealed {
			return
		}
		st.Tokens = ""
		st.NeedsReauth = true
		marked = true
	})
	return marked, err
}

// markDeadGrant marks the connection for re-authorization and returns the error the
// caller surfaces: ErrReauthRequired when the marking landed, otherwise cause
// unchanged — a concurrent connect or disconnect already replaced the grant, and
// the recorded summary must never contradict the stored state.
func (s *Service) markDeadGrant(ctx context.Context, sealed string, cause error) error {
	marked, err := s.requireReauth(ctx, sealed)
	if err != nil {
		return err
	}
	if marked {
		return ErrReauthRequired
	}
	return cause
}

// BeginConnect mints a one-time state and returns the consent URL for the
// redirect URI the deployment exposes (…/api/admin/gdrive/callback).
func (s *Service) BeginConnect(ctx context.Context, redirectURI string) (string, error) {
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		return "", err
	}
	connectKey := hex.EncodeToString(keyBytes)
	connectDue := s.now().Add(stateTTL)
	refused := false
	if err := s.updateSettings(ctx, func(st *settings) {
		// A run in flight owns the registry: swapping the grant under it would
		// record a summary that contradicts the row.
		if st.Syncing {
			refused = true
			return
		}
		st.ConnectKey = connectKey
		st.ConnectDue = connectDue
	}); err != nil {
		return "", err
	}
	if refused {
		return "", ErrSyncRunning
	}
	query := url.Values{
		"client_id":     {s.ClientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"scope":         {Scope},
		"state":         {connectKey},
		"access_type":   {"offline"},
		"prompt":        {"consent"},
	}
	return s.Endpoints.Auth + "?" + query.Encode(), nil
}

// Connect consumes the callback: the state must match the pending one exactly
// once, then the code becomes tokens and the backup folder appears.
func (s *Service) Connect(ctx context.Context, state, code, redirectURI string) (Status, error) {
	stored, err := s.readSettings(ctx)
	if err != nil {
		return Status{}, err
	}
	// Fail fast before the Google round trip; the persist block below refuses
	// again in case a run started meanwhile.
	if stored.Syncing {
		return Status{}, ErrSyncRunning
	}
	if stored.ConnectKey == "" || state == "" ||
		subtle.ConstantTimeCompare([]byte(state), []byte(stored.ConnectKey)) != 1 ||
		s.now().After(stored.ConnectDue) {
		return Status{}, errors.New("Google 連線狀態驗證失敗，請從後台重新連接。")
	}
	stored.ConnectKey = ""
	if code == "" {
		_ = s.updateSettings(ctx, func(st *settings) {
			// 只消費這次驗證過的 key：並行的 BeginConnect 剛換上的新 key
			// 不得被這筆清除。
			if st.ConnectKey == state {
				st.ConnectKey = ""
			}
		})
		return Status{}, errors.New("Google 未回傳授權碼。")
	}
	tokens, err := s.tokenExchange(ctx, url.Values{
		"code":          {code},
		"client_id":     {s.ClientID},
		"client_secret": {s.ClientSecret},
		"redirect_uri":  {redirectURI},
		"grant_type":    {"authorization_code"},
	})
	if err != nil {
		_ = s.updateSettings(ctx, func(st *settings) {
			if st.ConnectKey == state {
				st.ConnectKey = ""
			}
		})
		return Status{}, err
	}
	sealed, err := s.Seal(tokensJSON(tokens))
	if err != nil {
		return Status{}, err
	}
	applyGrant := func(st *settings) {
		st.Tokens = sealed
		st.NeedsReauth = false
		st.Email = ""
		st.FolderID = ""
	}
	applyGrant(&stored)
	// Persist before the follow-up calls: bearerToken reads the row, not the
	// local copy. 以 state 做 compare-and-swap 一次消費：整筆寫入只在這列
	// 仍是本次驗證的 key 時生效，並行的 BeginConnect／Connect 不受影響。
	consumed := false
	conflict := false
	if err := s.updateSettings(ctx, func(st *settings) {
		if st.ConnectKey != state {
			return
		}
		if st.Syncing {
			conflict = true
			return
		}
		st.ConnectKey = ""
		applyGrant(st)
		consumed = true
	}); err != nil {
		return Status{}, err
	}
	if conflict {
		return Status{}, ErrSyncRunning
	}
	if !consumed {
		return Status{}, errors.New("Google 連線狀態驗證失敗，請從後台重新連接。")
	}
	status, err := s.discover(ctx, &stored)
	if err != nil {
		return Status{}, err
	}
	return status, nil
}

// Disconnect drops the tokens. The sync registry is kept so a later reconnect
// resumes without re-uploading everything.
func (s *Service) Disconnect(ctx context.Context) error {
	return s.updateSettings(ctx, func(st *settings) {
		st.Tokens = ""
		st.NeedsReauth = false
		st.Email = ""
		st.FolderID = ""
	})
}

// Status reports the connection, the backup folder and the last sync run.
func (s *Service) Status(ctx context.Context) (Status, error) {
	stored, err := s.readSettings(ctx)
	if err != nil {
		return Status{}, err
	}
	if stored.Tokens != "" && (stored.Email == "" || stored.FolderID == "") {
		return s.discover(ctx, &stored)
	}
	return s.render(ctx, stored)
}

// discover fetches the account address and backup folder once after a connect
// whose follow-up calls were interrupted.
func (s *Service) discover(ctx context.Context, stored *settings) (Status, error) {
	if stored.Email == "" {
		var profile struct {
			Email string `json:"email"`
		}
		if err := s.doJSON(ctx, http.MethodGet, s.Endpoints.UserInfo, nil, "", &profile); err != nil {
			return Status{}, err
		}
		stored.Email = profile.Email
	}
	if stored.FolderID == "" {
		folderID, err := s.FindOrCreateFolder(ctx, DefaultFolderName)
		if err != nil {
			return Status{}, err
		}
		stored.FolderID = folderID
	}
	// 只補齊這次發現的欄位，且只在該列仍是同一份憑證時寫入：並行的
	// Disconnect／Connect 已寫入的值不覆蓋、不得被這筆過期寫入復活。
	if err := s.updateSettings(ctx, func(st *settings) {
		if st.Tokens != stored.Tokens {
			return
		}
		if st.Email == "" {
			st.Email = stored.Email
		}
		if st.FolderID == "" {
			st.FolderID = stored.FolderID
		}
	}); err != nil {
		return Status{}, err
	}
	return s.render(ctx, *stored)
}

// render turns one settings row plus the registry count into the API payload.
func (s *Service) render(ctx context.Context, stored settings) (Status, error) {
	status := Status{
		Connected:      stored.Tokens != "",
		ReauthRequired: stored.NeedsReauth,
		Email:          stored.Email,
		FolderID:       stored.FolderID,
		FolderName:     DefaultFolderName,
		LastSyncAt:     stored.LastSyncAt,
		LastSync:       stored.LastSync,
		Syncing:        stored.Syncing,
		Progress:       stored.Progress,
	}
	if err := s.Handle.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM gdrive_media WHERE status = 'synced'").Scan(&status.FileCount); err != nil {
		return Status{}, err
	}
	return status, nil
}

// FindOrCreateFolder resolves the backup folder by name under My Drive.
func (s *Service) FindOrCreateFolder(ctx context.Context, name string) (string, error) {
	return s.findOrCreateFolder(ctx, "", name)
}

// FindOrCreateChildFolder resolves a named folder directly under parentID.
func (s *Service) FindOrCreateChildFolder(ctx context.Context, parentID, name string) (string, error) {
	if parentID == "" {
		return "", errors.New("Google Drive 父資料夾識別碼不得為空。")
	}
	return s.findOrCreateFolder(ctx, parentID, name)
}

func (s *Service) findOrCreateFolder(ctx context.Context, parentID, name string) (string, error) {
	query := "mimeType = '" + FolderMime + "' and trashed = false and name = '" +
		escapeDriveQueryValue(name) + "'"
	metadata := map[string]any{"name": name, "mimeType": FolderMime}
	if parentID != "" {
		query += " and '" + escapeDriveQueryValue(parentID) + "' in parents"
		metadata["parents"] = []string{parentID}
	}
	var listing struct {
		Files []struct {
			ID string `json:"id"`
		} `json:"files"`
	}
	request := s.Endpoints.API + "/files?fields=files(id)&q=" + url.QueryEscape(query) + "&pageSize=1"
	if err := s.doJSON(ctx, http.MethodGet, request, nil, "", &listing); err != nil {
		return "", err
	}
	if len(listing.Files) > 0 && listing.Files[0].ID != "" {
		return listing.Files[0].ID, nil
	}
	var folder struct {
		ID string `json:"id"`
	}
	if err := s.doJSON(ctx, http.MethodPost, s.Endpoints.API+"/files", metadata, "application/json", &folder); err != nil {
		return "", err
	}
	if folder.ID == "" {
		return "", errors.New("Google Drive 未回傳資料夾識別碼。")
	}
	return folder.ID, nil
}

func escapeDriveQueryValue(value string) string {
	value = strings.ReplaceAll(value, "\\", "\\\\")
	return strings.ReplaceAll(value, "'", "\\'")
}

// MoveFileToFolder puts an existing backup file in its video's folder without
// deleting it, which also organizes files created by earlier flat backups.
func (s *Service) MoveFileToFolder(ctx context.Context, fileID, folderID string) error {
	if fileID == "" || folderID == "" {
		return errors.New("Google Drive 檔案與資料夾識別碼不得為空。")
	}
	var file struct {
		Parents []string `json:"parents"`
	}
	fileURL := s.Endpoints.API + "/files/" + url.PathEscape(fileID)
	if err := s.doJSON(ctx, http.MethodGet, fileURL+"?fields=parents", nil, "", &file); err != nil {
		return err
	}
	query := url.Values{"addParents": {folderID}}
	var remove []string
	for _, parentID := range file.Parents {
		if parentID == folderID {
			return nil
		}
		if parentID != "" {
			remove = append(remove, parentID)
		}
	}
	if len(remove) > 0 {
		query.Set("removeParents", strings.Join(remove, ","))
	}
	return s.doJSON(ctx, http.MethodPatch, fileURL+"?"+query.Encode(), nil, "", nil)
}

// DeleteFile permanently removes one backup file this app created. It is
// only called when the user explicitly deletes the video the file backs
// up; the sync path stays append-only. A file that is already gone (404)
// is success, so outbox retries are idempotent. The drive.file scope
// covers files the app created, which is every file in the backup folder.
func (s *Service) DeleteFile(ctx context.Context, fileID string) error {
	if fileID == "" {
		return errors.New("Google Drive 檔案識別碼不得為空。")
	}
	err := s.doJSON(ctx, http.MethodDelete,
		s.Endpoints.API+"/files/"+url.PathEscape(fileID), nil, "", nil)
	if isNotFound(err) {
		return nil
	}
	return err
}

// UploadFile streams one file into the folder with the resumable protocol and
// returns its Drive file id. The opener is called per attempt so a retried
// request never reads a half-consumed stream.
func (s *Service) UploadFile(ctx context.Context, folderID, name, mime string, size int64,
	open func() (io.ReadCloser, error)) (string, error) {
	return s.uploadFile(ctx, folderID, name, mime, size, open, nil)
}

func (s *Service) uploadFile(ctx context.Context, folderID, name, mime string, size int64,
	open func() (io.ReadCloser, error), progress func(int64)) (string, error) {
	metadata, err := json.Marshal(map[string]any{"name": name, "parents": []string{folderID}})
	if err != nil {
		return "", err
	}
	start, err := s.do(ctx, http.MethodPost, s.Endpoints.Upload+"/files?uploadType=resumable",
		bytesBody(metadata), "application/json", map[string]string{
			"X-Upload-Content-Type":   mime,
			"X-Upload-Content-Length": strconv.FormatInt(size, 10),
		})
	if err != nil {
		return "", err
	}
	startPayload, _ := io.ReadAll(io.LimitReader(start.Body, 4<<20))
	start.Body.Close()
	if start.StatusCode < 200 || start.StatusCode > 299 {
		return "", apiError(start.StatusCode, startPayload)
	}
	location := start.Header.Get("Location")
	if location == "" {
		return "", errors.New("Google Drive 未回傳上傳位置。")
	}
	reader, err := open()
	if err != nil {
		return "", err
	}
	defer reader.Close()
	chunkSize := s.ChunkBytes
	if chunkSize <= 0 {
		chunkSize = defaultChunk
	}
	var sent int64
	for {
		length := chunkSize
		if remaining := size - sent; remaining < length {
			length = remaining
		}
		chunk := make([]byte, length)
		read, readErr := io.ReadFull(reader, chunk)
		chunk = chunk[:read]
		if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) && !errors.Is(readErr, io.EOF) {
			return "", readErr
		}
		// 實體內容比宣告的 size 短時永遠補不滿上傳範圍；若帶著無效的
		// Content-Range 繼續送出，只會讓伺服器重複回 308 卡死在迴圈裡。
		if read == 0 && sent < size {
			return "", fmt.Errorf("Google Drive 上傳中斷：%q 的內容長度小於宣告的 %d bytes。", name, size)
		}
		rangeHeader := fmt.Sprintf("bytes %d-%d/%d", sent, sent+int64(read)-1, size)
		if size == 0 {
			rangeHeader = "bytes */0"
		}
		response, err := s.do(ctx, http.MethodPut, location, bytesBody(chunk), "application/octet-stream",
			map[string]string{"Content-Range": rangeHeader})
		if err != nil {
			return "", err
		}
		sent += int64(read)
		if progress != nil {
			progress(sent)
		}
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
		response.Body.Close()
		final := sent >= size
		if response.StatusCode == http.StatusPermanentRedirect && !final {
			continue
		}
		if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
			return "", fmt.Errorf("Google Drive 上傳失敗（HTTP %d）。", response.StatusCode)
		}
		var finished struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(payload, &finished)
		if finished.ID == "" {
			return "", errors.New("Google Drive 未回傳檔案識別碼。")
		}
		return finished.ID, nil
	}
}

// Sync copies queued originals and subtitles into per-video folders when named.
// Files already recorded at the same size and checksum are skipped; ordinary
// failures are recorded per file, while a dead grant or a dropped connection
// stops the whole run once with one error. A remembered Drive id that
// now answers 404 heals within the run: a vanished backup folder is recreated
// and a vanished cloud copy is re-uploaded; the sync itself still never deletes.
func (s *Service) Sync(ctx context.Context, files []SyncFile, progress func(SyncReport)) (SyncReport, error) {
	report := SyncReport{Total: len(files), Progress: SyncProgress{Total: len(files)}}
	mark := func() {
		report.Progress.Uploaded = report.Uploaded
		report.Progress.Skipped = report.Skipped
		report.Progress.Failed = report.Failed
		if progress != nil {
			progress(report)
		}
	}
	completeFile := func() {
		report.Progress.Completed++
		report.Progress.CurrentFile = ""
		report.Progress.CurrentBytes = 0
		report.Progress.CurrentFileBytes = 0
		mark()
	}
	mark()
	stored, err := s.readSettings(ctx)
	if err != nil {
		return report, err
	}
	// A rejected grant fails once, clearly, instead of failing every file.
	if stored.NeedsReauth {
		return report, ErrReauthRequired
	}
	videoFolders := make(map[string]string)
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		report.Progress.CurrentFile = file.Name
		report.Progress.CurrentBytes = 0
		report.Progress.CurrentFileBytes = file.Size
		mark()
		if file.Content != nil && file.Checksum == "" {
			digest := sha256.Sum256(file.Content)
			file.Checksum = hex.EncodeToString(digest[:])
		}
		var driveID, status, rowTime, rowError, checksum string
		var size int64
		err := s.Handle.QueryRowContext(ctx,
			"SELECT drive_file_id, size, checksum, status, synced_at, error FROM gdrive_media WHERE media_key = ?",
			file.MediaKey).Scan(&driveID, &size, &checksum, &status, &rowTime, &rowError)
		rowFound := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return report, err
		}
		// handleFileError records one file's failure and returns the error that must stop
		// the whole run — a dead grant or a dropped connection fails once, not once
		// per file — or nil when the run continues.
		handleFileError := func(err error) error {
			if isRunFatal(err) {
				return err
			}
			rowTime := s.now().Format(time.RFC3339)
			report.Failed++
			if len(report.Errors) < 3 {
				report.Errors = append(report.Errors, fmt.Sprintf("%s：%v", file.Name, err))
			}
			s.recordFile(ctx, file, driveID, "failed", rowTime, err.Error())
			completeFile()
			return nil
		}

		folderID := stored.FolderID
		if file.FolderName != "" {
			if stored.Tokens == "" {
				return report, ErrNotConnected
			}
			if folderID == "" {
				folderID, err = s.FindOrCreateFolder(ctx, DefaultFolderName)
				if err != nil {
					return report, err
				}
				stored.FolderID = folderID
				if err := s.rememberFolderID(ctx, folderID); err != nil {
					return report, err
				}
			}
			if cached, found := videoFolders[file.FolderName]; found {
				folderID = cached
			} else {
				folderID, err = s.FindOrCreateChildFolder(ctx, stored.FolderID, file.FolderName)
				if isNotFound(err) {
					// The remembered backup folder is gone (deleted in Drive or
					// created outside this grant's visibility). Re-resolve the
					// root once and retry, so one dead id cannot fail every file.
					videoFolders = make(map[string]string)
					stored.FolderID = ""
					folderID, err = s.FindOrCreateFolder(ctx, DefaultFolderName)
					if err != nil {
						return report, err
					}
					stored.FolderID = folderID
					if err := s.rememberFolderID(ctx, folderID); err != nil {
						return report, err
					}
					folderID, err = s.FindOrCreateChildFolder(ctx, stored.FolderID, file.FolderName)
				}
				if err != nil {
					if fatal := handleFileError(err); fatal != nil {
						return report, fatal
					}
					continue
				}
				videoFolders[file.FolderName] = folderID
			}
		}

		if driveID != "" && file.FolderName != "" {
			if err := s.MoveFileToFolder(ctx, driveID, folderID); err != nil {
				if !isNotFound(err) {
					if fatal := handleFileError(err); fatal != nil {
						return report, fatal
					}
					continue
				}
				// The remembered Drive copy is gone (deleted or trashed in
				// Drive). Forget the dead id and re-upload below; the backup
				// still never deletes during sync and simply re-creates the vanished copy.
				driveID = ""
			}
		}
		if rowFound && status == "synced" && size == file.Size && checksum == file.Checksum && driveID != "" {
			report.Skipped++
			completeFile()
			continue
		}
		if stored.Tokens == "" {
			return report, ErrNotConnected
		}
		if folderID == "" {
			folderID, err = s.FindOrCreateFolder(ctx, DefaultFolderName)
			if err != nil {
				return report, err
			}
			stored.FolderID = folderID
			if err := s.rememberFolderID(ctx, folderID); err != nil {
				return report, err
			}
		}
		contentType := file.ContentType
		if contentType == "" {
			contentType = "video/mp4"
		}
		open := func() (io.ReadCloser, error) {
			if file.Content != nil {
				return io.NopCloser(bytes.NewReader(file.Content)), nil
			}
			return os.Open(filepath.Clean(file.Path))
		}
		id, err := s.uploadFile(ctx, folderID, file.Name, contentType, file.Size, open, func(sent int64) {
			report.Progress.CurrentBytes = sent
			mark()
		})
		rowTime = s.now().Format(time.RFC3339)
		if err != nil {
			if fatal := handleFileError(err); fatal != nil {
				return report, fatal
			}
			continue
		}
		report.Uploaded++
		s.recordFile(ctx, file, id, "synced", rowTime, "")
		completeFile()
	}
	return report, nil
}

func (s *Service) recordFile(ctx context.Context, file SyncFile, driveID, status, syncedAt, message string) {
	tx, err := s.Handle.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	// A re-backup with changed content uploads a new Drive file and this
	// upsert replaces the registered id. The superseded copy still exists
	// in Drive (the sync never deletes), so its id is preserved for the
	// explicit-deletion path instead of being lost with the overwrite.
	var existingVideoID, existingDriveID string
	err = tx.QueryRowContext(ctx,
		"SELECT video_id, drive_file_id FROM gdrive_media WHERE media_key = ?",
		file.MediaKey).Scan(&existingVideoID, &existingDriveID)
	if err == nil && existingDriveID != "" && driveID != "" && existingDriveID != driveID {
		videoID := file.VideoID
		if videoID == "" {
			videoID = existingVideoID
		}
		_, _ = tx.ExecContext(ctx,
			"INSERT INTO gdrive_superseded_files (drive_file_id, media_key, video_id, created_at) "+
				"VALUES (?, ?, ?, ?) ON CONFLICT(drive_file_id) DO NOTHING",
			existingDriveID, file.MediaKey, videoID, s.now().Format(time.RFC3339))
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO gdrive_media (media_key, video_id, drive_file_id, name, size, checksum, status, synced_at, error) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) "+
			"ON CONFLICT(media_key) DO UPDATE SET video_id = excluded.video_id, drive_file_id = excluded.drive_file_id, "+
			"name = excluded.name, size = excluded.size, checksum = excluded.checksum, status = excluded.status, "+
			"synced_at = excluded.synced_at, error = excluded.error",
		file.MediaKey, file.VideoID, driveID, file.Name, file.Size, file.Checksum, status, syncedAt, truncate(message, 500)); err != nil {
		return
	}
	_ = tx.Commit()
}

// BeginSync stores the initial progress before the background worker starts.
// The flag is claimed under settingsMu so the read-check-write is one
// critical section and two concurrent triggers can never both start a run.
func (s *Service) BeginSync(ctx context.Context, total int) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	stored, err := s.readSettings(ctx)
	if err != nil {
		return err
	}
	if stored.Syncing {
		return ErrSyncRunning
	}
	stored.Syncing = true
	stored.Progress = SyncProgress{Total: total}
	return s.saveSettings(ctx, stored)
}

// UpdateSyncProgress persists progress so status polling survives page navigation and reloads.
func (s *Service) UpdateSyncProgress(ctx context.Context, progress SyncProgress) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	stored, err := s.readSettings(ctx)
	if err != nil {
		return err
	}
	if !stored.Syncing {
		return nil
	}
	stored.Progress = progress
	return s.saveSettings(ctx, stored)
}

// FinishSync stores the run summary the status line shows.
func (s *Service) FinishSync(ctx context.Context, report SyncReport, runErr error) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	stored, err := s.readSettings(ctx)
	if err != nil {
		return err
	}
	stored.Syncing = false
	stored.Progress = report.Progress
	stored.Progress.CurrentFile = ""
	stored.Progress.CurrentBytes = 0
	stored.Progress.CurrentFileBytes = 0
	stored.LastSyncAt = s.now().Format(time.RFC3339)
	stored.LastSync = report.Summary()
	if runErr != nil {
		stored.LastSync = "備份失敗：" + runErr.Error()
		// A disconnect (or reconnect) that landed while the run was winding down
		// changes what is true now: record the abort without re-asserting a state
		// the row no longer holds.
		if errors.Is(runErr, ErrReauthRequired) && !stored.NeedsReauth {
			stored.LastSync = "備份中止：當時的 Google 授權已失效。"
		}
		if errors.Is(runErr, ErrNotConnected) && stored.Tokens != "" {
			stored.LastSync = "備份中止：當時已中斷連線。"
		}
	}
	return s.saveSettings(ctx, stored)
}

// MarkSyncing records a run in progress so a second trigger is refused.
func (s *Service) MarkSyncing(ctx context.Context, on bool) error {
	return s.updateSettings(ctx, func(st *settings) { st.Syncing = on })
}

// bearer is one usable access token and the sealed bundle it came from.
type bearer struct {
	token  string
	sealed string
}

// bearerToken resolves a usable bearer token and the sealed bundle it came
// from, refreshing once when expired (or always when forced, e.g. after a 401)
// and re-sealing the bundle afterwards. A refresh that Google rejects as a dead
// grant marks the connection for re-authorization instead of letting every
// later call fail the same way.
func (s *Service) bearerToken(ctx context.Context, force bool) (bearer, error) {
	stored, err := s.readSettings(ctx)
	if err != nil {
		return bearer{}, err
	}
	if stored.Tokens == "" {
		if stored.NeedsReauth {
			return bearer{}, ErrReauthRequired
		}
		return bearer{}, ErrNotConnected
	}
	plain, err := s.Open(stored.Tokens)
	if err != nil {
		return bearer{}, err
	}
	var tokens Tokens
	if err := json.Unmarshal([]byte(plain), &tokens); err != nil {
		return bearer{}, err
	}
	if tokens.AccessToken == "" {
		return bearer{}, ErrNotConnected
	}
	if !force && s.now().Before(tokens.ExpiresAt.Add(-30*time.Second)) {
		return bearer{token: tokens.AccessToken, sealed: stored.Tokens}, nil
	}
	if tokens.RefreshToken == "" {
		return bearer{}, s.markDeadGrant(ctx, stored.Tokens, errors.New("Google 憑證已過期，請重新連接 Google 帳號。"))
	}
	refreshed, err := s.tokenExchange(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {s.ClientID},
		"client_secret": {s.ClientSecret},
		"refresh_token": {tokens.RefreshToken},
	})
	if err != nil {
		var authErr *AuthError
		if errors.As(err, &authErr) && authErr.RequiresReauth() {
			return bearer{}, s.markDeadGrant(ctx, stored.Tokens, err)
		}
		return bearer{}, err
	}
	if refreshed.RefreshToken == "" {
		refreshed.RefreshToken = tokens.RefreshToken
	}
	sealed, err := s.Seal(tokensJSON(refreshed))
	if err != nil {
		return bearer{}, err
	}
	// 只更新 token 欄位，且僅在該列仍是剛才 refresh 的同一份 bundle 時才
	// 寫入：並行的 Disconnect／Connect 必須生效，不得被這筆過期寫入復活。
	if err := s.updateSettings(ctx, func(st *settings) {
		if st.Tokens == stored.Tokens {
			st.Tokens = sealed
		}
	}); err != nil {
		return bearer{}, err
	}
	return bearer{token: refreshed.AccessToken, sealed: sealed}, nil
}

// tokenExchange performs one token-endpoint form post.
func (s *Service) tokenExchange(ctx context.Context, form url.Values) (Tokens, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Endpoints.Token,
		strings.NewReader(form.Encode()))
	if err != nil {
		return Tokens{}, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := s.HTTP.Do(request)
	if err != nil {
		return Tokens{}, fmt.Errorf("%w：%v", ErrTokenUnreachable, err)
	}
	defer response.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if response.StatusCode != http.StatusOK {
		var wire struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(payload, &wire)
		return Tokens{}, &AuthError{StatusCode: response.StatusCode, Code: wire.Error}
	}
	var wire struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(payload, &wire); err != nil {
		return Tokens{}, err
	}
	if wire.AccessToken == "" {
		return Tokens{}, errors.New("Google 未回傳存取權杖。")
	}
	return Tokens{
		AccessToken:  wire.AccessToken,
		RefreshToken: wire.RefreshToken,
		ExpiresAt:    s.now().Add(time.Duration(wire.ExpiresIn) * time.Second),
	}, nil
}

// do sends one authenticated request. Expired tokens are refreshed by
// bearerToken; on a 401 the token is force-refreshed once and the request is
// retried (the old access token may be revoked while the grant lives). A second
// 401 means Google rejects the grant itself, which is recorded for
// re-authorization instead of looping. The body factory reopens the payload per
// attempt.
func (s *Service) do(ctx context.Context, method, target string, body func() (io.ReadCloser, error),
	contentType string, headers map[string]string) (*http.Response, error) {
	send := func(token string) (*http.Response, error) {
		var reader io.ReadCloser
		if body != nil {
			var err error
			if reader, err = body(); err != nil {
				return nil, err
			}
		}
		request, err := http.NewRequestWithContext(ctx, method, target, reader)
		if err != nil {
			return nil, err
		}
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		request.Header.Set("Authorization", "Bearer "+token)
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		return s.HTTP.Do(request)
	}
	// One retry with a forced refresh covers an access token Google revoked
	// while the grant lives; a second 401 means Google rejects the grant itself.
	var sealed string
	for _, force := range []bool{false, true} {
		credential, err := s.bearerToken(ctx, force)
		if err != nil {
			return nil, err
		}
		sealed = credential.sealed
		response, err := send(credential.token)
		if err != nil {
			return nil, err
		}
		if response.StatusCode != http.StatusUnauthorized {
			return response, nil
		}
		response.Body.Close()
	}
	return nil, s.markDeadGrant(ctx, sealed, &AuthError{StatusCode: http.StatusUnauthorized})
}

// AuthError is one Google authentication rejection: a token-endpoint error or
// an authorization Google keeps refusing. The code is OAuth's own error string
// when the body carries one.
type AuthError struct {
	StatusCode int
	Code       string
}

func (e *AuthError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("Google 授權失敗（HTTP %d：%s）。", e.StatusCode, e.Code)
	}
	return fmt.Sprintf("Google 授權失敗（HTTP %d）。", e.StatusCode)
}

// RequiresReauth reports whether the rejection kills the stored grant: only an
// administrator re-authorization can fix that. Client-configuration errors and
// malformed requests surface without marking, so a fixable setup never destroys
// a healthy grant.
func (e *AuthError) RequiresReauth() bool {
	switch e.Code {
	case "invalid_grant":
		return true
	case "invalid_request", "invalid_client", "unauthorized_client", "deleted_client",
		"unsupported_grant_type", "invalid_scope", "server_error", "temporarily_unavailable":
		return false
	}
	// No recognised code (e.g. an unparseable body): a 400/401 from the token
	// endpoint while refreshing is Google refusing the grant.
	return e.StatusCode == http.StatusBadRequest || e.StatusCode == http.StatusUnauthorized
}

// APIError is one non-2xx Google Drive response. A 404 means a remembered id
// (the backup folder or an uploaded file) no longer exists, which the sync
// recovers from instead of failing every later run against the dead id.
type APIError struct {
	StatusCode int
	Reason     string
}

func (e *APIError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("Google Drive 要求失敗（HTTP %d）：%s。", e.StatusCode, e.Reason)
	}
	return fmt.Sprintf("Google Drive 要求失敗（HTTP %d）。", e.StatusCode)
}

// isRunFatal reports errors that cannot improve for the rest of a run: the
// grant is dead or refused, the connection is gone, or the token endpoint keeps
// failing. Those stop the run once instead of failing every remaining file.
func isRunFatal(err error) bool {
	if errors.Is(err, ErrReauthRequired) || errors.Is(err, ErrNotConnected) ||
		errors.Is(err, ErrTokenUnreachable) {
		return true
	}
	var authErr *AuthError
	if errors.As(err, &authErr) {
		return true
	}
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized
}

// isNotFound reports whether err is a Drive 404 for a remembered id.
func isNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

// apiError keeps Google's own reason text when the body carries one, so the
// admin sees why the request failed, not just the status code.
func apiError(status int, payload []byte) *APIError {
	apiErr := &APIError{StatusCode: status}
	var wire struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(payload, &wire) == nil {
		reason := strings.TrimSpace(wire.Error.Message)
		reason = strings.NewReplacer("\n", " ", "\r", " ").Replace(reason)
		apiErr.Reason = strings.TrimRight(truncate(reason, 200), ".。 ")
	}
	return apiErr
}

// doJSON performs one JSON request against the API surface.
func (s *Service) doJSON(ctx context.Context, method, target string, body any,
	contentType string, out any) error {
	var payload []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = encoded
	}
	response, err := s.do(ctx, method, target, bytesBody(payload), contentType, nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return apiError(response.StatusCode, raw)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func bytesBody(payload []byte) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(string(payload))), nil
	}
}

func tokensJSON(tokens Tokens) string {
	encoded, err := json.Marshal(tokens)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func truncate(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
