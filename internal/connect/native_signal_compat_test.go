package connect

import (
	"encoding/json"
	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"strings"
	"testing"
)

func TestNativeAuthStateOnlyPublicFields(t *testing.T) {
	j := types.NewJID("12025550123", types.DefaultUserServer)
	d := &store.Device{ID: &j, PushName: "fixture", Account: &waAdv.ADVSignedDeviceIdentity{Details: []byte{1, 2}, AccountSignature: []byte{3}, AccountSignatureKey: []byte{4}, DeviceSignature: []byte{5}}}
	state, e := nativeAuthState(d)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(state)
	if e != nil {
		t.Fatal(e)
	}
	for _, secret := range []string{"NoiseKey", "IdentityKey", "SignedPreKey", "AdvSecretKey", "privateKey", "TokenHash"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("secret field present")
		}
	}
	if !strings.Contains(string(raw), `"details":{"data":[1,2],"type":"Buffer"}`) {
		t.Fatal("public identity envelope", string(raw))
	}
	if _, e = nativeAuthState(&store.Device{}); e == nil {
		t.Fatal("unpaired state disclosed")
	}
}
func TestNativeSignalRoutesScope(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	for _, op := range []string{"generateMessageTag", "getAuthState", "assertSessions"} {
		want(t, s, "POST", "/baileys/"+op+"/two", "one-token", `{}`, 401)
		want(t, s, "POST", "/baileys/"+op+"/one", "one-token", `{}`, 201)
	}
	if _, e := individualSignalJIDs(Object{"jids": []any{"12025550123@s.whatsapp.net", 27}}); e == nil {
		t.Fatal("nonstring JID allowed")
	}
	if _, e := individualSignalJIDs(Object{"jids": []any{"12025550123@g.us"}}); e == nil {
		t.Fatal("group JID allowed")
	}
	if _, e := individualSignalJIDs(Object{"jids": []any{"12025550123@s.whatsapp.net"}}); e != nil {
		t.Fatal(e)
	}
}
