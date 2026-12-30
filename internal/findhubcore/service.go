// Package findhubcore implements only provider-independent state management for
// a separately authorized device catalogue source. No Google credentials,
// browser state, device collection, web routes or background tracking exist here.
package findhubcore

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
)

var (
	ErrAuthorization     = errors.New("explicit account and device authorization required")
	ErrSourceUnavailable = errors.New("authorized provider source unavailable")
	ErrConflict          = errors.New("account state changed")
	ErrInvalid           = errors.New("invalid catalogue or observation")
)

// Account is an opaque identity from the authorized provider; it is not an
// email, credential, or token. Permission must come from the provider, not UI.
type Account struct{ InstanceID, ProviderAccountID string }
type Device struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	OwnerVerified  bool   `json:"ownerVerified"`
	VisibleConsent bool   `json:"visibleConsent"`
}
type Catalogue struct {
	Account    Account
	Devices    []Device
	Complete   bool
	VerifiedAt time.Time
}
type Position struct {
	DeviceID   string    `json:"deviceId"`
	Lat        float64   `json:"latitude"`
	Lon        float64   `json:"longitude"`
	Accuracy   *float64  `json:"accuracy,omitempty"`
	RecordedAt time.Time `json:"recordedAt"`
	Source     string    `json:"source"`
}
type DevicePermission struct {
	Account        Account
	DeviceID       string
	ExpiresAt      time.Time
	OwnDevice      bool
	VisibleConsent bool
}

// Node reference tracking policy 808d47be. These are preferences only;
// no timer is installed without a separately authorized production source.
type Settings struct {
	IntervalSeconds               int  `json:"intervalSeconds"`
	TimeoutMS                     int  `json:"timeoutMs"`
	StaleAfterSeconds             int  `json:"staleAfterSeconds"`
	HistoryEnabled                bool `json:"historyEnabled"`
	RetentionDays                 int  `json:"retentionDays"`
	ReconciliationEnabled         bool `json:"reconciliationEnabled"`
	ReconciliationOnBoot          bool `json:"reconciliationOnBoot"`
	ReconciliationPeriodicEnabled bool `json:"reconciliationPeriodicEnabled"`
	ReconciliationPeriodSeconds   int  `json:"reconciliationPeriodSeconds"`
	ReconciliationLookbackHours   int  `json:"reconciliationLookbackHours"`
	ReconciliationMinGapSeconds   int  `json:"reconciliationMinGapSeconds"`
	ReconciliationAttempts        int  `json:"reconciliationAttempts"`
}

func DefaultSettings() Settings {
	return Settings{IntervalSeconds: 60, TimeoutMS: 30000, StaleAfterSeconds: 300, HistoryEnabled: true, RetentionDays: 30,
		ReconciliationEnabled: true, ReconciliationOnBoot: true, ReconciliationPeriodSeconds: 3600, ReconciliationLookbackHours: 48, ReconciliationMinGapSeconds: 300, ReconciliationAttempts: 3}
}
func (v Settings) Validate() error {
	for _, bounds := range [][3]int{{v.IntervalSeconds, 0, 86400}, {v.TimeoutMS, 1, 2147483647}, {v.StaleAfterSeconds, 30, 604800},
		{v.RetentionDays, 0, 36500}, {v.ReconciliationPeriodSeconds, 60, 2592000}, {v.ReconciliationLookbackHours, 1, 720},
		{v.ReconciliationMinGapSeconds, 30, 2592000}, {v.ReconciliationAttempts, 1, 10}} {
		if bounds[0] < bounds[1] || bounds[0] > bounds[2] {
			return ErrInvalid
		}
	}
	return nil
}

type State struct {
	Account        Account    `json:"account"`
	Catalogue      Catalogue  `json:"catalogue"`
	SelectedDevice string     `json:"selectedDevice,omitempty"`
	Settings       Settings   `json:"settings"`
	History        []Position `json:"history"`
}
type Repository interface {
	Load(context.Context, Account) (State, string, error)
	Save(context.Context, Account, string, State) error
}

// Source must be a genuinely authorized provider. It must independently
// validate the account and the selected physical device. No production source
// is registered by this package; the Google consumer issuance path is unresolved.
type Source interface {
	Catalogue(context.Context, Account) (Catalogue, error)
	AuthorizeOwnDevice(context.Context, Account, string) (DevicePermission, error)
	OwnDeviceObservations(context.Context, DevicePermission) ([]Position, error)
}
type Event struct {
	Name        string
	Account     Account
	DeviceCount int
}
type Service struct {
	Repo   Repository
	Source Source
	Now    func() time.Time
	Emit   func(Event)
}

func (s Service) clock() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
func validText(v string, max int) bool {
	return v != "" && len(v) <= max && strings.IndexFunc(v, func(r rune) bool { return r < 32 || r == 127 }) < 0
}
func validAccount(a Account) bool {
	return validText(a.InstanceID, 128) && validText(a.ProviderAccountID, 512)
}
func (s Service) ready(a Account) error {
	if !validAccount(a) || s.Repo == nil {
		return ErrInvalid
	}
	if s.Source == nil {
		return ErrSourceUnavailable
	}
	return nil
}

// Refresh follows Node's per-instance/account device identity and upsert model.
// Only the owner-certified devices are eligible for selection. Partial results
// preserve metadata but revoke stale authority; an explicit complete result
// replaces inventory, and no selection survives a missing/revoked device.
func (s Service) Refresh(ctx context.Context, a Account) (State, error) {
	if e := s.ready(a); e != nil {
		return State{}, e
	}
	old, rev, e := s.Repo.Load(ctx, a)
	if e != nil {
		return State{}, e
	}
	q, e := s.Source.Catalogue(ctx, a)
	if e != nil {
		return State{}, ErrSourceUnavailable
	}
	now := s.clock()
	if q.Account != a || q.VerifiedAt.IsZero() || q.VerifiedAt.After(now.Add(time.Minute)) || now.Sub(q.VerifiedAt) > 5*time.Minute || len(q.Devices) > 10000 {
		return State{}, ErrAuthorization
	}
	items := map[string]Device{}
	if !q.Complete {
		for _, d := range old.Catalogue.Devices {
			d.OwnerVerified = false
			d.VisibleConsent = false
			items[d.ID] = d
		}
	}
	seen := map[string]bool{}
	for _, d := range q.Devices {
		if !validText(d.ID, 512) || !validText(d.Name, 512) || len(d.Kind) > 64 || seen[d.ID] {
			return State{}, ErrInvalid
		}
		seen[d.ID] = true
		items[d.ID] = d
	}
	if len(items) > 10000 {
		return State{}, ErrInvalid
	}
	q.Devices = make([]Device, 0, len(items))
	for _, d := range items {
		q.Devices = append(q.Devices, d)
	}
	sort.Slice(q.Devices, func(i, j int) bool {
		if q.Devices[i].Name == q.Devices[j].Name {
			return q.Devices[i].ID < q.Devices[j].ID
		}
		return q.Devices[i].Name < q.Devices[j].Name
	})
	old.Account = a
	old.Catalogue = q
	if old.SelectedDevice != "" && !owned(q, old.SelectedDevice, now) {
		old.SelectedDevice = ""
	}
	if e = s.Repo.Save(ctx, a, rev, old); e != nil {
		return State{}, e
	}
	if s.Emit != nil {
		s.Emit(Event{Name: "findhub.devices.updated", Account: a, DeviceCount: len(q.Devices)})
	}
	return old, nil
}
func owned(c Catalogue, id string, now time.Time) bool {
	if !c.Complete || c.VerifiedAt.IsZero() || now.Sub(c.VerifiedAt) > 5*time.Minute || c.VerifiedAt.After(now.Add(time.Minute)) {
		return false
	}
	for _, d := range c.Devices {
		if d.ID == id {
			return d.OwnerVerified && d.VisibleConsent
		}
	}
	return false
}
func (s Service) Select(ctx context.Context, a Account, id string) error {
	if e := s.ready(a); e != nil {
		return e
	}
	state, rev, e := s.Repo.Load(ctx, a)
	if e != nil {
		return e
	}
	if state.Account != a || state.Catalogue.Account != a || !owned(state.Catalogue, id, s.clock()) {
		return ErrAuthorization
	}
	permission, e := s.Source.AuthorizeOwnDevice(ctx, a, id)
	if e != nil || !authorized(permission, a, id, s.clock()) {
		return ErrAuthorization
	}
	state.SelectedDevice = id
	return s.Repo.Save(ctx, a, rev, state)
}
func authorized(p DevicePermission, a Account, id string, now time.Time) bool {
	return p.Account == a && p.DeviceID == id && p.OwnDevice && p.VisibleConsent && p.ExpiresAt.After(now) && p.ExpiresAt.Before(now.Add(10*time.Minute))
}
func validPosition(p Position, id string, now time.Time) bool {
	return p.DeviceID == id && validText(p.Source, 64) && !math.IsNaN(p.Lat) && !math.IsNaN(p.Lon) && p.Lat >= -90 && p.Lat <= 90 && p.Lon >= -180 && p.Lon <= 180 &&
		(p.Accuracy == nil || (!math.IsNaN(*p.Accuracy) && !math.IsInf(*p.Accuracy, 0) && *p.Accuracy >= 0 && *p.Accuracy <= 40075017)) && !p.RecordedAt.IsZero() && !p.RecordedAt.After(now.Add(time.Minute))
}

// ReconcileSelected is one explicit operation, not a background scheduler.
// It obtains a fresh source permission for one selected consented owner device,
// then persists solely returned observations. It does not synthesize coordinates.
func (s Service) ReconcileSelected(ctx context.Context, a Account) (int, error) {
	if e := s.ready(a); e != nil {
		return 0, e
	}
	state, rev, e := s.Repo.Load(ctx, a)
	if e != nil {
		return 0, e
	}
	id := state.SelectedDevice
	if id == "" || state.Account != a || state.Catalogue.Account != a || !owned(state.Catalogue, id, s.clock()) {
		return 0, ErrAuthorization
	}
	permission, e := s.Source.AuthorizeOwnDevice(ctx, a, id)
	if e != nil || !authorized(permission, a, id, s.clock()) {
		return 0, ErrAuthorization
	}
	if !state.Settings.HistoryEnabled || !state.Settings.ReconciliationEnabled {
		return 0, nil
	}
	newRows, e := s.Source.OwnDeviceObservations(ctx, permission)
	if e != nil {
		return 0, ErrSourceUnavailable
	}
	now := s.clock()
	if !authorized(permission, a, id, now) || !owned(state.Catalogue, id, now) {
		return 0, ErrAuthorization
	}
	if len(newRows) > 1000 {
		return 0, ErrInvalid
	}
	for _, p := range newRows {
		if !validPosition(p, id, now) {
			return 0, ErrInvalid
		}
	}
	// Node history order is recordedAt descending and scoped by instance/device;
	// exact duplicate observation is retained once, never assigned another device.
	added := 0
	for _, p := range newRows {
		if state.Settings.RetentionDays > 0 && p.RecordedAt.Before(now.Add(-time.Duration(state.Settings.RetentionDays)*24*time.Hour)) {
			continue
		}
		duplicate := false
		for _, old := range state.History {
			if old.DeviceID == p.DeviceID && old.RecordedAt.Equal(p.RecordedAt) && old.Lat == p.Lat && old.Lon == p.Lon && old.Source == p.Source {
				duplicate = true
				break
			}
		}
		if !duplicate {
			if len(state.History) >= 10000 {
				return 0, ErrInvalid
			}
			state.History = append(state.History, p)
			added++
		}
	}
	prune(&state, now)
	if e = s.Repo.Save(ctx, a, rev, state); e != nil {
		return 0, e
	}
	return added, nil
}
func prune(state *State, now time.Time) {
	if state.Settings.RetentionDays == 0 {
		return
	}
	cutoff := now.Add(-time.Duration(state.Settings.RetentionDays) * 24 * time.Hour)
	keep := state.History[:0]
	for _, p := range state.History {
		if !p.RecordedAt.Before(cutoff) {
			keep = append(keep, p)
		}
	}
	state.History = keep
}

// History is a local read of previously authorized observations. It requires
// fresh explicit consent and ownership; no location provider query is made.
func (s Service) History(ctx context.Context, a Account, id string, limit int, from, to time.Time) ([]Position, error) {
	if e := s.ready(a); e != nil {
		return nil, e
	}
	if limit < 1 || limit > 1000 || (!from.IsZero() && !to.IsZero() && from.After(to)) {
		return nil, ErrInvalid
	}
	state, _, e := s.Repo.Load(ctx, a)
	if e != nil {
		return nil, e
	}
	if id == "" || state.SelectedDevice != id || state.Catalogue.Account != a || !owned(state.Catalogue, id, s.clock()) {
		return nil, ErrAuthorization
	}
	p, e := s.Source.AuthorizeOwnDevice(ctx, a, id)
	if e != nil || !authorized(p, a, id, s.clock()) {
		return nil, ErrAuthorization
	}
	out := []Position{}
	for _, r := range state.History {
		if r.DeviceID == id && (state.Settings.RetentionDays == 0 || !r.RecordedAt.Before(s.clock().Add(-time.Duration(state.Settings.RetentionDays)*24*time.Hour))) && (from.IsZero() || !r.RecordedAt.Before(from)) && (to.IsZero() || !r.RecordedAt.After(to)) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].RecordedAt.After(out[j].RecordedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Configure persists the Node-equivalent basic history/interval controls. It
// neither enables background collection nor changes source permission.
func (s Service) Configure(ctx context.Context, a Account, v Settings) error {
	if e := s.ready(a); e != nil {
		return e
	}
	if v.Validate() != nil {
		return ErrInvalid
	}
	state, rev, e := s.Repo.Load(ctx, a)
	if e != nil {
		return e
	}
	if state.Account != a || state.Catalogue.Account != a || state.Catalogue.VerifiedAt.IsZero() {
		return ErrAuthorization
	}
	state.Settings = v
	prune(&state, s.clock())
	if e = s.Repo.Save(ctx, a, rev, state); e != nil {
		return e
	}
	if s.Emit != nil {
		s.Emit(Event{Name: "findhub.tracking.update", Account: a})
	}
	return nil
}
