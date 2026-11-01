package downloader_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/downloader"
)

// route is one scripted hop for fakeDoer.
type route struct {
	status   int
	location string
}

// fakeDoer answers requests from a script and remembers what was asked.
type fakeDoer struct {
	routes  map[string]route
	failure error

	mutex    sync.Mutex
	requests []string
}

func (doer *fakeDoer) Do(request *http.Request) (*http.Response, error) {
	doer.mutex.Lock()
	doer.requests = append(doer.requests, request.URL.String())
	doer.mutex.Unlock()

	if doer.failure != nil {
		return nil, doer.failure
	}
	hop, ok := doer.routes[request.URL.Path]
	if !ok {
		return nil, errors.New("unexpected request to " + request.URL.String())
	}
	header := http.Header{}
	if hop.location != "" {
		header.Set("Location", hop.location)
	}
	return &http.Response{
		StatusCode: hop.status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader("")),
	}, nil
}

func (doer *fakeDoer) seen() []string {
	doer.mutex.Lock()
	defer doer.mutex.Unlock()
	return append([]string(nil), doer.requests...)
}

// publicLookup resolves the test names to documented example addresses.
func publicLookup(_ context.Context, host string) ([]string, error) {
	switch host {
	case "cdn.example.com", "other.example.com":
		return []string{"93.184.216.34"}, nil
	case "169.254.169.254":
		return []string{"169.254.169.254"}, nil
	case "internal.example.com":
		return []string{"10.0.0.5"}, nil
	case "rebind.example.com":
		// First answer is public; the connection then lands somewhere else,
		// which only the post-connect peer check can catch.
		return []string{"93.184.216.34", "127.0.0.1"}, nil
	}
	return nil, errors.New("no dns")
}

func newGuard() *downloader.Guard {
	return &downloader.Guard{Resolve: publicLookup}
}

func TestFollowValidatesEveryHop(t *testing.T) {
	doer := &fakeDoer{routes: map[string]route{
		"/start":     {status: 302, location: "/middle"},
		"/middle":    {status: 301, location: "https://other.example.com/final.mp4"},
		"/final.mp4": {status: 200},
	}}
	target, err := newGuard().FollowWith(context.Background(), "https://cdn.example.com/start", doer)
	if err != nil {
		t.Fatalf("FollowWith: %v", err)
	}
	if want := "https://other.example.com/final.mp4"; target != want {
		t.Fatalf("want %q, got %q", want, target)
	}
	if len(doer.seen()) != 3 {
		t.Fatalf("want 3 requests, got %v", doer.seen())
	}
}

// A redirect that points at a private address must be refused before the request
// is made; the guard is the only thing standing between a public page and the
// metadata endpoint.
func TestFollowRefusesPrivateHopWithoutRequesting(t *testing.T) {
	doer := &fakeDoer{routes: map[string]route{
		"/start": {status: 302, location: "http://169.254.169.254/latest/meta-data/"},
	}}
	_, err := newGuard().FollowWith(context.Background(), "https://cdn.example.com/start", doer)
	var blocked *downloader.BlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("want BlockedError, got %v", err)
	}
	for _, requested := range doer.seen() {
		if strings.Contains(requested, "169.254.169.254") {
			t.Fatalf("metadata endpoint was contacted: %v", doer.seen())
		}
	}
	if len(doer.seen()) != 1 {
		t.Fatalf("want only the first request, got %v", doer.seen())
	}
}

// One private answer among public ones is enough to refuse: a resolver that
// returns both is exactly the rebinding shape.
func TestFollowRefusesMixedAnswers(t *testing.T) {
	doer := &fakeDoer{}
	_, err := newGuard().FollowWith(context.Background(), "https://rebind.example.com/a.mp4", doer)
	var blocked *downloader.BlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("want BlockedError, got %v", err)
	}
	if len(doer.seen()) != 0 {
		t.Fatalf("no request should be made, got %v", doer.seen())
	}
}

func TestFollowRejectsMissingLocation(t *testing.T) {
	doer := &fakeDoer{routes: map[string]route{"/start": {status: 302}}}
	_, err := newGuard().FollowWith(context.Background(), "https://cdn.example.com/start", doer)
	var validation *downloader.ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("want ValidationError, got %v", err)
	}
	if !strings.Contains(err.Error(), "重新導向缺少目標") {
		t.Fatalf("unexpected message: %v", err)
	}
}

func TestFollowAllowsExactlyMaxRedirects(t *testing.T) {
	steps := downloader.MaxRedirects
	routes := map[string]route{}
	for index := 0; index <= steps; index++ {
		if index == steps {
			routes["/hop"+itoa(index)] = route{status: 200}
			continue
		}
		routes["/hop"+itoa(index)] = route{status: 302, location: "/hop" + itoa(index+1)}
	}
	doer := &fakeDoer{routes: routes}
	target, err := newGuard().FollowWith(context.Background(), "https://cdn.example.com/hop0", doer)
	if err != nil {
		t.Fatalf("FollowWith: %v", err)
	}
	if want := "https://cdn.example.com/hop" + itoa(steps); target != want {
		t.Fatalf("want %q, got %q", want, target)
	}
}

func TestFollowStopsAfterMaxRedirects(t *testing.T) {
	routes := map[string]route{}
	for index := 0; index <= downloader.MaxRedirects+1; index++ {
		routes["/hop"+itoa(index)] = route{status: 302, location: "/hop" + itoa(index+1)}
	}
	doer := &fakeDoer{routes: routes}
	_, err := newGuard().FollowWith(context.Background(), "https://cdn.example.com/hop0", doer)
	if err == nil || !strings.Contains(err.Error(), "重新導向次數過多") {
		t.Fatalf("want too-many-redirects, got %v", err)
	}
	if len(doer.seen()) != downloader.MaxRedirects+1 {
		t.Fatalf("want %d requests, got %d", downloader.MaxRedirects+1, len(doer.seen()))
	}
}

func TestFollowReportsErrorStatus(t *testing.T) {
	doer := &fakeDoer{routes: map[string]route{"/gone": {status: 410}}}
	_, err := newGuard().FollowWith(context.Background(), "https://cdn.example.com/gone", doer)
	if err == nil || !strings.Contains(err.Error(), "410") {
		t.Fatalf("want a 410 message, got %v", err)
	}
}

// A blocked peer found while connecting is not a connection problem, so it keeps
// the blocked message instead of the "cannot reach" one.
func TestFollowSurfacesBlockedPeer(t *testing.T) {
	doer := &fakeDoer{failure: &downloader.BlockedError{}}
	_, err := newGuard().FollowWith(context.Background(), "https://cdn.example.com/a.mp4", doer)
	var blocked *downloader.BlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("want BlockedError, got %v", err)
	}
	if err.Error() != downloader.BlockedMessage {
		t.Fatalf("unexpected message: %v", err)
	}
}

func TestFollowReportsUnreachableReason(t *testing.T) {
	cause := errors.New("connection refused")
	doer := &fakeDoer{failure: &url.Error{Op: "Get", URL: "https://cdn.example.com/a.mp4", Err: cause}}
	_, err := newGuard().FollowWith(context.Background(), "https://cdn.example.com/a.mp4", doer)
	if err == nil {
		t.Fatal("want an error")
	}
	if want := "無法連線到這個影片網址：connection refused"; err.Error() != want {
		t.Fatalf("want %q, got %q", want, err.Error())
	}
}

// The guarded client refuses a connection to a private peer even when the URL
// itself was never validated, which is what stops a rebinding name.
func TestClientBlocksLoopbackPeer(t *testing.T) {
	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		hits++
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	for _, target := range []string{server.URL, strings.Replace(server.URL, "127.0.0.1", "localhost", 1)} {
		_, err := newGuard().NewClient().Get(target)
		var blocked *downloader.BlockedError
		if !errors.As(err, &blocked) {
			t.Fatalf("%s: want BlockedError, got %v", target, err)
		}
	}
	if hits != 0 {
		t.Fatalf("the server should never have been reached, got %d hits", hits)
	}
}

func TestCheckRedirectAppliesTheSamePolicy(t *testing.T) {
	client := newGuard().NewClient()
	via := make([]*http.Request, downloader.MaxRedirects)
	request := httptest.NewRequest(http.MethodGet, "https://cdn.example.com/a.mp4", nil)
	if err := client.CheckRedirect(request, via); err == nil ||
		!strings.Contains(err.Error(), "重新導向次數過多") {
		t.Fatalf("want too-many-redirects, got %v", err)
	}

	private := httptest.NewRequest(http.MethodGet, "https://internal.example.com/a.mp4", nil)
	var blocked *downloader.BlockedError
	if err := client.CheckRedirect(private, nil); !errors.As(err, &blocked) {
		t.Fatalf("want BlockedError, got %v", err)
	}

	public := httptest.NewRequest(http.MethodGet, "https://other.example.com/a.mp4", nil)
	if err := client.CheckRedirect(public, nil); err != nil {
		t.Fatalf("public redirect refused: %v", err)
	}
}

func TestValidateRejectsNonAddresses(t *testing.T) {
	for _, address := range []string{"", "not-an-address", "93.184.216.034", "1.2.3.4.5"} {
		if downloader.IsPublicAddress(address) {
			t.Fatalf("%q should not be public", address)
		}
	}
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	return digits
}
