package connect

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const findHubDeployerFilename = "Connect-FindHub-Auth-Deploy.exe"
const maxFindHubDeployer = 32 << 20

func managerDirectory() string {
	if dir := os.Getenv("MANAGER_DIR"); dir != "" {
		return dir
	}
	return "/usr/share/connect-manager"
}

// Only the build-produced installer, at a fixed path, is downloadable. No
// credentials, cookies, extension source, arbitrary URL nor operator path
// are accepted by this handler. Validate the packaged checksum before serving.
func (s *Server) findHubDeployerDownload(w http.ResponseWriter, r *http.Request) {
	if !s.managerAdmin(w, r) {
		return
	}
	dir := filepath.Join(managerDirectory(), "downloads")
	path := filepath.Join(dir, findHubDeployerFilename)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 2 || info.Size() > maxFindHubDeployer {
		writeError(w, &ResponseError{404, "Assistente da extensão não incluído nesta compilação."})
		return
	}
	checkPath := path + ".sha256"
	checkInfo, err := os.Lstat(checkPath)
	if err != nil || !checkInfo.Mode().IsRegular() || checkInfo.Size() > 256 {
		writeError(w, &ResponseError{503, "Checksum do assistente indisponível."})
		return
	}
	raw, err := os.ReadFile(checkPath)
	// GNU sha256sum marks binary mode with * before the exact filename
	// (notably MSYS2 on Windows); also accept the text-mode marker.
	fields := strings.Fields(string(raw))
	if err != nil || len(fields) != 2 || (fields[1] != findHubDeployerFilename && fields[1] != "*"+findHubDeployerFilename) || len(fields[0]) != 64 {
		writeError(w, &ResponseError{503, "Checksum do assistente inválido."})
		return
	}
	hash, err := hex.DecodeString(fields[0])
	if err != nil || len(hash) != 32 {
		writeError(w, &ResponseError{503, "Checksum do assistente inválido."})
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, &ResponseError{503, "Assistente indisponível."})
		return
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() != info.Size() {
		writeError(w, &ResponseError{503, "Assistente alterado."})
		return
	}
	var magic [2]byte
	if _, err = io.ReadFull(f, magic[:]); err != nil || magic != [2]byte{'M', 'Z'} {
		writeError(w, &ResponseError{503, "Formato do assistente inválido."})
		return
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		writeError(w, &ResponseError{503, "Assistente indisponível."})
		return
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxFindHubDeployer+1))
	if err != nil || n != opened.Size() || n > maxFindHubDeployer || !eq(hex.EncodeToString(h.Sum(nil)), strings.ToLower(fields[0])) {
		writeError(w, &ResponseError{503, "Integridade do assistente não confirmada."})
		return
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		writeError(w, &ResponseError{503, "Assistente indisponível."})
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+findHubDeployerFilename+`"`)
	w.Header().Set("X-Content-SHA256", hex.EncodeToString(h.Sum(nil)))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, findHubDeployerFilename, opened.ModTime(), f)
}
