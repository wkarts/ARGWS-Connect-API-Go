package findhub

// Pure, provider-independent policy port of Connect API Node
// findhub-tracking.policy.ts (9d56d96). No provider requests, scheduler,
// persisted location, or authorization is performed by these functions.
import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type TrackingSettings struct {
	IntervalSeconds               int64 `json:"intervalSeconds"`
	TimeoutMS                     int64 `json:"timeoutMs"`
	StaleAfterSeconds             int64 `json:"staleAfterSeconds"`
	HistoryEnabled                bool  `json:"historyEnabled"`
	RetentionDays                 int64 `json:"retentionDays"`
	ReconciliationEnabled         bool  `json:"reconciliationEnabled"`
	ReconciliationOnBoot          bool  `json:"reconciliationOnBoot"`
	ReconciliationPeriodicEnabled bool  `json:"reconciliationPeriodicEnabled"`
	ReconciliationPeriodSeconds   int64 `json:"reconciliationPeriodSeconds"`
	ReconciliationLookbackHours   int64 `json:"reconciliationLookbackHours"`
	ReconciliationMinGapSeconds   int64 `json:"reconciliationMinGapSeconds"`
	ReconciliationAttempts        int64 `json:"reconciliationAttempts"`
}

// Node defaults, before deployment-specific overrides. Validate overrides before use.
func DefaultTrackingSettings() TrackingSettings {
	return TrackingSettings{60, 30000, 300, true, 30, true, true, false, 3600, 48, 300, 3}
}
func (s TrackingSettings) Validate() error {
	for _, v := range [][3]int64{
		{s.IntervalSeconds, 0, 86400}, {s.TimeoutMS, 1, 2147483647},
		{s.StaleAfterSeconds, 30, 604800}, {s.RetentionDays, 0, 36500},
		{s.ReconciliationPeriodSeconds, 60, 2592000}, {s.ReconciliationLookbackHours, 1, 720},
		{s.ReconciliationMinGapSeconds, 30, 2592000}, {s.ReconciliationAttempts, 1, 10},
	} {
		if v[0] < v[1] || v[0] > v[2] {
			return errors.New("tracking setting outside bounds")
		}
	}
	return nil
}

// Zero means serialized, continuous work after success, not parallel work.
// This function defines only the delay; callers must enforce source consent,
// cancellation, exclusivity and rate limits.
func TrackingDelay(intervalSeconds int64, failures int) (time.Duration, error) {
	if intervalSeconds < 0 || intervalSeconds > 86400 {
		return 0, errors.New("tracking interval outside bounds")
	}
	ms := intervalSeconds * 1000
	if failures > 0 {
		if ms < 1000 {
			ms = 1000
		}
		if failures > 4 {
			failures = 4
		}
		ms *= 1 << failures
		if ms > 86400000 {
			ms = 86400000
		}
	}
	return time.Duration(ms) * time.Millisecond, nil
}

type PositionObservation struct {
	DeviceID         string   `json:"deviceId"`
	GoogleDeviceID   string   `json:"googleDeviceId"`
	Latitude         float64  `json:"latitude"`
	Longitude        float64  `json:"longitude"`
	Altitude         *float64 `json:"altitude,omitempty"`
	Accuracy         *float64 `json:"accuracy,omitempty"`
	Timestamp        string   `json:"timestamp"`
	Source           string   `json:"source"`
	SemanticLocation *string  `json:"semanticLocation,omitempty"`
	OwnReport        bool     `json:"ownReport"`
}

func observationTime(p PositionObservation) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
	return t.Truncate(time.Millisecond)
}
func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func ValidPosition(p PositionObservation, now time.Time) bool {
	t := observationTime(p)
	return finite(p.Latitude) && p.Latitude >= -90 && p.Latitude <= 90 &&
		finite(p.Longitude) && p.Longitude >= -180 && p.Longitude <= 180 &&
		(p.Accuracy == nil || (finite(*p.Accuracy) && *p.Accuracy >= 0 && *p.Accuracy <= 40075017)) &&
		(p.Altitude == nil || (finite(*p.Altitude) && math.Abs(*p.Altitude) <= 100000)) &&
		t.After(time.Unix(0, 0)) && !t.After(now.Add(5*time.Minute))
}
func eqOptional[T comparable](a, b *T) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
func IsNewPositionObservation(p PositionObservation, previous *PositionObservation) bool {
	if previous == nil {
		return true
	}
	t, prev := observationTime(p), observationTime(*previous)
	if !t.Equal(prev) {
		return t.After(prev)
	}
	return p.Latitude != previous.Latitude || p.Longitude != previous.Longitude ||
		!eqOptional(p.Altitude, previous.Altitude) || !eqOptional(p.Accuracy, previous.Accuracy) ||
		!eqOptional(p.SemanticLocation, previous.SemanticLocation)
}
func positionAccuracy(p PositionObservation) float64 {
	if p.Accuracy == nil || !finite(*p.Accuracy) {
		return math.Inf(1)
	}
	return *p.Accuracy
}

// Sort valid reports newest first, then better accuracy, then own report.
func SortPositionPreference(reports []PositionObservation) {
	sort.SliceStable(reports, func(i, j int) bool {
		a, b := reports[i], reports[j]
		t, u := observationTime(a), observationTime(b)
		if !t.Equal(u) {
			return t.After(u)
		}
		x, y := positionAccuracy(a), positionAccuracy(b)
		if x != y {
			return x < y
		}
		return a.OwnReport && !b.OwnReport
	})
}

// Node JSON.stringify normalizes negative zero and emits literal U+2028/U+2029.
func jsPositionNumber(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}
func jsOptionalPositionNumber(v *float64) any {
	if v == nil {
		return nil
	}
	return jsPositionNumber(*v)
}
func nodeJSONLiteralSeparators(raw []byte) []byte {
	// Walk encoded JSON escapes together; do not alter a literal backslash
	// followed by the letters u2028 or u2029.
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			if len(raw)-i >= 6 && bytes.Equal(raw[i:i+5], []byte("\\u202")) && (raw[i+5] == '8' || raw[i+5] == '9') {
				out = append(out, 0xe2, 0x80, 0xa8+raw[i+5]-'8')
				i += 5
				continue
			}
			out = append(out, raw[i], raw[i+1])
			i++
			continue
		}
		out = append(out, raw[i])
	}
	return out
}
func PositionFingerprint(p PositionObservation) (string, error) {
	// Match the Node hash input field order. Do not hash identity or transport metadata.
	// Each storage record must still be scoped by authenticated account and device.
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode([]any{p.Timestamp, jsPositionNumber(p.Latitude), jsPositionNumber(p.Longitude), jsOptionalPositionNumber(p.Altitude), jsOptionalPositionNumber(p.Accuracy), p.Source, p.SemanticLocation, p.OwnReport}); err != nil {
		return "", err
	}
	h := sha256.Sum256(nodeJSONLiteralSeparators(bytes.TrimSuffix(b.Bytes(), []byte("\n"))))
	return hex.EncodeToString(h[:]), nil
}
func LocationAvailability(p *PositionObservation, staleAfterSeconds int64, providerStatus string, now time.Time) string {
	if providerStatus == "offline" {
		return "offline"
	}
	if p == nil || !ValidPosition(*p, now) {
		return "no_location"
	}
	if now.Sub(observationTime(*p)) > time.Duration(staleAfterSeconds)*time.Second {
		return "stale"
	}
	if providerStatus == "online" {
		return "online"
	}
	return "recent"
}
func HistoryEligible(p PositionObservation, s TrackingSettings, now time.Time) bool {
	return s.HistoryEnabled && ValidPosition(p, now) && (s.RetentionDays == 0 || !observationTime(p).Before(now.Add(-time.Duration(s.RetentionDays)*24*time.Hour)))
}

// MissingHistoryRange identifies the largest missing interval among bounded
// timestamps already provided to the caller from its authorized device history.
// It never requests new data. lastLocationAt is authoritative for the tail,
// rather than the end of a truncated history page.
type MissingHistoryRange struct{ From, To time.Time }

func LargestMissingHistoryRange(history []time.Time, lastLocationAt time.Time, now time.Time, s TrackingSettings, intervalSeconds int64) (MissingHistoryRange, bool, error) {
	if err := s.Validate(); err != nil {
		return MissingHistoryRange{}, false, err
	}
	if intervalSeconds < 0 || intervalSeconds > 86400 {
		return MissingHistoryRange{}, false, errors.New("tracking interval outside bounds")
	}
	lookback := now.Add(-time.Duration(s.ReconciliationLookbackHours) * time.Hour)
	threshold := max(s.ReconciliationMinGapSeconds, intervalSeconds*2)
	eligible := make([]time.Time, 0, min(len(history), 5000))
	// The caller supplies the newest bounded page, not arbitrary other-account rows.
	if len(history) > 5000 {
		return MissingHistoryRange{}, false, errors.New("history exceeds bounded page")
	}
	for _, t := range history {
		if !t.Before(lookback) && !t.After(now) {
			eligible = append(eligible, t)
		}
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i].Before(eligible[j]) })
	var selected MissingHistoryRange
	var longest time.Duration
	consider := func(from, to time.Time) {
		d := to.Sub(from)
		if d >= time.Duration(threshold)*time.Second && (longest == 0 || d > longest) {
			selected = MissingHistoryRange{from, to}
			longest = d
		}
	}
	for idx := 1; idx < len(eligible); idx++ {
		consider(eligible[idx-1], eligible[idx])
	}
	last := lastLocationAt
	if last.IsZero() && len(eligible) > 0 {
		last = eligible[len(eligible)-1]
	}
	if !last.IsZero() {
		if last.Before(lookback) {
			last = lookback
		}
		consider(last, now)
	}
	return selected, longest > 0, nil
}

// MergeTrackingSettings implements the strict Node endpoint schema: a partial
// object of integer/boolean settings only, with no additional properties.
func MergeTrackingSettings(base TrackingSettings, raw []byte) (TrackingSettings, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return base, errors.New("invalid tracking settings")
	}
	integers := map[string]*int64{"intervalSeconds": &base.IntervalSeconds, "timeoutMs": &base.TimeoutMS, "staleAfterSeconds": &base.StaleAfterSeconds, "retentionDays": &base.RetentionDays, "reconciliationPeriodSeconds": &base.ReconciliationPeriodSeconds, "reconciliationLookbackHours": &base.ReconciliationLookbackHours, "reconciliationMinGapSeconds": &base.ReconciliationMinGapSeconds, "reconciliationAttempts": &base.ReconciliationAttempts}
	bools := map[string]*bool{"historyEnabled": &base.HistoryEnabled, "reconciliationEnabled": &base.ReconciliationEnabled, "reconciliationOnBoot": &base.ReconciliationOnBoot, "reconciliationPeriodicEnabled": &base.ReconciliationPeriodicEnabled}
	for key, value := range fields {
		if dst, ok := integers[key]; ok {
			var n float64
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &n) != nil || !finite(n) || math.Trunc(n) != n || n < 0 || n > 2147483647 {
				return base, errors.New("invalid tracking integer")
			}
			*dst = int64(n)
		} else if dst, ok := bools[key]; ok {
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, dst) != nil {
				return base, errors.New("invalid tracking boolean")
			}
		} else {
			return base, errors.New("unknown tracking setting")
		}
	}
	if err := base.Validate(); err != nil {
		return base, err
	}
	return base, nil
}

// TrackingSettingsFromEnv mirrors the Node deployment defaults. Invalid numeric
// environment settings fail explicitly rather than inventing provider behavior.
func TrackingSettingsFromEnv() (TrackingSettings, error) {
	s := DefaultTrackingSettings()
	for key, dst := range map[string]*int64{
		"FINDHUB_DEFAULT_TRACKING_INTERVAL_SECONDS": &s.IntervalSeconds,
		"FINDHUB_LOCATION_TIMEOUT_MS":               &s.TimeoutMS,
		"FINDHUB_HISTORY_RETENTION_DAYS":            &s.RetentionDays,
		"FINDHUB_RECONCILIATION_PERIOD_SECONDS":     &s.ReconciliationPeriodSeconds,
		"FINDHUB_RECONCILIATION_LOOKBACK_HOURS":     &s.ReconciliationLookbackHours,
		"FINDHUB_RECONCILIATION_MIN_GAP_SECONDS":    &s.ReconciliationMinGapSeconds,
		"FINDHUB_RECONCILIATION_ATTEMPTS":           &s.ReconciliationAttempts,
	} {
		if v := os.Getenv(key); v != "" {
			n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil || !finite(n) || math.Trunc(n) != n || n < 0 || n > 2147483647 {
				return s, errors.New("invalid tracking environment setting")
			}
			*dst = int64(n)
		}
	}
	for key, dst := range map[string]*bool{
		"FINDHUB_STORE_POSITION_HISTORY":          &s.HistoryEnabled,
		"FINDHUB_RECONCILIATION_ENABLED":          &s.ReconciliationEnabled,
		"FINDHUB_RECONCILIATION_ON_BOOT":          &s.ReconciliationOnBoot,
		"FINDHUB_RECONCILIATION_PERIODIC_ENABLED": &s.ReconciliationPeriodicEnabled,
	} {
		if v, ok := os.LookupEnv(key); ok {
			*dst = strings.EqualFold(v, "true")
		}
	}
	return s, s.Validate()
}
