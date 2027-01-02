//go:build windows

package main

import (
	"bytes"
	"connect-api-go/internal/connect"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

const serviceName = "ConnectApiGo"

func platformCommand(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "--configure-service":
		if len(args) != 1 {
			return true, errors.New("configuration is supplied via standard input only")
		}
		return true, writeServiceConfig(os.Stdin, false)
	case "--update-service-config":
		if len(args) != 1 {
			return true, errors.New("configuration is supplied via standard input only")
		}
		return true, writeServiceConfig(os.Stdin, true)
	case "--service-config-info":
		if len(args) != 1 || !windows.GetCurrentProcessToken().IsElevated() {
			return true, errors.New("administrator elevation is required")
		}
		cfg, err := readServiceConfig()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return true, err
		}
		return true, json.NewEncoder(os.Stdout).Encode(serviceConfigInfo(cfg))
	case "--speech-catalog-config":
		// Read a draft credential from stdin, never command arguments or logs.
		// Retain the installed credential when blank; do not save this draft.
		if len(args) != 1 || !windows.GetCurrentProcessToken().IsElevated() {
			return true, errors.New("administrator elevation is required")
		}
		fields, err := decodeServiceFields(os.Stdin)
		if err != nil {
			return true, err
		}
		for key := range fields {
			switch key {
			case "SPEECH_PROVIDER", "SPEECH_MODEL", "SPEECH_LANGUAGE", "SPEECH_OPENAI_API_KEY", "SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON":
			default:
				return true, errors.New("unsupported speech configuration field")
			}
		}
		old, err := readServiceConfig()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return true, err
		}
		if old == nil {
			old = map[string]string{}
		}
		for key, v := range fields {
			if (key == "SPEECH_OPENAI_API_KEY" || key == "SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON") && len(v) == 0 {
				continue
			}
			old[key] = v
		}
		if err = applyServiceEnvironment(old); err != nil {
			return true, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cat, err := connect.DiscoverSpeechCatalog(ctx)
		if err != nil {
			return true, err
		}
		return true, json.NewEncoder(os.Stdout).Encode(cat)
	case "--test-service-config":
		if len(args) != 1 || !windows.GetCurrentProcessToken().IsElevated() {
			return true, errors.New("administrator elevation is required")
		}
		fields, err := decodeServiceFields(os.Stdin)
		if err != nil {
			return true, err
		}
		old, err := readServiceConfig()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return true, err
		}
		cfg, err := mergeServiceConfig(old, fields)
		if err != nil {
			return true, err
		}
		if err = applyServiceEnvironment(cfg); err != nil {
			return true, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		return true, connect.ProbeConfiguredResources(ctx)
	case "--service-admin":
		if len(args) != 2 {
			return true, errors.New("specify install, start, stop or remove")
		}
		switch args[1] {
		case "install", "start", "stop", "remove", "check-running":
			return true, administrativeService(args[1])
		}
		return true, errors.New("unsupported service administrative action")
	case "--service":
		if len(args) != 1 {
			return true, errors.New("unexpected service argument")
		}
		underSCM, err := svc.IsWindowsService()
		if err != nil || !underSCM {
			return true, errors.New("native service mode requires Windows SCM")
		}
		return true, svc.Run(serviceName, serviceHandler{})
	}
	return false, nil
}

// The lock remains a file after exit. Exclusive Windows share mode is held
// until all engines/store are closed; even a second port cannot reuse data.
func acquireDataDirectory(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	p, err := windows.UTF16PtrFromString(filepath.Join(dir, ".server.lock"))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, errors.New("data directory is unavailable or already owned by a running Connect API server")
	}
	return func() { _ = windows.CloseHandle(h) }, nil
}

func configDirectory() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), "CONF", "service"), nil
}

func rejectReparse(path string) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	attr, e := windows.GetFileAttributes(p)
	if e != nil {
		return e
	}
	if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("reparse point is forbidden for service configuration")
	}
	return nil
}

// DPAPI machine data can be decrypted on the same host; ACL is mandatory.
// Restrict the dedicated service folder to SYSTEM and Administrators, including
// inherited child ACLs. Installer must additionally protect the program folder.
func protectedConfigDirectory(dir string) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	if err := rejectReparse(parent); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	if err = windows.CreateDirectory(p, &sa); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	if err = rejectReparse(dir); err != nil {
		return err
	}
	if privateServiceDirectory(dir) {
		return nil
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, nil, dacl, nil)
}

func dpapi(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 || len(data) > 2*maxServiceConfig {
		return nil, errors.New("invalid service configuration size")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	out := windows.DataBlob{}
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_LOCAL_MACHINE|windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, errors.New("Windows could not protect or open the service configuration")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	if out.Size == 0 || out.Size > 2*maxServiceConfig {
		return nil, errors.New("invalid protected configuration size")
	}
	return bytes.Clone(unsafe.Slice(out.Data, out.Size)), nil
}

func writeServiceConfig(r io.Reader, patch bool) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("administrator elevation is required to configure the service")
	}
	dir, err := configDirectory()
	if err != nil {
		return err
	}
	if err = protectedConfigDirectory(dir); err != nil {
		return err
	}
	lockPath, err := windows.UTF16PtrFromString(filepath.Join(dir, ".config.lock"))
	if err != nil {
		return err
	}
	lock, err := windows.CreateFile(lockPath, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return errors.New("service configuration is busy")
	}
	defer windows.CloseHandle(lock)
	var cfg map[string]string
	if patch {
		fields, e := decodeServiceFields(r)
		if e != nil {
			return e
		}
		old, e := readServiceConfig()
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		cfg, err = mergeServiceConfig(old, fields)
		if err == nil && old == nil {
			exe, e := os.Executable()
			if e != nil {
				return e
			}
			if e = prepareServiceData(exe, cfg); e != nil {
				return e
			}
		}
	} else {
		cfg, err = decodeServiceConfig(r)
	}
	if err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	encrypted, err := dpapi(raw, true)
	clear(raw)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(encrypted); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// Temp file inherits the private directory DACL; atomic replace prevents
	// readers observing a partially written ciphertext. Secrets never in argv.
	dst := filepath.Join(dir, "config.dpapi")
	a, err := windows.UTF16PtrFromString(f.Name())
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func readServiceConfig() (map[string]string, error) {
	dir, err := configDirectory()
	if err != nil {
		return nil, err
	}
	// Only create ACL folder in write path; report missing configuration
	// without creating the directory on an informational query.
	if _, err = os.Stat(dir); err != nil {
		return nil, err
	}
	// Re-assert permissions before reading machine-scope DPAPI data.
	if err = protectedConfigDirectory(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "config.dpapi")
	if _, err = os.Stat(path); err != nil {
		return nil, err
	}
	if err = rejectReparse(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cipher, err := io.ReadAll(io.LimitReader(f, 2*maxServiceConfig+1))
	if err != nil {
		return nil, err
	}
	raw, err := dpapi(cipher, false)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	cfg, err := decodeServiceConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

func loadServiceConfig() error {
	cfg, err := readServiceConfig()
	if err != nil {
		return err
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	if managedInstall(exe) {
		if e = prepareServiceData(exe, cfg); e != nil {
			return e
		}
	}
	return applyServiceEnvironment(cfg)
}
func applyServiceEnvironment(cfg map[string]string) error {
	var err error
	// Unset inherited operator config keys; the encrypted file is authoritative.
	for k := range serviceKeys {
		if err = os.Unsetenv(k); err != nil {
			return err
		}
	}
	// Manager and media local paths are derived from the executable.
	for _, k := range []string{"MANAGER_DIR", "FFMPEG_PATH"} {
		if err = os.Unsetenv(k); err != nil {
			return err
		}
	}
	for k, v := range cfg {
		if err = os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}

type serviceHandler struct{}

func (serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, states chan<- svc.Status) (bool, uint32) {
	status := svc.Status{State: svc.StartPending, CheckPoint: 1, WaitHint: 30000}
	states <- status
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		if err := loadServiceConfig(); err != nil {
			done <- fmt.Errorf("service configuration unavailable: %w", err)
			return
		}
		done <- runServer(ctx, func() { ready <- struct{}{} })
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ready:
			if status.State == svc.StartPending {
				status = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
				states <- status
			}
		case err := <-done:
			if err != nil {
				return true, 1
			}
			return false, 0
		case <-tick.C:
			if status.State == svc.StartPending || status.State == svc.StopPending {
				status.CheckPoint++
				states <- status
			}
		case req, ok := <-requests:
			if !ok {
				cancel()
				<-done
				return false, 0
			}
			switch req.Cmd {
			case svc.Interrogate:
				states <- status
			case svc.Stop, svc.Shutdown:
				if status.State != svc.StopPending {
					status = svc.Status{State: svc.StopPending, CheckPoint: 1, WaitHint: 30000}
					states <- status
					cancel()
				}
			}
		}
	}
}
