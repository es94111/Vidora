package transport

import (
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// Cloudflare publishes the networks its edge connects from at
// https://www.cloudflare.com/ips/ and changes them rarely, with no push
// notification. The embedded snapshot lets a fresh process trust Cloudflare
// before the first fetch succeeds; the refresher then follows the live lists.
//
//go:embed cloudflare_ips_v4.txt
var cloudflareSnapshotV4 string

//go:embed cloudflare_ips_v6.txt
var cloudflareSnapshotV6 string

const (
	cloudflareIPv4URL = "https://www.cloudflare.com/ips-v4/"
	cloudflareIPv6URL = "https://www.cloudflare.com/ips-v6/"

	cloudflareMaxBody    = 64 << 10
	cloudflareMaxEntries = 256
	cloudflareMinBitsV4  = 8
	cloudflareMinBitsV6  = 16
	cloudflareStaleAfter = 7 * 24 * time.Hour
)

// cloudflareForbidden is address space no public CDN edge may claim. A list
// that overlaps it is rejected whole, so a poisoned response cannot turn
// loopback, link-local or private networks into trusted Cloudflare peers.
var cloudflareForbidden = func() []netip.Prefix {
	var prefixes []netip.Prefix
	for _, text := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8",
		"169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16",
		"224.0.0.0/4", "240.0.0.0/4",
		"::/128", "::1/128", "fc00::/7", "fe80::/10", "ff00::/8",
	} {
		prefixes = append(prefixes, netip.MustParsePrefix(text))
	}
	return prefixes
}()

type cloudflareSet struct {
	v4, v6 []netip.Prefix
}

var emptyCloudflareSet = &cloudflareSet{}

func (s *cloudflareSet) all() []netip.Prefix {
	return append(slices.Clone(s.v4), s.v6...)
}

// CloudflareRanges is the set of Cloudflare edge networks the policy accepts
// as proxy peers. Lookups read an immutable set; a refresh swaps in a whole
// new one, so a request never sees a half-updated list.
type CloudflareRanges struct {
	set     atomic.Pointer[cloudflareSet]
	started atomic.Bool
}

// NewCloudflareRanges returns the ranges seeded from the embedded snapshot.
// It starts no goroutine; Policy.StartCloudflareRefresh keeps the set current.
// An unusable snapshot (guarded by a test) leaves the set empty, which trusts
// no peer until a refresh succeeds.
func NewCloudflareRanges() *CloudflareRanges {
	ranges := &CloudflareRanges{}
	set, err := parseCloudflareSnapshot()
	if err != nil {
		set = emptyCloudflareSet
	}
	ranges.set.Store(set)
	return ranges
}

func parseCloudflareSnapshot() (*cloudflareSet, error) {
	v4, err := parseCloudflareList(cloudflareSnapshotV4, false)
	if err != nil {
		return nil, fmt.Errorf("embedded IPv4 snapshot: %w", err)
	}
	v6, err := parseCloudflareList(cloudflareSnapshotV6, true)
	if err != nil {
		return nil, fmt.Errorf("embedded IPv6 snapshot: %w", err)
	}
	return &cloudflareSet{v4: v4, v6: v6}, nil
}

func (c *CloudflareRanges) current() *cloudflareSet {
	if c == nil {
		return emptyCloudflareSet
	}
	if set := c.set.Load(); set != nil {
		return set
	}
	return emptyCloudflareSet
}

// Contains reports whether ip belongs to a Cloudflare edge network. It is safe
// on a nil receiver and while a refresh runs.
func (c *CloudflareRanges) Contains(ip net.IP) bool {
	address, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	address = address.Unmap()
	set := c.current()
	list := set.v6
	if address.Is4() {
		list = set.v4
	}
	for _, prefix := range list {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

// Prefixes returns a copy of the current ranges, IPv4 first.
func (c *CloudflareRanges) Prefixes() []netip.Prefix {
	return c.current().all()
}

// parseCloudflareList validates one published list. Any bad line rejects the
// whole list: a partly understood answer must never replace a good one.
func parseCloudflareList(body string, ipv6 bool) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		prefix, err := parseCloudflarePrefix(line, ipv6)
		if err != nil {
			return nil, err
		}
		prefixes = append(prefixes, prefix)
		if len(prefixes) > cloudflareMaxEntries {
			return nil, fmt.Errorf("more than %d ranges listed", cloudflareMaxEntries)
		}
	}
	if len(prefixes) == 0 {
		return nil, errors.New("no ranges listed")
	}
	slices.SortFunc(prefixes, comparePrefix)
	return slices.Compact(prefixes), nil
}

func parseCloudflarePrefix(text string, ipv6 bool) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(text)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("invalid range %q: %w", text, err)
	}
	if prefix.Addr().Is4In6() {
		return netip.Prefix{}, fmt.Errorf("IPv4-mapped range %q is not allowed", text)
	}
	if prefix.Addr().Is6() != ipv6 {
		return netip.Prefix{}, fmt.Errorf("range %q is in the wrong address family", text)
	}
	floor := cloudflareMinBitsV4
	if ipv6 {
		floor = cloudflareMinBitsV6
	}
	if prefix.Bits() < floor {
		return netip.Prefix{}, fmt.Errorf("range %q is broader than /%d", text, floor)
	}
	prefix = prefix.Masked()
	for _, reserved := range cloudflareForbidden {
		if prefix.Overlaps(reserved) {
			return netip.Prefix{}, fmt.Errorf("range %q overlaps reserved space %s", text, reserved)
		}
	}
	return prefix, nil
}

func comparePrefix(a, b netip.Prefix) int {
	if order := a.Addr().Compare(b.Addr()); order != 0 {
		return order
	}
	return cmp.Compare(a.Bits(), b.Bits())
}

// cloudflareFeed fetches the two published lists over HTTPS.
type cloudflareFeed struct {
	client *http.Client
	v4URL  string
	v6URL  string
}

func liveCloudflareFeed() cloudflareFeed {
	return cloudflareFeed{
		client: &http.Client{Timeout: 10 * time.Second},
		v4URL:  cloudflareIPv4URL,
		v6URL:  cloudflareIPv6URL,
	}
}

func (f cloudflareFeed) fetch(ctx context.Context, url string, ipv6 bool) ([]netip.Prefix, error) {
	if !strings.HasPrefix(url, "https://") {
		return nil, errors.New("range list URL must use https")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "text/plain")
	request.Header.Set("User-Agent", "Vidora-Cloudflare-Ranges/1")
	client := *f.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %s", response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, cloudflareMaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > cloudflareMaxBody {
		return nil, fmt.Errorf("response exceeds %d bytes", cloudflareMaxBody)
	}
	return parseCloudflareList(string(body), ipv6)
}

type cloudflareChange struct {
	added, removed []netip.Prefix
}

func (c cloudflareChange) empty() bool {
	return len(c.added) == 0 && len(c.removed) == 0
}

// refresh fetches both lists and swaps them in together. When either fetch
// fails the previous set stays in force untouched.
func (c *CloudflareRanges) refresh(ctx context.Context, feed cloudflareFeed) (cloudflareChange, error) {
	v4, err := feed.fetch(ctx, feed.v4URL, false)
	if err != nil {
		return cloudflareChange{}, fmt.Errorf("IPv4 list: %w", err)
	}
	v6, err := feed.fetch(ctx, feed.v6URL, true)
	if err != nil {
		return cloudflareChange{}, fmt.Errorf("IPv6 list: %w", err)
	}
	next := &cloudflareSet{v4: v4, v6: v6}
	previous := c.set.Swap(next)
	if previous == nil {
		previous = emptyCloudflareSet
	}
	return diffCloudflare(previous.all(), next.all()), nil
}

func diffCloudflare(before, after []netip.Prefix) cloudflareChange {
	var change cloudflareChange
	for _, prefix := range after {
		if !slices.Contains(before, prefix) {
			change.added = append(change.added, prefix)
		}
	}
	for _, prefix := range before {
		if !slices.Contains(after, prefix) {
			change.removed = append(change.removed, prefix)
		}
	}
	return change
}

func joinPrefixes(prefixes []netip.Prefix) string {
	texts := make([]string, len(prefixes))
	for index, prefix := range prefixes {
		texts[index] = prefix.String()
	}
	return strings.Join(texts, ",")
}

type cloudflareTiming struct {
	interval time.Duration
	minRetry time.Duration
	maxRetry time.Duration
}

var defaultCloudflareTiming = cloudflareTiming{
	interval: 24 * time.Hour,
	minRetry: time.Minute,
	maxRetry: time.Hour,
}

// nextInterval spreads the daily refresh by ±10% so instances started
// together do not query Cloudflare at the same moment.
func (t cloudflareTiming) nextInterval() time.Duration {
	spread := int64(t.interval / 10)
	if spread <= 0 {
		return t.interval
	}
	return t.interval + time.Duration(rand.Int64N(2*spread+1)-spread)
}

func (t cloudflareTiming) retryDelay(failures int) time.Duration {
	delay := t.minRetry
	for step := 1; step < failures && delay < t.maxRetry; step++ {
		delay *= 2
	}
	return min(delay, t.maxRetry)
}

// run refreshes immediately, then every interval until ctx ends. A failed
// attempt keeps the last good set and retries with a growing delay.
func (c *CloudflareRanges) run(ctx context.Context, feed cloudflareFeed, timing cloudflareTiming, logger *slog.Logger) {
	var (
		wait        time.Duration
		failures    int
		reported    bool
		lastSuccess = time.Now()
	)
	for {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		change, err := c.refresh(ctx, feed)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			failures++
			wait = timing.retryDelay(failures)
			stale := time.Since(lastSuccess)
			level := slog.LevelWarn
			if stale > cloudflareStaleAfter {
				level = slog.LevelError
			}
			logger.Log(ctx, level, "Cloudflare IP 範圍更新失敗，沿用上一份名單",
				"error", err, "failures", failures, "retry_in", wait, "stale_for", stale.Round(time.Second))
			continue
		}
		failures = 0
		lastSuccess = time.Now()
		wait = timing.nextInterval()
		set := c.current()
		if !reported || !change.empty() {
			logger.Info("Cloudflare IP 範圍已更新", "ipv4", len(set.v4), "ipv6", len(set.v6),
				"added", joinPrefixes(change.added), "removed", joinPrefixes(change.removed))
		} else {
			logger.Debug("Cloudflare IP 範圍無變動", "ipv4", len(set.v4), "ipv6", len(set.v6))
		}
		reported = true
	}
}

func (c *CloudflareRanges) startRefresh(ctx context.Context, feed cloudflareFeed, timing cloudflareTiming, logger *slog.Logger) bool {
	if c == nil || !c.started.CompareAndSwap(false, true) {
		return false
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	set := c.current()
	if len(set.v4)+len(set.v6) == 0 {
		logger.Warn("Cloudflare 內建網段快照不可用，更新成功前不信任任何 Cloudflare 位址")
	} else {
		logger.Info("已信任 Cloudflare 邊緣網段（內建快照，背景定期更新）", "ipv4", len(set.v4), "ipv6", len(set.v6))
	}
	// A panic inside the refresh loop would end the whole process; keep the
	// built-in snapshot and stop refreshing instead (review 高風險 #2).
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("Cloudflare 網段更新發生未預期錯誤", "panic", recovered)
			}
		}()
		c.run(ctx, feed, timing, logger)
	}()
	return true
}

// StartCloudflareRefresh fetches Cloudflare's published ranges now and then
// about once a day until ctx ends, keeping the trusted set current. A failure
// never empties the set. It returns false when Cloudflare trust is off or the
// refresher already runs.
func (p Policy) StartCloudflareRefresh(ctx context.Context, logger *slog.Logger) bool {
	return p.Cloudflare.startRefresh(ctx, liveCloudflareFeed(), defaultCloudflareTiming, logger)
}

// cloudflareFromEnv reads VIDORA_TRUST_CLOUDFLARE_IPS: unset, empty or "0" is
// off, "1" is on.
func cloudflareFromEnv() (bool, error) {
	value, _ := os.LookupEnv("VIDORA_TRUST_CLOUDFLARE_IPS")
	switch value {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	}
	return false, errors.New("VIDORA_TRUST_CLOUDFLARE_IPS must be 0 or 1")
}

// TrustedJA4 returns the JA4 TLS client fingerprint a trusted proxy forwarded
// in Cf-Ja4. It is "" for an untrusted peer or an absent, repeated or
// malformed header. Cloudflare sends the header only on Enterprise plans with
// Bot Management, so absence is normal. The value is audit evidence, never an
// access decision.
func (p Policy) TrustedJA4(headers http.Header, peer string) string {
	if !p.Secure() {
		return ""
	}
	address, err := parsePeer(peer)
	if err != nil || !p.trustedPeer(address) {
		return ""
	}
	values := headers.Values("Cf-Ja4")
	if len(values) != 1 || !validJA4(values[0]) {
		return ""
	}
	return values[0]
}

// validJA4 accepts the shape of a JA4 value such as
// t13d1516h2_8daaf6152771_e5627efa2ab1 loosely: short and made only of
// letters, digits and underscores, so it is safe to store and display.
func validJA4(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for index := 0; index < len(value); index++ {
		char := value[index]
		switch {
		case char >= '0' && char <= '9', char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char == '_':
		default:
			return false
		}
	}
	return true
}
