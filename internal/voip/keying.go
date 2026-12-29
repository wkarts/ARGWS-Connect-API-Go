package voip

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
)

func NewCallKey() ([32]byte, error) { var key [32]byte; _, e := rand.Read(key[:]); return key, e }

// DeriveDeviceKey follows the earlier video driver's per-device HKDF
// derivation. Both sides must use the exact canonical device JID chosen
// during signaling, not an account-level phone alias.
func DeriveDeviceKey(callKey [32]byte, deviceJID string) (Keying, error) {
	var k Keying
	if deviceJID == "" || len(deviceJID) > 128 {
		return k, ErrKey
	}
	allZero := true
	for _, v := range callKey {
		if v != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return k, errors.New("voip: missing call key")
	}
	derived, e := hkdf.Key(sha256.New, callKey[:], nil, deviceJID, 46)
	if e != nil {
		return k, e
	}
	copy(k.MasterKey[:], derived[:16])
	copy(k.MasterSalt[:], derived[16:30])
	clear(derived)
	return k, nil
}
