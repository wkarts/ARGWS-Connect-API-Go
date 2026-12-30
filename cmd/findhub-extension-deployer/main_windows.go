//go:build windows

// Find Hub Extension Deployer copies the user's explicitly chosen local
// unpacked extension ZIP to the user's LocalAppData. It never edits a browser
// profile, extension settings, policies, credentials, or performs login.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
	"unsafe"

	"connect-api-go/internal/extensiondeploy"
	"golang.org/x/sys/windows"
)

const title = "Connect|API — Instalador auxiliar Find Hub"
const (
	mbOK            = 0
	mbYesNo         = 4
	mbIconError     = 0x10
	mbIconQuestion  = 0x20
	mbIconWarning   = 0x30
	mbIconInfo      = 0x40
	mbDefaultNo     = 0x100
	mbSetForeground = 0x10000
	idYes           = 6
)

var user32 = windows.NewLazySystemDLL("user32.dll")
var comdlg32 = windows.NewLazySystemDLL("comdlg32.dll")
var messageBox = user32.NewProc("MessageBoxW")
var openFileNameProc = comdlg32.NewProc("GetOpenFileNameW")
var commonDialogError = comdlg32.NewProc("CommDlgExtendedError")

func msg(text string, flags uintptr) int {
	p, e := windows.UTF16PtrFromString(text)
	if e != nil {
		return 0
	}
	t, _ := windows.UTF16PtrFromString(title)
	r, _, _ := messageBox.Call(0, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(t)), flags|mbSetForeground)
	runtime.KeepAlive(p)
	runtime.KeepAlive(t)
	return int(r)
}
func confirm(text string) bool { return msg(text, mbYesNo|mbDefaultNo|mbIconWarning) == idYes }
func fail(e error) {
	msg("Não foi possível concluir a preparação.\n\n"+e.Error(), mbOK|mbIconError)
}

// Layout is the Windows SDK OPENFILENAMEW structure. Go alignment follows
// native x64 ABI; no callback or DLL is supplied by the archive.
type openFileName struct {
	Size                       uint32
	Owner, Instance            windows.Handle
	Filter, CustomFilter       *uint16
	MaxCustFilter, FilterIndex uint32
	File                       *uint16
	MaxFile                    uint32
	FileTitle                  *uint16
	MaxFileTitle               uint32
	InitialDir, Title          *uint16
	Flags                      uint32
	FileOffset, FileExtension  uint16
	DefExt                     *uint16
	CustData, Hook             uintptr
	TemplateName               *uint16
	Reserved                   unsafe.Pointer
	Reserved2, FlagsEx         uint32
}

func pickZIP() (string, error) {
	var buffer [32768]uint16
	filter := utf16.Encode([]rune("Extensão Connect|API (*.zip)\x00*.zip\x00\x00"))
	dlgTitle, _ := windows.UTF16PtrFromString("Selecione o ZIP confiável que você já possui")
	ext, _ := windows.UTF16PtrFromString("zip")
	// FILEMUSTEXIST, PATHMUSTEXIST, EXPLORER, NOCHANGEDIR, HIDEREADONLY,
	// DONTADDTORECENT. Do not persist selection or display arbitrary extensions.
	f := openFileName{Filter: &filter[0], FilterIndex: 1, File: &buffer[0], MaxFile: uint32(len(buffer)), Title: dlgTitle, DefExt: ext, Flags: 0x1000 | 0x800 | 0x80000 | 0x8 | 0x4 | 0x02000000}
	f.Size = uint32(unsafe.Sizeof(f))
	ret, _, _ := openFileNameProc.Call(uintptr(unsafe.Pointer(&f)))
	runtime.KeepAlive(f)
	runtime.KeepAlive(filter)
	runtime.KeepAlive(buffer)
	if ret == 0 {
		code, _, _ := commonDialogError.Call()
		if code == 0 {
			return "", nil
		}
		return "", fmt.Errorf("seletor de arquivo indisponível (0x%x)", code)
	}
	return windows.UTF16ToString(buffer[:]), nil
}
func shellOpen(file, arg string) error {
	f, e := windows.UTF16PtrFromString(file)
	if e != nil {
		return e
	}
	verb, _ := windows.UTF16PtrFromString("open")
	var a *uint16
	if arg != "" {
		a, e = windows.UTF16PtrFromString(arg)
		if e != nil {
			return e
		}
	}
	// Explicit "open", never "runas". Only fixed extension-manager pages
	// or the created local folder are supplied by main.
	return windows.ShellExecute(0, verb, f, a, nil, 1)
}
func browserPath(local string, relative string) string {
	roots := []string{local}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86} {
		if value, e := windows.KnownFolderPath(id, 0); e == nil && value != "" {
			roots = append(roots, value)
		}
	}
	for _, root := range roots {
		p := filepath.Join(root, relative)
		if filepath.IsAbs(p) && len(filepath.VolumeName(p)) == 2 {
			if info, e := os.Stat(p); e == nil && info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(p), ".exe") {
				return p
			}
		}
	}
	return ""
}
func main() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if windows.GetCurrentProcessToken().IsElevated() {
		fail(errors.New("execute como usuário comum, sem administrador"))
		return
	}
	local, e := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if e != nil {
		fail(errors.New("não foi possível localizar LocalAppData do usuário"))
		return
	}
	local = filepath.Clean(local)
	dest, e := extensiondeploy.Destination(local)
	if e != nil {
		fail(e)
		return
	}
	msg("Este auxiliar apenas prepara uma extensão ZIP que você já possui.\n\nNenhuma extensão será baixada, executada ou ativada automaticamente. Não forneça credenciais. Selecione somente o arquivo obtido de uma fonte que você reconhece e confia.", mbOK|mbIconInfo)
	zipPath, e := pickZIP()
	if e != nil {
		fail(e)
		return
	}
	if zipPath == "" {
		return
	}
	archive, e := extensiondeploy.ReadArchive(zipPath)
	if e != nil {
		fail(e)
		return
	}
	exists, e := extensiondeploy.Existing(local)
	if e != nil {
		fail(e)
		return
	}
	action := "Criar uma nova pasta local. Nenhum perfil do navegador será alterado."
	if exists {
		action = "A pasta existente será preservada em um backup separado antes da substituição."
	}
	prompt := fmt.Sprintf("Extensão: %s\nVersão: %s\nID público: %s\nSHA-256 do ZIP:\n%s\n\nDestino:\n%s\n\n%s\n\nO ID público e o SHA-256 NÃO comprovam assinatura nem procedência. Compare com uma fonte confiável antes de continuar. A instalação da extensão depende de sua ativação manual.\n\nVocê confia neste ZIP e autoriza preparar os arquivos?", extensiondeploy.Name, archive.Version(), extensiondeploy.ID, archive.SHA256(), dest, action)
	if !confirm(prompt) {
		return
	}
	result, e := extensiondeploy.Install(archive, local, exists)
	if e != nil {
		fail(e)
		return
	}
	text := "Arquivos preparados em:\n" + result.Directory
	if result.BackupDirectory != "" {
		text += "\n\nBackup anterior preservado em:\n" + result.BackupDirectory
	}
	text += "\n\nPara ativar manualmente no Chrome ou Edge:\n1. Abra o gerenciador de extensões.\n2. Ative Modo do desenvolvedor, se sua política permitir.\n3. Escolha Carregar sem compactação e selecione a pasta acima.\n4. Se já estiver instalada a partir desta pasta, use Atualizar/Recarregar.\n5. Confira o ID público antes de autorizar qualquer vínculo.\n\nO preparo dos arquivos NÃO vincula sua conta Google nem comprova funcionamento do Find Hub."
	msg(text, mbOK|mbIconInfo)
	if msg("Abrir a pasta preparada?", mbYesNo|mbDefaultNo|mbIconQuestion) == idYes {
		if e = shellOpen(result.Directory, ""); e != nil {
			fail(errors.New("não foi possível abrir a pasta; use o Explorer manualmente"))
		}
	}
	chrome := browserPath(local, filepath.Join("Google", "Chrome", "Application", "chrome.exe"))
	edge := browserPath(local, filepath.Join("Microsoft", "Edge", "Application", "msedge.exe"))
	if chrome != "" && msg("Abrir o gerenciador de extensões do Google Chrome? A ativação permanece manual.", mbYesNo|mbDefaultNo|mbIconQuestion) == idYes {
		if e = shellOpen(chrome, "chrome://extensions/"); e != nil {
			fail(errors.New("abra chrome://extensions/ manualmente"))
		}
	}
	if edge != "" && msg("Abrir o gerenciador de extensões do Microsoft Edge? A ativação permanece manual.", mbYesNo|mbDefaultNo|mbIconQuestion) == idYes {
		if e = shellOpen(edge, "edge://extensions/"); e != nil {
			fail(errors.New("abra edge://extensions/ manualmente"))
		}
	}
	if chrome == "" && edge == "" {
		msg("Navegador não localizado nos diretórios habituais. Abra chrome://extensions/ ou edge://extensions/ manualmente no navegador instalado.", mbOK|mbIconInfo)
	}
}
