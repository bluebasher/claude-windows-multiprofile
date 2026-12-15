package win

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Shortcut describes a .lnk file.
type Shortcut struct {
	Target      string
	Arguments   string
	WorkingDir  string
	Description string
	IconPath    string // optional
	IconIndex   int
	AppID       string // optional AppUserModelID written into the .lnk
}

// IShellLinkW vtable indices.
const (
	slGetPath         = 3
	slSetDescription  = 7
	slSetWorkingDir   = 9
	slGetArguments    = 10
	slSetArguments    = 11
	slSetIconLocation = 17
	slSetPath         = 20
)

// IPersistFile vtable indices.
const (
	pfLoad = 5
	pfSave = 6
)

// u16 converts s for a Win32/COM call. Strings never contain NUL here; a
// malformed one becomes empty rather than failing the whole shortcut.
func u16(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString("")
	}
	return p
}

// WriteShortcut creates or overwrites the .lnk at path.
func WriteShortcut(path string, sc Shortcut) error {
	return WithCOM(func() error {
		link, err := coCreate(&clsidShellLink, &iidIShellLinkW)
		if err != nil {
			return err
		}
		defer link.release()

		for _, step := range []struct {
			op    string
			index int
			value *uint16
		}{
			{"SetPath", slSetPath, u16(sc.Target)},
			{"SetArguments", slSetArguments, u16(sc.Arguments)},
			{"SetWorkingDirectory", slSetWorkingDir, u16(sc.WorkingDir)},
			{"SetDescription", slSetDescription, u16(sc.Description)},
		} {
			if err := hrErr("IShellLink."+step.op, link.call(step.index, uintptr(unsafe.Pointer(step.value)))); err != nil {
				return err
			}
		}
		if sc.IconPath != "" {
			icon := u16(sc.IconPath)
			if err := hrErr("IShellLink.SetIconLocation", link.call(slSetIconLocation, uintptr(unsafe.Pointer(icon)), uintptr(sc.IconIndex))); err != nil {
				return err
			}
		}
		if sc.AppID != "" {
			ps, err := link.query(&iidIPropertyStore)
			if err != nil {
				return err
			}
			err = storeSetString(ps, pidAppID, sc.AppID)
			if err == nil {
				err = storeCommit(ps)
			}
			ps.release()
			if err != nil {
				return err
			}
		}

		pf, err := link.query(&iidIPersistFile)
		if err != nil {
			return err
		}
		defer pf.release()
		file := u16(path)
		return hrErr("IPersistFile.Save", pf.call(pfSave, uintptr(unsafe.Pointer(file)), 1))
	})
}

// ReadShortcut returns a .lnk's target path, arguments and AppUserModelID.
func ReadShortcut(path string) (target, args, appID string, err error) {
	err = WithCOM(func() error {
		link, err := coCreate(&clsidShellLink, &iidIShellLinkW)
		if err != nil {
			return err
		}
		defer link.release()
		pf, err := link.query(&iidIPersistFile)
		if err != nil {
			return err
		}
		defer pf.release()
		file := u16(path)
		if err := hrErr("IPersistFile.Load", pf.call(pfLoad, uintptr(unsafe.Pointer(file)), 0 /* STGM_READ */)); err != nil {
			return err
		}

		buf := make([]uint16, 32768)
		if link.call(slGetPath, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0x4 /* SLGP_RAWPATH */) == 0 {
			target = windows.UTF16ToString(buf)
		}
		buf = make([]uint16, 32768)
		if link.call(slGetArguments, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))) == 0 {
			args = windows.UTF16ToString(buf)
		}
		if ps, err := link.query(&iidIPropertyStore); err == nil {
			appID = storeGetString(ps, pidAppID)
			ps.release()
		}
		return nil
	})
	return target, args, appID, err
}
