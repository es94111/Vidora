// Transport policy middleware: the port of vidora/server.py's parse_request
// and end_headers guards.
//
// Every request resolves its canonical origin first. Mutations without a
// matching Origin are refused before a handler can touch the database, and the
// response gains the same security headers Python sends so a browser sees an
// identical policy on both backends.
package web

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/transport"
)

// Messages kept byte-identical to vidora/server.py.
const (
	MessageInvalidTransport = "Invalid transport, host or origin."
	MessageCrossOrigin      = "跨來源修改要求已拒絕。"
	MessageLoginThrottled   = "登入嘗試過於頻繁，請冷卻後重試。"
	MessageRequestThrottled = "請求過於頻繁，請稍後再試。"
)

// Content security policies, copied from vidora/server.py.
const (
	cspDefault = "default-src 'self'; script-src 'self'; " +
		"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https://ytimg.com https://*.ytimg.com https://ggpht.com https://*.ggpht.com; " +
		"media-src 'self' blob:; font-src 'self'; connect-src 'self'; " +
		"worker-src 'self' blob:; frame-src 'none'; manifest-src 'self'; " +
		"form-action 'self'; frame-ancestors 'none'; base-uri 'self'; object-src 'none'"
	cspLogin = "default-src 'self'; script-src 'self' https://challenges.cloudflare.com; " +
		"frame-src https://challenges.cloudflare.com; style-src 'self'; " +
		"connect-src 'self' https://challenges.cloudflare.com; " +
		"form-action 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'"
)

// requestInfo is the resolved transport state for one request.
type requestInfo struct {
	origin   string
	loginIP  string
	activity string
	ja4      string
	secure   bool
}

type requestInfoKey struct{}

// RequestInfo returns the transport state resolved for a request.
func RequestInfo(r *http.Request) (origin, loginIP, activityIP string, secure bool) {
	info, _ := r.Context().Value(requestInfoKey{}).(requestInfo)
	return info.origin, info.loginIP, info.activity, info.secure
}

// requestJA4 returns the JA4 hash a trusted proxy forwarded for a request, or
// "" when none arrived or the peer is not trusted.
func requestJA4(r *http.Request) string {
	info, _ := r.Context().Value(requestInfoKey{}).(requestInfo)
	return info.ja4
}

// withTransport resolves the origin and enforces the same-origin rule.
func (s *Server) withTransport(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		policy := s.policy
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			// Probes answer anyone on purpose: the orchestrator, the deploy
			// controller and operator checks may arrive directly or through the
			// proxy chain (and may use HEAD), and both responses carry no user
			// data. That also means forwarded headers are fine here — enforcing
			// the browser transport rules would 403 every probe the proxy chain
			// relays.
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				next.ServeHTTP(w, r)
				return
			}
		}
		peer := peerAddress(r)
		headers := requestHeaders(r)
		origin, err := policy.RequestOrigin(headers, peer)
		if err != nil {
			s.logger.Warn("拒絕傳輸層請求", "path", store.Redact(r.URL.Path), "error", err)
			setSecurityHeaders(w, r, policy.Secure())
			writeJSON(w, http.StatusForbidden, map[string]any{"error": MessageInvalidTransport})
			return
		}
		loginIP, err := policy.ClientIP(headers, peer)
		if err != nil {
			s.logger.Warn("無法解析用戶端位址", "path", store.Redact(r.URL.Path), "error", err)
			setSecurityHeaders(w, r, policy.Secure())
			writeJSON(w, http.StatusForbidden, map[string]any{"error": MessageInvalidTransport})
			return
		}
		// Older proxies need not forward a client IP unless strict mode is on,
		// so activity metadata falls back to the peer address.
		activityIP, err := policy.ActivityIP(headers, peer)
		if err != nil {
			activityIP = canonicalPeer(peer)
		}
		if isMutation(r.Method) && !transport.SameOrigin(headers, origin) {
			setSecurityHeaders(w, r, policy.Secure())
			writeJSON(w, http.StatusForbidden, map[string]any{"error": MessageCrossOrigin})
			return
		}
		info := requestInfo{
			origin:   origin,
			loginIP:  loginIP,
			activity: activityIP,
			ja4:      policy.TrustedJA4(headers, peer),
			secure:   policy.Secure(),
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestInfoKey{}, info)))
	})
}

// withSecurityHeaders writes the header set Python's end_headers sends.
func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _, _, secure := RequestInfo(r)
		setSecurityHeaders(w, r, secure, s.streamOriginOf())
		next.ServeHTTP(w, r)
	})
}

// defaultCSP renders the default policy. A non-empty streamOrigin (the
// object-store origin presigned playback redirects to) is added to
// media-src — otherwise the browser would block the redirected video
// outright — and to connect-src, which governs the players' preconnect
// to that origin. With no direct playback the policy is byte-identical
// to the historical cspDefault.
func defaultCSP(streamOrigin string) string {
	if streamOrigin == "" {
		return cspDefault
	}
	policy := strings.Replace(cspDefault,
		"media-src 'self' blob:;", "media-src 'self' blob: "+streamOrigin+";", 1)
	policy = strings.Replace(policy,
		"connect-src 'self';", "connect-src 'self' "+streamOrigin+";", 1)
	return policy
}

// setSecurityHeaders applies the response header set to w. The transport
// rejection paths call it too: those answers are written before the inner
// header middleware would ever run, and must not go out bare. They pass
// no stream origin (their JSON answers load no media); the server's own
// header middleware passes the configured one for real pages.
func setSecurityHeaders(w http.ResponseWriter, r *http.Request, secure bool, streamOrigin ...string) {
	header := w.Header()
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Frame-Options", "DENY")
	header.Set("Cross-Origin-Opener-Policy", "same-origin")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("X-Permitted-Cross-Domain-Policies", "none")
	header.Set("Permissions-Policy",
		"camera=(), microphone=(), geolocation=(), payment=(), usb=(), interest-cohort=()")
	if secure {
		header.Set("Strict-Transport-Security", "max-age=31536000")
	}
	if strings.HasPrefix(r.URL.Path, "/s/") {
		// Guest share pages supply their own policy, including the stricter
		// share-login CSP, so this block never overrides it.
		header.Del("Referrer-Policy")
		header.Del("X-Content-Type-Options")
	} else if strings.TrimSuffix(r.URL.Path, "/") == "/login" {
		header.Set("Content-Security-Policy", cspLogin)
	} else {
		origin := ""
		if len(streamOrigin) > 0 {
			origin = streamOrigin[0]
		}
		header.Set("Content-Security-Policy", defaultCSP(origin))
	}
}

// admitLogin applies the login throttle. It writes the 429 answer and reports
// false when the attempt has to wait.
func (s *Server) admitLogin(w http.ResponseWriter, r *http.Request, phase string) bool {
	if s.loginLimits == nil {
		return true
	}
	_, loginIP, _, _ := RequestInfo(r)
	retry, err := s.loginLimits.Admit(r.Context(), loginIP, phase)
	if err != nil {
		s.logger.Error("登入限流無法運作", "phase", phase, "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return false
	}
	if retry <= 0 {
		return true
	}
	w.Header().Set("Retry-After", strconv.Itoa(retry))
	w.Header().Set("Cache-Control", "no-store")
	if phase == "callback" {
		body := "<!doctype html><meta charset=utf-8><title>登入冷卻中</title>" +
			"<p>登入嘗試過於頻繁，請等待 " + strconv.Itoa(retry) + " 秒。</p>" +
			`<a href="/login?retry_after=` + strconv.Itoa(retry) + `">返回登入頁面</a>`
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(body))
		return false
	}
	writeThrottled(w, MessageLoginThrottled, retry)
	return false
}

// admitRequest applies an API rate limit and returns the decision so the caller
// can Release a concurrency slot when it finishes.
func (s *Server) admitRequest(w http.ResponseWriter, r *http.Request, category, key string) (auth.Decision, bool) {
	if s.rateLimits == nil {
		return auth.Decision{}, true
	}
	_, loginIP, _, _ := RequestInfo(r)
	decision, err := s.rateLimits.Admit(r.Context(), category, key, loginIP, r.Method+" "+r.URL.Path)
	if err != nil {
		s.logger.Error("API 限流無法運作", "category", category, "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return auth.Decision{}, false
	}
	if decision.RetryAfter <= 0 {
		return decision, true
	}
	writeThrottled(w, MessageRequestThrottled, decision.RetryAfter)
	return auth.Decision{}, false
}

func writeThrottled(w http.ResponseWriter, message string, retry int) {
	w.Header().Set("Retry-After", strconv.Itoa(retry))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": message, "retry_after": retry})
}

func isMutation(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// requestHeaders adds the Host authority net/http keeps outside the header map,
// because transport.Policy reads it the way Python's message object does.
func requestHeaders(r *http.Request) http.Header {
	headers := r.Header.Clone()
	if r.Host != "" {
		headers.Set("Host", r.Host)
	}
	return headers
}

// peerAddress returns the peer address the policy expects: a bare IP literal.
func peerAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// canonicalPeer renders a peer address the way ipaddress.ip_address does,
// unwrapping an IPv4-mapped IPv6 address.
func canonicalPeer(peer string) string {
	address := net.ParseIP(peer)
	if address == nil {
		return peer
	}
	if ipv4 := address.To4(); ipv4 != nil {
		return ipv4.String()
	}
	return address.String()
}
