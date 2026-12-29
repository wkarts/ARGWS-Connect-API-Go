package connect

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
)

const maxFlowBody = 1 << 20
const flowIVSize = 16

var errFlowInvalid = errors.New("invalid Flow encrypted payload")
var errFlowDecryptKey = errors.New("Flow key cannot be decrypted")

type encryptedFlowRequest struct {
	EncryptedAESKey   string `json:"encrypted_aes_key"`
	EncryptedFlowData string `json:"encrypted_flow_data"`
	InitialVector     string `json:"initial_vector"`
}

type flowCrypt struct {
	gcm cipher.AEAD
	iv  []byte
}

func decodeFlowJSON(raw []byte) (Object, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v Object
	if e := d.Decode(&v); e != nil || v == nil {
		return nil, errFlowInvalid
	}
	var trailing any
	if e := d.Decode(&trailing); e == nil {
		return nil, errFlowInvalid
	} else if e != io.EOF {
		return nil, errFlowInvalid
	}
	return v, nil
}
func openFlowEnvelope(raw []byte, key *rsa.PrivateKey) (Object, flowCrypt, error) {
	var c flowCrypt
	var req encryptedFlowRequest
	if len(raw) == 0 || len(raw) > maxFlowBody || json.Unmarshal(raw, &req) != nil || key == nil {
		return nil, c, errFlowInvalid
	}
	enc, e := base64.StdEncoding.Strict().DecodeString(req.EncryptedAESKey)
	if e != nil || len(enc) != key.Size() {
		return nil, c, errFlowInvalid
	}
	iv, e := base64.StdEncoding.Strict().DecodeString(req.InitialVector)
	if e != nil || len(iv) != flowIVSize {
		return nil, c, errFlowInvalid
	}
	data, e := base64.StdEncoding.Strict().DecodeString(req.EncryptedFlowData)
	if e != nil || len(data) < 16 || len(data) > maxFlowBody {
		return nil, c, errFlowInvalid
	}
	aesKey, e := rsa.DecryptOAEP(sha256.New(), rand.Reader, key, enc, nil)
	if e != nil || len(aesKey) != 16 {
		return nil, c, errFlowDecryptKey
	}
	defer clear(aesKey)
	block, e := aes.NewCipher(aesKey)
	if e != nil {
		return nil, c, errFlowInvalid
	}
	gcm, e := cipher.NewGCMWithNonceSize(block, flowIVSize)
	if e != nil {
		return nil, c, errFlowInvalid
	}
	plain, e := gcm.Open(nil, iv, data, nil)
	if e != nil {
		return nil, c, errFlowInvalid
	}
	defer clear(plain)
	obj, e := decodeFlowJSON(plain)
	if e != nil {
		return nil, c, e
	}
	return obj, flowCrypt{gcm: gcm, iv: iv}, nil
}
func (c flowCrypt) sealResponse(v Object) (string, error) {
	if c.gcm == nil || len(c.iv) != flowIVSize {
		return "", errFlowInvalid
	}
	raw, e := json.Marshal(v)
	if e != nil || len(raw) > maxFlowBody {
		return "", errFlowInvalid
	}
	defer clear(raw)
	iv := bytes.Clone(c.iv)
	for k, b := range iv {
		iv[k] = ^b
	}
	sealed := c.gcm.Seal(nil, iv, raw, nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}
func flowRequestSignature(raw []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(raw)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
func parseFlowRSA(der []byte) (*rsa.PrivateKey, error) {
	k, e := x509.ParsePKCS8PrivateKey(der)
	if e != nil {
		return nil, errFlowInvalid
	}
	p, ok := k.(*rsa.PrivateKey)
	if !ok || p.N.BitLen() < 2048 || p.N.BitLen() > 4096 || p.Validate() != nil {
		return nil, errFlowInvalid
	}
	return p, nil
}

// Meta Data API v4 optional flow_token_signature: JWT HS256, exact flow token
// claim. Never accept another algorithm, embedded key or a different token.
// HMAC of the complete raw HTTP request remains mandatory independently.
func validFlowJWT(jwt, token, secret string, now time.Time) bool {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 || len(jwt) > 8192 || token == "" || secret == "" {
		return false
	}
	h, e := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	if e != nil {
		return false
	}
	header, e := decodeFlowJSON(h)
	if e != nil || str(header, "alg") != "HS256" || header["jwk"] != nil || header["jku"] != nil {
		return false
	}
	sig, e := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if e != nil || len(sig) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return false
	}
	p, e := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if e != nil {
		return false
	}
	claims, e := decodeFlowJSON(p)
	if e != nil || !hmac.Equal([]byte(str(claims, "flow_token")), []byte(token)) {
		return false
	}
	for _, claim := range []string{"exp", "nbf"} {
		if x, ok := claims[claim]; ok {
			n, ok := x.(json.Number)
			if !ok {
				return false
			}
			v, e := strconv.ParseInt(string(n), 10, 64)
			if e != nil {
				return false
			}
			if claim == "exp" && now.Unix() >= v {
				return false
			}
			if claim == "nbf" && now.Unix() < v {
				return false
			}
		}
	}
	return true
}
