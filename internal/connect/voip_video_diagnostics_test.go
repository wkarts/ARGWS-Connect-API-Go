package connect

import (
	"strings"
	"testing"
)

func TestVideoReceiveDiagnosticCountsOnly(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "diag-video", "token-diag-video")
	i, e := s.store.Get("diag-video")
	if e != nil {
		t.Fatal(e)
	}
	s.event(i, Event{Name: "internal.call.diagnostic", Data: Object{"callId": "fixture-call", "phase": "video-receive", "outcome": "ok", "videoRTP": uint64(10), "videoAuthenticated": uint64(8), "videoAuthFailed": uint64(2), "videoAssemblyGaps": uint64(4), "videoReorderBuffered": uint64(2), "videoFrames": uint64(1), "videoFramesQueued": uint64(1), "videoRTX": uint64(2), "videoFeedback": uint64(3), "videoNALFU": uint64(3), "videoKeyframesAssembled": uint64(2), "videoFeedbackTargets": uint64(8), "raw": "forbidden-payload", "ssrc": "forbidden-ssrc"}})
	var v string
	if e = s.store.db.QueryRow("SELECT body FROM diagnostic_events WHERE code=?", "call.video-receive").Scan(&v); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(v, "forbidden") || !strings.Contains(v, `"videoRTP":10`) || !strings.Contains(v, `"videoAuthFailed":2`) || !strings.Contains(v, `"videoAssemblyGaps":4`) || !strings.Contains(v, `"videoReorderBuffered":2`) || !strings.Contains(v, `"videoKeyframesAssembled":2`) || !strings.Contains(v, `"videoNALFU":3`) || !strings.Contains(v, `"videoFeedbackTargets":8`) {
		t.Fatal("unbounded or missing diagnostic")
	}
}
