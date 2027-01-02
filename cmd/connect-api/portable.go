package main

import (
	"os"
	"path/filepath"
	"runtime"
)

// Portable Windows installs resolve resources relative to the executable, not
// the process working directory or AppData. Explicit operator values win.
// Linux container paths and environment remain unchanged.
func portableDefaults(goos, executable string, lookup func(string) (string, bool)) map[string]string {
	defaults := map[string]string{}
	if goos != "windows" {
		return defaults
	}
	base := filepath.Dir(executable)
	for key, value := range map[string]string{
		"DATA_DIR":    filepath.Join(base, "data"),
		"MANAGER_DIR": filepath.Join(base, "manager"),
		"FFMPEG_PATH": filepath.Join(base, "bin", "ffmpeg.exe"),
		"LISTEN_ADDR": "127.0.0.1:8080",
	} {
		if old, ok := lookup(key); !ok || old == "" {
			defaults[key] = value
		}
	}
	return defaults
}

func configurePortable() error {
	if runtime.GOOS != "windows" {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	for key, value := range portableDefaults(runtime.GOOS, exe, os.LookupEnv) {
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	return nil
}
