package admin

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/es94111/vidora/internal/ai"
)

// A provider address is called by the server, so a saved value must not be able
// to reach anywhere on the deployment network. Plain HTTP is only accepted for
// loopback and private IPv4 addresses, which is what an operator running a
// local gateway needs.
var (
	localEndpointHosts  = map[string]bool{"localhost": true, "host.docker.internal": true}
	localEndpointSuffix = ".localhost"
	dnsNamePattern      = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)
	portPattern         = regexp.MustCompile(`^[0-9]+$`)
	privateEndpointV4   = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("100.64.0.0/10"),
	}
)

// endpointAuthority is a validated netloc: a host without brackets and its
// optional port.
type endpointAuthority struct {
	host string
	port int
}

func splitEndpointAuthority(authority string) (endpointAuthority, bool) {
	if authority == "" || strings.ContainsAny(authority, `\%@`) {
		return endpointAuthority{}, false
	}
	for _, character := range authority {
		if character <= 0x20 || character == 0x7f || unicode.IsSpace(character) {
			return endpointAuthority{}, false
		}
	}
	portText := ""
	host := ""
	if strings.HasPrefix(authority, "[") {
		end := strings.IndexByte(authority, ']')
		if end < 0 {
			return endpointAuthority{}, false
		}
		host = authority[1:end]
		remainder := authority[end+1:]
		if remainder != "" {
			if !strings.HasPrefix(remainder, ":") {
				return endpointAuthority{}, false
			}
			portText = remainder[1:]
		}
		address, err := netip.ParseAddr(host)
		if err != nil || !address.Is6() {
			return endpointAuthority{}, false
		}
	} else {
		host, portText, _ = strings.Cut(authority, ":")
		if strings.ContainsAny(host, "[]") || strings.Contains(portText, ":") {
			return endpointAuthority{}, false
		}
	}
	if host == "" {
		return endpointAuthority{}, false
	}
	port := 0
	if portText != "" {
		if !portPattern.MatchString(portText) {
			return endpointAuthority{}, false
		}
		parsed, err := strconv.Atoi(portText)
		if err != nil || parsed < 1 || parsed > 65535 {
			return endpointAuthority{}, false
		}
		port = parsed
	}
	return endpointAuthority{host: host, port: port}, true
}

func localEndpointHost(host string) bool {
	if host == "" || !isASCII(host) {
		return false
	}
	host = strings.ToLower(host)
	address, err := netip.ParseAddr(host)
	if err == nil {
		if address.Is6() {
			if address == netip.MustParseAddr("::1") {
				return true
			}
			if address.Is4In6() {
				return address.Unmap().IsLoopback()
			}
			return false
		}
		return address.IsLoopback()
	}
	if !dnsNamePattern.MatchString(host) || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) > 63 {
			return false
		}
	}
	if localEndpointHosts[host] {
		return true
	}
	return len(host) > len(localEndpointSuffix) && strings.HasSuffix(host, localEndpointSuffix)
}

func privateEndpointHost(host string) bool {
	address, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	if address.Is4In6() {
		address = address.Unmap()
	}
	if !address.Is4() {
		return false
	}
	for _, prefix := range privateEndpointV4 {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

func isASCII(value string) bool {
	for _, character := range value {
		if character > 0x7f {
			return false
		}
	}
	return true
}

// BaseURL validates a provider address. The trimmed value is returned so the
// saved setting matches what the connection test used.
func BaseURL(value any) (string, error) {
	text, err := Text(value, "API 網址", 1000)
	if err != nil {
		return "", err
	}
	text = strings.TrimRight(text, "/")
	parts := ai.SplitURL(text)
	if strings.Contains(parts.Netloc, "@") || parts.Query != "" || parts.Fragment != "" ||
		strings.ContainsAny(text, "?#") {
		return "", New(400, "API 網址不可含帳密、查詢參數或片段，請勿將金鑰放入網址。")
	}
	authority, ok := splitEndpointAuthority(parts.Netloc)
	if !ok {
		return "", New(400, "API 網址格式不正確。")
	}
	if parts.Scheme != "http" && parts.Scheme != "https" {
		return "", New(400, "API 網址僅支援 HTTPS。")
	}
	if parts.Scheme == "http" && !(localEndpointHost(authority.host) || privateEndpointHost(authority.host)) {
		return "", New(400, "API 網址僅支援 HTTPS；HTTP 僅限本機端點或私有 IPv4 位址（10/8、172.16/12、192.168/16、100.64/10）。")
	}
	return text, nil
}

// SafeEndpoint renders a saved address for display with any user information,
// query or fragment removed.
func SafeEndpoint(value string) string {
	parts := ai.SplitURL(value)
	netloc := parts.Netloc
	if index := strings.LastIndexByte(netloc, '@'); index >= 0 {
		netloc = netloc[index+1:]
	}
	host := ""
	if netloc != "" {
		authority, ok := splitEndpointAuthority(netloc)
		if !ok {
			return "設定格式錯誤"
		}
		host = strings.ToLower(authority.host)
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		if authority.port != 0 {
			host += ":" + strconv.Itoa(authority.port)
		}
	}
	return urlUnsplit(parts.Scheme, host, parts.Path)
}

var endpointNetlocSchemes = map[string]bool{
	"http": true, "https": true, "ws": true, "wss": true, "ftp": true, "file": true,
}

// urlUnsplit mirrors urllib.parse.urlunsplit, which is what the Python
// implementation used to build the redacted endpoint shown in the console.
func urlUnsplit(scheme, netloc, path string) string {
	switch {
	case netloc != "":
		if path != "" && !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		path = "//" + netloc + path
	case strings.HasPrefix(path, "//"):
		path = "//" + path
	case scheme != "" && endpointNetlocSchemes[scheme] && (path == "" || strings.HasPrefix(path, "/")):
		path = "//" + path
	}
	if scheme != "" {
		path = scheme + ":" + path
	}
	return path
}
