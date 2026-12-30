package findhub

import (
	"math"
	"testing"
	"time"
)

func TestNodeTrackingDefaultsAndBounds(t *testing.T) {
	s := DefaultTrackingSettings()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.IntervalSeconds != 60 || s.TimeoutMS != 30000 || s.StaleAfterSeconds != 300 || !s.HistoryEnabled || s.RetentionDays != 30 || !s.ReconciliationEnabled || !s.ReconciliationOnBoot || s.ReconciliationPeriodicEnabled || s.ReconciliationPeriodSeconds != 3600 || s.ReconciliationLookbackHours != 48 || s.ReconciliationMinGapSeconds != 300 || s.ReconciliationAttempts != 3 {
		t.Fatal("default mismatch")
	}
	s.IntervalSeconds = 0
	s.RetentionDays = 0
	s.TimeoutMS = 2147483647
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	s.TimeoutMS = 2147483648
	if s.Validate() == nil {
		t.Fatal("invalid timeout accepted")
	}
	for _, tc := range []struct {
		i    int64
		f    int
		want time.Duration
	}{
		{0, 0, 0}, {0, 1, 2 * time.Second}, {0, 5, 16 * time.Second}, {60, 0, time.Minute}, {60, 2, 4 * time.Minute}, {86400, 2, 24 * time.Hour}} {
		got, err := TrackingDelay(tc.i, tc.f)
		if err != nil || got != tc.want {
			t.Fatalf("%v: %v %v", tc, got, err)
		}
	}
}
func TestNodePositionPolicy(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	accuracy := 3.0
	semantic := "fixture"
	p := PositionObservation{Latitude: 10.125, Longitude: -20.5, Accuracy: &accuracy, Timestamp: "2026-01-01T00:00:00.000Z", Source: "NETWORK", SemanticLocation: &semantic}
	if !ValidPosition(p, now) {
		t.Fatal("valid synthetic report rejected")
	}
	h, err := PositionFingerprint(p)
	if err != nil || h != "15efabccec83a54e585983445bafa768ae155a0cb648b88b03723a490fb95936" {
		t.Fatalf("fingerprint %s %v", h, err)
	}
	same := p
	same.Source = "RECENT"
	same.OwnReport = true
	if IsNewPositionObservation(same, &p) {
		t.Fatal("transport change counted as new observation")
	}
	better := same
	betterAcc := 2.0
	better.Accuracy = &betterAcc
	if !IsNewPositionObservation(better, &p) {
		t.Fatal("precision change not counted")
	}
	older := better
	older.Timestamp = now.Add(-time.Minute).Format(time.RFC3339Nano)
	if IsNewPositionObservation(older, &p) {
		t.Fatal("old observation counted as new")
	}
	reports := []PositionObservation{older, p, same, better}
	SortPositionPreference(reports)
	if reports[0].Accuracy != better.Accuracy || !reports[1].OwnReport || reports[3].Timestamp != older.Timestamp {
		t.Fatal("preference order")
	}
	invalid := p
	invalid.Latitude = math.NaN()
	if ValidPosition(invalid, now) {
		t.Fatal("nan accepted")
	}
	invalid = p
	invalid.Timestamp = now.Add(5*time.Minute + time.Second).Format(time.RFC3339Nano)
	if ValidPosition(invalid, now) {
		t.Fatal("future rejected bound failed")
	}
	if LocationAvailability(&p, 300, "offline", now) != "offline" || LocationAvailability(nil, 300, "online", now) != "no_location" || LocationAvailability(&p, 30, "online", now.Add(time.Minute)) != "stale" || LocationAvailability(&p, 30, "online", now) != "online" || LocationAvailability(&p, 30, "", now) != "recent" {
		t.Fatal("availability mismatch")
	}
	s := DefaultTrackingSettings()
	s.RetentionDays = 1
	if HistoryEligible(p, s, now.Add(25*time.Hour)) {
		t.Fatal("expired position retained")
	}
	s.RetentionDays = 0
	if !HistoryEligible(p, s, now.Add(25*time.Hour)) {
		t.Fatal("unlimited retention mismatch")
	}
	s.HistoryEnabled = false
	if HistoryEligible(p, s, now) {
		t.Fatal("disabled history retained")
	}
}
func TestNodeLargestHistoryGap(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := DefaultTrackingSettings()
	timestamps := []time.Time{now.Add(-time.Hour), now.Add(-2 * time.Hour), now.Add(-3 * time.Hour), now.Add(-61 * time.Minute)}
	newest := now.Add(-time.Minute)
	gap, ok, err := LargestMissingHistoryRange(timestamps, newest, now, s, 60)
	if err != nil || !ok || !gap.From.Equal(now.Add(-3*time.Hour)) || !gap.To.Equal(now.Add(-2*time.Hour)) {
		t.Fatalf("largest gap: %+v %v %v", gap, ok, err)
	}
	gap, ok, err = LargestMissingHistoryRange(nil, now.Add(-72*time.Hour), now, s, 60)
	if err != nil || !ok || !gap.From.Equal(now.Add(-48*time.Hour)) || !gap.To.Equal(now) {
		t.Fatal("lookback bound")
	}
	if _, ok, err = LargestMissingHistoryRange(nil, time.Time{}, now, s, 60); ok || err != nil {
		t.Fatal("invented a missing period with no evidence")
	}
	if _, _, err = LargestMissingHistoryRange(make([]time.Time, 5001), time.Time{}, now, s, 60); err == nil {
		t.Fatal("unbounded history")
	}
}

func TestNodeFingerprintUnicodeAndZero(t *testing.T) {
	zero := math.Copysign(0, -1)
	accuracy := 3.0
	semantic := "<>&\\u2028\u2028\u2029"
	p := PositionObservation{Latitude: zero, Longitude: 0, Altitude: &zero, Accuracy: &accuracy, Timestamp: "2026-01-01T00:00:00.000Z", Source: "NETWORK", SemanticLocation: &semantic}
	h, err := PositionFingerprint(p)
	if err != nil || h != "018a020a8d1d424eed3322fd33913442518200ec1e78518fb104d7802a10ba03" {
		t.Fatalf("node unicode/negative zero fingerprint mismatch: %s %v", h, err)
	}
}

func TestNodeTrackingPartialAndEnvironment(t *testing.T) {
	s := DefaultTrackingSettings()
	v, e := MergeTrackingSettings(s, []byte(`{"intervalSeconds":0,"historyEnabled":false,"timeoutMs":1.0}`))
	if e != nil || v.IntervalSeconds != 0 || v.HistoryEnabled || v.TimeoutMS != 1 || v.RetentionDays != s.RetentionDays {
		t.Fatalf("merge %+v %v", v, e)
	}
	for _, raw := range []string{`null`, `[]`, `{}`, `{"x":1}`, `{"timeoutMs":null}`, `{"timeoutMs":0.5}`, `{"timeoutMs":0}`, `{"historyEnabled":null}`, `{"historyEnabled":"true"}`, `{"intervalSeconds":86401}`, `{}{}`} {
		_, e := MergeTrackingSettings(s, []byte(raw))
		if (e == nil) != (raw == "{}") {
			t.Fatalf("schema mismatch %s %v", raw, e)
		}
	}
	t.Setenv("FINDHUB_DEFAULT_TRACKING_INTERVAL_SECONDS", "0")
	t.Setenv("FINDHUB_STORE_POSITION_HISTORY", "false")
	t.Setenv("FINDHUB_LOCATION_TIMEOUT_MS", "9000")
	v, e = TrackingSettingsFromEnv()
	if e != nil || v.IntervalSeconds != 0 || v.HistoryEnabled || v.TimeoutMS != 9000 {
		t.Fatalf("env %+v %v", v, e)
	}
	t.Setenv("FINDHUB_LOCATION_TIMEOUT_MS", "0")
	if _, e = TrackingSettingsFromEnv(); e == nil {
		t.Fatal("invalid env accepted")
	}
}
