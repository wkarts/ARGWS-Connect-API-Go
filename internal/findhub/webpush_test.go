package findhub

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"testing"
)

// Fixture contains only synthetic P-256 keys, no actual push authentication.
func TestWebPushNativeFixture(t *testing.T) {
	curve := ecdh.P256()
	a := make([]byte, 32)
	a[31] = 1
	b := make([]byte, 32)
	b[31] = 2
	receiver, e := curve.NewPrivateKey(a)
	if e != nil {
		t.Fatal(e)
	}
	sender, e := curve.NewPrivateKey(b)
	if e != nil {
		t.Fatal(e)
	}
	keys := webPushKeys{a, receiver.PublicKey().Bytes(), bytes.Repeat([]byte{9}, 16)}
	pub := sender.PublicKey().Bytes()
	salt := bytes.Repeat([]byte{8}, 16)
	header := map[string]string{"Crypto-Key": "dh=" + base64.RawURLEncoding.EncodeToString(pub), "Encryption": "salt=" + base64.RawURLEncoding.EncodeToString(salt)}
	gotPub, gotSalt, e := webPushParams(header)
	if e != nil || !bytes.Equal(gotPub, pub) || !bytes.Equal(gotSalt, salt) {
		t.Fatal("header parse")
	}
	aead, nonce, e := webPushAEAD(keys, pub, salt)
	if e != nil {
		t.Fatal(e)
	}
	message := []byte("fixture only")
	padded := append([]byte{0, 2, 0, 0}, message...)
	ct := aead.Seal(nil, nonce, padded, nil)
	plain, e := decryptLegacyWebPush(keys, pub, salt, ct)
	if e != nil || !bytes.Equal(plain, message) {
		t.Fatal("fixture decryption failed")
	}
	ct[len(ct)-1] ^= 1
	if _, e := decryptLegacyWebPush(keys, pub, salt, ct); e == nil {
		t.Fatal("forged ciphertext accepted")
	}
	invalid := aead.Seal(nil, nonce, []byte{0, 2, 1, 0}, nil)
	if _, e := decryptLegacyWebPush(keys, pub, salt, invalid); e == nil {
		t.Fatal("invalid padding accepted")
	}
	if _, _, e := webPushParams(map[string]string{"Crypto-Key": header["Crypto-Key"] + ";" + header["Crypto-Key"], "Encryption": header["Encryption"]}); e == nil {
		t.Fatal("duplicate parameter accepted")
	}
}
