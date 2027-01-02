package connect

import (
	"os"
	"runtime"
	"strconv"
	"time"
)

// These are installation resource budgets, not a provider's per-request
// limits. The cloud worker segments each accepted source independently.
func speechLimitEnv(name string, fallback, min, max int64) int64 {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	v, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || v < min || v > max {
		return fallback
	}
	return v
}
func speechUploadLimit(mode string) int64 {
	if mode == "dictation" {
		return speechLimitEnv("DICTATION_MAX_AUDIO_BYTES", 5<<20, 1, 25<<20)
	}
	// BLOB storage and current database adapters require bounded admission;
	// this is the same configurable 250 MiB ceiling as the Node source.
	return speechLimitEnv("TRANSCRIPTION_MAX_AUDIO_BYTES", 50<<20, 1, 250<<20)
}
func speechDecodedLimit() int64 {
	// Local temporary PCM quota: 1 GiB (~9h 19min at 16 kHz mono),
	// independent of the compressed source size. Expand with installation storage.
	return speechLimitEnv("TRANSCRIPTION_MAX_DECODED_BYTES", 1<<30, 32000, 16<<30)
}
func speechDurationLimit(mode string) int64 {
	if mode == "dictation" {
		return speechLimitEnv("DICTATION_MAX_DURATION_SECONDS", 60, 0, 1800)
	}
	// No time limit by default. Optional explicit operator policy.
	return speechLimitEnv("TRANSCRIPTION_MAX_DURATION_SECONDS", 0, 0, 7*24*3600)
}
func speechNormalizeTimeout() time.Duration {
	return time.Duration(speechLimitEnv("TRANSCRIPTION_NORMALIZE_TIMEOUT_SECONDS", 600, 10, 3600)) * time.Second
}

func speechWorkerCount() int {
	n := runtime.GOMAXPROCS(0)
	if n < 2 {
		n = 2
	}
	if n > 8 {
		n = 8
	}
	return int(speechLimitEnv("SPEECH_MAX_CONCURRENT_JOBS", int64(n), 1, 32))
}
func speechPendingBudget() int64 {
	return speechLimitEnv("SPEECH_MAX_PENDING_AUDIO_BYTES", 1250<<20, 1, 16<<30)
}
func speechStorageBudget() int64 {
	return speechLimitEnv("SPEECH_MAX_STORED_AUDIO_BYTES", 2<<30, 1, 16<<30)
}
func speechActiveBudget() int64 {
	n := speechLimitEnv("SPEECH_MAX_ACTIVE_AUDIO_BYTES", 512<<20, 1, 16<<30)
	if maximum := speechUploadLimit("transcription"); n < maximum {
		n = maximum
	}
	return n
}

func speechUploadSlots() int {
	// Keep concurrent BLOB receivers within a separate bounded share of
	// source memory; callers wait rather than rejecting a queued job.
	n := int(speechActiveBudget() / speechUploadLimit("transcription") / 2)
	if n < 1 {
		n = 1
	}
	if n > 4 {
		n = 4
	}
	if workers := speechWorkerCount(); n > workers {
		n = workers
	}
	return n
}
