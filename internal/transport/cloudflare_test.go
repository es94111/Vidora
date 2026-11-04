package transport

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type cfFeedServer struct {
	server *httptest.Server

	mu      sync.Mutex
	v4, v6  string
	failing bool
	hits    int
	last    http.Header
}

func newCFFeedServer(t *testing.T, v4, v6 string) *cfFeedServer {
	t.Helper()
	feed := &cfFeedServer{v4: v4, v6: v6}
	feed.server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feed.mu.Lock()
		feed.hits++
		feed.last = r.Header.Clone()
		failing, body4, body6 := feed.failing, feed.v4, feed.v6
		feed.mu.Unlock()

		if failing {
			http.Error(w, "unavailable", http.StatusInternalServerError)
			return
		}
		var body string
		switch r.URL.Path {
		case "/ips-v4/":
			body = body4
		case "/ips-v6/":
			body = body6
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}))
	feed.server.Config.ErrorLog = log.New(io.Discard, "", 0)
	feed.server.StartTLS()
	t.Cleanup(feed.server.Close)
	return feed
}

func (f *cfFeedServer) feed() cloudflareFeed {
	return cloudflareFeed{
		client: f.server.Client(),
		v4URL:  f.server.URL + "/ips-v4/",
		v6URL:  f.server.URL + "/ips-v6/",
	}
}

func (f *cfFeedServer) publish(v4, v6 string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.v4, f.v6 = v4, v6
}

func (f *cfFeedServer) setFailing(failing bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failing = failing
}

func (f *cfFeedServer) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

func (f *cfFeedServer) lastHeader() http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

type cfLogBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *cfLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *cfLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func cfLogger(logs *cfLogBuffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func cfWaitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func cfIP(t *testing.T, text string) net.IP {
	t.Helper()
	ip := net.ParseIP(text)
	if ip == nil {
		t.Fatalf("invalid test address %q", text)
	}
	return ip
}

func cfPrefixes(texts ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(texts))
	for i, text := range texts {
		out[i] = netip.MustParsePrefix(text)
	}
	return out
}

func cfStrings(prefixes []netip.Prefix) []string {
	out := make([]string, len(prefixes))
	for i, prefix := range prefixes {
		out[i] = prefix.String()
	}
	return out
}

func cfList(count int) string {
	var body strings.Builder
	for i := 0; i < count; i++ {
		fmt.Fprintf(&body, "11.%d.%d.0/24\n", i/256, i%256)
	}
	return body.String()
}

var cfFastTiming = cloudflareTiming{
	interval: 15 * time.Millisecond,
	minRetry: 5 * time.Millisecond,
	maxRetry: 15 * time.Millisecond,
}

func TestCloudflareSnapshotIsValid(t *testing.T) {
	set, err := parseCloudflareSnapshot()
	if err != nil {
		t.Fatalf("the embedded snapshot must parse: %v", err)
	}
	if len(set.v4) != 15 || len(set.v6) != 7 {
		t.Fatalf("snapshot has %d IPv4 and %d IPv6 ranges, want 15 and 7", len(set.v4), len(set.v6))
	}
	listed := map[string]bool{}
	for _, prefix := range set.all() {
		listed[prefix.String()] = true
	}
	for _, want := range []string{
		"173.245.48.0/20", "104.16.0.0/13", "162.158.0.0/15",
		"2606:4700::/32", "2400:cb00::/32", "2a06:98c0::/29",
	} {
		if !listed[want] {
			t.Errorf("snapshot is missing %s", want)
		}
	}
}

func TestCloudflareRangesContains(t *testing.T) {
	ranges := NewCloudflareRanges()
	cases := []struct {
		address string
		want    bool
	}{
		{"173.245.48.0", true},
		{"173.245.63.255", true},
		{"173.245.47.255", false},
		{"173.245.64.0", false},
		{"103.21.244.1", true},
		{"172.67.1.1", true},
		{"162.159.255.255", true},
		{"198.41.200.1", true},
		{"2606:4700::1111", true},
		{"2606:4700:ffff:ffff:ffff:ffff:ffff:ffff", true},
		{"2400:cb00::1", true},
		{"2a06:98c7:ffff:ffff:ffff:ffff:ffff:ffff", true},
		{"2606:4701::1", false},
		{"2a06:98c8::1", false},
		{"::ffff:173.245.48.10", true},
		{"::ffff:198.51.100.7", false},
		{"198.51.100.7", false},
		{"203.0.113.9", false},
		{"8.8.8.8", false},
		{"127.0.0.1", false},
		{"10.0.0.1", false},
		{"2001:db8::7", false},
		{"::1", false},
	}
	for _, tc := range cases {
		if got := ranges.Contains(cfIP(t, tc.address)); got != tc.want {
			t.Errorf("Contains(%s) = %v, want %v", tc.address, got, tc.want)
		}
	}
	if !ranges.Contains(net.IPv4(173, 245, 48, 10).To4()) {
		t.Error("a 4-byte IPv4 address must match too")
	}
}

func TestCloudflareRangesNilAndZeroValueTrustNothing(t *testing.T) {
	edge := cfIP(t, "173.245.48.10")
	var missing *CloudflareRanges
	for name, ranges := range map[string]*CloudflareRanges{"nil": missing, "zero value": {}} {
		if ranges.Contains(edge) {
			t.Errorf("%s ranges must not trust %s", name, edge)
		}
		if got := ranges.Prefixes(); len(got) != 0 {
			t.Errorf("%s ranges must not list prefixes, got %v", name, got)
		}
	}

	ranges := NewCloudflareRanges()
	for _, ip := range []net.IP{nil, {}, {1, 2, 3}, make(net.IP, 17)} {
		if ranges.Contains(ip) {
			t.Errorf("malformed address %v must never be trusted", []byte(ip))
		}
	}
}

func TestCloudflareRangesPrefixesReturnsACopy(t *testing.T) {
	ranges := NewCloudflareRanges()
	prefixes := ranges.Prefixes()
	if len(prefixes) != 22 {
		t.Fatalf("got %d prefixes, want 22", len(prefixes))
	}
	for i := range prefixes {
		prefixes[i] = netip.MustParsePrefix("203.0.113.0/24")
	}
	if ranges.Contains(cfIP(t, "203.0.113.9")) {
		t.Error("mutating the returned slice must not change the trusted set")
	}
	if !ranges.Contains(cfIP(t, "173.245.48.10")) {
		t.Error("the trusted set must survive caller mutation")
	}
}

func TestParseCloudflareListNormalizesInput(t *testing.T) {
	got, err := parseCloudflareList("\r\n198.51.100.7/24\r\n  203.0.113.0/24  \n\n198.51.100.0/24\n192.0.2.0/24", false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24"}
	if !slices.Equal(cfStrings(got), want) {
		t.Fatalf("got %v, want sorted, masked and de-duplicated %v", cfStrings(got), want)
	}

	got, err = parseCloudflareList("2001:db8:1::/48\n2001:db8::/32\n", true)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"2001:db8::/32", "2001:db8:1::/48"}; !slices.Equal(cfStrings(got), want) {
		t.Fatalf("got %v, want %v", cfStrings(got), want)
	}
}

func TestParseCloudflareListAcceptsRangesAtTheFloor(t *testing.T) {
	if _, err := parseCloudflareList("8.0.0.0/8\n", false); err != nil {
		t.Errorf("a /8 IPv4 range is allowed: %v", err)
	}
	if _, err := parseCloudflareList("2000::/16\n", true); err != nil {
		t.Errorf("a /16 IPv6 range is allowed: %v", err)
	}
}

func TestParseCloudflareListRejectsUnsafeInput(t *testing.T) {
	cases := []struct {
		name string
		ipv6 bool
		body string
		want string
	}{
		{"empty body", false, "", "no ranges"},
		{"whitespace only", false, " \r\n\t\n", "no ranges"},
		{"not a prefix", false, "not-a-cidr\n", "invalid range"},
		{"missing mask", false, "198.51.100.1\n", "invalid range"},
		{"html error page", false, "<html>blocked</html>\n", "invalid range"},
		{"one bad line among good ones", false, "198.51.100.0/24\nnope\n203.0.113.0/24\n", "invalid range"},
		{"zoned IPv6", true, "fe80::1%eth0/64\n", "invalid range"},
		{"IPv6 in the IPv4 list", false, "2606:4700::/32\n", "wrong address family"},
		{"IPv4 in the IPv6 list", true, "173.245.48.0/20\n", "wrong address family"},
		{"IPv4-mapped IPv6", true, "::ffff:198.51.100.0/120\n", "IPv4-mapped"},
		{"default route", false, "0.0.0.0/0\n", "broader than /8"},
		{"too broad IPv4", false, "1.0.0.0/7\n", "broader than /8"},
		{"too broad IPv6", true, "2000::/15\n", "broader than /16"},
		{"loopback", false, "127.0.0.0/8\n", "reserved"},
		{"private 10/8", false, "10.0.0.0/8\n", "reserved"},
		{"inside private 10/8", false, "10.1.2.0/24\n", "reserved"},
		{"private 172.16/12", false, "172.16.0.0/12\n", "reserved"},
		{"private 192.168/16", false, "192.168.1.0/24\n", "reserved"},
		{"carrier-grade NAT", false, "100.64.0.0/10\n", "reserved"},
		{"link-local", false, "169.254.1.0/24\n", "reserved"},
		{"multicast", false, "239.1.0.0/16\n", "reserved"},
		{"future use", false, "240.0.0.0/8\n", "reserved"},
		{"this network", false, "0.1.0.0/16\n", "reserved"},
		{"swallows carrier-grade NAT", false, "100.0.0.0/8\n", "reserved"},
		{"swallows private 172.16/12", false, "172.0.0.0/8\n", "reserved"},
		{"swallows private 192.168/16", false, "192.0.0.0/8\n", "reserved"},
		{"unique local", true, "fc00::/16\n", "reserved"},
		{"inside unique local", true, "fd12:3456::/32\n", "reserved"},
		{"link-local IPv6", true, "fe80::/16\n", "reserved"},
		{"multicast IPv6", true, "ff02::/16\n", "reserved"},
		{"IPv6 loopback", true, "::1/128\n", "reserved"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCloudflareList(tc.body, tc.ipv6)
			if err == nil {
				t.Fatalf("accepted %q as %v", tc.body, cfStrings(got))
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func TestParseCloudflareListEntryLimit(t *testing.T) {
	got, err := parseCloudflareList(cfList(256), false)
	if err != nil {
		t.Fatalf("256 ranges must be accepted: %v", err)
	}
	if len(got) != 256 {
		t.Fatalf("got %d ranges, want 256", len(got))
	}
	if _, err := parseCloudflareList(cfList(257), false); err == nil || !strings.Contains(err.Error(), "more than 256") {
		t.Fatalf("257 ranges must be rejected, got %v", err)
	}
}

func TestCloudflareFetchReadsAPlainTextList(t *testing.T) {
	server := newCFFeedServer(t, "198.51.100.0/24\r\n203.0.113.0/24\r\n", "2001:db8::/32\n")
	feed := server.feed()

	got, err := feed.fetch(context.Background(), feed.v4URL, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"198.51.100.0/24", "203.0.113.0/24"}; !slices.Equal(cfStrings(got), want) {
		t.Fatalf("got %v, want %v", cfStrings(got), want)
	}
	header := server.lastHeader()
	if header.Get("Accept") != "text/plain" {
		t.Errorf("Accept = %q, want text/plain", header.Get("Accept"))
	}
	if header.Get("User-Agent") != "Vidora-Cloudflare-Ranges/1" {
		t.Errorf("User-Agent = %q", header.Get("User-Agent"))
	}

	got, err = feed.fetch(context.Background(), feed.v6URL, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"2001:db8::/32"}; !slices.Equal(cfStrings(got), want) {
		t.Fatalf("got %v, want %v", cfStrings(got), want)
	}
}

func TestCloudflareFetchRejectsUnusableResponses(t *testing.T) {
	var followed atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})
	mux.HandleFunc("/elsewhere", func(w http.ResponseWriter, r *http.Request) {
		followed.Add(1)
		_, _ = io.WriteString(w, "198.51.100.0/24\n")
	})
	mux.HandleFunc("/huge", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("a", cloudflareMaxBody+1))
	})
	mux.HandleFunc("/limit", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("a", cloudflareMaxBody))
	})
	mux.HandleFunc("/garbage", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "<html>captcha</html>")
	})
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) {})
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	feed := cloudflareFeed{client: server.Client()}

	cases := []struct{ path, want string }{
		{"/status", "unexpected status 500"},
		{"/missing", "unexpected status 404"},
		{"/redirect", "unexpected status 302"},
		{"/huge", "exceeds"},
		{"/limit", "invalid range"},
		{"/garbage", "invalid range"},
		{"/empty", "no ranges"},
	}
	for _, tc := range cases {
		t.Run(strings.TrimPrefix(tc.path, "/"), func(t *testing.T) {
			got, err := feed.fetch(context.Background(), server.URL+tc.path, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v and %v, want an error mentioning %q", got, err, tc.want)
			}
			if len(got) != 0 {
				t.Fatalf("a failed fetch must not return ranges, got %v", got)
			}
		})
	}
	if followed.Load() != 0 {
		t.Fatal("redirects must not be followed")
	}
}

func TestCloudflareFetchRefusesPlainHTTP(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, "198.51.100.0/24\n")
	}))
	t.Cleanup(server.Close)

	feed := cloudflareFeed{client: server.Client()}
	if _, err := feed.fetch(context.Background(), server.URL, false); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("a plain HTTP feed must be refused, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatal("no request may be sent to a plain HTTP feed")
	}
}

func TestCloudflareFetchVerifiesTheServerCertificate(t *testing.T) {
	server := newCFFeedServer(t, "198.51.100.0/24\n", "2001:db8::/32\n")
	feed := server.feed()
	feed.client = &http.Client{Timeout: 5 * time.Second}

	if _, err := feed.fetch(context.Background(), feed.v4URL, false); err == nil {
		t.Fatal("a server certificate outside the trust store must be refused")
	}
	if server.requests() != 0 {
		t.Fatal("no HTTP request may be sent over an unverified connection")
	}
}

func TestCloudflareFetchStopsWhenTheContextIsCancelled(t *testing.T) {
	server := newCFFeedServer(t, "198.51.100.0/24\n", "2001:db8::/32\n")
	feed := server.feed()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := feed.fetch(ctx, feed.v4URL, false); err == nil {
		t.Fatal("a cancelled context must abort the fetch")
	}
	if server.requests() != 0 {
		t.Fatal("a cancelled fetch must not reach the server")
	}
}

func TestCloudflareRefreshReplacesTheSnapshotAndReportsTheChange(t *testing.T) {
	server := newCFFeedServer(t, "198.51.100.0/24\n", "2001:db8::/32\n")
	ranges := NewCloudflareRanges()

	change, err := ranges.refresh(context.Background(), server.feed())
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"198.51.100.7", "2001:db8::7"} {
		if !ranges.Contains(cfIP(t, address)) {
			t.Errorf("%s from the live list must be trusted", address)
		}
	}
	for _, address := range []string{"173.245.48.10", "104.16.0.1", "2606:4700::1111"} {
		if ranges.Contains(cfIP(t, address)) {
			t.Errorf("%s only exists in the snapshot and must be gone after a refresh", address)
		}
	}

	added := cfStrings(change.added)
	slices.Sort(added)
	if want := []string{"198.51.100.0/24", "2001:db8::/32"}; !slices.Equal(added, want) {
		t.Errorf("added = %v, want %v", added, want)
	}
	if len(change.removed) != 22 {
		t.Errorf("removed %d ranges, want all 22 snapshot ranges", len(change.removed))
	}
	if change.empty() {
		t.Error("a refresh that changed the set must not report an empty change")
	}

	again, err := ranges.refresh(context.Background(), server.feed())
	if err != nil {
		t.Fatal(err)
	}
	if !again.empty() {
		t.Errorf("an unchanged feed must report no change, got %+v", again)
	}
}

func TestCloudflareRefreshKeepsTheOldSetOnAnyFailure(t *testing.T) {
	cases := []struct {
		name   string
		v4, v6 string
		down   bool
		want   string
	}{
		{"invalid IPv6 list", "198.51.100.0/24\n", "not-a-cidr\n", false, "IPv6 list"},
		{"invalid IPv4 list", "garbage\n", "2001:db8::/32\n", false, "IPv4 list"},
		{"empty IPv4 list", "", "2001:db8::/32\n", false, "IPv4 list"},
		{"empty IPv6 list", "198.51.100.0/24\n", "", false, "IPv6 list"},
		{"reserved range injected", "198.51.100.0/24\n10.0.0.0/8\n", "2001:db8::/32\n", false, "IPv4 list"},
		{"server down", "198.51.100.0/24\n", "2001:db8::/32\n", true, "IPv4 list"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newCFFeedServer(t, tc.v4, tc.v6)
			server.setFailing(tc.down)
			ranges := NewCloudflareRanges()
			before := ranges.Prefixes()

			if _, err := ranges.refresh(context.Background(), server.feed()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error mentioning %q", err, tc.want)
			}
			if !slices.Equal(ranges.Prefixes(), before) {
				t.Fatalf("a failed refresh must leave the set untouched, got %v", cfStrings(ranges.Prefixes()))
			}
			if ranges.Contains(cfIP(t, "198.51.100.7")) {
				t.Fatal("a half-valid refresh must not adopt the new IPv4 list")
			}
			if !ranges.Contains(cfIP(t, "173.245.48.10")) {
				t.Fatal("the previous list must keep being trusted")
			}
		})
	}
}

func TestDiffCloudflare(t *testing.T) {
	before := cfPrefixes("192.0.2.0/24", "198.51.100.0/24")
	after := cfPrefixes("198.51.100.0/24", "203.0.113.0/24")

	change := diffCloudflare(before, after)
	if got := cfStrings(change.added); !slices.Equal(got, []string{"203.0.113.0/24"}) {
		t.Errorf("added = %v", got)
	}
	if got := cfStrings(change.removed); !slices.Equal(got, []string{"192.0.2.0/24"}) {
		t.Errorf("removed = %v", got)
	}
	if change.empty() {
		t.Error("a real difference must not be empty")
	}
	if !diffCloudflare(before, before).empty() {
		t.Error("identical lists must produce an empty change")
	}
}

func TestCloudflareNextIntervalStaysWithinTenPercent(t *testing.T) {
	timing := cloudflareTiming{interval: 24 * time.Hour, minRetry: time.Minute, maxRetry: time.Hour}
	low, high := timing.interval-timing.interval/10, timing.interval+timing.interval/10
	first := timing.nextInterval()
	varied := false
	for i := 0; i < 2000; i++ {
		got := timing.nextInterval()
		if got < low || got > high {
			t.Fatalf("nextInterval() = %s, outside %s..%s", got, low, high)
		}
		varied = varied || got != first
	}
	if !varied {
		t.Fatal("the polling interval must carry jitter")
	}

	tiny := cloudflareTiming{interval: 9}
	if got := tiny.nextInterval(); got != 9 {
		t.Fatalf("an interval too small for jitter must be returned as is, got %s", got)
	}
}

func TestCloudflareRetryDelayDoublesUntilTheCap(t *testing.T) {
	timing := cloudflareTiming{interval: 24 * time.Hour, minRetry: time.Minute, maxRetry: time.Hour}
	for failures, want := range map[int]time.Duration{
		1:  time.Minute,
		2:  2 * time.Minute,
		3:  4 * time.Minute,
		6:  32 * time.Minute,
		7:  time.Hour,
		50: time.Hour,
	} {
		if got := timing.retryDelay(failures); got != want {
			t.Errorf("retryDelay(%d) = %s, want %s", failures, got, want)
		}
	}
}

func TestCloudflareRunTracksTheFeedAndSurvivesOutages(t *testing.T) {
	server := newCFFeedServer(t, "198.51.100.0/24\n", "2001:db8::/32\n")
	ranges := NewCloudflareRanges()
	logs := &cfLogBuffer{}
	first, second, third := cfIP(t, "198.51.100.7"), cfIP(t, "192.0.2.5"), cfIP(t, "203.0.113.9")
	snapshot := cfIP(t, "173.245.48.10")

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ranges.run(ctx, server.feed(), cfFastTiming, cfLogger(logs))
	}()

	cfWaitFor(t, "the immediate first fetch", func() bool { return ranges.Contains(first) })
	if ranges.Contains(snapshot) {
		t.Fatal("the live list must replace the embedded snapshot")
	}

	server.publish("192.0.2.0/24\n", "2001:db8:1::/48\n")
	cfWaitFor(t, "a changed list to be picked up", func() bool { return ranges.Contains(second) && !ranges.Contains(first) })

	server.setFailing(true)
	cfWaitFor(t, "a logged failure", func() bool { return strings.Contains(logs.String(), "更新失敗，沿用上一份名單") })
	attempts := server.requests()
	cfWaitFor(t, "retries to continue", func() bool { return server.requests() >= attempts+3 })
	if !ranges.Contains(second) || ranges.Contains(first) {
		t.Fatal("an outage must keep serving the last good list")
	}

	server.publish("203.0.113.0/24\n", "2001:db8:2::/48\n")
	server.setFailing(false)
	cfWaitFor(t, "recovery after the outage", func() bool { return ranges.Contains(third) && !ranges.Contains(second) })

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop after its context was cancelled")
	}
	if !strings.Contains(logs.String(), "Cloudflare IP 範圍已更新") {
		t.Errorf("applied updates must be logged, got:\n%s", logs.String())
	}
}

func TestCloudflareSwapNeverHidesAnAddressPresentInBothLists(t *testing.T) {
	const listA, listB = "198.51.100.0/24\n192.0.2.0/24\n", "198.51.100.0/24\n203.0.113.0/24\n"
	shared := cfIP(t, "198.51.100.7")
	server := newCFFeedServer(t, listA, "2001:db8::/32\n")
	ranges := NewCloudflareRanges()
	if _, err := ranges.refresh(context.Background(), server.feed()); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var readers sync.WaitGroup
	var misses atomic.Int32
	defer readers.Wait()
	defer cancel()
	for i := 0; i < 4; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for ctx.Err() == nil {
				if !ranges.Contains(shared) {
					misses.Add(1)
				}
				runtime.Gosched()
			}
		}()
	}

	for i := 0; i < 40; i++ {
		body := listA
		if i%2 == 0 {
			body = listB
		}
		server.publish(body, "2001:db8::/32\n")
		if _, err := ranges.refresh(context.Background(), server.feed()); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	readers.Wait()
	if misses.Load() != 0 {
		t.Fatalf("an address in both lists vanished %d times during a swap", misses.Load())
	}
}

func TestCloudflareStartRefreshStartsOnce(t *testing.T) {
	server := newCFFeedServer(t, "198.51.100.0/24\n", "2001:db8::/32\n")
	ranges := NewCloudflareRanges()
	logs := &cfLogBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	if !ranges.startRefresh(ctx, server.feed(), cfFastTiming, cfLogger(logs)) {
		t.Fatal("the first call must start the refresher")
	}
	if ranges.startRefresh(ctx, server.feed(), cfFastTiming, cfLogger(logs)) {
		t.Fatal("a second call must not start another refresher")
	}
	if !strings.Contains(logs.String(), "已信任 Cloudflare 邊緣網段") {
		t.Errorf("startup must be logged, got:\n%s", logs.String())
	}
	cfWaitFor(t, "the refresher to fetch", func() bool { return ranges.Contains(cfIP(t, "198.51.100.7")) })
}

func TestCloudflareStartRefreshIgnoresMissingRanges(t *testing.T) {
	var ranges *CloudflareRanges
	if ranges.startRefresh(context.Background(), cloudflareFeed{}, cloudflareTiming{}, nil) {
		t.Error("nil ranges have nothing to refresh")
	}
	if (Policy{}).StartCloudflareRefresh(context.Background(), nil) {
		t.Error("a policy without Cloudflare support has nothing to refresh")
	}
}

func TestCloudflareStartRefreshWarnsWhenNothingIsTrusted(t *testing.T) {
	server := newCFFeedServer(t, "198.51.100.0/24\n", "2001:db8::/32\n")
	server.setFailing(true)
	ranges := &CloudflareRanges{}
	logs := &cfLogBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	if !ranges.startRefresh(ctx, server.feed(), cfFastTiming, cfLogger(logs)) {
		t.Fatal("an empty set must still be refreshed")
	}
	if !strings.Contains(logs.String(), "內建網段快照不可用") {
		t.Errorf("an unusable snapshot must be reported, got:\n%s", logs.String())
	}
	if ranges.Contains(cfIP(t, "173.245.48.10")) {
		t.Fatal("nothing may be trusted before a successful refresh")
	}

	server.setFailing(false)
	cfWaitFor(t, "the empty set to heal", func() bool { return ranges.Contains(cfIP(t, "198.51.100.7")) })
}

func TestCloudflareFromEnv(t *testing.T) {
	const key = "VIDORA_TRUST_CLOUDFLARE_IPS"
	cases := []struct {
		name    string
		set     bool
		value   string
		want    bool
		wantErr bool
	}{
		{"unset", false, "", false, false},
		{"blank", true, "", false, false},
		{"zero", true, "0", false, false},
		{"one", true, "1", true, false},
		{"two", true, "2", false, true},
		{"padded", true, " 1", false, true},
		{"word", true, "true", false, true},
		{"yes", true, "yes", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(key, tc.value)
			if !tc.set {
				os.Unsetenv(key)
			}
			got, err := cloudflareFromEnv()
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), key+" must be 0 or 1") {
					t.Fatalf("got %v, want a 0-or-1 error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestValidJA4(t *testing.T) {
	for _, value := range []string{
		"t13d1516h2_8daaf6152771_b186095e22b6",
		"q13d0310h3_55b375c5d22e_cd85d2d88918",
		"a",
		strings.Repeat("a", 64),
	} {
		if !validJA4(value) {
			t.Errorf("%q must be accepted", value)
		}
	}
	for _, value := range []string{
		"",
		strings.Repeat("a", 65),
		"-",
		"a b",
		"a\nb",
		"t13d1516h2_8daaf6152771_b186095e22b6\n",
		" t13d1516h2",
		"t13d1516h2-8daaf6152771",
		"<script>",
		`a"b`,
		"指紋",
	} {
		if validJA4(value) {
			t.Errorf("%q must be rejected", value)
		}
	}
}
