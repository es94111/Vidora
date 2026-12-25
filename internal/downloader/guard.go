// Package downloader is the Go side of the video importer.
//
// PR-10c ports `vidora/downloader.py`: the SSRF guard that decides which URLs
// may be fetched, the HTTP hop-by-hop validation, the size and duration limits
// and the yt-dlp helpers. The port keeps the Python messages and refusals
// because they are what the API returns to a user.
package downloader

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The strings below are user-visible and therefore part of the contract.
const (
	// BlockedMessage refuses a local, private or otherwise internal address.
	BlockedMessage = "無法匯入本機或內部網路網址。"
	// SizeLimitMessage refuses a video above the byte limit.
	SizeLimitMessage = "影片超過匯入上限。"
	// DurationLimitMessage refuses a video above the duration limit.
	DurationLimitMessage = "影片片長超過匯入上限。"

	invalidFormatMessage     = "影片網址格式不正確。"
	schemeMessage            = "請輸入公開的 HTTP 或 HTTPS 影片網址。"
	portMessage              = "影片網址的連接埠不正確。"
	unreachableMessage       = "無法連線到這個影片網址。"
	unreachableReasonMessage = "無法連線到這個影片網址："
	redirectMissingMessage   = "影片網址的重新導向缺少目標。"
	tooManyRedirectsMessage  = "影片網址重新導向次數過多。"
	httpStatusMessage        = "無法連線到這個影片網址（HTTP %d）。"
)

// MaxRedirects bounds a redirect chain, matching MAX_REDIRECTS in Python.
const MaxRedirects = 5

// UserAgent identifies the importer to the media host.
const UserAgent = "Vidora/1.0 (+video import)"

// requestTimeout is the per-request timeout Python passed to urlopen.
const requestTimeout = 20 * time.Second

// VideoExtensions are the container extensions the importer will keep.
var VideoExtensions = map[string]bool{
	".mp4": true, ".m4v": true, ".mov": true, ".webm": true,
	".mkv": true, ".avi": true, ".mpg": true, ".mpeg": true,
}

// RedirectStatuses are the status codes that count as a redirect.
var RedirectStatuses = map[int]bool{
	301: true, 302: true, 303: true, 307: true, 308: true,
}

// ValidationError reports a URL the importer will not use. The message is shown
// to the user verbatim, so it is never wrapped in extra detail.
type ValidationError struct {
	Message string
}

func (err *ValidationError) Error() string {
	return err.Message
}

// BlockedError is the ValidationError for a local or internal address. Callers
// can tell it apart with errors.As instead of matching on the message.
type BlockedError struct {
	ValidationError
}

// Error always reports the blocked message, so a caller that builds a zero value
// still says something a user can read.
func (err *BlockedError) Error() string {
	return BlockedMessage
}

func newBlockedError() *BlockedError {
	return &BlockedError{ValidationError{Message: BlockedMessage}}
}

// SizeLimitError reports a video above the byte limit.
type SizeLimitError struct{}

func (err *SizeLimitError) Error() string {
	return SizeLimitMessage
}

// DurationLimitError reports a video above the duration limit.
type DurationLimitError struct{}

func (err *DurationLimitError) Error() string {
	return DurationLimitMessage
}

func invalidFormat() *ValidationError {
	return &ValidationError{Message: invalidFormatMessage}
}

// Resolver returns the addresses a hostname resolves to. Tests inject one so
// the recorded Python answers can be compared without real DNS.
type Resolver func(ctx context.Context, hostname string) ([]string, error)

// DefaultResolver uses the process resolver, which is what getaddrinfo did.
func DefaultResolver(ctx context.Context, hostname string) ([]string, error) {
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", hostname)
	if err != nil {
		return nil, err
	}
	result := make([]string, 0, len(addresses))
	for _, address := range addresses {
		text := address.String()
		if address.Is4In6() {
			text = address.Unmap().String()
		}
		result = append(result, text)
	}
	return result, nil
}

// Doer performs one HTTP request so a test can answer without a network.
type Doer interface {
	Do(request *http.Request) (*http.Response, error)
}

// Guard applies the importer's address policy: which names resolve, which
// addresses may be contacted, and how many redirects are followed.
type Guard struct {
	// Resolve answers hostname lookups. Nil means DefaultResolver.
	Resolve Resolver
	// Public decides whether an address may be contacted. Nil means
	// IsPublicAddress. It is a field so a test can reach a loopback server
	// without weakening the shipped policy.
	Public func(address string) bool

	mutex  sync.Mutex
	client *http.Client
}

// NewGuard returns a guard that uses the process resolver.
func NewGuard() *Guard {
	return &Guard{Resolve: DefaultResolver}
}

func (guard *Guard) public(address string) bool {
	if guard == nil || guard.Public == nil {
		return IsPublicAddress(address)
	}
	return guard.Public(address)
}

func (guard *Guard) resolver() Resolver {
	if guard == nil || guard.Resolve == nil {
		return DefaultResolver
	}
	return guard.Resolve
}

// Validate refuses a URL that is not a public HTTP(S) target and returns the
// form urllib.parse.urlunsplit would have produced.
func (guard *Guard) Validate(ctx context.Context, raw string) (string, error) {
	parts, err := urlsplit(raw, "")
	if err != nil {
		return "", invalidFormat()
	}
	hostname, port, err := hostnamePort(parts)
	if err != nil {
		return "", invalidFormat()
	}
	if parts.scheme != "http" && parts.scheme != "https" {
		return "", &ValidationError{Message: schemeMessage}
	}
	if hostname == "" || parts.credentials() {
		return "", &ValidationError{Message: schemeMessage}
	}
	if port != nil && (*port < 1 || *port > 65535) {
		return "", &ValidationError{Message: portMessage}
	}
	host := strings.ToLower(strings.TrimRight(hostname, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return "", newBlockedError()
	}
	addresses, err := guard.resolver()(ctx, host)
	if err != nil {
		return "", &ValidationError{Message: unreachableMessage}
	}
	if len(addresses) == 0 {
		return "", newBlockedError()
	}
	for _, address := range addresses {
		if !guard.public(address) {
			return "", newBlockedError()
		}
	}
	return urlunsplit(parts), nil
}

// hostnamePort mirrors reading .hostname and .port off a SplitResult, where a
// malformed port is a format error rather than a port error.
func hostnamePort(parts splitResult) (string, *int, error) {
	port, err := parts.port()
	if err != nil {
		return "", nil, err
	}
	return parts.hostname(), port, nil
}

// LocationTarget resolves one redirect target and validates it before it is
// ever contacted, which is what closes the "public name, private hop" gap.
func (guard *Guard) LocationTarget(ctx context.Context, current, location string) (string, error) {
	if location == "" {
		return "", &ValidationError{Message: redirectMissingMessage}
	}
	target, err := urljoin(current, location)
	if err != nil {
		return "", invalidFormat()
	}
	return guard.Validate(ctx, target)
}

// Follow walks a redirect chain, validating every hop, and returns the final
// public target. The caller hands that target to the downloader.
func (guard *Guard) Follow(ctx context.Context, raw string) (string, error) {
	return guard.FollowWith(ctx, raw, guard.httpClient())
}

// FollowWith is Follow with an injected Doer, so a test can script the hops.
func (guard *Guard) FollowWith(ctx context.Context, raw string, doer Doer) (string, error) {
	target, err := guard.Validate(ctx, raw)
	if err != nil {
		return "", err
	}
	for range MaxRedirects + 1 {
		request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if requestErr != nil {
			return "", invalidFormat()
		}
		request.Header.Set("Range", "bytes=0-0")
		request.Header.Set("User-Agent", UserAgent)
		request.Header.Set("Accept", "*/*")
		response, doErr := doer.Do(request)
		if doErr != nil {
			var blocked *BlockedError
			if errors.As(doErr, &blocked) {
				return "", blocked
			}
			return "", &ValidationError{Message: transportMessage(doErr)}
		}
		status := response.StatusCode
		location := response.Header.Get("Location")
		response.Body.Close()
		if status >= 200 && status < 300 {
			return target, nil
		}
		if !RedirectStatuses[status] {
			return "", &ValidationError{Message: fmt.Sprintf(httpStatusMessage, status)}
		}
		target, err = guard.LocationTarget(ctx, target, location)
		if err != nil {
			return "", err
		}
	}
	return "", &ValidationError{Message: tooManyRedirectsMessage}
}

// Transport errors can include a full URL or response text even inside a
// url.Error. Only emit known messages, including in responses to the extractor.
func transportMessage(err error) string {
	if IsBlocked(err) {
		return BlockedMessage
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		err = urlErr.Err
	}
	if errors.Is(err, syscall.ECONNREFUSED) || err.Error() == "connection refused" {
		return unreachableReasonMessage + "connection refused"
	}
	return unreachableMessage
}

// httpClient is the guarded client, built once per guard.
func (guard *Guard) httpClient() *http.Client {
	guard.mutex.Lock()
	defer guard.mutex.Unlock()
	if guard.client == nil {
		guard.client = guard.NewClient()
	}
	return guard.client
}

// newTransport is the transport every guarded client shares.
func (guard *Guard) newTransport() *http.Transport {
	return &http.Transport{
		// No proxy: an environment proxy would make the request from somewhere
		// the peer check cannot see.
		Proxy:               nil,
		DialContext:         guard.guardedDial,
		TLSHandshakeTimeout: requestTimeout,
	}
}

// checkRedirect validates every hop before it is followed.
func (guard *Guard) checkRedirect(request *http.Request, via []*http.Request) error {
	if len(via) >= MaxRedirects {
		return &ValidationError{Message: tooManyRedirectsMessage}
	}
	_, err := guard.Validate(request.Context(), request.URL.String())
	return err
}

// NewClient returns an HTTP client whose dials and redirects both go through
// the guard.
func (guard *Guard) NewClient() *http.Client {
	return &http.Client{
		Transport:     guard.newTransport(),
		Timeout:       requestTimeout,
		CheckRedirect: guard.checkRedirect,
	}
}

// IsBlocked reports whether a validated URL was refused for its address rather
// than for its shape or the network.
func IsBlocked(err error) bool {
	var blocked *BlockedError
	return errors.As(err, &blocked)
}

// ControlContext gets the numeric address selected by net.Dialer for each
// connection attempt, after DNS resolution but before the socket connects.
func (guard *Guard) checkDialAddress(_ context.Context, _ string, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil || !guard.public(host) {
		return newBlockedError()
	}
	return nil
}

// Both HTTP requests and CONNECT tunnels also verify the actual peer.
func (guard *Guard) guardedDial(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: requestTimeout, ControlContext: guard.checkDialAddress}
	connection, err := dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	peer, ok := connection.RemoteAddr().(*net.TCPAddr)
	if !ok || !guard.public(peer.IP.String()) {
		connection.Close()
		return nil, newBlockedError()
	}
	return connection, nil
}
