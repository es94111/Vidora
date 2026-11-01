package ai

import "strings"

// URLParts is the address split into the five components Python's urlsplit
// reports. Vidora rewrites provider addresses by component, and the Python code
// was the reference, so the same lenient splitting (and reassembly) is used here
// rather than net/url's stricter parser: a saved setting such as "not a url"
// must reach the same error instead of being rejected earlier.
type URLParts struct {
	Scheme   string
	Netloc   string
	Path     string
	Query    string
	Fragment string
}

// netlocSchemes are the schemes whose reassembly keeps the "//" host marker.
var netlocSchemes = map[string]bool{
	"http": true, "https": true, "ws": true, "wss": true, "ftp": true, "file": true,
}

// SplitURL splits an address the way urlsplit does.
func SplitURL(raw string) URLParts {
	value := strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(raw)
	value = strings.Trim(value, " ")

	parts := URLParts{}
	if index := schemeEnd(value); index > 0 {
		parts.Scheme = strings.ToLower(value[:index])
		value = value[index+1:]
	}
	if strings.HasPrefix(value, "//") {
		value = value[2:]
		end := strings.IndexAny(value, "/?#")
		if end < 0 {
			parts.Netloc = value
			value = ""
		} else {
			parts.Netloc = value[:end]
			value = value[end:]
		}
	}
	if index := strings.IndexByte(value, '#'); index >= 0 {
		parts.Fragment = value[index+1:]
		value = value[:index]
	}
	if index := strings.IndexByte(value, '?'); index >= 0 {
		parts.Query = value[index+1:]
		value = value[:index]
	}
	parts.Path = value
	return parts
}

// schemeEnd returns the index of the ':' that ends a scheme, or -1.
func schemeEnd(value string) int {
	index := strings.IndexByte(value, ':')
	if index <= 0 {
		return -1
	}
	for position, char := range []byte(value[:index]) {
		letter := char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
		if position == 0 {
			if !letter {
				return -1
			}
			continue
		}
		if letter || char >= '0' && char <= '9' || char == '+' || char == '-' || char == '.' {
			continue
		}
		return -1
	}
	return index
}

// Hostname is the lowercased host without its port or user information.
func (p URLParts) Hostname() string {
	host := p.Netloc
	if index := strings.LastIndexByte(host, '@'); index >= 0 {
		host = host[index+1:]
	}
	if strings.HasPrefix(host, "[") {
		if index := strings.IndexByte(host, ']'); index >= 0 {
			return strings.ToLower(host[:index+1])
		}
	}
	if index := strings.LastIndexByte(host, ':'); index >= 0 {
		host = host[:index]
	}
	return strings.ToLower(host)
}

// Port is the explicit port, or 0 when the address carries none.
func (p URLParts) Port() int {
	host := p.Netloc
	if index := strings.LastIndexByte(host, '@'); index >= 0 {
		host = host[index+1:]
	}
	if strings.HasPrefix(host, "[") {
		if index := strings.IndexByte(host, ']'); index >= 0 {
			host = host[index+1:]
		}
	}
	index := strings.LastIndexByte(host, ':')
	if index < 0 {
		return 0
	}
	port := 0
	for _, char := range []byte(host[index+1:]) {
		if char < '0' || char > '9' {
			return 0
		}
		port = port*10 + int(char-'0')
	}
	return port
}

// Origin is the address without its path, query or fragment.
func (p URLParts) Origin() string {
	return URLParts{Scheme: p.Scheme, Netloc: p.Netloc}.String()
}

// String reassembles the components the way urlunsplit does.
func (p URLParts) String() string {
	text := p.Path
	if p.Netloc != "" || (p.Scheme != "" && netlocSchemes[p.Scheme] && !strings.HasPrefix(text, "//")) {
		text = "//" + p.Netloc + text
	}
	if p.Scheme != "" {
		text = p.Scheme + ":" + text
	}
	if p.Query != "" {
		text = text + "?" + p.Query
	}
	if p.Fragment != "" {
		text = text + "#" + p.Fragment
	}
	return text
}
