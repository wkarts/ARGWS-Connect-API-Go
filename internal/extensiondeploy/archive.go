// Package extensiondeploy stages an explicitly selected, user-trusted
// unpacked extension. It does not download, execute or activate extensions.
package extensiondeploy

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	Name        = "Connect|API — Find Hub Auth"
	ID          = "dcnejnlafhanlldafkijledmonimkgng"
	maxZip      = 32 << 20
	maxFile     = 16 << 20
	maxTotal    = 64 << 20
	maxManifest = 128 << 10
	maxEntries  = 512
	maxDepth    = 16
)

var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,4})(\.(0|[1-9][0-9]{0,4})){0,3}$`)

// Archive holds a validated immutable snapshot of the user's chosen ZIP.
// The public extension ID is not a signature and is not proof of provenance.
type Archive struct {
	files   []archiveEntry
	version string
	digest  string
}
type archiveEntry struct {
	name string
	dir  bool
	data []byte
}

func (a *Archive) Version() string { return a.version }
func (a *Archive) SHA256() string  { return a.digest }

// ReadArchive validates one existing local regular ZIP, then takes a
// bounded immutable snapshot. No browser files, network or registry access.
func ReadArchive(filename string) (*Archive, error) {
	if !filepath.IsAbs(filename) || !strings.EqualFold(filepath.Ext(filename), ".zip") {
		return nil, errors.New("selecione um arquivo ZIP local completo")
	}
	if err := checkLocalFile(filename); err != nil {
		return nil, err
	}
	f, e := os.Open(filename)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxZip {
		return nil, errors.New("ZIP inválido ou maior que 32 MiB")
	}
	raw, e := io.ReadAll(io.LimitReader(f, maxZip+1))
	if e != nil {
		return nil, e
	}
	return ValidateArchive(raw)
}

func ValidateArchive(raw []byte) (*Archive, error) {
	if len(raw) == 0 || len(raw) > maxZip {
		return nil, errors.New("ZIP vazio ou maior que 32 MiB")
	}
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil {
		return nil, errors.New("ZIP inválido")
	}
	if len(z.File) == 0 || len(z.File) > maxEntries {
		return nil, errors.New("quantidade de arquivos ZIP inválida")
	}
	a := &Archive{}
	sum := sha256.Sum256(raw)
	a.digest = hex.EncodeToString(sum[:])
	type entryState struct {
		name                string
		directory, explicit bool
	}
	seen := map[string]entryState{}
	total := uint64(0)
	var manifest []byte
	for _, f := range z.File {
		dir := strings.HasSuffix(f.Name, "/")
		name := strings.TrimSuffix(f.Name, "/")
		if e = validateEntryPath(name); e != nil {
			return nil, e
		}
		mode := f.Mode()
		if (!dir && !mode.IsRegular()) || (dir && !mode.IsDir()) || f.Flags&1 != 0 {
			return nil, errors.New("ZIP contém entrada especial, criptografada ou link")
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return nil, errors.New("compressão ZIP não suportada")
		}
		// Treat every component case-insensitively (Windows). Implied directories
		// must not collide with differently cased names or existing files.
		parts := strings.Split(name, "/")
		for index := range parts {
			current := strings.Join(parts[:index+1], "/")
			key := strings.ToLower(current)
			last := index == len(parts)-1
			wantDir := !last || dir
			if old, ok := seen[key]; ok {
				if old.name != current || old.directory != wantDir || (last && old.explicit) {
					return nil, errors.New("ZIP contém caminhos duplicados ou conflitantes")
				}
				if last {
					old.explicit = true
					seen[key] = old
				}
			} else {
				seen[key] = entryState{current, wantDir, last}
			}
		}
		if dir {
			if f.UncompressedSize64 != 0 {
				return nil, errors.New("diretório ZIP contém dados")
			}
			a.files = append(a.files, archiveEntry{name: name, dir: true})
			continue
		}
		if !allowedExtensionFile(name) {
			return nil, errors.New("ZIP contém tipo de arquivo não permitido para esta extensão")
		}
		if f.UncompressedSize64 > maxFile || f.UncompressedSize64 > uint64(maxTotal)-total {
			return nil, errors.New("conteúdo ZIP excede limite de segurança")
		}
		// Cap extreme compression ratios. Small files are exempt; absolute
		// memory and decompressed ceilings still apply independently.
		if f.UncompressedSize64 > 1<<20 && (f.CompressedSize64 == 0 || f.UncompressedSize64/f.CompressedSize64 > 200) {
			return nil, errors.New("taxa de compressão ZIP excessiva")
		}
		if name == "manifest.json" && f.UncompressedSize64 > maxManifest {
			return nil, errors.New("manifesto excede limite")
		}
		rc, e := f.Open()
		if e != nil {
			return nil, errors.New("entrada ZIP ilegível")
		}
		data, e := io.ReadAll(io.LimitReader(rc, int64(f.UncompressedSize64)+1))
		ce := rc.Close()
		if e != nil || ce != nil || uint64(len(data)) != f.UncompressedSize64 {
			return nil, errors.New("tamanho ou integridade ZIP inválida")
		}
		total += uint64(len(data))
		a.files = append(a.files, archiveEntry{name: name, data: data})
		if name == "manifest.json" {
			manifest = data
		}
	}
	if len(manifest) == 0 {
		return nil, errors.New("manifest.json deve estar na raiz do ZIP")
	}
	v, e := validateManifest(manifest)
	if e != nil {
		return nil, e
	}
	a.version = v
	return a, nil
}

func validateEntryPath(name string) error {
	if name == "" || len(name) > 220 || !utf8.ValidString(name) || path.IsAbs(name) || path.Clean(name) != name || strings.ContainsAny(name, "\\:<>|\"?*") {
		return errors.New("caminho ZIP inseguro")
	}
	parts := strings.Split(name, "/")
	if len(parts) > maxDepth {
		return errors.New("diretório ZIP profundo demais")
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.TrimRight(p, " .") != p || len(p) > 100 {
			return errors.New("componente ZIP inseguro")
		}
		for _, r := range p {
			if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._ -", r) {
				return errors.New("nome ZIP contém caractere de controle")
			}
		}
		base := strings.ToUpper(strings.SplitN(p, ".", 2)[0])
		base = strings.TrimRight(base, " ")
		if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" || base == "CONIN$" || base == "CONOUT$" || ((strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && strings.Contains("123456789¹²³", strings.TrimPrefix(strings.TrimPrefix(base, "COM"), "LPT")) && len([]rune(base)) == 4) {
			return errors.New("nome reservado do Windows em ZIP")
		}
	}
	return nil
}

func allowedExtensionFile(name string) bool {
	// The official unpacked MV3 distribution uses script/document/icon/font
	// resources. Do not stage Windows shortcuts, installers or executables.
	switch strings.ToLower(path.Ext(name)) {
	case ".json", ".js", ".mjs", ".html", ".htm", ".css", ".png", ".svg", ".jpg", ".jpeg", ".webp", ".gif", ".ico", ".txt", ".md", ".wasm", ".woff", ".woff2", ".ttf", ".otf", ".map":
		return true
	default:
		return false
	}
}

func validateManifest(raw []byte) (string, error) {
	if len(raw) == 0 || len(raw) > maxManifest {
		return "", errors.New("manifesto inválido")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, e := d.Token()
	if e != nil || tok != json.Delim('{') {
		return "", errors.New("manifesto JSON inválido")
	}
	m := map[string]json.RawMessage{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return "", errors.New("manifesto incompleto")
		}
		name, ok := k.(string)
		if !ok {
			return "", errors.New("manifesto inválido")
		}
		if _, exists := m[name]; exists {
			return "", errors.New("manifesto contém chave duplicada")
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return "", errors.New("manifesto inválido")
		}
		m[name] = value
	}
	tok, e = d.Token()
	if e != nil || tok != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return "", errors.New("manifesto JSON inválido")
	}
	var name, key, version string
	var mv int
	if json.Unmarshal(m["name"], &name) != nil || json.Unmarshal(m["key"], &key) != nil || json.Unmarshal(m["version"], &version) != nil || json.Unmarshal(m["manifest_version"], &mv) != nil || name != Name || mv != 3 {
		return "", errors.New("manifesto não corresponde ao Connect|API Find Hub MV3")
	}
	if !versionPattern.MatchString(version) {
		return "", errors.New("versão da extensão inválida")
	}
	for _, part := range strings.Split(version, ".") {
		if len(part) == 5 && part > "65535" {
			return "", errors.New("versão da extensão inválida")
		}
	}
	der, e := base64.StdEncoding.Strict().DecodeString(key)
	if e != nil || len(der) > 4096 {
		return "", errors.New("chave pública da extensão inválida")
	}
	if _, e = x509.ParsePKIXPublicKey(der); e != nil {
		return "", errors.New("chave pública da extensão inválida")
	}
	sum := sha256.Sum256(der)
	id := make([]byte, 32)
	for i, x := range sum[:16] {
		id[2*i] = 'a' + (x >> 4)
		id[2*i+1] = 'a' + (x & 15)
	}
	if string(id) != ID {
		return "", fmt.Errorf("ID da extensão diferente de %s", ID)
	}
	return version, nil
}
