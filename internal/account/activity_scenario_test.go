package account

import (
	"context"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/geoip"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

// The scenarios below mirror tests/test_login_activity.py one branch at a time:
// flags are derived from stored history, so only a real database can show that
// the second sign-in is treated differently from the first.

const (
	activityChrome  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/120.0 Safari/537.36"
	activityFirefox = "Mozilla/5.0 (X11; Linux x86_64; rv:121.0) Gecko/20100101 Firefox/121.0"
	activityOwner   = "owner@example.test"
)

var (
	activityTokyo = geoip.Location{Country: "Japan", Region: "Tokyo", City: "Tokyo",
		Latitude: floatPointer(35.6762), Longitude: floatPointer(139.6503)}
	activityNewYork = geoip.Location{Country: "United States", Region: "New York", City: "New York",
		Latitude: floatPointer(40.7128), Longitude: floatPointer(-74.0060)}
)

func floatPointer(value float64) *float64 { return &value }

func activityStore(t *testing.T, now time.Time) *ActivityStore {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("5a", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := testpg.OpenForParity(t, context.Background(), filepath.Join(t.TempDir(), "vidora.sqlite3"), key)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return NewActivity(store.New(handle), nil, func() time.Time { return now },
		store.DevicePepper("activity-test-pepper"))
}

func mustRecordDevice(t *testing.T, activity *ActivityStore, status, ipAddress string,
	device store.DeviceSignals, geo *geoip.Location, at time.Time) *Activity {
	t.Helper()
	var event *Activity
	var err error
	if status == StatusSuccess {
		event, err = activity.RecordSuccess(context.Background(), activityOwner, ipAddress, device, geo, at)
	} else {
		event, err = activity.RecordFailure(context.Background(), activityOwner, "failed",
			ipAddress, device, geo, at)
	}
	if err != nil {
		t.Fatalf("record %s: %v", status, err)
	}
	if event == nil {
		t.Fatalf("record %s: event was rejected", status)
	}
	return event
}

func mustRecord(t *testing.T, activity *ActivityStore, status, ipAddress, userAgent string,
	geo *geoip.Location, at time.Time) *Activity {
	t.Helper()
	return mustRecordDevice(t, activity, status, ipAddress,
		store.DeviceSignals{UserAgent: userAgent}, geo, at)
}

func hasFlag(event *Activity, flag string) bool {
	for _, item := range event.Flags {
		if item == flag {
			return true
		}
	}
	return false
}

func TestRecordStoresDeviceReasonAndLocation(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	success := mustRecord(t, activity, StatusSuccess, "203.0.113.10", activityChrome, &activityTokyo, now)
	failure := mustRecord(t, activity, StatusFailed, "203.0.113.10", activityChrome, &activityTokyo, now.Add(time.Minute))

	if success.DeviceType != "電腦" {
		t.Errorf("device_type = %q, want 電腦", success.DeviceType)
	}
	if success.Location.Label != "Tokyo · Japan" {
		t.Errorf("label = %q", success.Location.Label)
	}
	if failure.Reason != "failed" {
		t.Errorf("reason = %q", failure.Reason)
	}
	events, err := activity.ListFor(context.Background(), activityOwner, ActivityLookbackDays, ActivityEventLimit)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(events) != 2 || events[0].Status != StatusFailed || events[1].Status != StatusSuccess {
		t.Fatalf("events = %+v", events)
	}
}

func TestFirstDeviceIsNewAndVersionOnlyChangesAreKnown(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	first := mustRecord(t, activity, StatusSuccess, "203.0.113.10", activityChrome, &activityTokyo, now)
	if len(first.Flags) != 1 || first.Flags[0] != "new_device" || first.Risk != RiskWarning {
		t.Fatalf("first flags = %v risk = %q", first.Flags, first.Risk)
	}
	upgraded := strings.Replace(activityChrome, "Chrome/120.0", "Chrome/121.0", 1)
	same := mustRecord(t, activity, StatusSuccess, "203.0.113.10", upgraded, &activityTokyo, now.Add(time.Minute))
	if hasFlag(same, "new_device") {
		t.Errorf("version-only change flagged a new device: %v", same.Flags)
	}
	other := mustRecord(t, activity, StatusSuccess, "203.0.113.10", activityFirefox, &activityTokyo, now.Add(2*time.Minute))
	if !hasFlag(other, "new_device") {
		t.Errorf("second device was not flagged: %v", other.Flags)
	}
}

func TestExistingSessionMakesDeviceKnown(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	stamp := store.FormatTimestamp(now)
	if _, err := activity.handle.DB().ExecContext(context.Background(), `INSERT INTO user_sessions
        (jti,email,fingerprint,user_agent,ip_address,created_at,last_active_at,expires_at)
        VALUES ('jti-1',?,'fingerprint',?,'10.0.0.1',?,?,?)`,
		activityOwner, activityChrome, stamp, stamp, store.FormatTimestamp(now.Add(24*time.Hour))); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	event := mustRecord(t, activity, StatusSuccess, "203.0.113.10", activityChrome, &activityTokyo, now)
	if hasFlag(event, "new_device") {
		t.Errorf("session device was flagged as new: %v", event.Flags)
	}
}

func TestNewNetworkIsFlaggedForSuccessOnly(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	mustRecord(t, activity, StatusSuccess, "10.0.0.10", activityChrome, &activityTokyo, now)
	changed := mustRecord(t, activity, StatusSuccess, "10.0.5.10", activityChrome, &activityTokyo, now.Add(time.Minute))
	if !hasFlag(changed, "new_network") {
		t.Errorf("changed network not flagged: %v", changed.Flags)
	}
	failed := mustRecord(t, activity, StatusFailed, "10.0.9.10", activityChrome, &activityTokyo, now.Add(2*time.Minute))
	if hasFlag(failed, "new_network") {
		t.Errorf("failure flagged a network change: %v", failed.Flags)
	}
}

func TestMultipleAddressesAreHighRisk(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	var last *Activity
	for index := 0; index < 3; index++ {
		last = mustRecord(t, activity, StatusSuccess, "198.51.100."+itoa(10+index), activityChrome,
			&activityTokyo, now.Add(time.Duration(index)*time.Minute))
	}
	if !hasFlag(last, "many_ips") || last.Risk != RiskHigh {
		t.Fatalf("flags = %v risk = %q", last.Flags, last.Risk)
	}
}

func TestRepeatedFailuresReachHighRisk(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	for index := 0; index < 5; index++ {
		event := mustRecord(t, activity, StatusFailed, "203.0.113.10", activityChrome, &activityTokyo,
			now.Add(time.Duration(index)*time.Second))
		if index < 4 && hasFlag(event, "repeated_failures") {
			t.Fatalf("attempt %d already flagged: %v", index+1, event.Flags)
		}
		if index == 4 {
			if len(event.Flags) != 1 || event.Flags[0] != "repeated_failures" {
				t.Fatalf("fifth flags = %v", event.Flags)
			}
			if event.Risk != RiskHigh {
				t.Fatalf("fifth risk = %q", event.Risk)
			}
		}
	}
}

func TestImpossibleTravelIsHighRisk(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	mustRecord(t, activity, StatusSuccess, "203.0.113.10", activityChrome, &activityTokyo, now)
	event := mustRecord(t, activity, StatusSuccess, "203.0.113.10", activityChrome, &activityNewYork, now.Add(time.Hour))
	if len(event.Flags) != 1 || event.Flags[0] != "impossible_travel" || event.Risk != RiskHigh {
		t.Fatalf("flags = %v risk = %q", event.Flags, event.Risk)
	}
}

func TestListForSummaryAndPrune(t *testing.T) {
	// prune compares against the database clock, so this case runs on it too.
	now := time.Now().UTC().Truncate(time.Second)
	activity := activityStore(t, now)
	old := mustRecord(t, activity, StatusSuccess, "203.0.113.10", activityChrome, &activityTokyo,
		now.Add(-40*24*time.Hour))
	recent := mustRecord(t, activity, StatusSuccess, "203.0.113.10", activityChrome, &activityTokyo,
		now.Add(-time.Minute))

	listed, err := activity.ListFor(context.Background(), activityOwner, ActivityLookbackDays, ActivityEventLimit)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != recent.ID {
		t.Fatalf("default lookback = %+v", listed)
	}
	wider, err := activity.ListFor(context.Background(), activityOwner, 60, ActivityEventLimit)
	if err != nil {
		t.Fatalf("list 60: %v", err)
	}
	if len(wider) != 2 {
		t.Fatalf("60 day lookback = %d events", len(wider))
	}
	limited, err := activity.ListFor(context.Background(), activityOwner, ActivityLookbackDays, 1)
	if err != nil {
		t.Fatalf("list limit 1: %v", err)
	}
	if len(limited) != 1 || limited[0].ID != recent.ID {
		t.Fatalf("limit = %+v", limited)
	}
	summary, err := activity.Summary(context.Background(), activityOwner, ActivityLookbackDays)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if summary != (ActivitySummary{Total: 1, Failed: 0, HighRisk: 0}) {
		t.Fatalf("summary = %+v", summary)
	}
	if _, err := activity.handle.DB().ExecContext(context.Background(),
		"UPDATE user_login_activity SET created_at = ? WHERE id = ?",
		store.FormatTimestamp(now.Add(-100*24*time.Hour)), recent.ID); err != nil {
		t.Fatalf("age event: %v", err)
	}
	removed, err := activity.Prune(context.Background(), ActivityRetentionDays)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if removed != 1 {
		t.Fatalf("pruned %d rows, want 1", removed)
	}
	survivors, err := activity.ListFor(context.Background(), activityOwner, 60, ActivityEventLimit)
	if err != nil {
		t.Fatalf("list after prune: %v", err)
	}
	if len(survivors) != 1 || survivors[0].ID != old.ID {
		t.Fatalf("survivors = %+v", survivors)
	}
}

// TestListForClampsLikePython pins the boundary semantics: Python's clamp
// keeps a zero or negative argument at one day instead of the default.
func TestListForClampsLikePython(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	inside := mustRecord(t, activity, StatusSuccess, "203.0.113.10", activityChrome, &activityTokyo,
		now.Add(-12*time.Hour))
	outside := mustRecord(t, activity, StatusSuccess, "203.0.113.10", activityChrome, &activityTokyo,
		now.Add(-3*24*time.Hour))
	for _, days := range []int{0, -5} {
		events, err := activity.ListFor(context.Background(), activityOwner, days, ActivityEventLimit)
		if err != nil {
			t.Fatalf("list days=%d: %v", days, err)
		}
		if len(events) != 1 || events[0].ID != inside.ID {
			t.Fatalf("days=%d returned %+v", days, events)
		}
	}
	all, err := activity.ListFor(context.Background(), activityOwner, 1000, ActivityEventLimit)
	if err != nil {
		t.Fatalf("list 1000: %v", err)
	}
	if len(all) != 2 || all[1].ID != outside.ID {
		t.Fatalf("retention cap returned %+v", all)
	}
	empty, err := activity.ListFor(context.Background(), activityOwner, ActivityLookbackDays, 0)
	if err != nil {
		t.Fatalf("list limit=0: %v", err)
	}
	if len(empty) != 1 || empty[0].ID != inside.ID {
		t.Fatalf("limit=0 returned %+v", empty)
	}
}

// activityMacSignals is one real desktop Chrome sign-in's worth of evidence.
var activityMacSignals = store.DeviceSignals{
	UserAgent:       activityChrome,
	UA:              `"Chromium";v="120", "Google Chrome";v="120"`,
	Mobile:          "?0",
	Platform:        `"macOS"`,
	PlatformVersion: `"14.2.1"`,
	Arch:            "arm",
	Bitness:         "64",
	DeviceMemory:    "8",
}

// TestFingerprintSurvivesUpdatesButNotSpoofing pins the anti-forgery contract:
// routine browser/OS updates keep one hardware fingerprint, while edited
// headers can only mint a new fingerprint (new_device) and expose the forgery
// (device_mismatch). The HMAC key never leaves the server, so no header set can
// replay a known device's recorded hash.
func TestFingerprintSurvivesUpdatesButNotSpoofing(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	first := mustRecordDevice(t, activity, StatusSuccess, "203.0.113.10", activityMacSignals, &activityTokyo, now)
	if len(first.DeviceFP) != 64 {
		t.Fatalf("device_fp = %q, want 64 hex characters", first.DeviceFP)
	}
	if !hasFlag(first, "new_device") {
		t.Fatalf("first sign-in flags = %v", first.Flags)
	}
	upgraded := activityMacSignals
	upgraded.UserAgent = strings.Replace(activityChrome, "Chrome/120.0", "Chrome/126.0.6478.127", 1)
	upgraded.PlatformVersion = `"14.5"`
	same := mustRecordDevice(t, activity, StatusSuccess, "203.0.113.10", upgraded, &activityTokyo, now.Add(time.Minute))
	if same.DeviceFP != first.DeviceFP {
		t.Fatalf("version-only update changed fingerprint: %q vs %q", same.DeviceFP, first.DeviceFP)
	}
	if hasFlag(same, "new_device") {
		t.Errorf("same hardware flagged as new: %v", same.Flags)
	}
	// The same User-Agent with forged hints: a "phone" that speaks desktop macOS.
	spoofed := activityMacSignals
	spoofed.Mobile = "?1"
	forged := mustRecordDevice(t, activity, StatusSuccess, "203.0.113.10", spoofed, &activityTokyo, now.Add(2*time.Minute))
	if forged.DeviceFP == first.DeviceFP {
		t.Fatal("spoofed headers reproduced a known fingerprint")
	}
	if !hasFlag(forged, "new_device") || !hasFlag(forged, "device_mismatch") {
		t.Fatalf("forged flags = %v", forged.Flags)
	}
	if forged.Risk != RiskWarning {
		t.Fatalf("forged risk = %q, want %q", forged.Risk, RiskWarning)
	}
	// The listed payload keeps the audit trail the administrator reads.
	events, err := activity.ListFor(context.Background(), activityOwner, ActivityLookbackDays, ActivityEventLimit)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3", len(events))
	}
	latest := events[0]
	if latest.DeviceFP != forged.DeviceFP || latest.Signals["mobile"] != "?1" {
		t.Fatalf("listed signals = %v fp = %q", latest.Signals, latest.DeviceFP)
	}
	mismatch, _ := latest.Signals["mismatch"].([]any)
	if len(mismatch) != 1 || mismatch[0] != "mobile_hint_vs_ua" {
		t.Fatalf("listed mismatch = %v", latest.Signals["mismatch"])
	}
}

// TestHardwareChangeIsANewDevice: a fingerprint is a hardware identity, so a
// different model or architecture is a different device even with one UA.
func TestHardwareChangeIsANewDevice(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	base := mustRecordDevice(t, activity, StatusSuccess, "203.0.113.10", activityMacSignals, &activityTokyo, now)
	other := activityMacSignals
	other.Arch = "x86"
	changed := mustRecordDevice(t, activity, StatusSuccess, "203.0.113.10", other, &activityTokyo, now.Add(time.Minute))
	if changed.DeviceFP == base.DeviceFP || !hasFlag(changed, "new_device") {
		t.Fatalf("hardware change flags = %v fp = %q", changed.Flags, changed.DeviceFP)
	}
}

// TestDeviceClassificationRecordsPhoneTabletDesktop proves the admin record
// answers "which device signed in" from hardware hints, not UA guesswork.
func TestDeviceClassificationRecordsPhoneTabletDesktop(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	activity := activityStore(t, now)
	desktop := mustRecordDevice(t, activity, StatusSuccess, "203.0.113.10", activityMacSignals, &activityTokyo, now)
	phone := activityMacSignals
	phone.Mobile = "?1"
	phone.Model = "Pixel 8"
	phone.Platform = `"android"`
	phoneEvent := mustRecordDevice(t, activity, StatusSuccess, "203.0.113.11", phone, &activityTokyo, now.Add(time.Minute))
	tablet := activityMacSignals
	tablet.Model = "SM-X710"
	tablet.Platform = `"android"`
	tabletEvent := mustRecordDevice(t, activity, StatusSuccess, "203.0.113.12", tablet, &activityTokyo, now.Add(2*time.Minute))
	if desktop.DeviceType != "電腦" || phoneEvent.DeviceType != "手機" || tabletEvent.DeviceType != "平板" {
		t.Fatalf("device types = %q %q %q", desktop.DeviceType, phoneEvent.DeviceType, tabletEvent.DeviceType)
	}
	if phoneEvent.Signals["model"] != "Pixel 8" {
		t.Fatalf("model evidence = %v", phoneEvent.Signals)
	}
}
