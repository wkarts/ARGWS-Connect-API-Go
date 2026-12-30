package connect

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"connect-api-go/internal/findhub"
)

const nativeTrackingSettingsKind = "findhub-native-tracking-settings"
const nativeTrackingSettingsID = "settings"

// Independent, encrypted configuration. No provider commands, background
// tracking, history writes, or capability promotion occur in this handler.
func (s *Store) nativeTrackingSettingsRead(instance string) (findhub.TrackingSettings, string, error) {
	var val findhub.TrackingSettings
	var cipher string
	e := s.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", instance, nativeTrackingSettingsKind, nativeTrackingSettingsID).Scan(&cipher)
	if errors.Is(e, sql.ErrNoRows) {
		v, err := findhub.TrackingSettingsFromEnv()
		return v, "", err
	}
	if e != nil {
		return val, "", e
	}
	raw, e := s.openValue(integrationRecordAAD(instance, nativeTrackingSettingsKind, nativeTrackingSettingsID), cipher)
	if e != nil || json.Unmarshal([]byte(raw), &val) != nil || val.Validate() != nil {
		return val, "", errors.New("native tracking settings unavailable")
	}
	return val, cipher, nil
}
func (s *Store) nativeTrackingSettingsSave(instance, old string, val findhub.TrackingSettings) error {
	raw, e := json.Marshal(val)
	if e != nil {
		return e
	}
	defer clear(raw)
	cipher, e := s.seal(integrationRecordAAD(instance, nativeTrackingSettingsKind, nativeTrackingSettingsID), string(raw))
	if e != nil {
		return e
	}
	if old == "" {
		_, e = s.db.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) VALUES(?,?,?,?,?,?,?,?)", instance, nativeTrackingSettingsKind, nativeTrackingSettingsID, "", "", cipher, nowISO(), nowISO())
		if e != nil {
			// Existing record means a concurrent writer won. Other storage errors
			// fail closed, without disclosing database internals.
			var exists string
			if s.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", instance, nativeTrackingSettingsKind, nativeTrackingSettingsID).Scan(&exists) == nil {
				return conflict("Find Hub tracking settings changed")
			}
			return &ResponseError{503, "Find Hub tracking settings unavailable"}
		}
		return nil
	}
	res, e := s.db.Exec("UPDATE integration_records SET cipher=?,updated=? WHERE instance_id=? AND record_kind=? AND id=? AND cipher=?", cipher, nowISO(), instance, nativeTrackingSettingsKind, nativeTrackingSettingsID, old)
	if e != nil {
		return &ResponseError{503, "Find Hub tracking settings unavailable"}
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return conflict("Find Hub tracking settings changed")
	}
	return nil
}
func (s *Server) nativeFindHubTrackingSettingsRoute(w http.ResponseWriter, r *http.Request, i Instance) bool {
	if r.Pattern != "GET /findhub/tracking/settings/{instanceName}" && r.Pattern != "PUT /findhub/tracking/settings/{instanceName}" {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Connect-FindHub-Tracking", "inactive")
	val, cipher, e := s.store.nativeTrackingSettingsRead(i.ID)
	if e != nil {
		writeError(w, &ResponseError{503, "Find Hub tracking settings unavailable"})
		return true
	}
	if r.Method == http.MethodPut {
		b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
		if e != nil {
			writeError(w, bad("Invalid Find Hub tracking settings"))
			return true
		}
		val, e = findhub.MergeTrackingSettings(val, b)
		if e != nil {
			writeError(w, bad("Invalid Find Hub tracking settings"))
			return true
		}
		if e = s.store.nativeTrackingSettingsSave(i.ID, cipher, val); e != nil {
			writeError(w, e)
			return true
		}
		s.event(i, Event{Name: "findhub.tracking.update", Data: Object{"settings": val}})
	}
	write(w, 200, val)
	return true
}
