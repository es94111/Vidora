package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/store"
)

// maxBuckets bounds the in-process admission tables, exactly like the Python
// MAX_BUCKETS. Everything here is per process because Vidora runs one process
// against SQLite.
const maxBuckets = 8192

// LoginSettings is the persisted login admission policy.
type LoginSettings struct {
	Attempts        int `json:"attempts"`
	WindowSeconds   int `json:"window_seconds"`
	CooldownSeconds int `json:"cooldown_seconds"`
}

// LoginLimits admits sign-in attempts per peer address and phase.
type LoginLimits struct {
	handle  *store.Store
	now     func() time.Time
	mu      sync.Mutex
	buckets map[[2]string]*loginBucket
}

type loginBucket struct {
	start time.Time
	count int
	until time.Time
}

// NewLoginLimits builds a login limiter. The clock is monotonic in production;
// tests pass their own to replay a Python sequence.
func NewLoginLimits(handle *store.Store, now func() time.Time) *LoginLimits {
	if now == nil {
		now = func() time.Time { return time.Now() }
	}
	return &LoginLimits{handle: handle, now: now, buckets: map[[2]string]*loginBucket{}}
}

// Settings reads the stored policy.
func (l *LoginLimits) Settings(ctx context.Context) (LoginSettings, error) {
	var settings LoginSettings
	err := l.handle.DB().QueryRowContext(ctx,
		"SELECT attempts, window_seconds, cooldown_seconds FROM login_rate_limit_settings WHERE id = 1").
		Scan(&settings.Attempts, &settings.WindowSeconds, &settings.CooldownSeconds)
	return settings, err
}

// Admit counts one attempt and returns the seconds to wait, or zero.
//
// Rejected attempts never extend a cooldown: only an admitted attempt moves the
// counter, so a blocked client cannot keep itself blocked by retrying.
func (l *LoginLimits) Admit(ctx context.Context, peer, phase string) (int, error) {
	now := l.now()
	address, err := peerKey(peer)
	if err != nil {
		return 0, err
	}
	key := [2]string{address, phase}
	l.mu.Lock()
	defer l.mu.Unlock()
	settings, err := l.Settings(ctx)
	if err != nil {
		return 0, err
	}
	window := time.Duration(settings.WindowSeconds) * time.Second
	cooldown := time.Duration(settings.CooldownSeconds) * time.Second
	bucket := l.buckets[key]
	if bucket != nil && bucket.until.After(now) {
		return waitSeconds(bucket.until.Sub(now)), nil
	}
	if bucket != nil && (!bucket.until.IsZero() || now.Sub(bucket.start) >= window) {
		delete(l.buckets, key)
		bucket = nil
	}
	if bucket == nil {
		if len(l.buckets) >= maxBuckets {
			for other, candidate := range l.buckets {
				if (!candidate.until.IsZero() && !candidate.until.After(now)) ||
					(candidate.until.IsZero() && now.Sub(candidate.start) >= window) {
					delete(l.buckets, other)
				}
			}
			if len(l.buckets) >= maxBuckets {
				return settings.CooldownSeconds, nil
			}
		}
		bucket = &loginBucket{start: now}
		l.buckets[key] = bucket
	}
	if bucket.count >= settings.Attempts {
		bucket.until = now.Add(cooldown)
		return settings.CooldownSeconds, nil
	}
	bucket.count++
	return 0, nil
}

func waitSeconds(remaining time.Duration) int {
	seconds := int(math.Ceil(remaining.Seconds()))
	if seconds < 1 {
		return 1
	}
	return seconds
}

// peerKey normalises an address the way login_limits._peer does: IPv4-mapped
// IPv6 collapses onto the IPv4 form, everything else keeps its canonical text.
func peerKey(value string) (string, error) {
	address := net.ParseIP(strings.TrimSpace(value))
	if address == nil {
		return "", fmt.Errorf("invalid IP address %q", value)
	}
	if four := address.To4(); four != nil {
		return four.String(), nil
	}
	return address.String(), nil
}

// RatePolicy is one API rate limit policy.
type RatePolicy struct {
	Enabled         bool `json:"enabled"`
	Attempts        int  `json:"attempts"`
	WindowSeconds   int  `json:"window_seconds"`
	CooldownSeconds int  `json:"cooldown_seconds"`
	Concurrency     int  `json:"concurrency"`
}

// RatePolicyInfo is the presentation metadata for one policy.
type RatePolicyInfo struct {
	Title       string
	Description string
	Concurrency bool
}

// RatePolicies lists the policies in declaration order, with the defaults
// vidora/rate_limits.py installs.
var RatePolicies = []struct {
	ID      string
	Info    RatePolicyInfo
	Default RatePolicy
}{
	{"ask", RatePolicyInfo{
		Title:       "Ask AI 提問",
		Description: "限制單一帳號在時間窗內呼叫 LLM 的次數，避免 Token 預算被腳本迅速耗盡。",
	}, RatePolicy{Enabled: true, Attempts: 30, WindowSeconds: 300, CooldownSeconds: 60}},
	{"upload", RatePolicyInfo{
		Title:       "影片上傳",
		Description: "限制大檔案替換的短期次數與同時進行數量，避免磁碟與佇列被重複提交塞滿。",
		Concurrency: true,
	}, RatePolicy{Enabled: true, Attempts: 10, WindowSeconds: 600, CooldownSeconds: 120, Concurrency: 2}},
	{"import", RatePolicyInfo{
		Title:       "網址匯入",
		Description: "限制遠端下載與背景工作的觸發頻率，並限制同時匯入數量。",
		Concurrency: true,
	}, RatePolicy{Enabled: true, Attempts: 5, WindowSeconds: 600, CooldownSeconds: 120, Concurrency: 1}},
	{"admin", RatePolicyInfo{
		Title:       "管理端點",
		Description: "限制單一管理員或來源 IP 對 /api/admin/* 的請求頻率，阻擋暴力探測。",
	}, RatePolicy{Enabled: true, Attempts: 240, WindowSeconds: 60, CooldownSeconds: 30}},
}

// blockLogSeconds throttles how often a blocked request is written down.
const blockLogSeconds = 5

// Rate limits the expensive or sensitive endpoints per account.
type RateLimits struct {
	handle *store.Store
	now    func() time.Time

	mu         sync.Mutex
	buckets    map[[2]string]*rateBucket
	active     map[[2]string]int
	lastLogged map[[2]string]time.Time
}

type rateBucket struct {
	start time.Time
	count int
	until time.Time
}

// NewRateLimits builds an API rate limiter.
func NewRateLimits(handle *store.Store, now func() time.Time) *RateLimits {
	if now == nil {
		now = func() time.Time { return time.Now() }
	}
	return &RateLimits{
		handle: handle, now: now,
		buckets: map[[2]string]*rateBucket{}, active: map[[2]string]int{},
		lastLogged: map[[2]string]time.Time{},
	}
}

// Reset drops the in-process counters; tests and a database restore use it.
func (r *RateLimits) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.buckets)
	clear(r.active)
	clear(r.lastLogged)
}

// Policies reads the stored policy, falling back to the defaults per field.
func (r *RateLimits) Policies(ctx context.Context) (map[string]RatePolicy, error) {
	var payload string
	err := r.handle.DB().QueryRowContext(ctx,
		"SELECT payload FROM api_rate_limit_settings WHERE id = 1").Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("API rate limit settings migration missing")
	}
	if err != nil {
		return nil, err
	}
	stored := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(payload), &stored); err != nil {
		return nil, err
	}
	policies := map[string]RatePolicy{}
	for _, entry := range RatePolicies {
		policy := entry.Default
		if raw, present := stored[entry.ID]; present {
			if err := json.Unmarshal(raw, &policy); err != nil {
				return nil, err
			}
		}
		policies[entry.ID] = policy
	}
	return policies, nil
}

// Decision is an admitted slot; RetryAfter is non-zero when the request was
// refused. Callers must Release a concurrent slot in a defer.
type Decision struct {
	RetryAfter int
	Category   string
	Key        string
	Concurrent bool

	limits   *RateLimits
	released bool
}

// Release frees the reserved concurrency slot, if any. It is safe to call twice.
func (d *Decision) Release() {
	if !d.Concurrent || d.released || d.limits == nil {
		return
	}
	d.released = true
	slot := [2]string{d.Category, d.Key}
	d.limits.mu.Lock()
	defer d.limits.mu.Unlock()
	if remaining := d.limits.active[slot] - 1; remaining > 0 {
		d.limits.active[slot] = remaining
	} else {
		delete(d.limits.active, slot)
	}
}

// Admit counts one attempt and reserves a concurrency slot when the policy has
// one. Rejected attempts never extend an existing cooldown.
func (r *RateLimits) Admit(ctx context.Context, category, key, peer, path string) (Decision, error) {
	policies, err := r.Policies(ctx)
	if err != nil {
		return Decision{}, err
	}
	policy, known := policies[category]
	if !known {
		return Decision{}, fmt.Errorf("unknown rate limit category %q", category)
	}
	if !policy.Enabled {
		return Decision{}, nil
	}
	now := r.now()
	identifier := truncate(keyOrAnonymous(key), 320)
	slot := [2]string{category, identifier}
	retry := 0
	concurrent := false
	window := time.Duration(policy.WindowSeconds) * time.Second
	cooldown := time.Duration(policy.CooldownSeconds) * time.Second
	r.mu.Lock()
	bucket := r.buckets[slot]
	if bucket != nil && bucket.until.After(now) {
		retry = waitSeconds(bucket.until.Sub(now))
	} else {
		if bucket != nil && (!bucket.until.IsZero() || now.Sub(bucket.start) >= window) {
			delete(r.buckets, slot)
			delete(r.lastLogged, slot)
			bucket = nil
		}
		if bucket == nil {
			if len(r.buckets) >= maxBuckets {
				for other, candidate := range r.buckets {
					if (!candidate.until.IsZero() && !candidate.until.After(now)) ||
						(candidate.until.IsZero() && now.Sub(candidate.start) >= window) {
						delete(r.buckets, other)
						delete(r.lastLogged, other)
					}
				}
			}
			if len(r.buckets) >= maxBuckets {
				retry = policy.CooldownSeconds
				bucket = nil
			} else {
				bucket = &rateBucket{start: now}
				r.buckets[slot] = bucket
			}
		}
		if retry == 0 && bucket != nil {
			switch {
			case bucket.count >= policy.Attempts:
				bucket.until = now.Add(cooldown)
				retry = policy.CooldownSeconds
			case policy.Concurrency > 0 && r.active[slot] >= policy.Concurrency:
				bucket.until = now.Add(cooldown)
				retry = policy.CooldownSeconds
			default:
				bucket.count++
				if policy.Concurrency > 0 {
					r.active[slot]++
					concurrent = true
				}
			}
		}
	}
	logBlocked := false
	if retry > 0 {
		if previous, seen := r.lastLogged[slot]; !seen || now.Sub(previous) >= blockLogSeconds*time.Second {
			if len(r.lastLogged) >= maxBuckets {
				cutoff := now.Add(-time.Hour)
				for other, stamp := range r.lastLogged {
					if stamp.Before(cutoff) {
						delete(r.lastLogged, other)
					}
				}
				if len(r.lastLogged) >= maxBuckets {
					clear(r.lastLogged)
				}
			}
			r.lastLogged[slot] = now
			logBlocked = true
		}
	}
	r.mu.Unlock()
	if logBlocked {
		r.record(ctx, category, identifier, peer, path, "blocked")
	}
	if retry > 0 {
		return Decision{RetryAfter: retry, Category: category, Key: identifier, limits: r}, nil
	}
	return Decision{Category: category, Key: identifier, Concurrent: concurrent, limits: r}, nil
}

// record appends one audit row. Admission keeps working when it fails, so the
// error is deliberately dropped.
func (r *RateLimits) record(ctx context.Context, category, actor, peer, path, outcome string) {
	_, _ = r.handle.DB().ExecContext(ctx,
		"INSERT INTO api_rate_limit_events (id, category, actor, peer, path, outcome, created_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?)",
		newJTI(), category, actor, truncate(peer, 64),
		truncate(store.Redact(path), 180), outcome, r.handle.Timestamp())
}

// Prune keeps the rejected-request trail bounded.
func (r *RateLimits) Prune(ctx context.Context, days int) (int64, error) {
	result, err := r.handle.DB().ExecContext(ctx,
		"DELETE FROM api_rate_limit_events WHERE julianday(created_at) < julianday('now', ?)",
		fmt.Sprintf("-%d days", days))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// BlockSummary aggregates rejected requests for alert evaluation.
type BlockSummary struct {
	Blocked int
	Actors  int
	Peers   int
}

// RecentBlocks summarises the blocked-request trail.
func (r *RateLimits) RecentBlocks(ctx context.Context, minutes int) (BlockSummary, error) {
	var summary BlockSummary
	err := r.handle.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) AS blocked, COUNT(DISTINCT actor) AS actors, COUNT(DISTINCT peer) AS peers "+
			"FROM api_rate_limit_events WHERE outcome = 'blocked' "+
			"AND julianday(created_at) >= julianday('now', ?)",
		fmt.Sprintf("-%d minutes", minutes)).
		Scan(&summary.Blocked, &summary.Actors, &summary.Peers)
	return summary, err
}

// keyOrAnonymous mirrors rate_limits._key: an empty actor still gets counted,
// and it must not collide with a real one.
func keyOrAnonymous(value string) string {
	if value == "" {
		return "anonymous"
	}
	return value
}

func truncate(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// newEventID renders a random version-4 UUID the way uuid.uuid4() does, because
// rate_limits stores the string form rather than the bare hex.
func newEventID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	buffer[6] = buffer[6]&0x0f | 0x40
	buffer[8] = buffer[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buffer[0:4], buffer[4:6], buffer[6:8], buffer[8:10], buffer[10:16])
}
