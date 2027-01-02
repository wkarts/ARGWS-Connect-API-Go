package voip

import (
	"bytes"
	"encoding/hex"
	"testing"
	"time"
)

func TestWhatsAppVideoRTCPProfileGolden(t *testing.T) {
	// Exact reference driver 4610f24 rtcp.js, with fixed time and seed.
	pli := WhatsAppVideoPictureLossIndication(1, 2)
	if got := hex.EncodeToString(pli); got != "91ce00020000000100000002" {
		t.Fatal(got)
	}
	seed := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17}
	sr, err := WhatsAppVideoSenderReportSDES(12, 90000, 5, 1200, time.Unix(1, 500000000), seed)
	if err != nil || len(sr) != 60 || ValidateRTCP(sr) != nil {
		t.Fatalf("%x %v", sr, err)
	}
	if got := hex.EncodeToString(sr); got != "90c800060000000c83aa7e818000000000015f9000000005000004b091ca00070000000c0112303630373040706a3830393061302e6f726700000000" {
		t.Fatal(got)
	}
	var a, b Keying
	a.MasterKey[0] = 1
	b.MasterKey[0] = 2
	tx, _ := NewSRTCP(a, b, 4)
	rx, _ := NewSRTCP(b, a, 4)
	for _, raw := range [][]byte{pli, sr} {
		enc, e := tx.Protect(raw)
		if e != nil {
			t.Fatal(e)
		}
		out, e := rx.Unprotect(enc)
		if e != nil || !bytes.Equal(raw, out) {
			t.Fatal(e)
		}
	}
}
