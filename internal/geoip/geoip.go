// Package geoip resolves approximate IP locations for the account-security
// screens. It is a port of vidora/geoip.py.
//
// Lookups are optional: an unset/invalid provider, a private address, or a
// failing provider all degrade to an empty label instead of an error, because
// the device list must render even when the location service is down.
package geoip

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Providers accepted by VIDORA_GEOIP_PROVIDER.
const (
	ProviderIPWhoIs = "ipwho.is"
	ProviderIPInfo  = "ipinfo.io"
	ProviderNone    = "none"
)

const (
	// DefaultProvider is used when the environment variable is unset.
	DefaultProvider = ProviderIPWhoIs
	// DefaultCacheSeconds bounds repeated lookups for a page showing several sessions.
	DefaultCacheSeconds = 86400
	// FailureCacheSeconds documents the intent of vidora/geoip.py. The Python
	// implementation declares it but compares every cache row against
	// cache_seconds(), so failures are cached just as long; the Go port keeps
	// that behaviour on purpose.
	FailureCacheSeconds = 300
	// cacheFloor and cacheCeiling clamp VIDORA_GEOIP_CACHE_SECONDS.
	cacheFloor        = 300
	cacheCeiling      = 2592000
	defaultTimeout    = 2 * time.Second
	maxResponseBytes  = 32 * 1024
	maxLocationLength = 120
)

// Location is the display-safe payload stored in geoip_cache and returned by
// Describe. The field set and JSON names match geoip._empty exactly, including
// the always-present null latitude/longitude and the omitted "private" flag.
type Location struct {
	Label     string   `json:"label"`
	Country   string   `json:"country"`
	Region    string   `json:"region"`
	City      string   `json:"city"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Source    string   `json:"source"`
	Private   bool     `json:"private,omitempty"`
}

// Empty is the payload for "no location known".
func Empty(source string) Location {
	return Location{Source: source}
}

func privateLocation(source string) Location {
	location := Empty(source)
	location.Label = "本機或私人網路"
	location.Private = true
	return location
}

// ResolveProvider normalises VIDORA_GEOIP_PROVIDER the way geoip.provider does.
func ResolveProvider(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" {
		name = DefaultProvider
	}
	switch name {
	case ProviderIPWhoIs, ProviderIPInfo, ProviderNone:
		return name, nil
	default:
		return "", errors.New("VIDORA_GEOIP_PROVIDER must be ipwho.is, ipinfo.io or none.")
	}
}

// ResolveCacheSeconds validates VIDORA_GEOIP_CACHE_SECONDS; a bad value falls
// back to the default instead of failing.
func ResolveCacheSeconds(raw string) int {
	text := strings.TrimSpace(raw)
	if text == "" {
		return DefaultCacheSeconds
	}
	value, err := strconv.Atoi(text)
	if err != nil {
		return DefaultCacheSeconds
	}
	if value < cacheFloor || value > cacheCeiling {
		return DefaultCacheSeconds
	}
	return value
}

// Options configures a Locator. DB and Client are the injection points for
// tests; production passes the migrated database and nil for the default client.
type Options struct {
	DB           *sql.DB
	Provider     string // "" means DefaultProvider; use ProviderNone to disable
	CacheSeconds int    // 0 means DefaultCacheSeconds
	Clock        func() time.Time
	Client       *http.Client
}

// Locator resolves and caches IP locations.
type Locator struct {
	db       *sql.DB
	provider string
	cache    int
	clock    func() time.Time
	client   *http.Client
}

// New builds a Locator. A nil DB disables caching, which keeps the type usable
// in tests that only exercise parsing.
func New(options Options) *Locator {
	name, err := ResolveProvider(options.Provider)
	if err != nil {
		name = ProviderNone
	}
	cache := options.CacheSeconds
	if cache == 0 {
		cache = DefaultCacheSeconds
	}
	clock := options.Clock
	if clock == nil {
		clock = time.Now
	}
	client := options.Client
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}
	return &Locator{db: options.DB, provider: name, cache: cache, clock: clock, client: client}
}

// Describe returns a display-safe location. It never fails: every problem
// produces an empty or (for private addresses) "本機或私人網路" label.
func (l *Locator) Describe(ctx context.Context, ip string) Location {
	if l.provider == ProviderNone {
		return Empty("")
	}
	address := publicAddress(ip)
	if address == "" {
		if strings.TrimSpace(ip) == "" {
			return Empty("")
		}
		return privateLocation(l.provider)
	}
	if cached, ok := l.cached(ctx, address); ok {
		return cached
	}
	result, err := l.fetch(ctx, address)
	if err != nil {
		result = Empty(l.provider)
	}
	l.remember(ctx, address, result)
	return result
}

// Prune drops cache rows that have not been refreshed within days.
func (l *Locator) Prune(ctx context.Context, days int) (int64, error) {
	if l.db == nil {
		return 0, nil
	}
	// 分批刪除（審查 B1）：單一長寫交易會佔住全站唯一的資料庫連線。
	total := 0
	for {
		result, err := l.db.ExecContext(ctx,
			"DELETE FROM geoip_cache WHERE rowid IN (SELECT rowid FROM geoip_cache WHERE fetched_at < CAST(strftime('%s', 'now', ?) AS INTEGER) LIMIT 2000)",
			fmt.Sprintf("-%d days", days))
		if err != nil {
			return int64(total), err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return int64(total), err
		}
		total += int(affected)
		if affected < 2000 {
			return int64(total), nil
		}
	}
}

// publicAddress returns the compressed address for a routable IP, or "" for
// private, reserved, multicast and unparseable values.
func publicAddress(ip string) string {
	address := net.ParseIP(strings.TrimSpace(ip))
	if address == nil {
		return ""
	}
	if address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() ||
		address.IsLinkLocalMulticast() || address.IsInterfaceLocalMulticast() ||
		address.IsMulticast() || address.IsUnspecified() {
		return ""
	}
	// net.IP has no IsReserved; the 240/4, 192.0.0.0/24, 192.0.2.0/24,
	// 198.51.100.0/24 and 203.0.113.0/24 ranges Python's ipaddress marks
	// reserved are the ones that show up in practice.
	if ipv4 := address.To4(); ipv4 != nil {
		switch {
		case ipv4[0] >= 240,
			ipv4[0] == 192 && ipv4[1] == 0 && ipv4[2] == 0,
			ipv4[0] == 192 && ipv4[1] == 0 && ipv4[2] == 2,
			ipv4[0] == 198 && ipv4[1] == 51 && ipv4[2] == 100,
			ipv4[0] == 203 && ipv4[1] == 0 && ipv4[2] == 113:
			return ""
		}
	}
	return address.String()
}

func (l *Locator) cached(ctx context.Context, address string) (Location, bool) {
	if l.db == nil {
		return Location{}, false
	}
	var (
		payload   string
		fetchedAt string
	)
	err := l.db.QueryRowContext(ctx,
		"SELECT payload, fetched_at FROM geoip_cache WHERE ip = ? AND provider = ?",
		address, l.provider).Scan(&payload, &fetchedAt)
	if err != nil {
		// A broken cache must not break the device list.
		return Location{}, false
	}
	seconds, err := strconv.ParseInt(strings.TrimSpace(fetchedAt), 10, 64)
	if err != nil {
		return Location{}, false
	}
	age := l.clock().Unix() - seconds
	if age < 0 || age > int64(l.cache) {
		return Location{}, false
	}
	if strings.TrimSpace(payload) == "" || payload == "{}" {
		return Location{}, false
	}
	var location Location
	if err := json.Unmarshal([]byte(payload), &location); err != nil {
		return Location{}, false
	}
	return location, true
}

func (l *Locator) remember(ctx context.Context, address string, location Location) {
	if l.db == nil {
		return
	}
	encoded, err := json.Marshal(location)
	if err != nil {
		return
	}
	_, _ = l.db.ExecContext(ctx,
		"INSERT INTO geoip_cache(ip, provider, payload, fetched_at) VALUES (?, ?, ?, ?) "+
			"ON CONFLICT(ip) DO UPDATE SET provider = excluded.provider, "+
			"payload = excluded.payload, fetched_at = excluded.fetched_at",
		address, l.provider, string(encoded), strconv.FormatInt(l.clock().Unix(), 10))
}

func (l *Locator) fetch(ctx context.Context, address string) (Location, error) {
	var endpoint string
	if l.provider == ProviderIPInfo {
		endpoint = "https://ipinfo.io/" + url.PathEscape(address) + "/json"
	} else {
		endpoint = "https://ipwho.is/" + url.PathEscape(address)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Empty(l.provider), err
	}
	request.Header.Set("User-Agent", "Vidora/1.0")
	request.Header.Set("Accept", "application/json")
	response, err := l.client.Do(request)
	if err != nil {
		return Empty(l.provider), err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return Empty(l.provider), err
	}
	payload, err := decode(body)
	if err != nil {
		// A non-JSON answer is remembered as "unknown" rather than retried in a
		// loop, matching geoip._decode's empty result.
		return Empty(l.provider), nil
	}
	if l.provider == ProviderIPInfo {
		return parseIPInfo(payload), nil
	}
	return parseIPWhoIs(payload), nil
}

func decode(body []byte) (map[string]any, error) {
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if object, ok := payload.(map[string]any); ok {
		return object, nil
	}
	return nil, errors.New("payload is not an object")
}

func parseIPWhoIs(payload map[string]any) Location {
	result := Empty(ProviderIPWhoIs)
	if success, ok := payload["success"].(bool); ok && !success {
		return result
	}
	result.Country = text(payload["country"])
	result.Region = text(payload["region"])
	result.City = text(payload["city"])
	result.Latitude = bounded(payload["latitude"], -90, 90)
	result.Longitude = bounded(payload["longitude"], -180, 180)
	result.Label = Label(result.Country, result.Region, result.City)
	return result
}

func parseIPInfo(payload map[string]any) Location {
	result := Empty(ProviderIPInfo)
	result.Country = text(payload["country"])
	result.Region = text(payload["region"])
	result.City = text(payload["city"])
	if location := strings.SplitN(text(payload["loc"]), ",", 2); len(location) == 2 {
		result.Latitude = bounded(location[0], -90, 90)
		result.Longitude = bounded(location[1], -180, 180)
	}
	result.Label = Label(result.Country, result.Region, result.City)
	return result
}

// Label renders the display label every account screen shows for one location:
// "city · country", falling back to the region when the city is unknown. The
// format is pinned by the auth.json activity.labels fixture (captured from
// vidora/account.py v1.46.0); account.locationLabel delegates here so the
// device list and the sign-in history cannot drift apart again.
func Label(country, region, city string) string {
	primary := city
	if primary == "" {
		primary = region
	}
	parts := make([]string, 0, 2)
	for _, part := range []string{primary, country} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " · ")
}

// text renders a JSON scalar the way Python's str()/slicing does, then caps it.
func text(value any) string {
	rendered, ok := value.(string)
	if !ok {
		if value == nil {
			return ""
		}
		rendered = fmt.Sprint(value)
	}
	if len(rendered) > maxLocationLength {
		runes := []rune(rendered)
		if len(runes) > maxLocationLength {
			runes = runes[:maxLocationLength]
		}
		return string(runes)
	}
	return rendered
}

func bounded(value any, low, high float64) *float64 {
	number := 0.0
	switch typed := value.(type) {
	case float64:
		number = typed
	case int:
		number = float64(typed)
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return nil
		}
		number = parsed
	default:
		return nil
	}
	if number < low || number > high {
		return nil
	}
	return &number
}

// ProviderFromEnv reads VIDORA_GEOIP_PROVIDER and VIDORA_GEOIP_CACHE_SECONDS.
func ProviderFromEnv() (string, int) {
	name, err := ResolveProvider(os.Getenv("VIDORA_GEOIP_PROVIDER"))
	if err != nil {
		name = ProviderNone
	}
	return name, ResolveCacheSeconds(os.Getenv("VIDORA_GEOIP_CACHE_SECONDS"))
}
