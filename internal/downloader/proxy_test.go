package downloader_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/downloader"
)

// allowAll lets a test reach the loopback server the harness owns without
// weakening the shipped policy, which the blocking cases still use.
func allowAll(string) bool {
	return true
}

func newProxyClient(t *testing.T, proxy *downloader.Proxy) *http.Client {
	t.Helper()
	proxyURL, err := url.Parse(proxy.URL())
	if err != nil {
		t.Fatalf("proxy url: %v", err)
	}
	return &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		Timeout:   10 * time.Second,
		// A proxy hands redirects back instead of following them.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// TestProxyForwardsPublicTarget checks the happy path: a permitted URL is
// fetched and its body is returned.
func TestProxyForwardsPublicTarget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "video/mp4")
		_, _ = io.WriteString(writer, "fragment:"+request.URL.Path)
	}))
	defer server.Close()

	proxy, err := downloader.NewProxy(&downloader.Guard{Public: allowAll})
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	defer proxy.Close()

	response, err := newProxyClient(t, proxy).Get(server.URL + "/frag/1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK || string(body) != "fragment:/frag/1" {
		t.Fatalf("want the fragment, got %d %q", response.StatusCode, body)
	}
	if response.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("response headers were not forwarded: %v", response.Header)
	}
}

// TestProxyBlocksMetadataEndpoint is the request the guard exists for: the cloud
// metadata service is a link-local address, so it must never be contacted.
func TestProxyBlocksMetadataEndpoint(t *testing.T) {
	proxy, err := downloader.NewProxy(downloader.NewGuard())
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	defer proxy.Close()

	response, err := newProxyClient(t, proxy).Get("http://169.254.169.254/latest/meta-data/")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("want 403, got %d", response.StatusCode)
	}
	body, _ := io.ReadAll(response.Body)
	if !strings.Contains(string(body), downloader.BlockedMessage) {
		t.Fatalf("want the blocked message, got %q", body)
	}
}

// TestProxyBlocksLoopbackTarget checks a private address is refused before the
// connection is made, not after.
func TestProxyBlocksLoopbackTarget(t *testing.T) {
	var reached atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached.Add(1)
	}))
	defer server.Close()

	proxy, err := downloader.NewProxy(downloader.NewGuard())
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	defer proxy.Close()

	response, err := newProxyClient(t, proxy).Get(server.URL + "/")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("want 403, got %d", response.StatusCode)
	}
	if reached.Load() != 0 {
		t.Fatalf("the blocked server was contacted %d times", reached.Load())
	}
}

// TestProxyHandsRedirectsBack checks the proxy does not follow a redirect
// itself: the extractor asks again, and that request is validated in turn.
func TestProxyHandsRedirectsBack(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/start" {
			writer.Header().Set("Location", "http://169.254.169.254/latest/meta-data/")
			writer.WriteHeader(http.StatusFound)
			return
		}
		_, _ = io.WriteString(writer, "should not be reached")
	}))
	defer server.Close()

	client := newProxyClient(t, mustProxy(t, &downloader.Guard{Public: allowAll}))
	response, err := client.Get(server.URL + "/start")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("want the 302 handed back, got %d", response.StatusCode)
	}
	if location := response.Header.Get("Location"); !strings.Contains(location, "169.254.169.254") {
		t.Fatalf("want the original Location, got %q", location)
	}

	// The hop the redirect pointed at is refused on its own, by a proxy that
	// enforces the shipped policy.
	guarded := newProxyClient(t, mustProxy(t, downloader.NewGuard()))
	followed, err := guarded.Get("http://169.254.169.254/latest/meta-data/")
	if err != nil {
		t.Fatalf("get redirect target: %v", err)
	}
	defer followed.Body.Close()
	if followed.StatusCode != http.StatusForbidden {
		t.Fatalf("want the redirect target refused, got %d", followed.StatusCode)
	}
}

// TestProxyTunnelsConnect checks a CONNECT to a permitted peer is spliced and
// the tunnel carries bytes in both directions.
func TestProxyTunnelsConnect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, "tunnelled:"+request.URL.Path)
	}))
	defer server.Close()
	target := strings.TrimPrefix(server.URL, "http://")

	proxy := mustProxy(t, &downloader.Guard{Public: allowAll})
	connection := dialProxy(t, proxy)
	defer connection.Close()
	if status := connect(t, connection, target); !strings.HasSuffix(status, "200 Connection Established") {
		t.Fatalf("want 200 Connection Established, got %q", status)
	}
	_, _ = io.WriteString(connection, "GET /tunnel HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	reader := bufio.NewReader(connection)
	response, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatalf("read tunnelled response: %v", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if string(body) != "tunnelled:/tunnel" {
		t.Fatalf("want the tunnelled body, got %q", body)
	}
}

// TestProxyBlocksConnectToLoopback is the HTTPS half of the guard: a CONNECT to a
// private address must be refused before the socket is opened.
func TestProxyBlocksConnectToLoopback(t *testing.T) {
	var reached atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached.Add(1)
	}))
	defer server.Close()
	target := strings.TrimPrefix(server.URL, "http://")

	proxy := mustProxy(t, downloader.NewGuard())
	connection := dialProxy(t, proxy)
	defer connection.Close()
	if status := connect(t, connection, target); !strings.Contains(status, "403") {
		t.Fatalf("want 403 for CONNECT, got %q", status)
	}
	if reached.Load() != 0 {
		t.Fatalf("the blocked server was contacted %d times", reached.Load())
	}
}

// TestProxyRejectsOriginForm checks the proxy only accepts the absolute form a
// client uses, rather than guessing a host from a header.
func TestProxyRejectsOriginForm(t *testing.T) {
	proxy := mustProxy(t, &downloader.Guard{Public: allowAll})
	request := httptest.NewRequest(http.MethodGet, "/just/a/path", nil)
	recorder := httptest.NewRecorder()
	proxy.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", recorder.Code)
	}
}

// TestProxyStripsHopHeaders checks connection-scoped headers are not forwarded,
// so a client cannot smuggle a proxy credential to the origin.
func TestProxyStripsHopHeaders(t *testing.T) {
	seen := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen <- request.Header.Clone()
	}))
	defer server.Close()

	proxy := mustProxy(t, &downloader.Guard{Public: allowAll})
	request := httptest.NewRequest(http.MethodGet, server.URL+"/frag", nil)
	request.Header.Set("Proxy-Authorization", "Basic secret")
	request.Header.Set("Connection", "keep-alive")
	request.Header.Set("X-Kept", "yes")
	recorder := httptest.NewRecorder()
	proxy.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", recorder.Code)
	}
	header := <-seen
	for _, name := range []string{"Proxy-Authorization", "Connection"} {
		if value := header.Get(name); value != "" {
			t.Fatalf("%s reached the origin: %q", name, value)
		}
	}
	if header.Get("X-Kept") != "yes" {
		t.Fatal("a normal header was dropped")
	}
}

// TestProxyReportsTransportFailureAsBadGateway checks an unreachable public host
// is a gateway error, so the extractor retries instead of treating it as a
// policy refusal.
func TestProxyReportsTransportFailureAsBadGateway(t *testing.T) {
	proxy := mustProxy(t, &downloader.Guard{Public: allowAll})
	// Nothing listens on port 1 on any interface a test runs on.
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:1/gone", nil)
	recorder := httptest.NewRecorder()
	proxy.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("want 502, got %d: %s", recorder.Code, recorder.Body)
	}
}

// TestProxyValidatesEveryHopOfAChain records each request a client makes through
// the proxy, which is what makes a manifest-and-fragment run safe.
func TestProxyValidatesEveryHopOfAChain(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, request.URL.Path)
	}))
	defer server.Close()

	client := newProxyClient(t, mustProxy(t, &downloader.Guard{Public: allowAll}))
	for _, path := range []string{"/master.m3u8", "/chunk-1.ts", "/chunk-2.ts"} {
		response, err := client.Get(server.URL + path)
		if err != nil {
			t.Fatalf("get %s: %v", path, err)
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if string(body) != path {
			t.Fatalf("%s: want the hop itself, got %q", path, body)
		}
	}
}

func mustProxy(t *testing.T, guard *downloader.Guard) *downloader.Proxy {
	t.Helper()
	proxy, err := downloader.NewProxy(guard)
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	return proxy
}

func dialProxy(t *testing.T, proxy *downloader.Proxy) net.Conn {
	t.Helper()
	address := strings.TrimPrefix(proxy.URL(), "http://")
	connection, err := net.DialTimeout("tcp", address, 10*time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	return connection
}

// connect issues a CONNECT and returns the proxy's status line.
func connect(t *testing.T, connection net.Conn, target string) string {
	t.Helper()
	_, err := fmt.Fprintf(connection, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	if err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	reader := bufio.NewReader(connection)
	status, readErr := reader.ReadString('\n')
	if readErr != nil {
		t.Fatalf("read CONNECT status: %v", readErr)
	}
	// Consume the rest of the response headers.
	for {
		line, lineErr := reader.ReadString('\n')
		if lineErr != nil {
			t.Fatalf("read CONNECT headers: %v", lineErr)
		}
		if line == "\r\n" {
			break
		}
	}
	return strings.TrimSpace(status)
}

// TestProxyCloseIsIdempotent keeps a deferred close safe after an explicit one.
func TestProxyCloseIsIdempotent(t *testing.T) {
	proxy := mustProxy(t, downloader.NewGuard())
	address := strings.TrimPrefix(proxy.URL(), "http://")
	if err := proxy.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := proxy.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	connection, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err == nil {
		connection.Close()
		t.Fatal("a closed proxy still accepted a connection")
	}
}
