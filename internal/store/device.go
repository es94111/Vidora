package store

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/netip"
	"regexp"
	"strings"

	"github.com/es94111/vidora/internal/geoip"
)

// Device descriptions shown on the "signed-in devices" screen. They live here
// rather than in package auth because the column limits are part of the storage
// contract: user_sessions.user_agent and .ip_address are cleaned before insert.
const (
	// MaxUserAgent is the stored length of a User-Agent header.
	MaxUserAgent = 512
	// MaxIP is the stored length of a peer address.
	MaxIP = 64
	// SessionDeviceLimit caps the device list.
	SessionDeviceLimit = 50
)

// CleanUserAgent collapses runs of whitespace and truncates to MaxUserAgent.
func CleanUserAgent(value string) string {
	text := strings.Join(strings.Fields(value), " ")
	if len(text) > MaxUserAgent {
		return text[:MaxUserAgent]
	}
	return text
}

// CleanIP trims and truncates a peer address.
func CleanIP(value string) string {
	text := strings.TrimSpace(value)
	if len(text) > MaxIP {
		return text[:MaxIP]
	}
	return text
}

var digitRun = regexp.MustCompile(`\d+`)

// versionRun matches whole dotted version runs (Chrome/126.0.6478.127,
// 14.2.1), so a routine update never changes the hashed identity.
var versionRun = regexp.MustCompile(`\d+(?:\.\d+)*`)

// AgentHash hashes a version-stripped User-Agent so routine browser updates
// still look like the same device.
func AgentHash(userAgent string) string {
	text := strings.ToLower(CleanUserAgent(userAgent))
	text = digitRun.ReplaceAllString(text, "#")
	if text == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// DeviceSignals is everything the server can observe about the hardware behind
// one request: the User-Agent plus the User-Agent Client Hints the browser
// volunteered and the negotiated TLS parameters when this process terminates
// TLS. The values are evidence, not identity: headers are client-controlled,
// so they only become a device identity after DeviceFingerprint mixes them
// under a server-side key.
type DeviceSignals struct {
	UserAgent         string
	UA                string // Sec-CH-UA brand list
	Mobile            string // Sec-CH-UA-Mobile: "?0", "?1" or ""
	Model             string // Sec-CH-UA-Model: the hardware model where the browser reports one
	Platform          string // Sec-CH-UA-Platform
	PlatformVersion   string // Sec-CH-UA-Platform-Version
	Arch              string // Sec-CH-UA-Arch
	Bitness           string // Sec-CH-UA-Bitness
	DeviceMemory      string // Sec-CH-Device-Memory
	TLSFingerprint    string // negotiated version/cipher when TLS terminates here, else ""
	TerminationDirect bool   // true when TLS terminated in this process
	JA4               string // trusted-proxy JA4 ClientHello hash; evidence only, never hashed
}

// deviceHintHeaders are the User-Agent Client Hints DeviceSignalsFromHeader
// reads. The login pages request them with Accept-CH so the callback that
// proves the identity carries the hardware answers.
var deviceHintHeaders = []struct {
	field string
	key   string
}{
	{"Sec-CH-UA", "ua"},
	{"Sec-CH-UA-Mobile", "mobile"},
	{"Sec-CH-UA-Model", "model"},
	{"Sec-CH-UA-Platform", "platform"},
	{"Sec-CH-UA-Platform-Version", "platform_version"},
	{"Sec-CH-UA-Arch", "arch"},
	{"Sec-CH-UA-Bitness", "bitness"},
	{"Sec-CH-Device-Memory", "device_memory"},
}

// DeviceHintRequest is the Accept-CH value the login pages send so later
// same-origin requests (the OAuth callback above all) carry the hardware hints.
const DeviceHintRequest = "Sec-CH-UA-Model, Sec-CH-UA-Platform-Version, " +
	"Sec-CH-UA-Arch, Sec-CH-UA-Bitness, Sec-CH-Device-Memory"

// DeviceSignalsFromHeader collects the device evidence one request carries.
func DeviceSignalsFromHeader(header http.Header) DeviceSignals {
	return DeviceSignals{
		UserAgent:       header.Get("User-Agent"),
		UA:              header.Get("Sec-CH-UA"),
		Mobile:          header.Get("Sec-CH-UA-Mobile"),
		Model:           header.Get("Sec-CH-UA-Model"),
		Platform:        header.Get("Sec-CH-UA-Platform"),
		PlatformVersion: header.Get("Sec-CH-UA-Platform-Version"),
		Arch:            header.Get("Sec-CH-UA-Arch"),
		Bitness:         header.Get("Sec-CH-UA-Bitness"),
		DeviceMemory:    header.Get("Sec-CH-Device-Memory"),
	}
}

// WithTLS records the negotiated TLS parameters observed on the connection.
// A reverse-proxy deployment leaves them empty; fingerprinting still works but
// loses the one signal an application-layer client cannot forge.
func (d DeviceSignals) WithTLS(fingerprint string, direct bool) DeviceSignals {
	d.TLSFingerprint = fingerprint
	d.TerminationDirect = direct
	return d
}

// WithJA4 records the JA4 ClientHello hash a trusted proxy forwarded. It is
// audit evidence only: Fingerprint and Mismatches never read it, because a
// routine browser update changes the hash and must not look like a new device.
func (d DeviceSignals) WithJA4(ja4 string) DeviceSignals {
	d.JA4 = ja4
	return d
}

// DevicePepper derives the device-hash key from the deployment's session
// secret. The HMAC key never reaches a client or the database, so nobody who
// only sees request headers or stored rows can compute a valid fingerprint for
// hardware the server has not observed. Rotating the session secret rotates
// every fingerprint, which correctly looks like all-new devices.
func DevicePepper(secret string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("vidora-device-hash-v1"))
	return mac.Sum(nil)
}

// canonical renders the hashed identity. Routine updates must not change it
// (browser and OS versions are version-stripped), but hardware must: the model,
// architecture, bitness and memory stay literal, so a different phone or a
// 32-bit build is a different device.
func (d DeviceSignals) canonical() string {
	parts := []string{
		"vidora-device-v1",
		versionRun.ReplaceAllString(strings.ToLower(CleanUserAgent(d.UserAgent)), "#"),
		versionRun.ReplaceAllString(strings.ToLower(strings.TrimSpace(d.UA)), "#"),
		strings.TrimSpace(d.Mobile),
		strings.ToLower(strings.TrimSpace(d.Model)),
		strings.ToLower(strings.TrimSpace(d.Platform)),
		versionRun.ReplaceAllString(strings.ToLower(strings.TrimSpace(d.PlatformVersion)), "#"),
		strings.ToLower(strings.TrimSpace(d.Arch)),
		strings.TrimSpace(d.Bitness),
		strings.TrimSpace(d.DeviceMemory),
		strings.TrimSpace(d.TLSFingerprint),
	}
	return strings.Join(parts, "\x1f")
}

// Fingerprint is the keyed hardware hash (硬體雜湊) recorded at sign-in. It is
// an HMAC, not a plain digest, so a user cannot forge another device's
// fingerprint without the server key; changing any signal simply yields a new,
// previously unseen fingerprint that trips the new_device risk flag.
func (d DeviceSignals) Fingerprint(pepper []byte) string {
	canonical := d.canonical()
	if strings.Trim(canonical, "\x1f") == "vidora-device-v1" {
		return ""
	}
	mac := hmac.New(sha256.New, pepper)
	mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil))
}

var (
	tabletModelPattern = regexp.MustCompile(`(?i)^iPad|Tablet|SM-[TXP]\d|Tab\b|Kindle|Silk`)
	phoneModelPattern  = regexp.MustCompile(`(?i)^iPhone|Pixel \d|SM-[A-Z]\d|Redmi|Moto \w`)
	desktopUAHint      = regexp.MustCompile(`(?i)Windows NT|Macintosh|CrOS|X11`)
)

// Classify merges the User-Agent parse with the hardware hints: the browser's
// own mobile bit and reported model outrank UA guesswork, so an iPad reports
// 平板 and Android tablets stop depending on one UA token. Contradictions keep
// the hint's verdict and are flagged by Mismatches.
func (d DeviceSignals) Classify() DeviceDescription {
	description := DescribeAgent(d.UserAgent)
	model := strings.TrimSpace(d.Model)
	switch {
	case tabletModelPattern.MatchString(model):
		description.Device = "平板"
	case phoneModelPattern.MatchString(model):
		description.Device = "手機"
	case d.Mobile == "?1":
		description.Device = "手機"
	case d.Mobile == "?0" && description.Device == "未知":
		description.Device = "電腦"
	}
	if platform := platformLabel(d.Platform); platform != "" {
		description.OS = platform
	}
	return description
}

func platformLabel(platform string) string {
	switch strings.ToLower(strings.Trim(platform, `" `)) {
	case "windows":
		return "Windows"
	case "macos":
		return "macOS"
	case "android":
		return "Android"
	case "ios":
		return "iOS"
	case "ipados":
		return "iPadOS"
	case "chrome os", "chromeos", "chromium os":
		return "ChromeOS"
	case "linux":
		return "Linux"
	default:
		return ""
	}
}

// Mismatches reports contradictions between the header-claimed hints and the
// User-Agent: exactly what a spoofed sign-in produces. The stored flags let an
// administrator see that a "device" was assembled from edited headers instead
// of reported by a real browser.
func (d DeviceSignals) Mismatches() []string {
	reasons := []string{}
	ua := strings.ToLower(d.UserAgent)
	if d.Mobile == "?1" && desktopUAHint.MatchString(d.UserAgent) &&
		!strings.Contains(ua, "android") && !strings.Contains(ua, "iphone") {
		reasons = append(reasons, "mobile_hint_vs_ua")
	}
	if d.Mobile == "?0" && strings.Contains(ua, "iphone") {
		reasons = append(reasons, "desktop_hint_vs_ua")
	}
	if model := strings.ToLower(strings.TrimSpace(d.Model)); model != "" {
		platform := strings.ToLower(strings.Trim(d.Platform, `" `))
		tablet := tabletModelPattern.MatchString(d.Model)
		if (tablet || phoneModelPattern.MatchString(d.Model)) &&
			(platform == "windows" || platform == "macos" || platform == "linux") {
			reasons = append(reasons, "model_vs_platform")
		}
	}
	return reasons
}

// Evidence is the JSON column shape behind user_login_activity.device_signals:
// the hints that produced the fingerprint plus its verification verdict, so an
// administrator can audit why two sign-ins share or differ in a fingerprint.
func (d DeviceSignals) Evidence() map[string]any {
	hints := 0
	for _, header := range deviceHintHeaders {
		if strings.TrimSpace(d.field(header.key)) != "" {
			hints++
		}
	}
	evidence := map[string]any{
		"model":               hintValue(d.Model),
		"platform":            hintValue(d.Platform),
		"platform_version":    hintValue(d.PlatformVersion),
		"arch":                hintValue(d.Arch),
		"bitness":             hintValue(d.Bitness),
		"device_memory":       hintValue(d.DeviceMemory),
		"mobile":              hintValue(d.Mobile),
		"hint_count":          hints,
		"tls":                 strings.TrimSpace(d.TLSFingerprint),
		"tls_terminated_here": d.TerminationDirect,
		"ja4":                 strings.TrimSpace(d.JA4),
		"mismatch":            d.Mismatches(),
	}
	return evidence
}

// hintValue strips the structured-header quoting of one Client Hint: values
// arrive as `"arm"`, and an unreported model is the literal `""`. The stored
// evidence and every screen then read the same plain values; screens also run
// their display through this shape because rows recorded before v1.57.4 kept
// the quotes.
func hintValue(value string) string {
	return strings.Trim(strings.TrimSpace(value), `"`)
}

func (d DeviceSignals) field(key string) string {
	switch key {
	case "ua":
		return d.UA
	case "mobile":
		return d.Mobile
	case "model":
		return d.Model
	case "platform":
		return d.Platform
	case "platform_version":
		return d.PlatformVersion
	case "arch":
		return d.Arch
	case "bitness":
		return d.Bitness
	case "device_memory":
		return d.DeviceMemory
	default:
		return ""
	}
}

// Network renders the /24 (or /48 for IPv6) block a peer address belongs to, or
// "" when the value is not an address.
func Network(ip string) string {
	// netip keeps an IPv4-mapped address an IPv6 address, as ipaddress does in
	// Python, so "::ffff:203.0.113.5" belongs to "::/48" rather than ::1's block.
	address, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return ""
	}
	if address.Is4() {
		prefix, _ := address.Prefix(24)
		return prefix.String()
	}
	prefix, _ := address.Prefix(48)
	return prefix.String()
}

// DeviceDescription is the parsed shape of one User-Agent header.
type DeviceDescription struct {
	Browser string
	Version string
	OS      string
	Device  string
}

var agentPatterns = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"Edge", regexp.MustCompile(`(?i)Edg(?:e|A|iOS)?/([\d.]+)`)},
	{"Samsung Internet", regexp.MustCompile(`(?i)SamsungBrowser/([\d.]+)`)},
	{"Opera", regexp.MustCompile(`(?i)OPR/([\d.]+)`)},
	{"Chrome", regexp.MustCompile(`(?i)(?:Chrome|CriOS)/([\d.]+)`)},
	{"Firefox", regexp.MustCompile(`(?i)(?:Firefox|FxiOS)/([\d.]+)`)},
	{"Safari", regexp.MustCompile(`(?i)Version/([\d.]+).*Safari`)},
}

var (
	commandLinePattern = regexp.MustCompile(`(?i)curl/|wget/|python-requests|httpx`)
	iOSPattern         = regexp.MustCompile(`(?i)iPhone|iPod`)
	iPadPattern        = regexp.MustCompile(`(?i)iPad`)
	androidPattern     = regexp.MustCompile(`(?i)Android`)
	tabletPattern      = regexp.MustCompile(`(?i)Tablet|SM-T`)
	windowsPattern     = regexp.MustCompile(`(?i)Windows NT`)
	macPattern         = regexp.MustCompile(`(?i)Mac OS X|Macintosh`)
	chromeOSPattern    = regexp.MustCompile(`(?i)CrOS`)
	linuxPattern       = regexp.MustCompile(`(?i)Linux`)
	botPattern         = regexp.MustCompile(`(?i)bot|crawler|spider`)
)

// DescribeAgent classifies a User-Agent header the way user_sessions.describe_agent
// does, including the Chinese labels the UI shows.
func DescribeAgent(userAgent string) DeviceDescription {
	text := CleanUserAgent(userAgent)
	if text == "" {
		return DeviceDescription{Browser: "未知", OS: "未知", Device: "unknown"}
	}
	browser, version := "", ""
	for _, candidate := range agentPatterns {
		if match := candidate.pattern.FindStringSubmatch(text); match != nil {
			browser, version = candidate.name, match[1]
			break
		}
	}
	if browser == "" {
		if commandLinePattern.MatchString(text) {
			browser = "命令列工具"
		} else {
			browser = "其他"
		}
	}
	operating, device := "其他", "未知"
	switch {
	case iOSPattern.MatchString(text):
		operating, device = "iOS", "手機"
	case iPadPattern.MatchString(text):
		operating, device = "iPadOS", "平板"
	case androidPattern.MatchString(text):
		operating = "Android"
		device = "手機"
		if tabletPattern.MatchString(text) {
			device = "平板"
		}
	case windowsPattern.MatchString(text):
		operating, device = "Windows", "電腦"
	case macPattern.MatchString(text):
		operating, device = "macOS", "電腦"
	case chromeOSPattern.MatchString(text):
		operating, device = "ChromeOS", "電腦"
	case linuxPattern.MatchString(text):
		operating, device = "Linux", "電腦"
	case botPattern.MatchString(text):
		operating, device = "其他", "機器人"
	}
	return DeviceDescription{Browser: browser, Version: version, OS: operating, Device: device}
}

// DevicePayload is the JSON shape list_for returns for one device.
func (s *Store) DevicePayload(ctx context.Context, row DeviceSession, currentJTI string, withLocation bool) map[string]any {
	description := DescribeAgent(row.UserAgent)
	payload := map[string]any{
		"jti":            row.JTI,
		"current":        row.JTI == currentJTI,
		"user_agent":     row.UserAgent,
		"device":         description.payload(),
		"ip_address":     row.IPAddress,
		"created_at":     row.CreatedAt,
		"last_active_at": row.LastActiveAt,
		"expires_at":     row.ExpiresAt,
	}
	if withLocation {
		if s.locator == nil || row.IPAddress == "" {
			payload["location"] = geoip.Empty("")
		} else {
			payload["location"] = s.locator.Describe(ctx, row.IPAddress)
		}
	}
	return payload
}

// Payload renders the description the way the UI reads it.
func (d DeviceDescription) Payload() map[string]any { return d.payload() }

func (d DeviceDescription) payload() map[string]any {
	return map[string]any{
		"browser": d.Browser,
		"version": d.Version,
		"os":      d.OS,
		"device":  d.Device,
	}
}
