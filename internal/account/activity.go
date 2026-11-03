package account

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/geoip"
	"github.com/es94111/vidora/internal/store"
)

// Sign-in history retention and risk thresholds, ported from
// vidora/login_activity.py. Only successful sign-ins and account-specific
// failures are stored, so a typo in an unknown address never becomes a record.
const (
	ActivityRetentionDays = 90
	ActivityLookbackDays  = 30
	ActivityEventLimit    = 50

	shortWindowMinutes     = 15
	travelWindowHours      = 24
	manyIPThreshold        = 3
	failedAttemptThreshold = 5
	travelMinKM            = 500.0
	travelMaxKMH           = 900.0
)

// Sign-in statuses.
const (
	StatusSuccess = "success"
	StatusFailed  = "failed"
)

// Risk levels.
const (
	RiskNormal  = "normal"
	RiskWarning = "warning"
	RiskHigh    = "high"
)

// Activity is the public shape of one stored sign-in event.
type Activity struct {
	ID         string           `json:"id"`
	CreatedAt  string           `json:"created_at"`
	IPAddress  string           `json:"ip_address"`
	UserAgent  string           `json:"user_agent"`
	Device     map[string]any   `json:"device"`
	DeviceType string           `json:"device_type"`
	DeviceFP   string           `json:"device_fp"`
	Signals    map[string]any   `json:"device_signals"`
	Status     string           `json:"status"`
	Reason     string           `json:"reason"`
	Location   ActivityLocation `json:"location"`
	Risk       string           `json:"risk"`
	Flags      []string         `json:"flags"`
}

// ActivityLocation is the address portion of an Activity.
type ActivityLocation struct {
	Label     string   `json:"label"`
	Country   string   `json:"country"`
	Region    string   `json:"region"`
	City      string   `json:"city"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

// ActivitySummary counts one account's recent sign-ins.
type ActivitySummary struct {
	Total    int `json:"total"`
	Failed   int `json:"failed"`
	HighRisk int `json:"high_risk"`
}

// ActivityStore records and reads sign-in history.
type ActivityStore struct {
	handle  *store.Store
	locator *geoip.Locator
	pepper  []byte
	now     func() time.Time
}

// NewActivity builds a recorder. The locator may be nil, in which case new
// events carry an empty location; tests inject both the locator and the clock.
// The pepper (store.DevicePepper) keys the hardware fingerprint HMAC so stored
// device hashes cannot be forged or replayed from request headers alone.
func NewActivity(handle *store.Store, locator *geoip.Locator, now func() time.Time, pepper []byte) *ActivityStore {
	if now == nil {
		now = func() time.Time { return time.Now() }
	}
	return &ActivityStore{handle: handle, locator: locator, pepper: pepper, now: now}
}

// Record stores one event and returns its payload, or nil when the event is
// unusable (no address, unknown status). History is informative, so the caller
// treats an error as "not recorded" rather than failing the sign-in.
func (a *ActivityStore) Record(ctx context.Context, email, status, reason, ipAddress string,
	device store.DeviceSignals, geo *geoip.Location, at time.Time) (*Activity, error) {
	email = truncateRunes(strings.ToLower(strings.TrimSpace(email)), 320)
	if email == "" || (status != StatusSuccess && status != StatusFailed) {
		return nil, nil
	}
	if at.IsZero() {
		at = a.now()
	}
	at = at.UTC()
	ipAddress = store.CleanIP(ipAddress)
	device.UserAgent = store.CleanUserAgent(device.UserAgent)
	if geo == nil {
		location := geoip.Empty("")
		if a.locator != nil {
			location = a.locator.Describe(ctx, ipAddress)
		}
		geo = &location
	}
	location := activityLocation(geo)
	// Two identities per event: the legacy UA hash keeps the Python-era
	// continuity checks working, while device_fp is the keyed hardware hash
	// the administrator interface shows. A spoofed header set can only mint a
	// fresh fingerprint (and a mismatch flag), never replay a known one.
	deviceHash := store.AgentHash(device.UserAgent)
	deviceFP := device.Fingerprint(a.pepper)
	description := device.Classify()
	mismatches := device.Mismatches()
	network := store.Network(ipAddress)
	created := store.FormatTimestamp(at)

	recent, err := a.recent(ctx, email, at.Add(-shortWindowMinutes*time.Minute))
	if err != nil {
		return nil, err
	}
	previous, err := a.latestSuccess(ctx, email)
	if err != nil {
		return nil, err
	}
	// Travel checks need a longer window than the burst counters. Python always
	// takes the travel branch because 24 h is wider than 15 min.
	travel, err := a.recent(ctx, email, at.Add(-travelWindowHours*time.Hour))
	if err != nil {
		return nil, err
	}
	window := recent
	if status == StatusSuccess {
		window = travel
	}
	flags, err := a.flags(ctx, window, email, status, ipAddress,
		deviceHash, deviceFP, network, at, geo, previous, len(mismatches) > 0)
	if err != nil {
		return nil, err
	}
	risk := riskOf(flags)
	eventID := newEventID()
	encoded, err := json.Marshal(flags)
	if err != nil {
		return nil, err
	}
	encodedSignals, err := json.Marshal(device.Evidence())
	if err != nil {
		return nil, err
	}
	_, err = a.handle.DB().ExecContext(ctx,
		"INSERT INTO user_login_activity (id, email, created_at, ip_address, user_agent, device_type, "+
			"status, reason, country, region, city, latitude, longitude, device_hash, network, risk, flags, "+
			"device_fp, device_signals) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		eventID, email, created, ipAddress, device.UserAgent,
		description.Device, status, truncateRunes(reason, 120),
		location.Country, location.Region, location.City,
		location.Latitude, location.Longitude, deviceHash, network, risk, string(encoded),
		deviceFP, string(encodedSignals))
	if err != nil {
		return nil, err
	}
	location.Label = locationLabel(location.Country, location.Region, location.City)
	return &Activity{
		ID: eventID, CreatedAt: created, IPAddress: ipAddress, UserAgent: device.UserAgent,
		Device: description.Payload(), DeviceType: description.Device,
		DeviceFP: deviceFP, Signals: device.Evidence(),
		Status: status,
		Reason: truncateRunes(reason, 120), Location: location, Risk: risk, Flags: flags,
	}, nil
}

// RecordSuccess stores an admitted sign-in.
func (a *ActivityStore) RecordSuccess(ctx context.Context, email, ipAddress string,
	device store.DeviceSignals, geo *geoip.Location, at time.Time) (*Activity, error) {
	return a.Record(ctx, email, StatusSuccess, "", ipAddress, device, geo, at)
}

// RecordFailure stores a rejected sign-in for a known address.
func (a *ActivityStore) RecordFailure(ctx context.Context, email, reason, ipAddress string,
	device store.DeviceSignals, geo *geoip.Location, at time.Time) (*Activity, error) {
	return a.Record(ctx, email, StatusFailed, reason, ipAddress, device, geo, at)
}

// ListFor returns an account's recent sign-ins, newest first.
func (a *ActivityStore) ListFor(ctx context.Context, email string, days, limit int) ([]Activity, error) {
	// Python clamps into range rather than resetting to the default, so a zero
	// or negative lookback means one day, not thirty.
	days = clamp(days, 1, ActivityRetentionDays)
	limit = clamp(limit, 1, 200)
	since := a.now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
	rows, err := a.query(ctx,
		"SELECT * FROM user_login_activity WHERE email = ? "+
			"AND julianday(created_at) >= julianday(?) ORDER BY created_at DESC LIMIT ?",
		strings.ToLower(strings.TrimSpace(email)), store.FormatTimestamp(since), limit)
	if err != nil {
		return nil, err
	}
	events := make([]Activity, 0, len(rows))
	for _, row := range rows {
		events = append(events, row.payload())
	}
	return events, nil
}

// Summary counts the events an account owner would see on the security page.
func (a *ActivityStore) Summary(ctx context.Context, email string, days int) (ActivitySummary, error) {
	if days < 1 {
		days = 1
	}
	since := a.now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
	var summary ActivitySummary
	var failed, highRisk sql.NullInt64
	err := a.handle.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) AS total, "+
			"SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END) AS failed, "+
			"SUM(CASE WHEN risk = 'high' THEN 1 ELSE 0 END) AS high_risk "+
			"FROM user_login_activity WHERE email = ? AND julianday(created_at) >= julianday(?)",
		strings.ToLower(strings.TrimSpace(email)), store.FormatTimestamp(since)).
		Scan(&summary.Total, &failed, &highRisk)
	if err != nil {
		return ActivitySummary{}, err
	}
	summary.Failed = int(failed.Int64)
	summary.HighRisk = int(highRisk.Int64)
	return summary, nil
}

// Prune enforces the retention window; the maintenance tick calls it daily.
// The window is taken as given, exactly like Python's "-{int(days)} days".
func (a *ActivityStore) Prune(ctx context.Context, days int) (int64, error) {
	result, err := a.handle.DB().ExecContext(ctx,
		"DELETE FROM user_login_activity WHERE julianday(created_at) < julianday('now', ?)",
		"-"+itoa(days)+" days")
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// flags derives the risk signals Python's _flags appends, in the same order.
func (a *ActivityStore) flags(ctx context.Context, rows []activityRow, email, status, ipAddress,
	deviceHash, deviceFP, network string, now time.Time, geo *geoip.Location, previous *activityRow,
	deviceMismatch bool) ([]string, error) {
	flags := []string{}
	if status == StatusSuccess {
		known, err := a.knownDevice(ctx, email, deviceHash, deviceFP)
		if err != nil {
			return nil, err
		}
		if !known {
			flags = append(flags, "new_device")
		}
	}
	if deviceMismatch {
		flags = append(flags, "device_mismatch")
	}
	if status == StatusSuccess && network != "" && previous != nil &&
		previous.Network != "" && previous.Network != network {
		flags = append(flags, "new_network")
	}
	if status == StatusSuccess && impossibleTravel(rows, now, geo.Latitude, geo.Longitude) {
		flags = append(flags, "impossible_travel")
	}
	addresses := map[string]bool{}
	for _, row := range rows {
		if row.IPAddress != "" {
			addresses[row.IPAddress] = true
		}
	}
	if ipAddress != "" {
		addresses[ipAddress] = true
	}
	if len(addresses) >= manyIPThreshold {
		flags = append(flags, "many_ips")
	}
	if status == StatusFailed {
		failures := 1
		for _, row := range rows {
			if row.Status == StatusFailed {
				failures++
			}
		}
		if failures >= failedAttemptThreshold {
			flags = append(flags, "repeated_failures")
		}
	}
	return flags, nil
}

// knownDevice answers "have we seen this hardware before?". The keyed
// device_fp is authoritative once the account has any fingerprint history: a
// header set that hashes to a new fingerprint is a new device even when its
// User-Agent matches a known one, which is exactly what a spoofed header run
// produces. While history predates the fingerprints, the legacy User-Agent
// match keeps continuity; signal-less requests are treated as known so a
// missing User-Agent cannot raise an alert on every visit.
func (a *ActivityStore) knownDevice(ctx context.Context, email, deviceHash, deviceFP string) (bool, error) {
	if deviceFP != "" {
		var found int
		err := a.handle.DB().QueryRowContext(ctx,
			"SELECT 1 FROM user_login_activity WHERE email = ? AND status = 'success' "+
				"AND device_fp = ? LIMIT 1", email, deviceFP).Scan(&found)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		err = a.handle.DB().QueryRowContext(ctx,
			"SELECT 1 FROM user_login_activity WHERE email = ? AND device_fp != '' LIMIT 1",
			email).Scan(&found)
		if err == nil {
			return false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
	}
	if deviceHash == "" {
		return true, nil
	}
	var found int
	err := a.handle.DB().QueryRowContext(ctx,
		"SELECT 1 FROM user_login_activity WHERE email = ? AND status = 'success' "+
			"AND device_hash = ? LIMIT 1", email, deviceHash).Scan(&found)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	agents, err := a.queryAgents(ctx, email)
	if err != nil {
		return false, err
	}
	for _, agent := range agents {
		if store.AgentHash(agent) == deviceHash {
			return true, nil
		}
	}
	return false, nil
}

func (a *ActivityStore) queryAgents(ctx context.Context, email string) ([]string, error) {
	rows, err := a.handle.DB().QueryContext(ctx,
		"SELECT user_agent FROM user_sessions WHERE email = ? AND revoked_at IS NULL", email)
	if err != nil {
		if missingTable(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var agents []string
	for rows.Next() {
		var agent sql.NullString
		if err := rows.Scan(&agent); err != nil {
			return nil, err
		}
		agents = append(agents, agent.String)
	}
	return agents, rows.Err()
}

func (a *ActivityStore) recent(ctx context.Context, email string, since time.Time) ([]activityRow, error) {
	return a.query(ctx,
		"SELECT * FROM user_login_activity WHERE email = ? "+
			"AND julianday(created_at) >= julianday(?) ORDER BY created_at DESC LIMIT 100",
		email, store.FormatTimestamp(since))
}

func (a *ActivityStore) latestSuccess(ctx context.Context, email string) (*activityRow, error) {
	rows, err := a.query(ctx,
		"SELECT * FROM user_login_activity WHERE email = ? AND status = 'success' "+
			"ORDER BY created_at DESC LIMIT 1", email)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (a *ActivityStore) query(ctx context.Context, statement string, args ...any) ([]activityRow, error) {
	rows, err := a.handle.DB().QueryContext(ctx, statement, args...)
	if err != nil {
		if missingTable(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var result []activityRow
	for rows.Next() {
		values := make([]any, len(columns))
		for index := range values {
			values[index] = new(sql.NullString)
		}
		if err := rows.Scan(values...); err != nil {
			return nil, err
		}
		result = append(result, scanActivity(columns, values))
	}
	return result, rows.Err()
}

// activityRow is a flattened user_login_activity row. SELECT * lets the same
// scan serve the burst, travel and listing queries.
type activityRow struct {
	ID         string
	CreatedAt  string
	IPAddress  string
	UserAgent  string
	DeviceType string
	Status     string
	Reason     string
	Country    string
	Region     string
	City       string
	Latitude   *float64
	Longitude  *float64
	DeviceHash string
	DeviceFP   string
	Signals    string
	Network    string
	Risk       string
	Flags      string
}

func scanActivity(columns []string, values []any) activityRow {
	var row activityRow
	for index, column := range columns {
		holder, ok := values[index].(*sql.NullString)
		if !ok || !holder.Valid {
			continue
		}
		switch column {
		case "id":
			row.ID = holder.String
		case "created_at":
			row.CreatedAt = holder.String
		case "ip_address":
			row.IPAddress = holder.String
		case "user_agent":
			row.UserAgent = holder.String
		case "device_type":
			row.DeviceType = holder.String
		case "status":
			row.Status = holder.String
		case "reason":
			row.Reason = holder.String
		case "country":
			row.Country = holder.String
		case "region":
			row.Region = holder.String
		case "city":
			row.City = holder.String
		case "latitude":
			row.Latitude = floatOf(holder.String)
		case "longitude":
			row.Longitude = floatOf(holder.String)
		case "device_hash":
			row.DeviceHash = holder.String
		case "device_fp":
			row.DeviceFP = holder.String
		case "device_signals":
			row.Signals = holder.String
		case "network":
			row.Network = holder.String
		case "risk":
			row.Risk = holder.String
		case "flags":
			row.Flags = holder.String
		}
	}
	return row
}

// payload renders a stored row the way login_activity._payload does.
func (r activityRow) payload() Activity {
	flags := []string{}
	var decoded any
	if err := json.Unmarshal([]byte(r.Flags), &decoded); err == nil {
		if list, ok := decoded.([]any); ok {
			for _, item := range list {
				flags = append(flags, stringOf(item))
			}
		}
	}
	signals := map[string]any{}
	if err := json.Unmarshal([]byte(r.Signals), &signals); err != nil {
		signals = map[string]any{}
	}
	description := store.DescribeAgent(r.UserAgent)
	deviceType := r.DeviceType
	if deviceType == "" {
		deviceType = description.Device
	}
	return Activity{
		ID: r.ID, CreatedAt: r.CreatedAt, IPAddress: r.IPAddress, UserAgent: r.UserAgent,
		Device: description.Payload(), DeviceType: deviceType,
		DeviceFP: r.DeviceFP, Signals: signals, Status: r.Status,
		Reason: r.Reason,
		Location: ActivityLocation{
			Label: locationLabel(r.Country, r.Region, r.City), Country: r.Country, Region: r.Region,
			City: r.City, Latitude: r.Latitude, Longitude: r.Longitude,
		},
		Risk: r.Risk, Flags: flags,
	}
}

// impossibleTravel looks only at the newest successful sign-in that carries
// coordinates, matching Python's early `return False` inside the loop.
func impossibleTravel(rows []activityRow, now time.Time, latitude, longitude *float64) bool {
	if latitude == nil || longitude == nil {
		return false
	}
	for _, row := range rows {
		if row.Status != StatusSuccess || row.Latitude == nil || row.Longitude == nil {
			continue
		}
		previous, err := parseTimestamp(row.CreatedAt)
		if err != nil {
			continue
		}
		seconds := now.Sub(previous).Seconds()
		if seconds <= 0 || seconds > travelWindowHours*3600 {
			continue
		}
		distance := distanceKM(*row.Latitude, *row.Longitude, *latitude, *longitude)
		return distance >= travelMinKM && distance/(seconds/3600) > travelMaxKMH
	}
	return false
}

// distanceKM is the haversine distance between two points.
func distanceKM(lat1, lon1, lat2, lon2 float64) float64 {
	const radius = 6371.0
	phi1, phi2 := radians(lat1), radians(lat2)
	deltaPhi := radians(lat2 - lat1)
	deltaLambda := radians(lon2 - lon1)
	value := math.Pow(math.Sin(deltaPhi/2), 2) +
		math.Cos(phi1)*math.Cos(phi2)*math.Pow(math.Sin(deltaLambda/2), 2)
	return radius * 2 * math.Atan2(math.Sqrt(value), math.Sqrt(1-value))
}

func radians(value float64) float64 { return value * math.Pi / 180 }

func riskOf(flags []string) string {
	high := map[string]bool{"impossible_travel": true, "many_ips": true, "repeated_failures": true}
	for _, flag := range flags {
		if high[flag] {
			return RiskHigh
		}
	}
	for _, flag := range flags {
		if flag == "new_device" || flag == "device_mismatch" {
			return RiskWarning
		}
	}
	return RiskNormal
}

func activityLocation(geo *geoip.Location) ActivityLocation {
	return ActivityLocation{
		Country:   truncateRunes(geo.Country, 120),
		Region:    truncateRunes(geo.Region, 120),
		City:      truncateRunes(geo.City, 120),
		Latitude:  geo.Latitude,
		Longitude: geo.Longitude,
	}
}

// locationLabel shows "city · country", falling back to the region.
func locationLabel(country, region, city string) string {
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

// parseTimestamp accepts the ISO-8601 variants Python's fromisoformat handles.
func parseTimestamp(value string) (time.Time, error) {
	layouts := []string{
		time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999", "2006-01-02",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, strings.TrimSpace(value)); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, errors.New("unparseable timestamp")
}

func floatOf(value string) *float64 {
	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return nil
	}
	return &parsed
}

func itoa(value int) string { return strconv.Itoa(value) }

// newEventID mirrors uuid.uuid4().hex, which login_activity uses for ids.
func newEventID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}

func stringOf(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case nil:
		return "None"
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(encoded)
	}
}

func clamp(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
