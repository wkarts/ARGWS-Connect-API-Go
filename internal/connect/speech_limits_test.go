package connect

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSpeechDurationNoHardHourLimit(t *testing.T) {
	ffmpeg, e := exec.LookPath(ffmpegExecutable())
	if e != nil {
		if os.Getenv("CONNECT_REQUIRE_PACKAGED_FFMPEG") == "true" {
			t.Fatal("packaged FFmpeg unavailable")
		}
		t.Skip("FFmpeg unavailable")
	}
	t.Setenv("TRANSCRIPTION_MAX_DURATION_SECONDS", "")
	t.Setenv("TRANSCRIPTION_MAX_DECODED_BYTES", "")
	// Generated synthetic silence only. Compressed input is small; native
	// normalization must produce every sample of a >1-hour audio source.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	input, e := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "anullsrc=r=8000:cl=mono", "-t", "5401", "-c:a", "flac", "-f", "flac", "pipe:1").Output()
	if e != nil {
		t.Fatal("synthetic fixture generation failed", e)
	}
	dataDir := t.TempDir()
	calls, processed, total := 0, 0, 0
	text, duration, e := transcribeAudioInSpool(ctx, dataDir, input, "transcription", "openai", "fixture", "pt-BR", func(_ context.Context, wav []byte, _, _, _ string) (string, error) {
		calls++
		if len(wav) > 960044 || len(wav) < 46 || int(binary.LittleEndian.Uint32(wav[40:44])) != len(wav)-44 {
			t.Fatal("invalid bounded chunk")
		}
		return "fixture", nil
	}, func(done, size int) {
		if done < processed || size != 5401000 {
			t.Fatal("invalid progression")
		}
		processed, total = done, size
	})
	if e != nil || calls != 181 || duration != 5401000 || processed != total || total != duration || strings.Count(text, "fixture") != 181 {
		t.Fatalf("long audio was not fully segmented; calls=%d duration=%d done=%d err=%v", calls, duration, processed, e)
	}
	if entries, e := os.ReadDir(filepath.Join(dataDir, speechSpoolDirName)); e != nil || len(entries) != 0 {
		t.Fatal("long source left PCM spool artifacts")
	}
}

func TestSpeechAudioErrorSeparationAndLimits(t *testing.T) {
	if _, e := exec.LookPath(ffmpegExecutable()); e != nil {
		if os.Getenv("CONNECT_REQUIRE_PACKAGED_FFMPEG") == "true" {
			t.Fatal("packaged FFmpeg unavailable")
		}
		t.Skip("FFmpeg unavailable")
	}
	ctx := context.Background()
	recognize := func(context.Context, []byte, string, string, string) (string, error) {
		t.Fatal("invalid source reached provider")
		return "", nil
	}
	input := makeWAV(make([]byte, 2*32000))
	_, _, e := transcribeAudio(ctx, nil, "transcription", "google", "fixture", "pt", recognize, nil)
	if e == nil || e.Error() != "EMPTY_AUDIO" {
		t.Fatal("empty source misclassified", e)
	}
	_, _, e = transcribeAudio(ctx, []byte("invalid container"), "transcription", "google", "fixture", "pt", recognize, nil)
	if e == nil || e.Error() != "INVALID_AUDIO" {
		t.Fatal("invalid source misclassified", e)
	}
	t.Setenv("TRANSCRIPTION_MAX_DECODED_BYTES", "32000")
	_, _, e = transcribeAudio(ctx, input, "transcription", "google", "fixture", "pt", recognize, nil)
	if e == nil || e.Error() != "AUDIO_DECODED_LIMIT" {
		t.Fatal("decoded capacity misclassified", e)
	}
	t.Setenv("TRANSCRIPTION_MAX_DECODED_BYTES", "1048576")
	t.Setenv("TRANSCRIPTION_MAX_DURATION_SECONDS", "1")
	_, _, e = transcribeAudio(ctx, input, "transcription", "google", "fixture", "pt", recognize, nil)
	if e == nil || e.Error() != "AUDIO_DURATION_LIMIT" {
		t.Fatal("explicit duration policy not honored", e)
	}
	t.Setenv("TRANSCRIPTION_MAX_DURATION_SECONDS", "0")
	cancelled, stop := context.WithCancel(ctx)
	stop()
	_, _, e = transcribeAudio(cancelled, input, "transcription", "google", "fixture", "pt", recognize, nil)
	if !errors.Is(e, context.Canceled) {
		t.Fatal("cancellation lost", e)
	}
}

func TestSpeechBrowserWebmAndZeroSamples(t *testing.T) {
	ffmpeg, e := exec.LookPath(ffmpegExecutable())
	if e != nil {
		if os.Getenv("CONNECT_REQUIRE_PACKAGED_FFMPEG") == "true" {
			t.Fatal("packaged FFmpeg unavailable")
		}
		t.Skip("FFmpeg unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Empty-but-valid WAV and compressed browser-style Opus container.
	// An actual valid zero-length track must never masquerade as a long job.
	_, _, e = transcribeAudio(ctx, makeWAV(nil), "transcription", "openai", "fixture", "pt", func(context.Context, []byte, string, string, string) (string, error) {
		t.Fatal("zero samples reached cloud")
		return "", nil
	}, nil)
	if e == nil || e.Error() != "EMPTY_AUDIO" {
		t.Fatal("valid empty audio not distinguished", e)
	}
	for _, format := range []string{"webm", "ogg"} {
		b, e := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=400:sample_rate=48000", "-t", "0.5", "-c:a", "libopus", "-f", format, "pipe:1").Output()
		if e != nil {
			// The pinned Windows LGPL executable disables external autodetection,
			// so libopus may not exist. Exercise its own Opus encoder instead;
			// a packaged build must actually test both browser containers.
			b, e = exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=400:sample_rate=48000", "-t", "0.5", "-c:a", "opus", "-strict", "-2", "-f", format, "pipe:1").Output()
			if e != nil {
				if os.Getenv("CONNECT_REQUIRE_PACKAGED_FFMPEG") == "true" {
					t.Fatalf("packaged FFmpeg %s fixture encoder unavailable: %v", format, e)
				}
				t.Skipf("synthetic %s encoder unavailable", format)
			}
		}
		calls := 0
		_, dur, e := transcribeAudio(ctx, b, "transcription", "openai", "fixture", "pt", func(context.Context, []byte, string, string, string) (string, error) { calls++; return "fixture", nil }, nil)
		if e != nil || calls != 1 || dur < 400 || dur > 600 {
			t.Fatalf("browser container %s normalization: duration=%d calls=%d err=%v", format, dur, calls, e)
		}
	}
}

func TestSpeechConfiguredUploadBudgets(t *testing.T) {
	t.Setenv("TRANSCRIPTION_MAX_AUDIO_BYTES", "104857600")
	t.Setenv("TRANSCRIPTION_MAX_DECODED_BYTES", "2147483648")
	t.Setenv("TRANSCRIPTION_MAX_DURATION_SECONDS", "0")
	s, _ := setup(t)
	health := s.speech.health("")
	if health["maxUploadBytes"] != int64(104857600) || health["maxDecodedBytes"] != int64(2147483648) || health["maxDurationSeconds"] != int64(0) {
		t.Fatal("health does not report configured resource budgets")
	}
	t.Setenv("TRANSCRIPTION_MAX_AUDIO_BYTES", "invalid")
	if speechUploadLimit("transcription") != 50<<20 {
		t.Fatal("invalid upload config did not use safe default")
	}
}
