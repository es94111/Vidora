// The guest share surface: everything under /s/{token}/.
//
// A share link is a capability, so the order of the Python route table is the
// contract for branch order, messages, and guest isolation.
// Nothing here trusts a viewer session until share.AuthorizedView has resolved
// one, and every payload re-authorizes before it is written.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
)

// Messages kept byte-identical to vidora/share_routes.py.
const (
	messageShareLinkMissing   = "找不到這個分享連結。"
	messageShareActionMissing = "找不到這個分享操作。"
	messageShareUnreadable    = "無法讀取影片分享，請稍後再試。"
	messageShareFormat        = "分享驗證格式不正確。"
	messageSharePickVideo     = "請先選取分享影片。"
	messageShareGone          = "這個分享連結已無法使用。"
	messageShareSourceChanged = "影片來源已變更，請向分享者索取新連結。"
	messageSharePlayerStale   = "影片來源已變更，請重新載入播放器。"
	messageShareCaptionsOff   = "這個分享連結未開放字幕。"
	messageShareNoVideo       = "找不到分享影片。"
	messageShareBadPosition   = "觀看位置格式不正確。"
	messageSharePastEnd       = "觀看位置超出影片長度。"
)

// sharePostBodyLimit is _body(limit=4096) for every share POST.
const sharePostBodyLimit int64 = 4096

// errShareUnavailable stands in for the AttributeError Python raises when a
// service is missing: the handler answers the share route's generic 500.
var errShareUnavailable = errors.New("分享服務尚未就緒")

// errShareMalformed is the (ValueError, TypeError) answer.
var errShareMalformed = share.NewError(http.StatusBadRequest, messageShareFormat)

var (
	// sharePagePattern is /s/(TOKEN)(?:/(.*))?. The capture presence separates
	// a request for the link itself from a request for one of its actions.
	sharePagePattern = regexp.MustCompile(`^/s/(` + share.TokenPattern + `)(?:/(.*))?$`)
	// shareLoginPattern marks the one page allowed to load the challenge.
	shareLoginPattern      = regexp.MustCompile(`^/s/` + share.TokenPattern + `/login/?$`)
	shareViewerPagePattern = regexp.MustCompile(`^/s/` + share.TokenPattern + `/$`)
	shareWatchPattern      = regexp.MustCompile(`^videos/([A-Za-z0-9-]+)/watch$`)
	// shareNestedPattern is one video inside a link, with the same
	// sub-resources the frozen dispatch chain answers.
	shareNestedPattern = regexp.MustCompile(`^videos/([A-Za-z0-9-]+)(?:/(media|playback(?:/[0-9a-f]{64}\.mp4)?|background|` +
		`status|progress|ai|ai/stop|storyboards(?:/[0-9a-f]{64}\.jpg)?|captions/(?:original|translated|bilingual)\.vtt))?$`)
	sharePlaybackPattern = regexp.MustCompile(`^playback/([0-9a-f]{64})\.mp4$`)
	shareBoardsPattern   = regexp.MustCompile(`^storyboards(?:/([0-9a-f]{64})\.jpg)?$`)
	shareCaptionMode     = regexp.MustCompile(`^captions/(original|translated|bilingual)\.vtt$`)
)

// shareHeaders writes the guest policy ShareRoutes.end_headers adds. The
// middleware runs before any handler, so a handler that sets its own
// Cache-Control still wins.
func (s *Server) shareHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		if header.Get("Cache-Control") == "" {
			header.Set("Cache-Control", "no-store")
		}
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Cross-Origin-Resource-Policy", "same-origin")
		loginPage := shareLoginPattern.MatchString(r.URL.Path)
		challenge := ""
		if loginPage {
			challenge = " https://challenges.cloudflare.com"
		}
		imageSources := "'self'"
		if r.Method == http.MethodGet && shareViewerPagePattern.MatchString(r.URL.Path) {
			// Ask AI renders JPEG data URLs captured from the viewer's video canvas.
			imageSources += " data:"
		}
		// Direct (presigned) playback redirects the guest's video element
		// to the object-store origin: media-src must allow it or the
		// browser blocks the redirected video, and connect-src must
		// allow the player's preconnect to it. Without a presign-capable
		// backend the policy is unchanged.
		streamOrigin := ""
		if origin := s.streamOriginOf(); origin != "" {
			streamOrigin = " " + origin
		}
		policy := "default-src 'none'; script-src 'self'" + challenge + "; style-src 'self'; " +
			"img-src " + imageSources + "; media-src 'self' blob:" + streamOrigin + "; connect-src 'self'" + streamOrigin + challenge + "; " +
			"form-action 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'"
		if loginPage {
			policy += "; frame-src" + challenge
		}
		header.Set("Content-Security-Policy", policy)
		next.ServeHTTP(w, r)
	})
}

// publicShare dispatches /s/*.
func (s *Server) publicShare(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	match := sharePagePattern.FindStringSubmatchIndex(path)
	if match == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": messageShareLinkMissing})
		return
	}
	token := path[match[2]:match[3]]
	action := ""
	if match[4] >= 0 {
		action = path[match[4]:match[5]]
	} else {
		// No action segment at all: normalise the link to its page URL.
		if r.Method == http.MethodGet {
			redirect(w, "/s/"+token+"/")
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"error": messageShareActionMissing})
		return
	}
	if r.Method == http.MethodGet && action == "" {
		if s.frontend.usesVue(pageShare) {
			// Read the requirements alongside the player bundle. The client
			// still requests a viewing grant only after processing this read.
			w.Header().Add("Link", `<./info>; rel=preload; as=fetch; crossorigin=anonymous`)
		}
		s.servePage(w, r, pageShare)
		return
	}
	if err := s.dispatchShare(w, r, token, action); err != nil {
		s.shareFailure(w, err)
	}
}

// dispatchShare walks the share actions in the same order as _public_share, so
// the first matching branch is the one that answers.
func (s *Server) dispatchShare(w http.ResponseWriter, r *http.Request, token, action string) error {
	method := r.Method
	if method == http.MethodGet && (action == "login" || action == "login/") {
		return s.shareLogin(w, r, token, action)
	}
	if method == http.MethodGet && action == "info" {
		return s.shareInfo(w, r, token)
	}
	if method == http.MethodGet && action == "viewer" {
		return s.shareViewer(w, r)
	}
	if method == http.MethodPost {
		switch action {
		case "google":
			return s.shareGoogleStart(w, r, token)
		case "code":
			return s.shareCode(w, r, token)
		case "open":
			return s.shareOpen(w, r, token)
		case "watch":
			return s.shareWatch(w, r, token, "")
		}
		if match := shareWatchPattern.FindStringSubmatch(action); match != nil {
			return s.shareWatch(w, r, token, match[1])
		}
	}
	if (method == http.MethodGet || method == http.MethodPost) && action == "progress" {
		return s.shareProgress(w, r, token, "", method)
	}
	if method == http.MethodGet && action == "status" {
		return s.shareStatus(w, r, token)
	}
	if method == http.MethodGet && action == "view" {
		return s.shareView(w, r, token)
	}
	if method == http.MethodGet && action == "videos" {
		return s.shareFolder(w, r, token)
	}
	if (method == http.MethodGet || method == http.MethodDelete) && action == "ai" {
		return s.shareHistory(w, r, token, "", method)
	}
	if method == http.MethodPost && action == "ai" {
		return s.shareAsk(w, r, token, "")
	}
	if method == http.MethodPost && action == "ai/stop" {
		return s.shareAskStop(w, r, token, "")
	}
	if (method == http.MethodGet || method == http.MethodHead) && action == "background" {
		return s.shareAudioBackground(w, r, token, "")
	}
	if match := shareNestedPattern.FindStringSubmatch(action); match != nil {
		videoID, resource := match[1], match[2]
		if (method == http.MethodGet || method == http.MethodHead) && resource == "background" {
			return s.shareAudioBackground(w, r, token, videoID)
		}
		if method == http.MethodGet && resource == "storyboards" {
			return s.shareStoryboards(w, r, token, videoID, "")
		}
		if method == http.MethodGet && strings.HasPrefix(resource, "storyboards/") {
			name := strings.TrimSuffix(strings.TrimPrefix(resource, "storyboards/"), ".jpg")
			return s.shareStoryboards(w, r, token, videoID, name)
		}
		if (method == http.MethodGet || method == http.MethodPost) && resource == "progress" {
			return s.shareProgress(w, r, token, videoID, method)
		}
		if (method == http.MethodGet || method == http.MethodDelete) && resource == "ai" {
			return s.shareHistory(w, r, token, videoID, method)
		}
		if method == http.MethodPost && resource == "ai" {
			return s.shareAsk(w, r, token, videoID)
		}
		if method == http.MethodPost && resource == "ai/stop" {
			return s.shareAskStop(w, r, token, videoID)
		}
		if method == http.MethodGet {
			switch {
			case resource == "":
				return s.shareVideo(w, r, token, videoID)
			case resource == "media":
				return s.shareMedia(w, r, token, videoID, "")
			case resource == "playback":
				return s.sharePlayback(w, r, token, videoID)
			case strings.HasPrefix(resource, "playback/"):
				name := strings.TrimSuffix(strings.TrimPrefix(resource, "playback/"), ".mp4")
				return s.shareMedia(w, r, token, videoID, name)
			case resource == "status":
				return s.shareVideoStatus(w, r, token, videoID)
			}
			if mode := shareCaptionMode.FindStringSubmatch(resource); mode != nil {
				return s.shareCaptions(w, r, token, videoID, mode[1])
			}
		}
	}
	if method == http.MethodGet && action == "playback" {
		return s.sharePlayback(w, r, token, "")
	}
	if method == http.MethodGet {
		if match := sharePlaybackPattern.FindStringSubmatch(action); match != nil {
			return s.shareMedia(w, r, token, "", match[1])
		}
		if match := shareBoardsPattern.FindStringSubmatch(action); match != nil {
			return s.shareStoryboards(w, r, token, "", match[1])
		}
		if action == "media" {
			return s.shareMedia(w, r, token, "", "")
		}
		if mode := shareCaptionMode.FindStringSubmatch(action); mode != nil {
			return s.shareCaptions(w, r, token, "", mode[1])
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": messageShareActionMissing})
	return nil
}

// shareLogin renders the Google challenge page, or sends a link that no longer
// needs it back to the player.
func (s *Server) shareLogin(w http.ResponseWriter, r *http.Request, token, action string) error {
	if s.shares == nil {
		return errShareUnavailable
	}
	info, err := s.shares.Info(r.Context(), token, nil)
	if err != nil {
		return err
	}
	if !info.GoogleRequired {
		redirect(w, "/s/"+token+"/")
		return nil
	}
	if action == "login/" {
		redirect(w, "/s/"+token+"/login")
		return nil
	}
	requestDeviceHints(w)
	if s.frontend.usesVue(pageShareLogin) {
		w.Header().Add("Link", loginConfigPreload)
	}
	s.servePage(w, r, pageShareLogin)
	return nil
}

// shareInfo reports what the guest page must ask for before it can play.
func (s *Server) shareInfo(w http.ResponseWriter, r *http.Request, token string) error {
	if s.shares == nil {
		return errShareUnavailable
	}
	info, err := s.shares.Info(r.Context(), token, s.shareGoogleIdentity(r, token))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"password_required": info.PasswordRequired,
		"email_required":    info.EmailRequired,
		"google_required":   info.GoogleRequired,
		"google_email":      info.GoogleEmail,
		"google_authorized": info.GoogleAuthorized,
	})
	return nil
}

// shareViewer tells the guest page whether its own Vidora cookie is signed in.
func (s *Server) shareViewer(w http.ResponseWriter, r *http.Request) error {
	email := ""
	if s.authEnabled() {
		session, err := s.sessionOf(r)
		if err != nil {
			return err
		}
		if session != nil {
			email = session.Email
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": email != "", "email": email})
	return nil
}

// shareGoogleStart begins the allowlisted-account verification.
func (s *Server) shareGoogleStart(w http.ResponseWriter, r *http.Request, token string) error {
	if s.shares == nil || s.signIn == nil || s.states == nil {
		return errShareUnavailable
	}
	payload, err := shareBody(r, sharePostBodyLimit)
	if err != nil {
		return err
	}
	info, err := s.shares.Info(r.Context(), token, nil)
	if err != nil {
		return err
	}
	if !info.GoogleRequired {
		return share.NewError(http.StatusBadRequest, "這個分享連結不需要 Google 驗證。")
	}
	if !s.admitLogin(w, r, "start") {
		return nil
	}
	config, err := auth.TurnstileConfigFromEnv(auth.Load())
	if err != nil {
		return share.NewError(http.StatusServiceUnavailable, "登入驗證設定不完整，請聯絡管理員。")
	}
	if config.Enabled {
		config.Action = auth.ShareLoginAction
		response, _ := payload["cf-turnstile-response"].(string)
		if err := s.verifyLoginChallenge(r, config, response); err != nil {
			return share.NewError(http.StatusForbidden, err.Error())
		}
	}
	state, err := s.states.NewState(token)
	if err != nil {
		return err
	}
	setCookie(w, auth.StateCookieName, state, int(auth.OAuthStateTTL.Seconds()), s.secureAuthCookie(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"authorization_url": s.signIn.AuthorizationURL(state, true),
	})
	return nil
}

// shareCode is the retired email-code flow: it only ever answers the 410 that
// tells an old page to use Google instead.
func (s *Server) shareCode(w http.ResponseWriter, r *http.Request, token string) error {
	if _, err := shareBody(r, sharePostBodyLimit); err != nil {
		return err
	}
	if err := share.RequestCode(token, nil, canonicalPeer(peerAddress(r))); err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]any{})
	return nil
}

// shareOpen redeems the link, issues the viewer cookie and returns the player
// payload in one round trip.
func (s *Server) shareOpen(w http.ResponseWriter, r *http.Request, token string) error {
	if s.shares == nil {
		return errShareUnavailable
	}
	payload, err := shareBody(r, sharePostBodyLimit)
	if err != nil {
		return err
	}
	// per-client 嘗試預算的客戶端識別必須取自受信任代理解析的 ClientIP
	// （與登入限流同一把鍵）：直連都被傳輸層拒收，拿對端位址當鍵會讓
	// 全體觀看者共用同一個額度桶。
	_, loginIP, _, _ := RequestInfo(r)
	client := loginIP
	if client == "" {
		client = canonicalPeer(peerAddress(r))
	}
	grant, err := s.shares.OpenView(r.Context(), token, payload,
		client, s.shareGoogleIdentity(r, token))
	if err != nil {
		return err
	}
	var body map[string]any
	if grant.Share.FolderID != nil {
		folder, err := s.shares.FolderView(r.Context(), token, grant.Session)
		if err != nil {
			return err
		}
		access := share.Access{Share: grant.Share, ViewerEmail: grant.ViewerEmail, ExpiresAt: grant.ExpiresAt}
		aiPayload, err := s.shareAIPayload(r.Context(), r, grant.Share, access)
		if err != nil {
			return err
		}
		folder["ai"] = aiPayload
		if err := s.attachFolderProgress(r, grant.Share.ID, folder); err != nil {
			return err
		}
		body = map[string]any{"folder": folder}
	} else {
		access := share.Access{Share: grant.Share, ViewerEmail: grant.ViewerEmail, ExpiresAt: grant.ExpiresAt}
		view, err := s.shareViewPayload(r, token, access, grant.Session)
		if err != nil {
			return err
		}
		body = map[string]any{"view": view}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(encoded)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Add("Set-Cookie", s.shareViewCookie(r, token, grant.Session, grant.ExpiresAt))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(encoded)
	return nil
}

// shareStatus reports the remaining viewing grant.
func (s *Server) shareStatus(w http.ResponseWriter, r *http.Request, token string) error {
	access, err := s.sharedAccess(r, token, "")
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"active": true, "expires_at": shareISO(access.ExpiresAt)})
	return nil
}

// shareVideoStatus is the same answer for one video of a folder link.
func (s *Server) shareVideoStatus(w http.ResponseWriter, r *http.Request, token, videoID string) error {
	access, err := s.sharedAccess(r, token, videoID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"active": true, "expires_at": shareISO(access.ExpiresAt)})
	return nil
}

// shareView renders the player payload for a single-video link.
func (s *Server) shareView(w http.ResponseWriter, r *http.Request, token string) error {
	access, err := s.sharedAccess(r, token, "")
	if err != nil {
		return err
	}
	if access.Share.FolderID != nil {
		return share.NewError(http.StatusNotFound, messageSharePickVideo)
	}
	session := cookieValue(r, share.ViewCookie)
	view, err := s.shareViewPayload(r, token, access, session)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"view": view})
	return nil
}

// shareVideo renders the player payload for one video of a folder link.
func (s *Server) shareVideo(w http.ResponseWriter, r *http.Request, token, videoID string) error {
	access, err := s.sharedAccess(r, token, videoID)
	if err != nil {
		return err
	}
	session := cookieValue(r, share.ViewCookie)
	view, err := s.shareViewPayload(r, token, access, session)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"view": view})
	return nil
}

// shareFolder renders the video list of a folder link.
func (s *Server) shareFolder(w http.ResponseWriter, r *http.Request, token string) error {
	if s.shares == nil {
		return errShareUnavailable
	}
	folder, err := s.shares.FolderView(r.Context(), token, cookieValue(r, share.ViewCookie))
	if err != nil {
		return err
	}
	access, err := s.sharedAccess(r, token, "")
	if err != nil {
		return err
	}
	if err := s.attachFolderProgress(r, access.Share.ID, folder); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"folder": folder})
	return nil
}

// shareViewerEmail is the Vidora account behind the request, if any: saved
// playback positions belong to that account exactly like the resume point.
func (s *Server) shareViewerEmail(r *http.Request) (string, error) {
	if !s.authEnabled() {
		return "", nil
	}
	session, err := s.sessionOf(r)
	if err != nil {
		return "", err
	}
	if session == nil {
		return "", nil
	}
	return session.Email, nil
}

// shareSavedPosition is the resume position this viewer already saved for one
// shared video: the lists mark finished playback from the same record.
func (s *Server) shareSavedPosition(r *http.Request, shareID, videoID string) (any, error) {
	if s.store == nil || shareID == "" || videoID == "" {
		return nil, nil
	}
	email, err := s.shareViewerEmail(r)
	if err != nil || email == "" {
		return nil, err
	}
	position, err := s.store.HistoryProgress(r.Context(), email, shareID, videoID)
	if err != nil || position == nil {
		return nil, err
	}
	return *position, nil
}

// attachFolderProgress adds the saved resume position of the signed-in viewer
// to every listed video, so the folder list can show which ones are finished.
func (s *Server) attachFolderProgress(r *http.Request, shareID string, folder map[string]any) error {
	if s.store == nil || shareID == "" {
		return nil
	}
	email, err := s.shareViewerEmail(r)
	if err != nil || email == "" {
		return err
	}
	videos, ok := folder["videos"].([]map[string]any)
	if !ok || len(videos) == 0 {
		return nil
	}
	positions, err := s.store.ShareHistoryProgress(r.Context(), email, shareID)
	if err != nil {
		return err
	}
	for _, video := range videos {
		if position, found := positions[textOf(video["id"])]; found {
			video["position_ms"] = position
		}
	}
	return nil
}

// shareViewPayload is _share_view_payload. The share prefix keeps every URL
// inside the link, and the grant is re-checked before the payload is built.
func (s *Server) shareViewPayload(r *http.Request, token string, access share.Access, session string) (map[string]any, error) {
	if s.shares == nil {
		return nil, errShareUnavailable
	}
	current := access.Share
	captionData, err := s.shareCaptionPayload(r.Context(), current)
	if err != nil {
		return nil, err
	}
	videoID := pointerTextValue(current.VideoID)
	prefix := "/s/" + token + "/"
	if current.FolderID != nil {
		prefix += "videos/" + videoID + "/"
	}
	tracks := []any{}
	if segments, ok := captionData["segments"].([]any); ok && len(segments) > 0 {
		for _, track := range []struct {
			mode     string
			label    string
			language string
		}{
			{"original", "原文", "und"},
			{"translated", "繁體中文", "zh-Hant"},
			{"bilingual", "雙語", "zh-Hant"},
		} {
			tracks = append(tracks, map[string]any{
				"label":    track.label,
				"language": track.language,
				"url":      prefix + "captions/" + track.mode + ".vtt",
				"default":  track.mode == "bilingual",
			})
		}
	}
	if current.FolderID != nil {
		if _, err := s.shares.AuthorizedVideo(r.Context(), token, session, videoID); err != nil {
			return nil, err
		}
	} else if _, err := s.shares.AuthorizedView(r.Context(), token, session); err != nil {
		return nil, err
	}
	video, err := s.sharePlaybackVideo(r.Context(), current)
	if err != nil {
		return nil, err
	}
	chapters, err := s.shares.ChapterViewPayload(r.Context(), token, session, videoID)
	if err != nil {
		return nil, err
	}
	aiPayload, err := s.shareAIPayload(r.Context(), r, current, access)
	if err != nil {
		return nil, err
	}
	savedPosition, err := s.shareSavedPosition(r, current.ID, videoID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"id":               videoID,
		"title":            pointerTextAny(current.Title),
		"translated_title": pointerTextAny(current.TranslatedTitle),
		"duration_ms":      pointerIntAny(current.DurationMS),
		"position_ms":      savedPosition,
		"media_url":        prefix + "media",
		"caption_tracks":   tracks,
		"playback":         s.playbackPayload(video, prefix, true),
		"captions":         captionData,
		"chapters":         chapters,
		"ai":               aiPayload,
		"expires_at":       shareISO(access.ExpiresAt),
	}, nil
}

// shareCaptionPayload is _share_caption_payload. Layouts are not stored in Go
// yet, so the guest always receives layout: null.
func (s *Server) shareCaptionPayload(ctx context.Context, current *share.Share) (map[string]any, error) {
	if s.store == nil {
		return nil, errShareUnavailable
	}
	videoID := pointerTextValue(current.VideoID)
	owner := current.Owner
	video, err := s.store.GetVideo(ctx, videoID, &owner)
	if errors.Is(err, store.ErrNotFound) || (err == nil && video == nil) {
		return nil, share.NewError(http.StatusGone, messageShareGone)
	}
	if err != nil {
		return nil, err
	}
	segments, err := s.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		return nil, err
	}
	cues, err := s.store.ListTranslationCues(ctx, videoID, &owner)
	if err != nil {
		return nil, err
	}
	// The guest player pages one sentence per cue (一句一段); legacy paragraph
	// cues are cut on the way out instead of flooding the viewer's picture.
	transcriptOnly := len(cues) == 0 && captions.IsOwnTrack(segments)
	segments, cues = captions.PlaybackSplit(segments, cues, captions.BudgetFromSettings(settingsOf(video)))
	if transcriptOnly {
		cues = nil // its lines are cut to size already; cues would join them to sentences again
	}
	chineseOnly := captions.ChineseTalk(segments)
	settings, _ := video["settings"].(map[string]any)
	style := store.CleanCaptionStyle(settings)
	defaults := make(map[string]any, len(captions.StyleSchema)+3)
	for _, field := range captions.StyleSchema {
		defaults[field.Key] = style[field.Key]
	}
	defaults["caption_format"] = "vtt"
	if textOf(settings["caption_format"]) == "ass" {
		defaults["caption_format"] = "ass"
	}
	switch mode := textOf(settings["caption_mode"]); mode {
	case "auto", "original", "translated", "bilingual", "none":
		defaults["caption_mode"] = mode
	default:
		defaults["caption_mode"] = "bilingual"
	}
	if override := textOf(settings["caption_language_override"]); override == "original" ||
		override == "translated" || override == "bilingual" {
		defaults["caption_language_override"] = override
	} else {
		defaults["caption_language_override"] = nil
	}
	playback, _ := captions.PlaybackTranslations(segments, cues, captions.BudgetFromSettings(settings))
	sourceRows, _ := captions.PlaybackSources(segments, playback...)
	projected := make([]any, 0, len(sourceRows))
	for _, segment := range sourceRows {
		projected = append(projected, map[string]any{
			"id":              segment["id"],
			"ordinal":         segment["ordinal"],
			"start_ms":        segment["start_ms"],
			"end_ms":          segment["end_ms"],
			"source_text":     segment["source_text"],
			"translated_text": segment["translated_text"],
		})
	}
	translations := make([]any, 0, len(cues))
	for _, cue := range playback {
		translation := map[string]any{
			"id":       cue["id"],
			"ordinal":  cue["ordinal"],
			"start_ms": cue["start_ms"],
			"end_ms":   cue["end_ms"],
			"text":     cue["text"],
		}
		if source, ok := cue["source_text"]; ok {
			translation["source_text"] = source
		}
		translations = append(translations, translation)
	}
	videoKey := textOf(video["id"])
	return map[string]any{
		"enabled":          true,
		"id":               videoKey,
		"revision":         numberOf(video["current_subtitle_revision"]),
		"preference_scope": map[string]any{"share_id": current.ID, "video_id": videoKey},
		"schema":           captions.StyleSchemaPayload(),
		"duration_ms":      numberOf(video["duration_ms"]),
		"settings":         defaults,
		"segments":         projected,
		"translation_cues": translations,
		"chinese_only":     chineseOnly,
		"layout":           nil,
	}, nil
}

// shareCaptions exports one caption track as WebVTT.
func (s *Server) shareCaptions(w http.ResponseWriter, r *http.Request, token, videoID, mode string) error {
	access, err := s.sharedAccess(r, token, videoID)
	if err != nil {
		return err
	}
	current := access.Share
	if current.FolderID != nil && videoID == "" {
		return share.NewError(http.StatusNotFound, messageSharePickVideo)
	}
	if s.store == nil {
		return errShareUnavailable
	}
	owner := current.Owner
	selected := pointerTextValue(current.VideoID)
	video, err := s.store.GetVideo(r.Context(), selected, &owner)
	if errors.Is(err, store.ErrNotFound) || (err == nil && video == nil) {
		return share.NewError(http.StatusGone, messageShareGone)
	}
	if err != nil {
		return err
	}
	segments, err := s.store.ListSegments(r.Context(), selected, &owner)
	if err != nil {
		return err
	}
	cues, err := s.store.ListTranslationCues(r.Context(), selected, &owner)
	if err != nil {
		return err
	}
	// Guest caption tracks show one sentence per cue (一句一段) just like the
	// owner's downloads, so a shared video never floods the viewer's picture.
	body := captions.ExportTrack(segments, "vtt", mode, cues, settingsOf(video))
	// A revocation that lands mid-render must still stop the download.
	if _, err := s.sharedAccess(r, token, videoID); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
	return nil
}

// sharePlayback reports the derived MP4 status under the guest prefix.
func (s *Server) sharePlayback(w http.ResponseWriter, r *http.Request, token, videoID string) error {
	access, err := s.sharedAccess(r, token, videoID)
	if err != nil {
		return err
	}
	current := access.Share
	if current.FolderID != nil && videoID == "" {
		return share.NewError(http.StatusNotFound, messageSharePickVideo)
	}
	prefix := "/s/" + token + "/"
	if videoID != "" {
		prefix += "videos/" + videoID + "/"
	}
	video, err := s.sharePlaybackVideo(r.Context(), current)
	if err != nil {
		return err
	}
	payload := s.playbackPayload(video, prefix, true)
	if _, err := s.sharedAccess(r, token, videoID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"playback": payload})
	return nil
}

// shareMedia streams the stored original or the derived MP4. sourceID is empty
// for the original.
func (s *Server) shareMedia(w http.ResponseWriter, r *http.Request, token, videoID, sourceID string) error {
	access, err := s.sharedAccess(r, token, videoID)
	if err != nil {
		return err
	}
	current := access.Share
	if current.FolderID != nil && videoID == "" {
		return share.NewError(http.StatusNotFound, messageSharePickVideo)
	}
	session := cookieValue(r, share.ViewCookie)
	allowed := func() bool {
		_, err := s.shareAccess(context.Background(), token, videoID, session)
		return err == nil
	}
	if sourceID != "" {
		return s.streamSharePlaybackCopy(w, r, current, sourceID, allowed)
	}
	storage := s.mediaStorage()
	if storage == nil {
		return errShareUnavailable
	}
	mimeType := pointerTextValue(current.MediaType)
	if mimeType == "" {
		mimeType = "video/mp4"
	}
	if !strings.HasPrefix(mimeType, "video/") && !audioMediaTypeForShare(mimeType, pointerTextValue(current.MediaKey)) {
		mimeType = "application/octet-stream"
	}
	// The share grant was verified above (sharedAccess), so the same
	// presigned direct path as the owner's media route may answer: the
	// URL is short-lived and is only minted for a request that already
	// holds a valid share session. Proxy streaming stays as the fallback.
	if s.redirectToPresigned(w, r, storage, pointerTextValue(current.MediaKey)) {
		return nil
	}
	media.ServeObject(w, r, storage, media.ServeOptions{
		Key:          pointerTextValue(current.MediaKey),
		MimeType:     mimeType,
		CacheControl: "no-store",
		Allowed:      allowed,
		ErrorWriter:  shareStreamError,
	})
	return nil
}

// streamSharePlaybackCopy is _serve_webm: the derived file, re-authorized both
// on the share grant and on the video still being the one the link was made
// for.
func (s *Server) streamSharePlaybackCopy(w http.ResponseWriter, r *http.Request, current *share.Share, sourceID string, allowed func() bool) error {
	video, err := s.sharePlaybackVideo(r.Context(), current)
	if err != nil {
		return err
	}
	if s.playback == nil {
		return errShareUnavailable
	}
	status := s.playback.Describe(textOf(video["media_key"]), sourceVersion(video), true)
	if status.SourceID != sourceID {
		return share.NewError(http.StatusConflict, messageSharePlayerStale)
	}
	if status.State != "ready" {
		if status.State == "failed" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"playback": derivedStatusPayload(status)})
			return nil
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"playback": derivedStatusPayload(status)})
		return nil
	}
	// The share grant was verified above, so a copy mirrored to an
	// object-storage backend takes the same presigned direct path as the
	// owner's playback route; when the redirect does not answer, the
	// proxy serves the local file, or the mirror object itself when the
	// local copy was evicted.
	if key, ok := s.playback.PublishedKey(sourceID, status.MimeType); ok {
		if s.redirectToPresigned(w, r, s.mediaStorage(), key) {
			return nil
		}
	}
	source := s.mediaStillCurrent(video)
	target, targetKey := s.playbackCopyTarget(sourceID)
	media.ServeObject(w, r, target, media.ServeOptions{
		Key:          targetKey,
		MimeType:     status.MimeType,
		CacheControl: "no-store",
		Allowed:      func() bool { return source() && allowed() },
		ErrorWriter:  shareStreamError,
	})
	return nil
}

// shareStoryboards describes or streams the hover-preview sprite sheet.
func (s *Server) shareStoryboards(w http.ResponseWriter, r *http.Request, token, videoID, sourceID string) error {
	access, err := s.sharedAccess(r, token, videoID)
	if err != nil {
		return err
	}
	current := access.Share
	if current.FolderID != nil && videoID == "" {
		return share.NewError(http.StatusNotFound, messageSharePickVideo)
	}
	session := cookieValue(r, share.ViewCookie)
	allowed := func() bool {
		_, err := s.shareAccess(context.Background(), token, videoID, session)
		return err == nil
	}
	prefix := "/s/" + token + "/"
	if videoID != "" {
		prefix += "videos/" + videoID + "/"
	}
	video, err := s.sharePlaybackVideo(r.Context(), current)
	if err != nil {
		return err
	}
	if sourceID == "" {
		writeJSON(w, http.StatusOK, map[string]any{"storyboard": s.storyboardPayload(video, prefix, true)})
		return nil
	}
	if s.storyboards == nil {
		return errShareUnavailable
	}
	duration := float64(numberOf(video["duration_ms"])) / 1000
	status := s.storyboards.Describe(textOf(video["media_key"]), sourceVersion(video), duration, true)
	if status.SourceID != sourceID {
		return share.NewError(http.StatusConflict, messageSharePlayerStale)
	}
	if status.State != "ready" {
		writeJSON(w, http.StatusAccepted, map[string]any{"storyboard": s.storyboardPayload(video, prefix, true)})
		return nil
	}
	media.ServeObject(w, r, &media.LocalStorage{Root: s.storyboards.Root()}, media.ServeOptions{
		Key:          sourceID + media.StoryboardExtension,
		MimeType:     media.StoryboardMimeType,
		CacheControl: "no-store",
		Allowed:      allowed,
		ErrorWriter:  shareStreamError,
	})
	return nil
}

// shareWatch records a playback event for a guest, re-authorizing the grant on
// every event. The record belongs to whoever actually watches: the grant's
// verified e-mail, else the signed-in visitor, else the anonymous pool — never
// the content owner.
func (s *Server) shareWatch(w http.ResponseWriter, r *http.Request, token, videoID string) error {
	if !isJSONRequest(r) {
		return share.NewError(http.StatusUnsupportedMediaType, "觀看事件只接受 application/json。")
	}
	payload, err := shareBody(r, sharePostBodyLimit)
	if err != nil {
		return err
	}
	if s.activity == nil {
		return admin.New(http.StatusServiceUnavailable, "觀看紀錄服務尚未就緒。")
	}
	viewer, err := s.signedInViewer(r)
	if err != nil {
		return err
	}
	result, err := s.activity.RecordShareWatch(r.Context(), token,
		cookieValue(r, share.ViewCookie), viewer, payload, videoID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}

// shareProgress reads or writes the resume position of the signed-in viewer.
func (s *Server) shareProgress(w http.ResponseWriter, r *http.Request, token, videoID, method string) error {
	access, err := s.sharedAccess(r, token, videoID)
	if err != nil {
		return err
	}
	current := access.Share
	if current.FolderID != nil && videoID == "" {
		return share.NewError(http.StatusNotFound, messageSharePickVideo)
	}
	if current.VideoID == nil || *current.VideoID == "" {
		return share.NewError(http.StatusNotFound, messageShareNoVideo)
	}
	selected := *current.VideoID
	email := ""
	if s.authEnabled() {
		session, err := s.sessionOf(r)
		if err != nil {
			return err
		}
		if session != nil {
			email = session.Email
		}
	}
	if method == http.MethodGet {
		value := any(nil)
		if email != "" && s.store != nil {
			position, err := s.store.HistoryProgress(r.Context(), email, current.ID, selected)
			if err != nil {
				return err
			}
			if position != nil {
				value = *position
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"position_ms": value})
		return nil
	}
	payload, err := shareBody(r, sharePostBodyLimit)
	if err != nil {
		return err
	}
	position, ok := integerValue(payload["position_ms"])
	if !ok || position < 0 {
		return share.NewError(http.StatusBadRequest, messageShareBadPosition)
	}
	duration := int64(0)
	if current.DurationMS != nil && *current.DurationMS > 0 {
		duration = *current.DurationMS
	}
	if duration > 0 {
		if position > duration+2000 {
			return share.NewError(http.StatusBadRequest, messageSharePastEnd)
		}
		if position > duration {
			position = duration
		}
	}
	saved := false
	if email != "" && s.store != nil {
		saved, err = s.store.SaveHistory(r.Context(), email, current.ID, selected, position)
		if err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": saved})
	return nil
}

// shareGoogleIdentity prefers the signed identity cookie the link issued, then
// falls back to a Vidora session, so an allowlisted member verifies once.
func (s *Server) shareGoogleIdentity(r *http.Request, token string) map[string]any {
	if s.shares != nil {
		identity, err := s.shares.ReadGoogleIdentity(r.Context(), token, cookieValue(r, share.GoogleCookie))
		if err == nil && identity != nil {
			return identity
		}
	}
	session, err := s.sessionOf(r)
	if err != nil || session == nil {
		return nil
	}
	return map[string]any{
		"email":          session.Email,
		"sub":            session.Subject,
		"email_verified": true,
	}
}

// shareAccess resolves a viewer grant for one video of a link.
func (s *Server) shareAccess(ctx context.Context, token, videoID, session string) (share.Access, error) {
	if s.shares == nil {
		return share.Access{}, errShareUnavailable
	}
	if videoID != "" {
		return s.shares.AuthorizedVideo(ctx, token, session, videoID)
	}
	return s.shares.AuthorizedView(ctx, token, session)
}

// sharedAccess is shareAccess for the request's own viewer cookie.
func (s *Server) sharedAccess(r *http.Request, token, videoID string) (share.Access, error) {
	return s.shareAccess(r.Context(), token, videoID, cookieValue(r, share.ViewCookie))
}

// sharePlaybackVideo is _share_playback_video: the link only plays the source
// version it was made for, so a re-encoded video asks for a new link.
func (s *Server) sharePlaybackVideo(ctx context.Context, current *share.Share) (map[string]any, error) {
	if s.store == nil {
		return nil, errShareUnavailable
	}
	owner := current.Owner
	video, err := s.store.GetVideo(ctx, pointerTextValue(current.VideoID), &owner)
	if errors.Is(err, store.ErrNotFound) || (err == nil && video == nil) {
		return nil, share.NewError(http.StatusGone, messageShareSourceChanged)
	}
	if err != nil {
		return nil, err
	}
	mediaKey := textOf(video["media_key"])
	if mediaKey == "" || current.MediaKey == nil || mediaKey != *current.MediaKey {
		return nil, share.NewError(http.StatusGone, messageShareSourceChanged)
	}
	return video, nil
}

// shareViewCookie renders the viewer grant cookie. It is scoped to one link, so
// a guest can hold several links at once without them overwriting each other.
func (s *Server) shareViewCookie(r *http.Request, token, session string, expiresAt int64) string {
	maxAge := expiresAt - s.shareNow()
	if maxAge < 0 {
		maxAge = 0
	}
	attributes := []string{
		share.ViewCookie + "=" + session,
		"Path=/s/" + token + "/",
		"HttpOnly",
		"SameSite=Strict",
		"Max-Age=" + strconv.FormatInt(maxAge, 10),
	}
	if s.shareSecure(r) {
		attributes = append(attributes, "Secure")
	}
	return strings.Join(attributes, "; ")
}

// shareSecure is _secure_auth_cookie or an HTTPS public origin.
func (s *Server) shareSecure(r *http.Request) bool {
	if s.secureAuthCookie(r) {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(os.Getenv("VIDORA_PUBLIC_ORIGIN"))), "https://")
}

// shareNow reads the share clock, which tests can pin.
func (s *Server) shareNow() int64 {
	if s.shares != nil {
		return s.shares.Now()
	}
	return time.Now().Unix()
}

// shareFailure renders a share error the way the Python route does: the share
// status wins, then an admin error, then the generic unreadable message.
func (s *Server) shareFailure(w http.ResponseWriter, err error) {
	if status, message := share.StatusOf(err); status != 0 {
		writeJSON(w, status, map[string]any{"error": message})
		return
	}
	var adminErr *admin.Error
	if errors.As(err, &adminErr) {
		writeJSON(w, adminErr.Status, map[string]any{"error": adminErr.Message})
		return
	}
	s.logger.Error("分享請求失敗", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]any{"error": messageShareUnreadable})
}

// shareStreamError writes a streaming failure as JSON, like _error does.
func shareStreamError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": message})
}

// shareBody is _body(limit) for the share routes: anything unreadable is the
// share format message rather than the application's JSON diagnostics.
func shareBody(r *http.Request, limit int64) (map[string]any, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || int64(len(body)) > limit {
		return nil, errShareMalformed
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return map[string]any{}, nil
	}
	var payload any
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, errShareMalformed
	}
	// 尾端不得再有內容：`{"a":1} garbage` 整體並非有效 JSON。
	if !jsonAtEOF(decoder) {
		return nil, errShareMalformed
	}
	object, ok := payload.(map[string]any)
	if !ok {
		return nil, errShareMalformed
	}
	return object, nil
}

// isJSONRequest applies the share routes' Content-Type test.
func isJSONRequest(r *http.Request) bool {
	base, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	return strings.EqualFold(strings.TrimSpace(base), "application/json")
}

// integerValue accepts a JSON integer and rejects fractions, which Python's
// `type(value) is int` also refuses.
func integerValue(value any) (int64, bool) {
	switch typed := value.(type) {
	case json.Number:
		// A literal like 5.0 carries a fraction marker, and Python refuses it.
		if strings.ContainsAny(string(typed), ".eE") {
			return 0, false
		}
		parsed, err := strconv.ParseInt(string(typed), 10, 64)
		return parsed, err == nil
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	}
	return 0, false
}

// shareISO is sharing._iso: an epoch second as an ISO instant, or null.
func shareISO(epoch int64) any {
	if epoch == 0 {
		return nil
	}
	return time.Unix(epoch, 0).UTC().Format("2006-01-02T15:04:05+00:00")
}

// pointerTextValue dereferences an optional text column.
func pointerTextValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// pointerTextAny keeps a missing text column distinct from an empty one.
func pointerTextAny(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

// pointerIntAny keeps a missing integer column distinct from zero.
func pointerIntAny(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}
