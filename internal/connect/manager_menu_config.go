package connect

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const managerMenuFilename = "manager.conf"
const managerMenuConsent = "CONCORDO EM HABILITAR A VISUALIZACAO DE DADOS PRIVADOS"
const managerMenuDefault = `# Connect|API - Recursos opcionais de visualizacao no Manager
# O servidor API continua funcionando normalmente. Estes parametros nao
# alteram a API REST/Graph, nao apagam dados e nao desativam webhooks.
# Os menus permitem visualizar dados privados das contas vinculadas.
# Altere somente os recursos desejados para true e digite a concordancia:
# CONSENT=CONCORDO EM HABILITAR A VISUALIZACAO DE DADOS PRIVADOS
# Recarregue o Manager apos salvar. Status e testes da instancia permanecem.
SHOW_CONVERSATIONS=false
SHOW_MESSAGES=false
SHOW_CONTACTS=false
CONSENT=
`

type managerMenuFeatures struct {
	Conversations, Messages, Contacts bool
}

// Never overwrite an existing installation's explicit preferences. Failure
// to create the optional file is not a reason to prevent API startup.
func ensureManagerMenuConfig(dir string) {
	f, err := os.OpenFile(filepath.Join(dir, managerMenuFilename), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	_, _ = io.WriteString(f, managerMenuDefault)
	_ = f.Close()
}

// Only a small, regular, locally maintained configuration file can opt in.
// Any missing, invalid, ambiguous or unreadable configuration fails closed.
func readManagerMenuConfig(dir string) (features managerMenuFeatures) {
	path := filepath.Join(dir, managerMenuFilename)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8192 {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(raw) > 8192 {
		return
	}
	// Accept BOM from Windows text editors, and CRLF through Scanner.
	scanner := bufio.NewScanner(bytes.NewReader(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})))
	seen := map[string]string{}
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return managerMenuFeatures{}
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if _, exists := seen[key]; exists {
			return managerMenuFeatures{}
		}
		switch key {
		case "SHOW_CONVERSATIONS", "SHOW_MESSAGES", "SHOW_CONTACTS":
			if value != "true" && value != "false" {
				return managerMenuFeatures{}
			}
		case "CONSENT":
			if value != "" && value != managerMenuConsent {
				return managerMenuFeatures{}
			}
		default:
			return managerMenuFeatures{}
		}
		seen[key] = value
	}
	if scanner.Err() != nil || seen["CONSENT"] != managerMenuConsent {
		return managerMenuFeatures{}
	}
	return managerMenuFeatures{Conversations: seen["SHOW_CONVERSATIONS"] == "true", Messages: seen["SHOW_MESSAGES"] == "true", Contacts: seen["SHOW_CONTACTS"] == "true"}
}
