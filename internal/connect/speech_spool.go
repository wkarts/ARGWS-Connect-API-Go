package connect

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
)

const speechSpoolDirName = ".speech-pcm"

var speechSpoolFileName = regexp.MustCompile(`^connect-pcm-[a-f0-9]{32}\.pcm$`)

// The sole service process owns DATA_DIR under its installation lock. Keep
// decoded PCM in a private directory on its disk, not the container /tmp
// tmpfs. Portable backup walks only the DB/config and sessions allowlist.
func openSpeechSpool(dataDir string) (*os.Root, error) {
	dir, e := filepath.Abs(filepath.Join(dataDir, speechSpoolDirName))
	if e != nil {
		return nil, errors.New("AUDIO_TEMP_STORAGE")
	}
	if e = CreatePrivateBackupDirectory(dir); e != nil && !os.IsExist(e) {
		return nil, errors.New("AUDIO_TEMP_STORAGE")
	}
	if e = checkSessionPath(dir, true); e != nil {
		return nil, errors.New("AUDIO_TEMP_STORAGE")
	}
	before, e := os.Lstat(dir)
	if e != nil || !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("AUDIO_TEMP_STORAGE")
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, errors.New("AUDIO_TEMP_STORAGE")
	}
	after, e := root.Stat(".")
	if e != nil || !os.SameFile(before, after) {
		root.Close()
		return nil, errors.New("AUDIO_TEMP_STORAGE")
	}
	return root, nil
}

// Run only at worker startup, when no transcription job can hold a spool
// file. Delete exclusively generated, ordinary, owner-private entries. Do
// not walk subdirectories, follow links, or delete unknown names. Root-based
// path operations cannot escape the opened directory.
func cleanSpeechSpool(dataDir string) error {
	root, e := openSpeechSpool(dataDir)
	if e != nil {
		return e
	}
	defer root.Close()
	f, e := root.Open(".")
	if e != nil {
		return errors.New("AUDIO_TEMP_STORAGE")
	}
	names, e := f.Readdirnames(-1)
	f.Close()
	if e != nil {
		return errors.New("AUDIO_TEMP_STORAGE")
	}
	failed := false
	for _, name := range names {
		if !speechSpoolFileName.MatchString(name) {
			continue
		}
		st, e := root.Lstat(name)
		if e != nil || !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if e = checkSessionPath(filepath.Join(root.Name(), name), false); e != nil {
			continue
		}
		if e = root.Remove(name); e != nil {
			failed = true
		}
	}
	if failed {
		return errors.New("AUDIO_TEMP_STORAGE")
	}
	return nil
}

func createSpeechSpoolFile(dataDir string) (*os.File, func(), error) {
	root, e := openSpeechSpool(dataDir)
	if e != nil {
		return nil, nil, e
	}
	var token [16]byte
	if _, e = rand.Read(token[:]); e != nil {
		root.Close()
		return nil, nil, errors.New("AUDIO_TEMP_STORAGE")
	}
	name := "connect-pcm-" + hex.EncodeToString(token[:]) + ".pcm"
	f, e := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		root.Close()
		return nil, nil, errors.New("AUDIO_TEMP_STORAGE")
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || checkSessionPath(filepath.Join(root.Name(), name), false) != nil {
		f.Close()
		_ = root.Remove(name)
		root.Close()
		return nil, nil, errors.New("AUDIO_TEMP_STORAGE")
	}
	cleanup := func() {
		_ = f.Close()
		// Never remove a replaced entry. A failed delete can be retried by
		// startup recovery; no path or sensitive content goes into logs.
		current, e := root.Lstat(name)
		if e == nil && current.Mode().IsRegular() && os.SameFile(st, current) {
			if e = root.Remove(name); e != nil {
				slog.Warn("speech temporary audio cleanup failed")
			}
		}
		_ = root.Close()
	}
	// POSIX unlinks an open file safely. Once the handle closes (including
	// process termination), the inode is released, without crash residue.
	// Windows open files may reject unlink; deferred cleanup/startup handles it.
	if e = root.Remove(name); e == nil {
		cleanup = func() { _ = f.Close(); _ = root.Close() }
	}
	return f, cleanup, nil
}
