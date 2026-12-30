package findhub

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

// MCS v41 framing and control messages ported from the Node Find Hub receiver.
// The wire layer does not register a device or connect to any service.
const maxMCSFrame = 1 << 20

var errMCS = errors.New("invalid Find Hub MCS frame")

type mcsFrame struct {
	tag     byte
	payload []byte
}
type mcsReader struct {
	in    *bufio.Reader
	first bool
}

func newMCSReader(in io.Reader) *mcsReader {
	return &mcsReader{in: bufio.NewReader(in), first: true}
}
func (r *mcsReader) next() (mcsFrame, error) {
	if r.first {
		version, err := r.in.ReadByte()
		if err != nil {
			return mcsFrame{}, err
		}
		if version < 38 {
			return mcsFrame{}, errMCS
		}
		r.first = false
	}
	tag, err := r.in.ReadByte()
	if err != nil {
		return mcsFrame{}, err
	}
	n, err := binary.ReadUvarint(r.in)
	if err != nil || n > maxMCSFrame {
		return mcsFrame{}, errMCS
	}
	payload := make([]byte, int(n))
	if _, err = io.ReadFull(r.in, payload); err != nil {
		return mcsFrame{}, err
	}
	return mcsFrame{tag: tag, payload: payload}, nil
}
func encodeMCSFrame(tag byte, payload []byte, first bool) ([]byte, error) {
	if len(payload) > maxMCSFrame {
		return nil, errMCS
	}
	var out []byte
	if first {
		out = append(out, 41)
	}
	out = append(out, tag)
	out = binary.AppendUvarint(out, uint64(len(payload)))
	return append(out, payload...), nil
}
func protoString(b []byte, field protowire.Number, v string) []byte {
	return protowire.AppendString(protowire.AppendTag(b, field, protowire.BytesType), v)
}
func protoBytes(b []byte, field protowire.Number, v []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(b, field, protowire.BytesType), v)
}
func protoUint(b []byte, field protowire.Number, v uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(b, field, protowire.VarintType), v)
}
func encodeMCSHeartbeatAck(last uint64) []byte {
	if last == 0 {
		return nil
	}
	return protoUint(nil, 2, last)
}
func encodeMCSSelectiveAck(persistentID string, last uint64) ([]byte, error) {
	if len(persistentID) == 0 || len(persistentID) > 1024 || strings.IndexFunc(persistentID, func(r rune) bool { return r < 32 || r >= 127 }) >= 0 {
		return nil, errMCS
	}
	ack := protoString(nil, 1, persistentID)
	extension := protoBytes(protoUint(nil, 1, 12), 2, ack)
	out := protoString(protoUint(nil, 2, 1), 3, "")
	out = protoBytes(out, 7, extension)
	return protoUint(out, 10, last), nil
}

// Only an existing, authorized registration may populate this structure.
// Do not log, serialize to an API response, generate or guess registration secrets.
type mcsCredentials struct {
	androidID     string
	securityToken string
	persistentIDs []string
}

func encodeMCSLogin(c mcsCredentials) ([]byte, error) {
	id, err := strconv.ParseUint(c.androidID, 10, 64)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != c.androidID || !validOpaqueCredential(c.securityToken) || len(c.persistentIDs) > 512 {
		return nil, errMCS
	}
	if token, err := strconv.ParseUint(c.securityToken, 10, 64); err != nil || token == 0 || strconv.FormatUint(token, 10) != c.securityToken {
		return nil, errMCS
	}
	b := protoString(nil, 1, "94.0.4606.51")
	b = protoString(b, 2, "mcs.android.com")
	b = protoString(b, 3, c.androidID)
	b = protoString(b, 4, c.androidID)
	b = protoString(b, 5, c.securityToken)
	b = protoString(b, 6, "android-"+strconv.FormatUint(id, 16))
	b = protoBytes(b, 8, protoString(protoString(nil, 1, "new_vc"), 2, "1"))
	b = protoUint(b, 12, 0)
	b = protoBytes(b, 13, protoUint(protoUint(protoString(nil, 1, ""), 2, 1), 3, 10000))
	b = protoUint(b, 14, 1)
	b = protoUint(b, 16, 2)
	b = protoUint(b, 17, 1)
	seen := map[string]bool{}
	for _, p := range c.persistentIDs {
		if _, err := encodeMCSSelectiveAck(p, 0); err != nil || seen[p] {
			return nil, errMCS
		}
		seen[p] = true
		b = protoString(b, 10, p)
	}
	return b, nil
}

type mcsNotification struct {
	persistentID string
	appData      map[string]string
	encrypted    []byte
}

func decodeMCSNotification(raw []byte) (mcsNotification, error) {
	if len(raw) == 0 || len(raw) > maxMCSFrame {
		return mcsNotification{}, errMCS
	}
	d := decoder{remaining: 4096}
	m := d.parse(raw)
	n := mcsNotification{persistentID: d.str(m, 9), appData: map[string]string{}, encrypted: m.data(21)}
	for _, pair := range m.repeated(7) {
		p := d.parse(pair)
		key, value := d.str(p, 1), d.str(p, 2)
		if key == "" || len(key) > 128 || len(value) > 8192 || len(n.appData) >= 128 {
			return mcsNotification{}, errMCS
		}
		if _, ok := n.appData[key]; ok {
			return mcsNotification{}, errMCS
		}
		n.appData[key] = value
	}
	if d.err != nil {
		return mcsNotification{}, errMCS
	}
	if n.persistentID != "" {
		if _, err := encodeMCSSelectiveAck(n.persistentID, 0); err != nil {
			return mcsNotification{}, err
		}
	}
	return n, nil
}
func parseMCSLoginResponse(raw []byte) error {
	if len(raw) == 0 || len(raw) > maxMCSFrame {
		return errMCS
	}
	d := decoder{remaining: 4096}
	m := d.parse(raw)
	if d.err != nil || d.str(m, 1) == "" || len(m.repeated(3)) != 0 || d.err != nil {
		return errMCS
	}
	return nil
}
