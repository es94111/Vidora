package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
