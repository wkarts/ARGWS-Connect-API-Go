package extensiondeploy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const parentName = "ARGWS"
const helperName = "ConnectFindHubAuth"
const extensionName = "extension"

type InstallResult struct {
	Directory       string
	BackupDirectory string
}

// Destination computes the one supported install directory. localRoot must
// be a real user-owned LocalAppData directory supplied by the platform GUI.
func Destination(localRoot string) (string, error) {
	if !filepath.IsAbs(localRoot) || filepath.Clean(localRoot) != localRoot {
		return "", errors.New("diretório local do usuário inválido")
	}
	if err := checkLocalDirectory(localRoot); err != nil {
		return "", err
	}
	return filepath.Join(localRoot, parentName, helperName, extensionName), nil
}
func Existing(localRoot string) (bool, error) {
	dest, e := Destination(localRoot)
	if e != nil {
		return false, e
	}
	parent := filepath.Dir(dest)
	if e = checkLocalDirectory(parent); errors.Is(e, os.ErrNotExist) {
		return false, nil
	} else if e != nil {
		return false, e
	}
	if e = checkLocalDirectory(dest); errors.Is(e, os.ErrNotExist) {
		return false, nil
	} else if e != nil {
		return false, e
	}
	return true, nil
}

// Install writes the immutable validated archive to a new sibling directory
// and atomically renames the existing extension to a unique backup only when
// replacement was explicitly approved. No browser configuration is edited.
func Install(a *Archive, localRoot string, replaceApproved bool) (InstallResult, error) {
	var result InstallResult
	if a == nil || len(a.files) == 0 || a.version == "" || a.digest == "" {
		return result, errors.New("ZIP não foi validado")
	}
	dest, e := Destination(localRoot)
	if e != nil {
		return result, e
	}
	parent := filepath.Dir(dest)
	// Reuse the original Node helper path; validate each ancestor before
	// making the next one so an existing junction cannot redirect extraction.
	for _, folder := range []string{filepath.Join(localRoot, parentName), parent} {
		if e = os.Mkdir(folder, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return result, e
		}
		if e = checkLocalDirectory(folder); e != nil {
			return result, e
		}
	}
	exists, e := Existing(localRoot)
	if e != nil {
		return result, e
	}
	if exists && !replaceApproved {
		return result, errors.New("substituição não autorizada")
	}
	stage, e := os.MkdirTemp(parent, ".findhub-stage-")
	if e != nil {
		return result, e
	}
	defer os.RemoveAll(stage) // stage belongs to this invocation only
	if e = checkLocalDirectory(stage); e != nil {
		return result, e
	}
	for _, entry := range a.files {
		target := filepath.Join(stage, filepath.FromSlash(entry.name))
		rel, e := filepath.Rel(stage, target)
		if e != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return result, errors.New("entrada ZIP fora do destino")
		}
		if entry.dir {
			if e = os.MkdirAll(target, 0700); e != nil {
				return result, e
			}
			if e = checkLocalDirectory(target); e != nil {
				return result, e
			}
			continue
		}
		folder := filepath.Dir(target)
		if e = os.MkdirAll(folder, 0700); e != nil {
			return result, e
		}
		if e = checkLocalDirectory(folder); e != nil {
			return result, e
		}
		file, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return result, e
		}
		n, we := file.Write(entry.data)
		ce := file.Close()
		if we != nil {
			return result, we
		}
		if ce != nil {
			return result, ce
		}
		if n != len(entry.data) {
			return result, errors.New("gravação incompleta")
		}
	}
	// Recheck parent and target immediately before executing renames.
	if e = checkLocalDirectory(parent); e != nil {
		return result, e
	}
	current, e := Existing(localRoot)
	if e != nil {
		return result, e
	}
	if current != exists {
		return result, errors.New("diretório de destino mudou; reabra o instalador")
	}
	if current {
		if !replaceApproved {
			return result, errors.New("substituição não autorizada")
		}
		backup, e := os.MkdirTemp(parent, "extension.backup-")
		if e != nil {
			return result, e
		}
		if e = os.Remove(backup); e != nil {
			return result, e
		}
		if e = os.Rename(dest, backup); e != nil {
			return result, e
		}
		result.BackupDirectory = backup
	}
	if e = os.Rename(stage, dest); e != nil {
		if result.BackupDirectory != "" {
			if restore := os.Rename(result.BackupDirectory, dest); restore != nil {
				return result, fmt.Errorf("não foi possível publicar nem restaurar automaticamente; backup preservado em %s: %w", result.BackupDirectory, e)
			}
			result.BackupDirectory = ""
		}
		return result, e
	}
	result.Directory = dest
	return result, nil
}

// Local path validation walks every existing ancestor to reject symlinks,
// junctions/reparse points, and non-directory components. No network paths.
func checkPath(p string, dir bool) error {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return errors.New("caminho local inválido")
	}
	if e := checkLocalVolume(p); e != nil {
		return e
	}
	current := p
	first := true
	for {
		info, e := os.Lstat(current)
		if e != nil {
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 || (!first || dir) && !info.IsDir() || first && !dir && !info.Mode().IsRegular() {
			return errors.New("caminho contém link ou tipo não permitido")
		}
		if e = checkNoReparse(current); e != nil {
			return e
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
		current = parent
		first = false
	}
}
func checkLocalFile(p string) error      { return checkPath(p, false) }
func checkLocalDirectory(p string) error { return checkPath(p, true) }
