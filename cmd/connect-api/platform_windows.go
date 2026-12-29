//go:build windows

package main

import (
	"bytes"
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
		return true, writeServiceConfig(os.Stdin)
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
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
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
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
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

func writeServiceConfig(r io.Reader) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("administrator elevation is required to configure the service")
	}
	cfg, err := decodeServiceConfig(r)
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
	dir, err := configDirectory()
	if err != nil {
		return err
	}
	if err = protectedConfigDirectory(dir); err != nil {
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

func loadServiceConfig() error {
	dir, err := configDirectory()
	if err != nil {
		return err
	}
	// Re-assert permissions before reading machine-scope DPAPI data.
	if err = protectedConfigDirectory(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, "config.dpapi")
	if err = rejectReparse(path); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	cipher, err := io.ReadAll(io.LimitReader(f, 2*maxServiceConfig+1))
	if err != nil {
		return err
	}
	raw, err := dpapi(cipher, false)
	if err != nil {
		return err
	}
	defer clear(raw)
	cfg, err := decodeServiceConfig(bytes.NewReader(raw))
	if err != nil {
		return err
	}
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
