package connect

import (
	"bytes"
	"compress/zlib"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"net/http"
	"strings"
)

// The original Node Find Hub contract accepts a bounded raster, strips PNG
// ancillary chunks, never fetches URLs and keeps avatars local to the device.
const nativeFindHubAvatarKind = "findhub-native-avatar"
const nativeFindHubAvatarPrefix = "data:image/png;base64,"
const nativeFindHubAvatarMax = 128 * 1024

func normalizeNativeFindHubAvatar(v *string) (string, error) {
	if v == nil {
		return "", nil
	}
	invalid := bad("Avatar PNG inválido: use RGB/RGBA de até 256 × 256 pixels e 128 KiB.")
	if len(*v) > 174786 || !strings.HasPrefix(*v, nativeFindHubAvatarPrefix) {
		return "", invalid
	}
	encoded := strings.TrimPrefix(*v, nativeFindHubAvatarPrefix)
	raw, e := base64.StdEncoding.Strict().DecodeString(encoded)
	signature := []byte{137, 80, 78, 71, 13, 10, 26, 10}
	if e != nil || len(raw) < 57 || len(raw) > nativeFindHubAvatarMax || base64.StdEncoding.EncodeToString(raw) != encoded || !bytes.Equal(raw[:8], signature) {
		return "", invalid
	}
	out := append([]byte{}, signature...)
	var compressed bytes.Buffer
	var rowSize, expected int
	ended, dataEnded := false, false
	for off := 8; off < len(raw); {
		if len(raw)-off < 12 {
			return "", invalid
		}
		n := uint64(binary.BigEndian.Uint32(raw[off:]))
		if n > uint64(len(raw)-off-12) {
			return "", invalid
		}
		end := off + 12 + int(n)
		typ := string(raw[off+4 : off+8])
		for _, r := range typ {
			if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
				return "", invalid
			}
		}
		if crc32.ChecksumIEEE(raw[off+4:end-4]) != binary.BigEndian.Uint32(raw[end-4:]) || (off == 8 && typ != "IHDR") {
			return "", invalid
		}
		payload := raw[off+8 : end-4]
		switch typ {
		case "IHDR":
			if off != 8 || len(payload) != 13 {
				return "", invalid
			}
			w, h := binary.BigEndian.Uint32(payload), binary.BigEndian.Uint32(payload[4:])
			color := payload[9]
			if w == 0 || h == 0 || w > 256 || h > 256 || payload[8] != 8 || (color != 2 && color != 6) || payload[10] != 0 || payload[11] != 0 || payload[12] != 0 {
				return "", invalid
			}
			channels := 3
			if color == 6 {
				channels = 4
			}
			rowSize = 1 + int(w)*channels
			expected = rowSize * int(h)
			out = append(out, raw[off:end]...)
		case "IDAT":
			if dataEnded || expected == 0 {
				return "", invalid
			}
			compressed.Write(payload)
			out = append(out, raw[off:end]...)
		case "IEND":
			if n != 0 || compressed.Len() == 0 || end != len(raw) {
				return "", invalid
			}
			out = append(out, raw[off:end]...)
			ended = true
		default:
			if typ[0] >= 'A' && typ[0] <= 'Z' {
				return "", invalid
			}
			if compressed.Len() > 0 {
				dataEnded = true
			}
		}
		off = end
	}
	if !ended || expected == 0 {
		return "", invalid
	}
	r, e := zlib.NewReader(&compressed)
	if e != nil {
		return "", invalid
	}
	pixels, e := io.ReadAll(io.LimitReader(r, int64(expected)+1))
	ce := r.Close()
	if e != nil || ce != nil || len(pixels) != expected {
		return "", invalid
	}
	for p := 0; p < len(pixels); p += rowSize {
		if pixels[p] > 4 {
			return "", invalid
		}
	}
	return nativeFindHubAvatarPrefix + base64.StdEncoding.EncodeToString(out), nil
}
func (s *Server) nativeFindHubAvatarVersions(instance string, devices []nativeFindHubDevice) []nativeFindHubDevice {
	out := append([]nativeFindHubDevice{}, devices...)
	rows, e := s.store.db.Query("SELECT id,record_name FROM integration_records WHERE instance_id=? AND record_kind=?", instance, nativeFindHubAvatarKind)
	if e != nil {
		return out
	}
	defer rows.Close()
	versions := map[string]string{}
	for rows.Next() {
		var id, v string
		if rows.Scan(&id, &v) != nil {
			return out
		}
		if len(v) == 16 {
			versions[id] = v
		}
	}
	if rows.Err() != nil {
		return out
	}
	for j := range out {
		if v := versions[out[j].ID]; v != "" {
			out[j].AvatarVersion = &v
		}
	}
	return out
}
func (s *Store) readNativeFindHubAvatar(instance, id string) (string, string, error) {
	var cipher string
	e := s.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", instance, nativeFindHubAvatarKind, id).Scan(&cipher)
	if errors.Is(e, sql.ErrNoRows) {
		return "", "", nil
	}
	if e != nil {
		return "", "", e
	}
	data, e := s.openValue(integrationRecordAAD(instance, nativeFindHubAvatarKind, id), cipher)
	return data, cipher, e
}
func (s *Store) writeNativeFindHubAvatar(instance, id, old, accountCipher, data string) error {
	next, e := s.seal(integrationRecordAAD(instance, nativeFindHubAvatarKind, id), data)
	if e != nil {
		return e
	}
	version := ""
	if data != "" {
		version = digest(data)[:16]
	}
	const check = " EXISTS (SELECT 1 FROM integration_records WHERE instance_id=? AND record_kind=? AND id=? AND cipher=?)"
	var result sql.Result
	if old == "" {
		result, e = s.db.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) SELECT ?,?,?,?,?,?,?,? WHERE"+check+" AND NOT EXISTS (SELECT 1 FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?)", instance, nativeFindHubAvatarKind, id, "", version, next, nowISO(), nowISO(), instance, nativeFindHubKind, nativeFindHubRecordID, accountCipher, instance, nativeFindHubAvatarKind, id)
	} else if s.db.mysql {
		result, e = s.db.Exec("UPDATE integration_records AS avatar INNER JOIN integration_records AS acct ON acct.instance_id=avatar.instance_id AND acct.record_kind=? AND acct.id=? AND acct.cipher=? SET avatar.cipher=?,avatar.record_name=?,avatar.updated=? WHERE avatar.instance_id=? AND avatar.record_kind=? AND avatar.id=? AND avatar.cipher=?", nativeFindHubKind, nativeFindHubRecordID, accountCipher, next, version, nowISO(), instance, nativeFindHubAvatarKind, id, old)
	} else {
		result, e = s.db.Exec("UPDATE integration_records SET cipher=?,record_name=?,updated=? WHERE instance_id=? AND record_kind=? AND id=? AND cipher=? AND"+check, next, version, nowISO(), instance, nativeFindHubAvatarKind, id, old, instance, nativeFindHubKind, nativeFindHubRecordID, accountCipher)
	}
	if e != nil {
		return conflict("Find Hub account or avatar changed")
	}
	n, e := result.RowsAffected()
	if e != nil || n != 1 {
		return conflict("Find Hub account or avatar changed")
	}
	return nil
}
func (s *Server) nativeFindHubAvatarRoute(w http.ResponseWriter, r *http.Request, i Instance, a nativeFindHubAccount, accountCipher string) bool {
	if r.Pattern != "GET /findhub/device/avatar/{deviceId}/{instanceName}" && r.Pattern != "PUT /findhub/device/avatar/{deviceId}/{instanceName}" {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	if a.AccountToken == "" || (a.State != "CATALOGUE_READY" && a.State != "CATALOGUE_STALE") {
		writeError(w, conflict("Native catalogue is not authorized"))
		return true
	}
	var device *nativeFindHubDevice
	for j := range a.Catalogue {
		if a.Catalogue[j].ID == r.PathValue("deviceId") {
			device = &a.Catalogue[j]
			break
		}
	}
	if device == nil {
		writeError(w, &ResponseError{404, "Find Hub device not found"})
		return true
	}
	data, old, e := s.store.readNativeFindHubAvatar(i.ID, device.ID)
	if e != nil {
		writeError(w, &ResponseError{503, "Find Hub avatar unavailable"})
		return true
	}
	if r.Method == http.MethodGet {
		var value any
		if data != "" {
			value = data
		}
		write(w, 200, Object{"avatarData": value})
		return true
	}
	var request struct {
		Avatar json.RawMessage `json:"avatar"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 180<<10))
	d.DisallowUnknownFields()
	if d.Decode(&request) != nil || d.Decode(new(any)) != io.EOF || len(request.Avatar) == 0 {
		writeError(w, bad("Invalid avatar request"))
		return true
	}
	var value *string
	if json.Unmarshal(request.Avatar, &value) != nil {
		writeError(w, bad("Invalid avatar request"))
		return true
	}
	data, e = normalizeNativeFindHubAvatar(value)
	if e != nil {
		writeError(w, e)
		return true
	}
	if e = s.store.writeNativeFindHubAvatar(i.ID, device.ID, old, accountCipher, data); e != nil {
		writeError(w, e)
		return true
	}
	out := s.nativeFindHubAvatarVersions(i.ID, []nativeFindHubDevice{*device})[0]
	var image any
	if data != "" {
		image = data
	}
	raw, _ := json.Marshal(out)
	var body Object
	_ = json.Unmarshal(raw, &body)
	body["avatarData"] = image
	// Devices are forwarded without image bytes or provider credentials. This
	// uses the same configured event transports as the Node contract.
	s.event(i, Event{Name: "findhub.devices.updated", Data: Object{"devices": s.nativeFindHubAvatarVersions(i.ID, a.Catalogue)}})
	write(w, 200, body)
	return true
}
