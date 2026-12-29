package connect

import (
	"path/filepath"
	"testing"
)

func TestFFmpegExecutable(t *testing.T) {
	t.Setenv("FFMPEG_PATH", "")
	if ffmpegExecutable() != "ffmpeg" {
		t.Fatal("system FFmpeg fallback changed")
	}
	custom := filepath.Join(t.TempDir(), "bin", "ffmpeg.exe")
	t.Setenv("FFMPEG_PATH", custom)
	if ffmpegExecutable() != custom {
		t.Fatal("portable executable path ignored")
	}
}
