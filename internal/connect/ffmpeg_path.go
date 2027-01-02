package connect

import "os"

func ffmpegExecutable() string {
	if path := os.Getenv("FFMPEG_PATH"); path != "" {
		return path
	}
	return "ffmpeg"
}
