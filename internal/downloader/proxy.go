package downloader

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
)

// hopHeaders are the connection-scoped headers a proxy must not forward.
var hopHeaders = []string{
	"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
	"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

// Proxy is a forward proxy that keeps every request the extractor makes on the
// guard: the start URL, each redirect target, every manifest and every fragment.
//
// The point is that yt-dlp does its own DNS lookups, follows its own redirects
// and fetches secondary media URLs the caller never sees. Validating only the
// start URL, as an HTTP client wrapper would, leaves all of that unguarded.
// Routing the subprocess through this proxy means a request either reaches a
// public peer or fails, whatever yt-dlp decided to fetch.
type Proxy struct {
	guard    *Guard
	client   *http.Client
	listener net.Listener
	server   *http.Server
	url      string

	closeOnce sync.Once
}

// NewProxy starts a proxy on a loopback port. The caller must close it.
func NewProxy(guard *Guard) (*Proxy, error) {
	if guard == nil {
		guard = NewGuard()
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	proxy := &Proxy{
		guard:    guard,
		listener: listener,
		// A proxy hands redirects back to its client instead of following them,
		// so the extractor asks again and the new hop is validated in turn.
		// There is also no overall deadline: a fragment may take a while and the
		// connection deadline on the dial already bounds the start.
		client: &http.Client{
			Transport:     guard.newTransport(),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		server: &http.Server{
			Handler:           nil,
			ReadHeaderTimeout: requestTimeout,
		},
	}
	proxy.url = "http://" + listener.Addr().String()
	proxy.server.Handler = proxy
	go func() {
		// Serve only fails on listener errors; a panic here must not end the
		// process either (審查 B12) — the proxy then simply stops accepting.
		defer func() { _ = recover() }()
		_ = proxy.server.Serve(listener)
	}()
	return proxy, nil
}

// URL is the value to hand the extractor, e.g. "http://127.0.0.1:53111".
func (proxy *Proxy) URL() string {
	return proxy.url
}

// Close stops the proxy. Connections already tunnelled are closed by their own
// handlers when either side ends.
func (proxy *Proxy) Close() error {
	var err error
	proxy.closeOnce.Do(func() {
		err = proxy.server.Close()
		if listenerErr := proxy.listener.Close(); err == nil && listenerErr != nil && !errors.Is(listenerErr, net.ErrClosed) {
			err = listenerErr
		}
	})
	return err
}

// ServeHTTP refuses a request whose target is not public, and forwards the ones
// that are.
func (proxy *Proxy) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodConnect {
		proxy.tunnel(writer, request)
		return
	}
	proxy.forward(writer, request)
}

func (proxy *Proxy) forward(writer http.ResponseWriter, request *http.Request) {
	if request.URL == nil || request.URL.Host == "" {
		http.Error(writer, "代理需要完整網址。", http.StatusBadRequest)
		return
	}
	target, err := proxy.guard.Validate(request.Context(), request.URL.String())
	if err != nil {
		http.Error(writer, err.Error(), statusFor(err))
		return
	}
	outbound, err := http.NewRequestWithContext(request.Context(), request.Method, target, request.Body)
	if err != nil {
		http.Error(writer, invalidFormatMessage, http.StatusBadRequest)
		return
	}
	outbound.Header = request.Header.Clone()
	for _, header := range hopHeaders {
		outbound.Header.Del(header)
	}
	// Ask for an unencoded body so the byte limit the downloader enforces counts
	// what the caller will actually store.
	outbound.Header.Del("Accept-Encoding")

	response, err := proxy.client.Do(outbound)
	if err != nil {
		http.Error(writer, err.Error(), statusFor(err))
		return
	}
	defer response.Body.Close()

	header := writer.Header()
	for name, values := range response.Header {
		if isHopHeader(name) {
			continue
		}
		for _, value := range values {
			header.Add(name, value)
		}
	}
	writer.WriteHeader(response.StatusCode)
	_, _ = io.Copy(writer, response.Body)
}

// tunnel carries a CONNECT to a validated public peer, then splices bytes.
func (proxy *Proxy) tunnel(writer http.ResponseWriter, request *http.Request) {
	if _, _, err := net.SplitHostPort(request.Host); err != nil {
		http.Error(writer, invalidFormatMessage, http.StatusBadRequest)
		return
	}
	if _, err := proxy.guard.Validate(request.Context(), "https://"+request.Host+"/"); err != nil {
		http.Error(writer, err.Error(), statusFor(err))
		return
	}
	dialer := &net.Dialer{Timeout: requestTimeout}
	upstream, err := guardedDial(dialer, proxy.guard.public)(request.Context(), "tcp", request.Host)
	if err != nil {
		http.Error(writer, err.Error(), statusFor(err))
		return
	}
	hijacker, ok := writer.(http.Hijacker)
	if !ok {
		upstream.Close()
		http.Error(writer, unreachableMessage, http.StatusInternalServerError)
		return
	}
	client, buffered, err := hijacker.Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	if _, err := fmt.Fprint(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		client.Close()
		upstream.Close()
		return
	}
	done := make(chan struct{}, 2)
	go func() {
		// A panic must still release the parent's wait below (審查 B12).
		defer func() { _ = recover(); done <- struct{}{} }()
		_, _ = io.Copy(upstream, buffered)
		closeWrite(upstream)
	}()
	go func() {
		defer func() { _ = recover(); done <- struct{}{} }()
		_, _ = io.Copy(client, upstream)
		client.Close()
	}()
	<-done
	<-done
	upstream.Close()
}

// closeWrite half-closes a stream so the peer sees end-of-body while the other
// direction keeps flowing.
func closeWrite(connection net.Conn) {
	if tcp, ok := connection.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
		return
	}
	connection.Close()
}

func isHopHeader(name string) bool {
	for _, header := range hopHeaders {
		if http.CanonicalHeaderKey(header) == http.CanonicalHeaderKey(name) {
			return true
		}
	}
	return false
}

// statusFor reports a refusal as forbidden and a transport problem as a bad
// gateway, so the extractor retries what is worth retrying.
func statusFor(err error) int {
	if IsBlocked(err) {
		return http.StatusForbidden
	}
	return http.StatusBadGateway
}
