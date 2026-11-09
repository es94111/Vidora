package share

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/es94111/vidora/internal/store"
)

// rateEntry is one bucket of the sliding-window limiter.
type rateEntry struct {
	Scope   string
	Maximum int64
	Seconds int64
}

// Access is an authorized viewing grant plus the link it belongs to.
type Access struct {
	Share       *Share
	ViewerEmail string
	ExpiresAt   int64
}

// Grant is the result of redeeming a link: the cookie value to set and the row
// the player needs.
type Grant struct {
	Session     string
	ExpiresAt   int64
	Share       *Share
	ViewerEmail string
}

// Map renders a share row the way Python's dict(row) does, joined columns
// included. The HTTP layer fills its templates from this.
func (s *Share) Map() map[string]any {
	result := make(map[string]any, len(s.Raw))
	for key, value := range s.Raw {
		result[key] = value
	}
	return result
}

// PasswordProtected reports whether the link needs a typed password.
func (s *Share) PasswordProtected() bool { return s.PasswordHash != "" }

// AllowedEmails is the parsed allowlist.
func (s *Share) AllowedEmails() []string { return jsonStrings(s.AllowedEmailsJSON) }

// ShareInfo is what the guest page may learn before it asks for a password or a
// Google account.
type ShareInfo struct {
	PasswordRequired bool
	EmailRequired    bool
	GoogleRequired   bool
	GoogleEmail      string
	GoogleAuthorized bool
}

// Info is vidora.sharing.share_info.
func (s *Service) Info(ctx context.Context, token string, identity map[string]any) (ShareInfo, error) {
	current, err := s.lookup(ctx, token, true)
	if err != nil {
		return ShareInfo{}, err
	}
	recipients := current.AllowedEmails()
	email := ""
	if len(recipients) > 0 {
		email = googleEmail(identity)
	}
	return ShareInfo{
		PasswordRequired: current.PasswordProtected(),
		EmailRequired:    len(recipients) > 0,
		GoogleRequired:   len(recipients) > 0,
		GoogleEmail:      email,
		GoogleAuthorized: email != "" && contains(recipients, email),
	}, nil
}

// OpenView redeems a link and spends one view.
//
// The password, allowlist and capacity checks all run before the grant is
// written, and the write re-reads the row inside its transaction so a settings
// change between the check and the insert cannot hand out a stale grant.
func (s *Service) OpenView(ctx context.Context, token string, payload map[string]any,
	client string, identity map[string]any) (Grant, error) {
	current, err := s.lookup(ctx, token, true)
	if err != nil {
		return Grant{}, err
	}
	recipients := current.AllowedEmails()
	if err := s.accessLimit(ctx, current.ID, client, len(recipients) > 0 || current.PasswordProtected()); err != nil {
		return Grant{}, err
	}
	password := ""
	if raw, present := payload["password"]; present {
		if typed, ok := raw.(string); ok {
			password = typed
		} else if raw != nil {
			return Grant{}, newError(StatusForbidden, "分享密碼不正確。")
		}
	}
	if !PasswordMatches(password, current.PasswordHash) {
		return Grant{}, newError(StatusForbidden, "分享密碼不正確。")
	}
	email := ""
	if len(recipients) > 0 {
		email = googleEmail(identity)
	}
	if len(recipients) > 0 && (email == "" || !contains(recipients, email)) {
		return Grant{}, newError(StatusForbidden, "請使用獲准觀看此分享的 Google 帳號登入。")
	}
	now := s.now()
	session := tokenURLSafe(32)
	var granted Share
	var expires int64
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		entry, found, err := queryOne(ctx, tx, SelectShare+"WHERE s.id = ?", current.ID)
		if err != nil {
			return err
		}
		if !found {
			return errLinkUnavailable
		}
		live := scanShare(entry)
		if err := s.assertActive(ctx, tx, &live, now, true); err != nil {
			return err
		}
		if live.SettingsRevision != current.SettingsRevision {
			return newError(StatusConflict, "分享設定剛剛變更，請重新載入後再驗證。")
		}
		// A view may never outlive the link itself.
		expires = now + ViewTTL
		if live.ExpiresAt != nil && *live.ExpiresAt < expires {
			expires = *live.ExpiresAt
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO share_views(session_hash, share_id, viewer_email, created_at, expires_at) "+
				"VALUES (?, ?, ?, ?, ?)", HashValue(session), live.ID, email, now, expires); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE video_shares SET view_count = view_count + 1, last_view_at = ? WHERE id = ?",
			now, live.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO share_daily_views(share_id, day, views) VALUES (?, ?, 1) "+
				"ON CONFLICT(share_id, day) DO UPDATE SET views = views + 1", live.ID, dayKey(now)); err != nil {
			return err
		}
		// Retain the audit window the owner UI promises, and nothing older.
		// 讀取熱路徑上的 sweep 一律分批（第 7 輪爆炸 #2）：單一巨量 DELETE 會
		// 長時間佔住唯一連線。
		for _, sweep := range []struct {
			table, condition string
			args             []any
		}{
			{"share_views", "created_at < ? AND expires_at <= ?", []any{now - int64(HistoryDays)*86400, now}},
			{"share_daily_views", "day < ?", []any{dayKey(now - int64(HistoryDays-1)*86400)}},
		} {
			for {
				outcome, err := tx.ExecContext(ctx,
					"DELETE FROM "+sweep.table+" WHERE rowid IN (SELECT rowid FROM "+sweep.table+" WHERE "+sweep.condition+" LIMIT 2000)",
					sweep.args...)
				if err != nil {
					return err
				}
				affected, err := outcome.RowsAffected()
				if err != nil {
					return err
				}
				if affected < 2000 {
					break
				}
			}
		}
		granted = live
		return nil
	})
	if err != nil {
		return Grant{}, err
	}
	return Grant{Session: session, ExpiresAt: expires, Share: &granted, ViewerEmail: email}, nil
}

// ShareIsFolder reports whether a link points at a folder, before asking for a
// viewer session.
//
// Capacity is deliberately not spent here: a viewer whose session is already
// open may still read or clear their own memory after the last view was used.
func (s *Service) ShareIsFolder(ctx context.Context, token string) (bool, error) {
	current, err := s.lookup(ctx, token, false)
	if err != nil {
		return false, err
	}
	return current.FolderID != nil, nil
}

// AuthorizedView resolves a viewer session, never spending capacity: a grant
// that was already issued stays usable until it expires.
func (s *Service) AuthorizedView(ctx context.Context, token, session string) (Access, error) {
	if err := s.requireEnabled(); err != nil {
		return Access{}, err
	}
	if !ValidToken(session) {
		return Access{}, errSessionRequired
	}
	now := s.now()
	current, err := s.findShare(ctx, s.store.DB(), token)
	if err != nil {
		return Access{}, err
	}
	if err := s.assertActive(ctx, s.store.DB(), current, now, false); err != nil {
		return Access{}, err
	}
	entry, found, err := queryOne(ctx, s.store.DB(),
		"SELECT viewer_email, expires_at FROM share_views WHERE session_hash = ? AND share_id = ?",
		HashValue(session), current.ID)
	if err != nil {
		return Access{}, err
	}
	if !found || intOf(entry["expires_at"]) <= now {
		return Access{}, errViewInvalid
	}
	viewer := textOf(entry["viewer_email"])
	recipients := current.AllowedEmails()
	if len(recipients) > 0 && !contains(recipients, viewer) {
		return Access{}, newError(StatusForbidden, "目前的 Google 帳號已不在獲准觀看名單。")
	}
	expires := intOf(entry["expires_at"])
	if current.ExpiresAt != nil && *current.ExpiresAt < expires {
		expires = *current.ExpiresAt
	}
	return Access{Share: current, ViewerEmail: viewer, ExpiresAt: expires}, nil
}

// FolderView is what a folder link renders.
func (s *Service) FolderView(ctx context.Context, token, session string) (map[string]any, error) {
	access, err := s.AuthorizedView(ctx, token, session)
	if err != nil {
		return nil, err
	}
	if access.Share.FolderID == nil {
		return nil, newError(StatusNotFound, "找不到這個資料夾分享。")
	}
	videos, err := folderVideos(ctx, s.store.DB(), access.Share)
	if err != nil {
		return nil, err
	}
	summary, err := changeSummary(ctx, s.store.DB(), access.Share.ID)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(videos))
	for _, video := range videos {
		items = append(items, map[string]any{
			"id":               video["id"],
			"title":            video["title"],
			"translated_title": video["translated_title"],
			"duration_ms":      video["duration_ms"],
		})
	}
	title := ""
	if access.Share.Title != nil {
		title = *access.Share.Title
	}
	return map[string]any{
		"title":      title,
		"videos":     items,
		"expires_at": iso(&access.ExpiresAt),
		"changes":    summary,
	}, nil
}

// AuthorizedVideo narrows a folder grant to one of its videos.
func (s *Service) AuthorizedVideo(ctx context.Context, token, session, videoID string) (Access, error) {
	access, err := s.AuthorizedView(ctx, token, session)
	if err != nil {
		return Access{}, err
	}
	if access.Share.FolderID == nil {
		return Access{}, newError(StatusNotFound, "找不到這個資料夾分享。")
	}
	videos, err := folderVideos(ctx, s.store.DB(), access.Share)
	if err != nil {
		return Access{}, err
	}
	for _, video := range videos {
		if textOf(video["id"]) != videoID {
			continue
		}
		merged := access.Share.Map()
		for key, value := range video {
			merged[key] = value
		}
		merged["id"] = access.Share.ID
		merged["video_id"] = videoID
		narrowed := scanShare(merged)
		access.Share = &narrowed
		return access, nil
	}
	return Access{}, newError(StatusGone, "這部影片已不在此分享範圍。")
}

// ChapterViewPayload reads permission, the viewer grant, the selected video and
// its chapters in one snapshot.
func (s *Service) ChapterViewPayload(ctx context.Context, token, session, videoID string) (map[string]any, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	if !ValidToken(session) {
		return nil, errSessionRequired
	}
	now := s.now()
	current, err := s.findShare(ctx, s.store.DB(), token)
	if err != nil {
		return nil, err
	}
	if err := s.assertActive(ctx, s.store.DB(), current, now, false); err != nil {
		return nil, err
	}
	entry, found, err := queryOne(ctx, s.store.DB(),
		"SELECT viewer_email, expires_at FROM share_views WHERE session_hash = ? AND share_id = ?",
		HashValue(session), current.ID)
	if err != nil {
		return nil, err
	}
	if !found || intOf(entry["expires_at"]) <= now {
		return nil, errViewInvalid
	}
	recipients := current.AllowedEmails()
	if len(recipients) > 0 && !contains(recipients, textOf(entry["viewer_email"])) {
		return nil, newError(StatusForbidden, "目前的 Google 帳號已不在獲准觀看名單。")
	}
	selected := videoID
	if current.FolderID != nil {
		videos, err := folderVideos(ctx, s.store.DB(), current)
		if err != nil {
			return nil, err
		}
		member := false
		for _, video := range videos {
			if textOf(video["id"]) == videoID {
				member = true
				break
			}
		}
		if videoID == "" || !member {
			return nil, newError(StatusGone, "這部影片已不在此分享範圍。")
		}
	} else {
		if current.VideoID == nil {
			return nil, newError(StatusGone, "這部影片已不在此分享範圍。")
		}
		if videoID != "" && videoID != *current.VideoID {
			return nil, newError(StatusNotFound, "找不到這部分享影片。")
		}
		selected = *current.VideoID
	}
	if !current.AllowChapters() {
		return map[string]any{"enabled": false}, nil
	}
	owner := current.Owner
	payload, err := s.store.GetChapters(ctx, selected, &owner)
	if err != nil {
		return nil, err
	}
	if payload == nil {
		return nil, newError(StatusGone, "這部影片已不在此分享範圍。")
	}
	payload["enabled"] = true
	return payload, nil
}

// CreateGoogleIdentity signs the allowlisted email into a cookie value, so a
// viewer proves the account once and the link keeps working without Google.
func (s *Service) CreateGoogleIdentity(ctx context.Context, token string, identity map[string]any) (string, error) {
	current, err := s.lookup(ctx, token, true)
	if err != nil {
		return "", err
	}
	email := googleEmail(identity)
	if email == "" || !contains(current.AllowedEmails(), email) {
		return "", newError(StatusForbidden, "這個 Google 帳號未獲准觀看此分享。")
	}
	payload := map[string]any{
		"share_id":       current.ID,
		"email":          email,
		"sub":            fmt.Sprint(identity["sub"]),
		"email_verified": true,
		"exp":            s.now() + ViewTTL,
	}
	encoded, err := encodeIdentity(payload)
	if err != nil {
		return "", err
	}
	return encoded + "." + macValue(secret(), "share-google:v1:"+encoded), nil
}

// ReadGoogleIdentity verifies a stored identity cookie. Anything malformed,
// expired, or issued for another link reads as "no identity".
func (s *Service) ReadGoogleIdentity(ctx context.Context, token, credential string) (map[string]any, error) {
	if credential == "" || len(credential) > 2048 || !identityPattern.MatchString(credential) {
		return nil, nil
	}
	separator := strings.LastIndexByte(credential, '.')
	encoded, signature := credential[:separator], credential[separator+1:]
	if subtle.ConstantTimeCompare([]byte(macValue(secret(), "share-google:v1:"+encoded)), []byte(signature)) != 1 {
		return nil, nil
	}
	payload, ok := decodeIdentity(encoded)
	if !ok {
		return nil, nil
	}
	if expiry, ok := integer(payload["exp"]); !ok || expiry <= s.now() {
		return nil, nil
	}
	if googleEmail(payload) == "" {
		return nil, nil
	}
	current, err := s.lookup(ctx, token, false)
	if err != nil {
		return nil, err
	}
	if textOf(payload["share_id"]) != current.ID {
		return nil, nil
	}
	return payload, nil
}

// googleEmail is the only identity claim this feature trusts: a verified address
// on an account that actually has a subject claim.
func googleEmail(identity map[string]any) string {
	if identity == nil {
		return ""
	}
	verified, _ := identity["email_verified"].(bool)
	if !verified {
		return ""
	}
	subject := textOf(identity["sub"])
	if subject == "" {
		return ""
	}
	email, err := Email(identity["email"])
	if err != nil {
		return ""
	}
	return email
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

// RequestCode is the retired email-code flow. It answers with the same 410 the
// Python version does so old pages get a clear message instead of a 404.
func RequestCode(token string, payload map[string]any, client string) error {
	return newError(StatusGone, "已停止寄送電子郵件驗證碼，請改用 Google 登入驗證。")
}

// accessLimit is vidora.sharing._access_limit: a per-link, per-client budget
// that is stricter once the link is protected by a password or an allowlist.
func (s *Service) accessLimit(ctx context.Context, shareID, client string, protected bool) error {
	identity := macValue(secret(), "client:"+client)
	maximum, seconds := int64(60), int64(60)
	if protected {
		maximum, seconds = 10, 600
	}
	return s.limits(ctx, []rateEntry{
		{Scope: "access:" + shareID + ":" + identity, Maximum: maximum, Seconds: seconds},
		{Scope: "access-total:" + shareID, Maximum: maximum * 30, Seconds: seconds},
	})
}

// limits charges every bucket or none, so a request rejected by one bucket never
// consumes the others' budget. The budget itself is a weighted sliding window:
// the current bucket counts in full and the previous one pro rata to its
// remaining time. That closes the fixed-window edge where a burst right before
// a bucket change plus one right after briefly doubles the allowance (review
// 低風險 #15).
func (s *Service) limits(ctx context.Context, entries []rateEntry) error {
	now := s.now()
	blocked := false
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM share_rate_limits WHERE expires_at <= ?", now); err != nil {
			return err
		}
		keys := make([]string, len(entries))
		expiries := make([]int64, len(entries))
		for index, entry := range entries {
			bucket := now / entry.Seconds
			keys[index] = macValue(secret(), fmt.Sprintf("rate:%s:%d", entry.Scope, bucket))
			// Retain the row one extra window so the previous bucket is still
			// visible to the estimate after the sweep above.
			expiries[index] = (bucket + 2) * entry.Seconds
			used, err := bucketCount(ctx, tx, keys[index])
			if err != nil {
				return err
			}
			previous, err := bucketCount(ctx, tx,
				macValue(secret(), fmt.Sprintf("rate:%s:%d", entry.Scope, bucket-1)))
			if err != nil {
				return err
			}
			elapsed := now - bucket*entry.Seconds
			weighted := float64(previous) * float64(entry.Seconds-elapsed) / float64(entry.Seconds)
			if float64(used)+weighted+1 > float64(entry.Maximum) {
				blocked = true
			}
		}
		if blocked {
			return nil
		}
		for index := range entries {
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO share_rate_limits(key_hash, count, expires_at) VALUES (?, 1, ?) "+
					"ON CONFLICT(key_hash) DO UPDATE SET count = count + 1", keys[index], expiries[index]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if blocked {
		return newError(StatusTooMany, "嘗試次數過多，請稍後再試。")
	}
	return nil
}

// bucketCount reads one rate bucket's counter, 0 when the bucket has no row.
func bucketCount(ctx context.Context, tx *sql.Tx, key string) (int64, error) {
	row, found, err := queryOne(ctx, tx,
		"SELECT count FROM share_rate_limits WHERE key_hash = ?", key)
	if err != nil || !found {
		return 0, err
	}
	return intOf(row["count"]), nil
}

// encodeIdentity renders the identity payload with the compact separators Python
// uses, so a cookie minted by either stack verifies in the other.
func encodeIdentity(payload map[string]any) (string, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(encoded), nil
}

func decodeIdentity(value string) (map[string]any, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		if padded, padErr := base64.URLEncoding.DecodeString(value + "==="); padErr == nil {
			raw = padded
		} else {
			return nil, false
		}
	}
	payload := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, false
	}
	return payload, true
}

// Store exposes the data layer for the wiring layer, so the HTTP package can
// share one migrated store without re-reading migrations.
func (s *Service) Store() *store.Store { return s.store }

// Now is the service clock as epoch seconds.
func (s *Service) Now() int64 { return s.now() }

// identityPattern is the cookie shape vidora.sharing.read_google_identity
// accepts: base64url payload, a dot, and a hex HMAC.
var identityPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[a-f0-9]{64}$`)
