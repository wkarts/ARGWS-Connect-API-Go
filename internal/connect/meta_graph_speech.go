package connect

import "net/http"

// Reuse the existing persistent cloud-only speech queue and authorization
// scope, not a second worker or a local Whisper runtime.
func (s *Server) graphTranscription(w http.ResponseWriter, r *http.Request) {
	i, e := s.graphAuthorize(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if id := r.PathValue("jobId"); id != "" {
		s.speech.jobAction(w, r, i.ID, "transcription", id, true)
		return
	}
	s.speech.enqueue(w, r, i.ID, "transcription", true)
}
