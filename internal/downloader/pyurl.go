package downloader

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
)

// The importer has to reproduce `urllib.parse` rather than "a" URL parser,
// because the user-visible messages depend on which step rejected a URL and
// because the validated string is handed to the downloader verbatim. Go's
// net/url re-encodes paths and rejects some inputs Python accepts, so the
// splitting and joining are ported instead of borrowed.

var errInvalidURL = errors.New("invalid url")

// usesNetloc and usesRelative are the scheme lists from urllib.parse; they
// decide how urlunsplit and urljoin treat an empty netloc.
var usesNetloc = map[string]bool{
	"": true, "ftp": true, "http": true, "gopher": true, "nntp": true,
	"telnet": true, "imap": true, "wais": true, "file": true, "mms": true,
	"https": true, "shttp": true, "snews": true, "prospero": true,
	"rtsp": true, "rtsps": true, "rtspu": true, "rsync": true, "svn": true,
	"svn+ssh": true, "sftp": true, "nfs": true, "git": true, "git+ssh": true,
	"ws": true, "wss": true, "itms-services": true,
}

var usesRelative = map[string]bool{
	"": true, "ftp": true, "http": true, "gopher": true, "nntp": true,
	"imap": true, "wais": true, "file": true, "https": true, "shttp": true,
	"mms": true, "prospero": true, "rtsp": true, "rtspu": true, "sftp": true,
	"svn": true, "svn+ssh": true, "ws": true, "wss": true,
}

var usesParams = map[string]bool{
	"": true, "ftp": true, "hdl": true, "prospero": true, "http": true,
	"imap": true, "https": true, "shttp": true, "rtsp": true, "rtsps": true,
	"rtspu": true, "sip": true, "sips": true, "mms": true, "sftp": true,
	"tel": true,
}

// splitResult is urllib.parse's SplitResult, keeping the raw netloc so the
// validated URL keeps the host's spelling.
type splitResult struct {
	scheme   string
	netloc   string
	path     string
	params   string
	query    string
	fragment string
}

func isC0OrSpace(value rune) bool {
	return value <= 0x20
}

func isASCIIAlpha(value byte) bool {
	return (value >= 'a' && value <= 'z') || (value >= 'A' && value <= 'Z')
}

func isSchemeChar(value rune) bool {
	switch {
	case value >= 'a' && value <= 'z', value >= 'A' && value <= 'Z', value >= '0' && value <= '9':
		return true
	case value == '+', value == '-', value == '.':
		return true
	}
	return false
}

func removeUnsafeBytes(text string) string {
	if !strings.ContainsAny(text, "\t\r\n") {
		return text
	}
	return strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(text)
}

// urlsplit mirrors urllib.parse.urlsplit, including its quirks: only leading
// control characters and spaces are stripped, and inner tabs and newlines are
// deleted rather than rejected.
func urlsplit(raw, defaultScheme string) (splitResult, error) {
	text := removeUnsafeBytes(strings.TrimLeftFunc(raw, isC0OrSpace))
	scheme := strings.TrimFunc(defaultScheme, isC0OrSpace)
	result := splitResult{}

	if index := strings.IndexByte(text, ':'); index > 0 && isASCIIAlpha(text[0]) {
		candidate := true
		for _, value := range text[:index] {
			if !isSchemeChar(value) {
				candidate = false
				break
			}
		}
		if candidate {
			scheme = strings.ToLower(text[:index])
			text = text[index+1:]
		}
	}

	if strings.HasPrefix(text, "//") {
		netloc, rest := splitNetloc(text, 2)
		text = rest
		hasOpen := strings.Contains(netloc, "[")
		hasClose := strings.Contains(netloc, "]")
		if hasOpen != hasClose {
			return result, errInvalidURL
		}
		if hasOpen {
			if err := checkBracketedNetloc(netloc); err != nil {
				return result, err
			}
		}
		result.netloc = netloc
	}

	if index := strings.IndexByte(text, '#'); index >= 0 {
		result.fragment = text[index+1:]
		text = text[:index]
	}
	if index := strings.IndexByte(text, '?'); index >= 0 {
		result.query = text[index+1:]
		text = text[:index]
	}
	if err := checkNetloc(result.netloc); err != nil {
		return result, err
	}
	result.scheme = scheme
	result.path = text
	return result, nil
}

func splitNetloc(text string, start int) (string, string) {
	if start > len(text) {
		start = len(text)
	}
	delimiter := len(text)
	for _, candidate := range "/?#" {
		if index := strings.IndexByte(text[start:], byte(candidate)); index >= 0 {
			if position := start + index; position < delimiter {
				delimiter = position
			}
		}
	}
	return text[start:delimiter], text[delimiter:]
}

// checkNetloc rejects a non-ASCII netloc: CPython normalises it with NFKC and
// refuses the result when that introduces a delimiter. Without the normal
// tables the only faithful answer is to refuse the host, which fails closed.
func checkNetloc(netloc string) error {
	for _, value := range netloc {
		if value > 0x7f {
			return errInvalidURL
		}
	}
	return nil
}

func checkBracketedNetloc(netloc string) error {
	_, _, hostinfo := rpartition(netloc, "@")
	before, bracketed, found := strings.Cut(hostinfo, "[")
	var hostname, port string
	if found {
		if before != "" {
			return errInvalidURL
		}
		hostname, port, _ = strings.Cut(bracketed, "]")
		if port != "" && !strings.HasPrefix(port, ":") {
			return errInvalidURL
		}
		port = strings.TrimPrefix(port, ":")
	} else {
		hostname, port, _ = strings.Cut(hostinfo, ":")
	}
	_ = port
	return checkBracketedHost(hostname)
}

func checkBracketedHost(hostname string) error {
	if rest, found := strings.CutPrefix(hostname, "v"); found {
		prefix, suffix, ok := strings.Cut(rest, ".")
		if !ok || prefix == "" || suffix == "" {
			return errInvalidURL
		}
		for _, value := range prefix {
			switch {
			case value >= 'a' && value <= 'f', value >= 'A' && value <= 'F',
				value >= '0' && value <= '9':
			default:
				return errInvalidURL
			}
		}
		return nil
	}
	parsed, err := parseHostAddress(hostname)
	if err != nil {
		return errInvalidURL
	}
	if parsed.Is4() {
		return errInvalidURL
	}
	return nil
}

func partition(text, separator string) (string, string, string) {
	if separator == "" {
		return text, "", ""
	}
	if index := strings.Index(text, separator); index >= 0 {
		return text[:index], separator, text[index+len(separator):]
	}
	return text, "", ""
}

func rpartition(text, separator string) (string, string, string) {
	if separator == "" {
		return "", "", text
	}
	if index := strings.LastIndex(text, separator); index >= 0 {
		return text[:index], separator, text[index+len(separator):]
	}
	return "", "", text
}

// urlunsplit mirrors urllib.parse.urlunsplit.
func urlunsplit(parts splitResult) string {
	path := parts.path
	switch {
	case parts.netloc != "":
		if path != "" && !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		path = "//" + parts.netloc + path
	case strings.HasPrefix(path, "//"):
		path = "//" + path
	case parts.scheme != "" && usesNetloc[parts.scheme] && (path == "" || strings.HasPrefix(path, "/")):
		path = "//" + path
	}
	text := path
	if parts.scheme != "" {
		text = parts.scheme + ":" + text
	}
	if parts.query != "" {
		text += "?" + parts.query
	}
	if parts.fragment != "" {
		text += "#" + parts.fragment
	}
	return text
}

// urlparse adds urllib.parse's "params" split, which urljoin relies on.
func urlparse(raw, defaultScheme string) (splitResult, error) {
	parts, err := urlsplit(raw, defaultScheme)
	if err != nil {
		return parts, err
	}
	if usesParams[parts.scheme] && strings.Contains(parts.path, ";") {
		path, params := splitParams(parts.path)
		parts.path = path
		parts.params = params
	}
	return parts, nil
}

func splitParams(path string) (string, string) {
	start := strings.LastIndex(path, "/")
	if start < 0 {
		start = len(path) - 1
	}
	index := strings.Index(path[start+1:], ";")
	if index < 0 {
		return path, ""
	}
	index += start + 1
	return path[:index], path[index+1:]
}

func urlunparse(parts splitResult) string {
	path := parts.path
	if parts.params != "" {
		path += ";" + parts.params
	}
	return urlunsplit(splitResult{
		scheme:   parts.scheme,
		netloc:   parts.netloc,
		path:     path,
		query:    parts.query,
		fragment: parts.fragment,
	})
}

// urljoin mirrors urllib.parse.urljoin, including returning the reference
// untouched when its scheme is not relative.
func urljoin(base, reference string) (string, error) {
	if base == "" {
		return reference, nil
	}
	if reference == "" {
		return base, nil
	}
	baseParts, err := urlparse(base, "")
	if err != nil {
		return "", err
	}
	parts, err := urlparse(reference, baseParts.scheme)
	if err != nil {
		return "", err
	}
	if parts.scheme != baseParts.scheme || !usesRelative[parts.scheme] {
		return reference, nil
	}
	netloc := baseParts.netloc
	if usesNetloc[parts.scheme] {
		if parts.netloc != "" {
			return urlunparse(parts), nil
		}
	}
	if parts.path == "" && parts.params == "" {
		query := parts.query
		if query == "" {
			query = baseParts.query
		}
		return urlunparse(splitResult{
			scheme:   parts.scheme,
			netloc:   netloc,
			path:     baseParts.path,
			params:   baseParts.params,
			query:    query,
			fragment: parts.fragment,
		}), nil
	}

	baseSegments := strings.Split(baseParts.path, "/")
	if baseSegments[len(baseSegments)-1] != "" {
		baseSegments = baseSegments[:len(baseSegments)-1]
	}
	var segments []string
	if strings.HasPrefix(parts.path, "/") {
		segments = strings.Split(parts.path, "/")
	} else {
		segments = append(append([]string{}, baseSegments...), strings.Split(parts.path, "/")...)
		if len(segments) > 2 {
			trimmed := make([]string, 0, len(segments))
			trimmed = append(trimmed, segments[0])
			for _, segment := range segments[1 : len(segments)-1] {
				if segment != "" {
					trimmed = append(trimmed, segment)
				}
			}
			trimmed = append(trimmed, segments[len(segments)-1])
			segments = trimmed
		}
	}

	resolved := make([]string, 0, len(segments))
	for _, segment := range segments {
		switch segment {
		case "..":
			if len(resolved) > 0 {
				resolved = resolved[:len(resolved)-1]
			}
		case ".":
			continue
		default:
			resolved = append(resolved, segment)
		}
	}
	if last := segments[len(segments)-1]; last == "." || last == ".." {
		resolved = append(resolved, "")
	}

	path := strings.Join(resolved, "/")
	if path == "" {
		path = "/"
	}
	return urlunparse(splitResult{
		scheme:   parts.scheme,
		netloc:   netloc,
		path:     path,
		params:   parts.params,
		query:    parts.query,
		fragment: parts.fragment,
	}), nil
}

// hostinfo mirrors SplitResult._hostinfo: the last '@' separates user info, and
// a bracketed host may carry a port after ']'.
func hostinfo(netloc string) (string, *string) {
	_, _, remainder := rpartition(netloc, "@")
	var hostname, port string
	if inside, found := cutFrom(remainder, "["); found {
		hostname, port, _ = strings.Cut(inside, "]")
		_, port, _ = strings.Cut(port, ":")
	} else {
		hostname, port, _ = strings.Cut(remainder, ":")
	}
	if port == "" {
		return hostname, nil
	}
	return hostname, &port
}

// cutFrom splits at the first separator, returning the text after it.
func cutFrom(text, separator string) (string, bool) {
	index := strings.Index(text, separator)
	if index < 0 {
		return "", false
	}
	return text[index+len(separator):], true
}

// hostname mirrors SplitResult.hostname: lowercased, with the zone kept as-is.
func (parts splitResult) hostname() string {
	host, _ := hostinfo(parts.netloc)
	head, percent, zone := partition(host, "%")
	return strings.ToLower(head) + percent + zone
}

// port mirrors SplitResult.port: digits only, 0..65535, otherwise an error.
func (parts splitResult) port() (*int, error) {
	_, text := hostinfo(parts.netloc)
	if text == nil {
		return nil, nil
	}
	value := 0
	for _, digit := range *text {
		if digit < '0' || digit > '9' {
			return nil, errInvalidURL
		}
		value = value*10 + int(digit-'0')
		if value > 65535 {
			return nil, errInvalidURL
		}
	}
	return &value, nil
}

// credentials mirrors SplitResult.username and .password as one flag: Python
// only refused a URL when one of them was non-empty.
func (parts splitResult) credentials() bool {
	userinfo, separator, _ := rpartition(parts.netloc, "@")
	if separator == "" {
		return false
	}
	username, password, _ := strings.Cut(userinfo, ":")
	return username != "" || password != ""
}

// queryValues mirrors urllib.parse.parse_qs with keep_blank_values=False: a
// blank value is dropped, and '%' escapes plus '+' are decoded.
func queryValues(query string) map[string][]string {
	values := make(map[string][]string)
	for _, pair := range strings.Split(query, "&") {
		if pair == "" {
			continue
		}
		key, value, _ := strings.Cut(pair, "=")
		if value == "" {
			continue
		}
		decodedKey, keyErr := url.QueryUnescape(key)
		if keyErr != nil {
			decodedKey = key
		}
		decodedValue, valueErr := url.QueryUnescape(value)
		if valueErr != nil {
			decodedValue = value
		}
		values[decodedKey] = append(values[decodedKey], decodedValue)
	}
	return values
}

// parseHostAddress parses a bracketed host, keeping IPv6 semantics.
func parseHostAddress(hostname string) (netip.Addr, error) {
	return netip.ParseAddr(hostname)
}
