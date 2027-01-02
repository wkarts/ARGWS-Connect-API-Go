package connect

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"connect-api-go/internal/findhubcore"
)

// Independent encrypted storage for the replacement module. Not registered as a
// REST route, background worker or provider. Historic rows are untouched.
const rebuildFindHubKind = "findhub-rebuild-v1"

type rebuildFindHubRepo struct{ store *Store }

func (r rebuildFindHubRepo) Load(ctx context.Context, a findhubcore.Account) (findhubcore.State, string, error) {
	var state findhubcore.State
	var cipher string
	key := digest(a.ProviderAccountID)
	err := r.store.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", a.InstanceID, rebuildFindHubKind, key).Scan(&cipher)
	if errors.Is(err, sql.ErrNoRows) {
		return findhubcore.State{Account: a, Settings: findhubcore.DefaultSettings()}, "", nil
	}
	if err != nil {
		return state, "", err
	}
	if err = ctx.Err(); err != nil {
		return state, "", err
	}
	raw, err := r.store.openValue(integrationRecordAAD(a.InstanceID, rebuildFindHubKind, key), cipher)
	if err != nil || json.Unmarshal([]byte(raw), &state) != nil || state.Account != a {
		return findhubcore.State{}, "", findhubcore.ErrAuthorization
	}
	if state.Settings.Validate() != nil || len(state.History) > 10000 {
		return findhubcore.State{}, "", findhubcore.ErrInvalid
	}
	return state, cipher, nil
}
func (r rebuildFindHubRepo) Save(ctx context.Context, a findhubcore.Account, old string, state findhubcore.State) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if state.Account != a {
		return findhubcore.ErrAuthorization
	}
	if state.Settings.Validate() != nil || len(state.History) > 10000 {
		return findhubcore.ErrInvalid
	}
	raw, err := json.Marshal(state)
	if err != nil || len(raw) > 4<<20 {
		return findhubcore.ErrInvalid
	}
	defer clear(raw)
	key := digest(a.ProviderAccountID)
	cipher, err := r.store.seal(integrationRecordAAD(a.InstanceID, rebuildFindHubKind, key), string(raw))
	if err != nil {
		return err
	}
	if old == "" {
		_, err = r.store.db.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) VALUES(?,?,?,?,?,?,?,?)", a.InstanceID, rebuildFindHubKind, key, "", "", cipher, nowISO(), nowISO())
		if err != nil {
			return findhubcore.ErrConflict
		}
		return nil
	}
	res, err := r.store.db.Exec("UPDATE integration_records SET cipher=?,updated=? WHERE instance_id=? AND record_kind=? AND id=? AND cipher=?", cipher, nowISO(), a.InstanceID, rebuildFindHubKind, key, old)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return findhubcore.ErrConflict
	}
	return nil
}
