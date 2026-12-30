package connect

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"connect-api-go/internal/findhub"
)

func nativeAvatarFixture(t *testing.T) (string, string) {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	im.SetNRGBA(0, 0, color.NRGBA{R: 80, G: 12, B: 54, A: 180})
	var b bytes.Buffer
	if e := png.Encode(&b, im); e != nil {
		t.Fatal(e)
	}
	raw := b.Bytes()
	plain := nativeFindHubAvatarPrefix + base64.StdEncoding.EncodeToString(raw)
	// PNG text is deliberately discarded, matching the Node normalization.
	var chunk bytes.Buffer
	payload := []byte("Comment\x00fixture metadata")
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(payload)))
	chunk.WriteString("tEXt")
	chunk.Write(payload)
	_ = binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(append([]byte("tEXt"), payload...)))
	meta := append([]byte{}, raw[:33]...)
	meta = append(meta, chunk.Bytes()...)
	meta = append(meta, raw[33:]...)
	return plain, nativeFindHubAvatarPrefix + base64.StdEncoding.EncodeToString(meta)
}
func TestNativeFindHubAvatarNormalize(t *testing.T) {
	plain, meta := nativeAvatarFixture(t)
	if got, e := normalizeNativeFindHubAvatar(&meta); e != nil || got != plain {
		t.Fatalf("normalization mismatch: %v", e)
	}
	if got, e := normalizeNativeFindHubAvatar(nil); e != nil || got != "" {
		t.Fatal("remove")
	}
	for _, v := range []string{"https://example.invalid/a.png", "data:image/svg+xml;base64,AAAA", plain + "A", plain[:len(plain)-4], ""} {
		if _, e := normalizeNativeFindHubAvatar(&v); e == nil {
			t.Errorf("accepted invalid payload")
		}
	}
}
func TestNativeFindHubAvatarScopeAndRefresh(t *testing.T) {
	t.Setenv("FINDHUB_UPSTREAM_URL", "")
	s, _ := setup(t)
	s.nativeCatalogue = func(context.Context, string, string, string) (findhub.CatalogueResult, error) {
		return findhub.CatalogueResult{Devices: []findhub.Device{{GoogleDeviceID: "avatar-fixture", Name: "Fixture local"}}}, nil
	}
	const name = "avatar-native"
	const token = "avatar-fixture-token"
	nativeWant(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"`+name+`","token":"`+token+`","integration":"GOOGLE-FIND-HUB"}`, 201)
	nativeWant(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"avatar-other","token":"avatar-other-token","integration":"GOOGLE-FIND-HUB"}`, 201)
	var challenge Object
	_ = json.Unmarshal(nativeWant(t, s, "POST", "/findhub/auth/start/"+name, adminKey, `{"email":"avatar@example.invalid"}`, 201), &challenge)
	input, _ := json.Marshal(Object{"sessionId": str(challenge, "sessionId"), "bridgeToken": str(challenge, "bridgeToken"), "email": "avatar@example.invalid", "androidId": "123456", "accountToken": "synthetic-aas-account-token", "authorizedAccount": true})
	nativeWant(t, s, "POST", "/findhub/auth/import/"+name, adminKey, string(input), 200)
	i, _ := s.store.Get(name)
	a, c, e := s.store.nativeFindHubRead(i.ID)
	if e != nil || len(a.Catalogue) != 1 {
		t.Fatal("enroll", e)
	}
	id := a.Catalogue[0].ID
	path := "/findhub/device/avatar/" + id + "/" + name
	plain, meta := nativeAvatarFixture(t)
	body, _ := json.Marshal(Object{"avatar": meta})
	nativeWant(t, s, "PUT", path, "avatar-other-token", string(body), 401)
	nativeWant(t, s, "PUT", "/findhub/device/avatar/unknown/"+name, token, string(body), 404)
	nativeWant(t, s, "PUT", path, token, `{}`, 400)
	nativeWant(t, s, "PUT", path, token, `{"avatar":"https://example.invalid/a.png"}`, 400)
	nativeWant(t, s, "PUT", path, token, string(body), 200)
	var avatar Object
	_ = json.Unmarshal(nativeWant(t, s, "GET", path, token, "", 200), &avatar)
	if str(avatar, "avatarData") != plain {
		t.Fatal("invalid normalized avatar")
	}
	if data, cipher, e := s.store.readNativeFindHubAvatar(i.ID, id); e != nil || data != plain || strings.Contains(cipher, plain) {
		t.Fatal("avatar not encrypted")
	}
	a.LastAttempt = time.Now().Add(-2 * time.Minute).Unix()
	if _, e = s.store.nativeFindHubCAS(i.ID, c, a); e != nil {
		t.Fatal(e)
	}
	list := string(nativeWant(t, s, "POST", "/findhub/devices/refresh/"+name, token, "", 200))
	if !strings.Contains(list, digest(plain)[:16]) || strings.Contains(list, "data:image/png") {
		t.Fatal("avatar lost during refresh or leaked image")
	}
	if e = s.store.writeNativeFindHubAvatar(i.ID, id, "", c, plain); e == nil {
		t.Fatal("accepted stale account")
	}
	nativeWant(t, s, "PUT", path, token, `{"avatar":null}`, 200)
	if got := string(nativeWant(t, s, "GET", path, token, "", 200)); !strings.Contains(got, `"avatarData":null`) {
		t.Fatal("remove failed")
	}
	nativeWant(t, s, "POST", "/findhub/disconnect/"+name, token, "", 200)
	nativeWant(t, s, "GET", path, token, "", 409)
}
