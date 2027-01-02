package connect

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"connect-api-go/internal/findhubcore"
)

type rebuildFixtureSource struct {
	catalogue    findhubcore.Catalogue
	permission   findhubcore.DevicePermission
	observations []findhubcore.Position
	reads        int
}

func (f *rebuildFixtureSource) Catalogue(_ context.Context, a findhubcore.Account) (findhubcore.Catalogue, error) {
	return f.catalogue, nil
}
func (f *rebuildFixtureSource) AuthorizeOwnDevice(_ context.Context, a findhubcore.Account, id string) (findhubcore.DevicePermission, error) {
	return f.permission, nil
}
func (f *rebuildFixtureSource) OwnDeviceObservations(_ context.Context, p findhubcore.DevicePermission) ([]findhubcore.Position, error) {
	f.reads++
	return f.observations, nil
}

func TestRebuildFindHubAuthorizedAccountFlow(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "rebuild-fixture", "fixture-token")
	i, _ := s.store.Get("rebuild-fixture")
	a := findhubcore.Account{InstanceID: i.ID, ProviderAccountID: "synthetic-provider-account"}
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	f := &rebuildFixtureSource{
		catalogue:    findhubcore.Catalogue{Account: a, Complete: true, VerifiedAt: now, Devices: []findhubcore.Device{{ID: "fixture-own-device", Name: "Synthetic own device", Kind: "PHONE", OwnerVerified: true, VisibleConsent: true}, {ID: "fixture-unowned-device", Name: "Synthetic unowned device", Kind: "PHONE"}}},
		permission:   findhubcore.DevicePermission{Account: a, DeviceID: "fixture-own-device", ExpiresAt: now.Add(3 * time.Minute), OwnDevice: true, VisibleConsent: true},
		observations: []findhubcore.Position{{DeviceID: "fixture-own-device", Lat: 0.01, Lon: 0.02, RecordedAt: now.Add(-time.Minute), Source: "synthetic-fixture-only"}},
	}
	repo := rebuildFindHubRepo{s.store}
	ctx := context.Background()
	var events []findhubcore.Event
	core := findhubcore.Service{Repo: repo, Now: func() time.Time { return now }, Emit: func(e findhubcore.Event) { events = append(events, e) }}
	if _, e := core.Refresh(ctx, a); !errors.Is(e, findhubcore.ErrSourceUnavailable) {
		t.Fatal("fake provider readiness")
	}
	core.Source = f
	state, e := core.Refresh(ctx, a)
	if e != nil || len(state.Catalogue.Devices) != 2 || len(events) != 1 {
		t.Fatal("catalogue refresh failed", e)
	}
	if e = core.Select(ctx, a, "fixture-unowned-device"); !errors.Is(e, findhubcore.ErrAuthorization) {
		t.Fatal("unowned device selected")
	}
	if _, e = core.ReconcileSelected(ctx, a); !errors.Is(e, findhubcore.ErrAuthorization) || f.reads != 0 {
		t.Fatal("unselected collection")
	}
	if e = core.Select(ctx, a, "fixture-own-device"); e != nil {
		t.Fatal(e)
	}
	added, e := core.ReconcileSelected(ctx, a)
	if e != nil || added != 1 {
		t.Fatal("fixture observations not persisted", e)
	}
	added, e = core.ReconcileSelected(ctx, a)
	if e != nil || added != 0 {
		t.Fatal("duplicate fixture persisted", e)
	}
	rows, e := core.History(ctx, a, "fixture-own-device", 100, time.Time{}, time.Time{})
	if e != nil || len(rows) != 1 || rows[0].Lat != 0.01 {
		t.Fatal("authorized history missing", e)
	}
	// Actual native store ciphertext is private and scoped.
	var cipher string
	if e = s.store.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=?", i.ID, rebuildFindHubKind).Scan(&cipher); e != nil || strings.Contains(cipher, "fixture-own-device") || strings.Contains(cipher, "synthetic-fixture-only") {
		t.Fatal("plaintext leakage", e)
	}
	o := findhubcore.Account{InstanceID: i.ID, ProviderAccountID: "separate-account"}
	if _, e = core.Refresh(ctx, o); !errors.Is(e, findhubcore.ErrAuthorization) {
		t.Fatal("cross-account catalogue accepted")
	}
	// Node's retention rule preserves only records inside the configured period.
	f.observations = []findhubcore.Position{{DeviceID: "fixture-own-device", Lat: 0.03, Lon: 0.04, RecordedAt: now.Add(-48 * time.Hour), Source: "synthetic-fixture-only"}}
	if count, err := core.ReconcileSelected(ctx, a); err != nil || count != 1 {
		t.Fatal("second authorized history row missing", err)
	}
	if _, err := core.History(ctx, a, "fixture-own-device", 1001, time.Time{}, time.Time{}); !errors.Is(err, findhubcore.ErrInvalid) {
		t.Fatal("unbounded history accepted")
	}
	if _, err := core.History(ctx, a, "fixture-own-device", 100, now, now.Add(-time.Minute)); !errors.Is(err, findhubcore.ErrInvalid) {
		t.Fatal("invalid range accepted")
	}
	old, rev, e := repo.Load(ctx, a)
	if e != nil {
		t.Fatal(e)
	}
	settings := findhubcore.DefaultSettings()
	settings.IntervalSeconds = 120
	settings.RetentionDays = 1
	if e = core.Configure(ctx, a, settings); e != nil {
		t.Fatal(e)
	}
	if e = repo.Save(ctx, a, rev, old); !errors.Is(e, findhubcore.ErrConflict) {
		t.Fatal("stale writer accepted")
	}
	// Foreign observation from source is rejected in full; no partial new row.
	f.observations = []findhubcore.Position{{DeviceID: "fixture-unowned-device", Lat: 1, Lon: 2, RecordedAt: now, Source: "synthetic-fixture-only"}}
	if _, e = core.ReconcileSelected(ctx, a); !errors.Is(e, findhubcore.ErrInvalid) {
		t.Fatal("foreign observation accepted")
	}
	rows, e = core.History(ctx, a, "fixture-own-device", 100, time.Time{}, time.Time{})
	if e != nil || len(rows) != 1 {
		t.Fatal("prior valid history lost")
	}
	f.permission.VisibleConsent = false
	if _, e = core.History(ctx, a, "fixture-own-device", 100, time.Time{}, time.Time{}); !errors.Is(e, findhubcore.ErrAuthorization) {
		t.Fatal("revoked local history returned")
	}
	f.catalogue.Devices = []findhubcore.Device{}
	f.catalogue.Complete = false
	state, e = core.Refresh(ctx, a)
	if e != nil || state.SelectedDevice != "" {
		t.Fatal("stale catalogue retained selection")
	}
	raw, _ := json.Marshal(state)
	if strings.Contains(string(raw), `"ownerVerified":true`) {
		t.Fatal("stale ownership retained")
	}
}
