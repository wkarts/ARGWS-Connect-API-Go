package voip

import (
	"context"
	"encoding/binary"
	"testing"
	"time"
)

func TestAuthenticatedRTXCannotPoisonPrimarySequenceAnchor(t *testing.T) {
	for _, mode := range []string{"before-primary", "far-ahead", "timestamp-collision"} {
		t.Run(mode, func(t *testing.T) {
			cfgA, cfgB, callA, _ := mediaConfigFixture(t, true)
			cfgA.PeerVideoCandidates = []uint32{22, 42}
			cfgA.PeerRTXPrimary = map[uint32]uint32{23: 22, 43: 42}
			cfgA.Streams = RelayStreams{Self: []uint32{11, 12}, Peer: []uint32{21, 22, 23, 42, 43}}
			ra, rb := mediaPair()
			s, e := newMediaSession(context.Background(), callA, ra, cfgA, pcmFixture{})
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			peer, _ := mediaDevice(cfgB.OwnDevice)
			own, _ := mediaDevice(cfgB.PeerDevice)
			tx, _ := DeriveDeviceKey(cfgB.SendCallKey, peer)
			rx, _ := DeriveDeviceKey(cfgB.ReceiveCallKey, own)
			crypt, _ := NewSRTP(tx, rx, 4, 4)
			send := func(seq uint16, ts, ssrc uint32, pt uint8, p []byte) {
				t.Helper()
				raw, e := BuildRTP(RTPHeader{Sequence: seq, Timestamp: ts, SSRC: ssrc, PayloadType: pt, Marker: true}, p)
				if e != nil {
					t.Fatal(e)
				}
				wire, e := crypt.Protect(raw)
				if e != nil {
					t.Fatal(e)
				}
				if e = rb.Send(wire); e != nil {
					t.Fatal(e)
				}
			}
			rtx := []byte{0, 0, 0x41, 0x21}
			binary.BigEndian.PutUint16(rtx, 31000)
			primary := uint32(22)
			n := uint64(0)
			switch mode {
			case "before-primary":
				send(1, 100, 23, videoRTX, rtx)
				n++
			case "far-ahead":
				send(1000, 100, 22, videoPT, []byte{0x41, 0x21})
				n++
				send(1, 100, 23, videoRTX, rtx)
				n++
			case "timestamp-collision":
				// RTX 23 belongs to primary 22. A timestamp observed on 42
				// cannot be substituted for the authenticated negotiated identity.
				primary = 42
				send(1000, 100, 42, videoPT, []byte{0x41, 0x21})
				n++
				send(1, 100, 23, videoRTX, rtx)
				n++
			}
			untilMedia(t, func() bool { return s.Stats().VideoAuthenticated == n })
			send(1001, 200, primary, videoPT, []byte{0x65, 0xb8})
			select {
			case f := <-s.Video():
				if !f.KeyFrame || f.Timestamp != 200 {
					t.Fatal("invalid recovered picture")
				}
			case <-time.After(300 * time.Millisecond):
				t.Fatalf("authenticated primary IDR locked out by RTX: %+v", s.Stats())
			}
		})
	}
}
