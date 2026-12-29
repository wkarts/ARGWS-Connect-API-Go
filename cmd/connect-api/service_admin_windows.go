//go:build windows

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// All administrative actions are tied to the executable's exact service
// image. Never take over a same-name service installed elsewhere.
func administrativeService(action string) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("administrator elevation is required")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	expected := syscall.EscapeArg(executable) + " --service"
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		if action == "remove" || action == "stop" {
			return nil
		}
		if action != "install" {
			return errors.New("service is not installed")
		}
		// The installer creates its dedicated program folder under Program
		// Files. Arbitrary portable paths can be user-writable, so never
		// elevate one of these as a machine-wide SYSTEM service.
		if !managedInstall(executable) {
			return errors.New("install the service in the dedicated Program Files folder; portable mode remains available elsewhere")
		}
		var e error
		if e = checkDirectoryAncestors(filepath.Dir(executable)); e != nil {
			return e
		}
		cfg, e := readServiceConfig()
		if e != nil {
			return errors.New("configure the service before installing it")
		}
		if e = prepareServiceData(executable, cfg); e != nil {
			return e
		}
		s, e = m.CreateService(serviceName, executable, mgr.Config{DisplayName: "Connect API Go", Description: "Connect API Go — WhatsApp e Manager", StartType: mgr.StartAutomatic, ErrorControl: mgr.ErrorNormal}, "--service")
		if e != nil {
			return e
		}
		return s.Close()
	}
	if err != nil {
		return err
	}
	defer s.Close()
	cfg, err := s.Config()
	if err != nil {
		return err
	}
	if !strings.EqualFold(cfg.BinaryPathName, expected) && !strings.EqualFold(cfg.BinaryPathName, "\""+executable+"\" --service") {
		return errors.New("a service with this name belongs to another installation")
	}
	switch action {
	case "check-running":
		state, e := s.Query()
		if e != nil {
			return e
		}
		if state.State != svc.Running {
			return errors.New("service is not running")
		}
		return nil
	case "install":
		return nil // Preserve operator startup settings on updates.
	case "start":
		if _, err = readServiceConfig(); err != nil {
			return errors.New("service configuration unavailable")
		}
		state, e := s.Query()
		if e != nil {
			return e
		}
		if state.State == svc.Running {
			return nil
		}
		if state.State != svc.StartPending {
			if e = s.Start(); e != nil {
				return e
			}
		}
		return waitServiceState(s, svc.Running)
	case "stop", "remove":
		state, e := s.Query()
		if e != nil {
			return e
		}
		if state.State != svc.Stopped {
			if state.State != svc.StopPending {
				if _, e = s.Control(svc.Stop); e != nil {
					return e
				}
			}
			if e = waitServiceState(s, svc.Stopped); e != nil {
				return e
			}
		}
		if action == "remove" {
			return s.Delete()
		}
		return nil
	default:
		return errors.New("unsupported service administrative action")
	}
}

func managedInstall(exe string) bool {
	base := os.Getenv("ProgramFiles")
	return base != "" && strings.EqualFold(filepath.Clean(filepath.Dir(exe)), filepath.Join(base, "Connect API Go"))
}

func waitServiceState(s *mgr.Service, want svc.State) error {
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		status, err := s.Query()
		if err != nil {
			return err
		}
		if status.State == want {
			return nil
		}
		if want == svc.Running && status.State == svc.Stopped {
			return errors.New("service stopped before becoming ready")
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("service operation timed out; no process was forcibly terminated")
}

// Inspect every existing ancestor, including the chosen directory. Never
// follow junctions/mount points in privileged directory setup.
func checkDirectoryAncestors(dir string) error {
	for {
		if err := rejectReparse(dir); err != nil {
			return err
		}
		next := filepath.Dir(dir)
		if next == dir {
			return nil
		}
		dir = next
	}
}

func prepareServiceData(exe string, cfg map[string]string) error {
	dir := cfg["DATA_DIR"]
	if dir == "" {
		dir = filepath.Join(filepath.Dir(exe), "data")
	}
	dir = filepath.Clean(dir)
	volume := filepath.VolumeName(dir)
	if len(volume) != 2 || volume[1] != ':' || dir == volume+string(os.PathSeparator) {
		return errors.New("select a dedicated local data directory")
	}
	root, _ := windows.UTF16PtrFromString(volume + "\\")
	if windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return errors.New("data directory must be on a fixed local drive")
	}
	parent := filepath.Dir(dir)
	if err := checkDirectoryAncestors(parent); err != nil {
		return errors.New("data directory parent must exist and cannot be a reparse point")
	}
	if !strings.EqualFold(parent, filepath.Dir(exe)) {
		// External dedicated folders can be located directly under a local
		// drive, or under a hierarchy already restricted to administrators.
		// Never change ACLs of a parent shared with unrelated applications.
		for p := parent; filepath.Dir(p) != p; p = filepath.Dir(p) {
			if !privateServiceDirectory(p) {
				return errors.New("external data directory parent must be administrator-private; choose a dedicated folder directly under a local drive")
			}
		}
		if !safeVolumeRoot(volume + string(os.PathSeparator)) {
			return errors.New("volume root permits unprivileged modification of other directories")
		}
	}
	// Never change ACLs of a nonempty unrelated directory. A prior
	// install retains its protected marker and config through uninstall.
	marker := filepath.Join(dir, ".connect-api-go-owner")
	expected := strings.ToLower(filepath.Clean(exe))
	if entries, err := os.ReadDir(dir); err == nil {
		if err = checkDirectoryAncestors(dir); err != nil {
			return err
		}
		if len(entries) != 0 {
			if !privateServiceDirectory(dir) {
				return errors.New("existing data directory does not have the private installation permissions")
			}
			var e error
			if e = rejectReparse(marker); e != nil {
				return errors.New("existing data directory is not owned by this installation")
			}
			f, e := os.Open(marker)
			if e != nil {
				return e
			}
			defer f.Close()
			raw, e := io.ReadAll(io.LimitReader(f, 32768))
			if e != nil || string(raw) != expected {
				return errors.New("existing data directory is not owned by this installation")
			}
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := protectedConfigDirectory(dir); err != nil {
		return err
	}
	f, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.WriteString(expected); err != nil {
		return err
	}
	return f.Sync()
}

// Compare the effective expected ACEs, not localized or reordered SDDL text.
func privateServiceDirectory(dir string) bool {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	expected, err := windows.SecurityDescriptorFromString("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	wantedOwner, _, e := expected.Owner()
	if err != nil || e != nil || owner == nil || !owner.Equals(wantedOwner) {
		return false
	}
	flags, _, err := sd.Control()
	if err != nil || flags&windows.SE_DACL_PROTECTED == 0 {
		return false
	}
	actual, _, err := sd.DACL()
	want, _, e := expected.DACL()
	if err != nil || e != nil || actual == nil || want == nil || actual.AceCount != want.AceCount {
		return false
	}
	for idx := uint32(0); idx < uint32(want.AceCount); idx++ {
		var target *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(want, idx, &target) != nil {
			return false
		}
		found := false
		for i := uint32(0); i < uint32(actual.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if windows.GetAce(actual, i, &ace) != nil {
				return false
			}
			if ace.Header.AceType == target.Header.AceType && ace.Header.AceFlags == target.Header.AceFlags && ace.Mask == target.Mask &&
				(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals((*windows.SID)(unsafe.Pointer(&target.SidStart))) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// A data folder at a drive root is safe only if untrusted principals cannot
// delete other directories or rewrite the volume-root security descriptor.
// Standard read/list and create-child rights are not treated as deletion.
func safeVolumeRoot(root string) bool {
	sd, err := windows.GetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return false
	}
	admin, _ := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	system, _ := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	trusted, _ := windows.StringToSid("S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464")
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil {
			return false
		}
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return false
		}
		if ace.Mask&(0x40|0x40000|0x80000|0x10000000) != 0 {
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if (admin == nil || !sid.Equals(admin)) && (system == nil || !sid.Equals(system)) && (trusted == nil || !sid.Equals(trusted)) {
				return false
			}
		}
	}
	return true
}
