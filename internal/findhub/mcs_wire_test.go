package findhub

import (
	"bytes"
	"io"
	"testing"
)

type byteReader struct{ r io.Reader }

func (r byteReader) Read(b []byte) (int, error) {
	if len(b) > 1 {
		b = b[:1]
	}
	return r.r.Read(b)
}

func TestMCSWireFragmentedPackets(t *testing.T) {
	login := protoString(nil, 1, "fixture-login")
	a, err := encodeMCSFrame(3, login, true)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := encodeMCSFrame(0, nil, false)
	r := newMCSReader(byteReader{bytes.NewReader(append(a, b...))})
	f, err := r.next()
	if err != nil || f.tag != 3 || parseMCSLoginResponse(f.payload) != nil {
		t.Fatal("login packet")
	}
	f, err = r.next()
	if err != nil || f.tag != 0 || len(f.payload) != 0 {
		t.Fatal("heartbeat packet")
	}
}
func TestMCSRejectsBadWire(t *testing.T) {
	for _, raw := range [][]byte{{37, 3, 0}, {41, 3, 0xff}, {41, 3, 0xff, 0xff, 0xff, 0xff, 0x7f}, {41, 3, 1}} {
		if _, err := newMCSReader(bytes.NewReader(raw)).next(); err == nil {
			t.Fatal("invalid frame accepted")
		}
	}
	if parseMCSLoginResponse(protoBytes(protoString(nil, 1, "login"), 3, nil)) == nil {
		t.Fatal("login error accepted")
	}
}
func TestMCSLoginAndAckFixture(t *testing.T) {
	wire, e := encodeMCSLogin(mcsCredentials{androidID: "42", securityToken: "123", persistentIDs: []string{"fixture-persistent"}})
	if e != nil {
		t.Fatal(e)
	}
	d := decoder{remaining: 100}
	m := d.parse(wire)
	if d.str(m, 3) != "42" || d.str(m, 6) != "android-2a" || d.str(m, 5) != "123" || m.number(16) != 2 || string(m.data(10)) != "fixture-persistent" {
		t.Fatal("login fixture mismatch")
	}
	ack, e := encodeMCSSelectiveAck("fixture-persistent", 7)
	if e != nil {
		t.Fatal(e)
	}
	a := d.parse(ack)
	ext := d.parse(a.data(7))
	sel := d.parse(ext.data(2))
	if ext.number(1) != 12 || d.str(sel, 1) != "fixture-persistent" || a.number(10) != 7 {
		t.Fatal("ack fixture mismatch")
	}
	if _, e := encodeMCSLogin(mcsCredentials{androidID: "0", securityToken: "123"}); e == nil {
		t.Fatal("fake ID accepted")
	}
}
func TestMCSNotificationBounded(t *testing.T) {
	pair := protoString(protoString(nil, 1, "encoding"), 2, "fixture-value")
	payload := protoBytes(protoString(protoBytes(nil, 7, pair), 9, "fixture"), 21, []byte{1, 2, 3})
	n, e := decodeMCSNotification(payload)
	if e != nil || n.persistentID != "fixture" || n.appData["encoding"] != "fixture-value" || !bytes.Equal(n.encrypted, []byte{1, 2, 3}) {
		t.Fatal("notification fixture")
	}
	if _, e := decodeMCSNotification(protoBytes(payload, 7, pair)); e == nil {
		t.Fatal("duplicate header accepted")
	}
}
