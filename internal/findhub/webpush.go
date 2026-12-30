package findhub

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
)

// Legacy aesgcm WebPush transport used by the original Connect|API Node
// receiver. Keys must belong to the explicitly authorized device enrollment.
// The decrypted notification is returned only to the native protocol parser.
var errWebPush = errors.New("Find Hub encrypted notification invalid")

type webPushKeys struct {
	private, public, authSecret []byte
}

func webPushParams(appData map[string]string) ([]byte, []byte, error) {
	header := func(lower, upper string) string {
		if v := appData[lower]; v != "" {
			return v
		}
		return appData[upper]
	}
	param := func(raw, want string) string {
		found := ""
		for _, p := range strings.Split(raw, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
			if ok && strings.EqualFold(k, want) {
				if found != "" {
					return ""
				}
				found = strings.TrimSpace(v)
			}
		}
		return found
	}
	decode := func(s string) ([]byte, error) {
		if len(s) == 0 || len(s) > 256 {
			return nil, errWebPush
		}
		return base64.RawURLEncoding.Strict().DecodeString(strings.TrimRight(s, "="))
	}
	pub, e := decode(param(header("crypto-key", "Crypto-Key"), "dh"))
	if e != nil {
		return nil, nil, errWebPush
	}
	salt, e := decode(param(header("encryption", "Encryption"), "salt"))
	if e != nil || len(pub) != 65 || len(salt) != 16 {
		return nil, nil, errWebPush
	}
	return pub, salt, nil
}

func webPushAEAD(keys webPushKeys, senderPublic, salt []byte) (cipher.AEAD, []byte, error) {
	if len(keys.private) != 32 || len(keys.public) != 65 || len(keys.authSecret) != 16 || len(senderPublic) != 65 || len(salt) != 16 {
		return nil, nil, errWebPush
	}
	curve := ecdh.P256()
	private, e := curve.NewPrivateKey(keys.private)
	if e != nil {
		return nil, nil, errWebPush
	}
	if !bytes.Equal(private.PublicKey().Bytes(), keys.public) {
		return nil, nil, errWebPush
	}
	public, e := curve.NewPublicKey(senderPublic)
	if e != nil {
		return nil, nil, errWebPush
	}
	shared, e := private.ECDH(public)
	if e != nil {
		return nil, nil, errWebPush
	}
	defer clear(shared)
	prk, e := hkdf.Key(sha256.New, shared, keys.authSecret, "Content-Encoding: auth\x00", 32)
	if e != nil {
		return nil, nil, errWebPush
	}
	defer clear(prk)
	context := []byte("P-256\x00")
	context = binary.BigEndian.AppendUint16(context, uint16(len(keys.public)))
	context = append(context, keys.public...)
	context = binary.BigEndian.AppendUint16(context, uint16(len(senderPublic)))
	context = append(context, senderPublic...)
	key, e := hkdf.Key(sha256.New, prk, salt, "Content-Encoding: aesgcm\x00"+string(context), 16)
	if e != nil {
		return nil, nil, errWebPush
	}
	defer clear(key)
	nonce, e := hkdf.Key(sha256.New, prk, salt, "Content-Encoding: nonce\x00"+string(context), 12)
	if e != nil {
		return nil, nil, errWebPush
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, nil, errWebPush
	}
	aead, e := cipher.NewGCM(block)
	if e != nil {
		return nil, nil, errWebPush
	}
	return aead, nonce, nil
}
func decryptLegacyWebPush(keys webPushKeys, senderPublic, salt, payload []byte) ([]byte, error) {
	if len(payload) < 16 || len(payload) > maxMCSFrame {
		return nil, errWebPush
	}
	aead, nonce, e := webPushAEAD(keys, senderPublic, salt)
	if e != nil {
		return nil, e
	}
	defer clear(nonce)
	plain, e := aead.Open(nil, nonce, payload, nil)
	if e != nil {
		return nil, errWebPush
	}
	if len(plain) < 2 {
		clear(plain)
		return nil, errWebPush
	}
	padding := int(binary.BigEndian.Uint16(plain[:2]))
	if padding > len(plain)-2 {
		clear(plain)
		return nil, errWebPush
	}
	for _, b := range plain[2 : 2+padding] {
		if b != 0 {
			clear(plain)
			return nil, errWebPush
		}
	}
	value := bytes.Clone(plain[2+padding:])
	clear(plain)
	return value, nil
}
