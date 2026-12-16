package win

import (
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The taskbar groups windows by AppUserModelID, not by process. Every Claude
// profile runs the same packaged Claude.exe, so without an explicit id per
// window all profiles collapse into one button. These helpers write the id
// (plus relaunch metadata, so a pinned button reopens the right profile) onto
// a running window, and onto .lnk files.

var procSHGetPropertyStoreForWindow = shell32.NewProc("SHGetPropertyStoreForWindow")

// WindowIdentity is what gets stamped onto a window.
type WindowIdentity struct {
	AppID           string // e.g. Claude.Profile.Dev
	RelaunchCommand string // what a pinned button runs
	DisplayName     string // label of a pinned button
	IconResource    string // "<path>,<index>"
}

func setWindowIdentity(hwnd windows.HWND, id WindowIdentity) error {
	var ps *iface
	hr, _, _ := procSHGetPropertyStoreForWindow.Call(uintptr(hwnd),
		uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&ps)))
	if err := hrErr("SHGetPropertyStoreForWindow", hr); err != nil {
		return err
	}
	defer ps.release()
	if err := storeSetString(ps, pidAppID, id.AppID); err != nil {
		return err
	}
	// The relaunch properties are best effort: the id alone already splits
	// the taskbar button.
	if id.RelaunchCommand != "" {
		_ = storeSetString(ps, pidRelaunchCommand, id.RelaunchCommand)
	}
	if id.DisplayName != "" {
		_ = storeSetString(ps, pidRelaunchDisplay, id.DisplayName)
	}
	if id.IconResource != "" {
		_ = storeSetString(ps, pidRelaunchIcon, id.IconResource)
	}
	return storeCommit(ps)
}

// windowAppID reads a window's explicit AppUserModelID ("" when it has none).
func windowAppID(hwnd windows.HWND) string {
	var ps *iface
	hr, _, _ := procSHGetPropertyStoreForWindow.Call(uintptr(hwnd),
		uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&ps)))
	if int32(hr) < 0 || ps == nil {
		return ""
	}
	defer ps.release()
	return storeGetString(ps, pidAppID)
}

// --- window enumeration ------------------------------------------------------

var (
	procGetWindowTextW = user32.NewProc("GetWindowTextW")

	enumMu     sync.Mutex
	enumResult []windows.HWND
	enumPID    uint32
	enumCB     = windows.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err == nil && pid == enumPID {
			enumResult = append(enumResult, hwnd)
		}
		return 1
	})
)

// topLevelWindows returns every top-level window owned by pid.
func topLevelWindows(pid uint32) []windows.HWND {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumResult, enumPID = nil, pid
	_ = windows.EnumWindows(enumCB, nil)
	return enumResult
}

func windowText(hwnd windows.HWND) string {
	buf := make([]uint16, 512)
	n, _, _ := procGetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func className(hwnd windows.HWND) string {
	buf := make([]uint16, 256)
	n, _ := windows.GetClassName(hwnd, &buf[0], int32(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

// isClaudeWindow keeps Chromium's real top-level windows (class
// Chrome_WidgetWin_*, title "Claude" or one LabelWindows gave it) and skips
// the hidden IME/DDE helper windows Electron creates with the same class.
func isClaudeWindow(hwnd windows.HWND) bool {
	return strings.HasPrefix(className(hwnd), "Chrome_WidgetWin_") && isClaudeTitle(windowText(hwnd))
}

// --- window titles -----------------------------------------------------------

const titleSuffix = " · Claude"

// ProfileTitle is the title LabelWindows gives a profile's window. The name
// comes first: taskbar thumbnails and Alt+Tab cut long titles off at the end.
func ProfileTitle(name string) string { return name + titleSuffix }

func isClaudeTitle(t string) bool { return t == "Claude" || strings.HasSuffix(t, titleSuffix) }

var procSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")

const (
	wmSetText        = 0x000C
	smtoAbortIfHung  = 0x0002
	setTextTimeoutMS = 1000
)

// LabelWindows titles pid's Claude windows with title, so the taskbar
// thumbnails, Alt+Tab and the window's own title tell the profiles apart (all
// of them are titled "Claude" otherwise). Only windows whose title differs are
// touched; call it again to undo Claude resetting the title. Best effort.
func LabelWindows(pid uint32, title string) {
	t, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	for _, hwnd := range topLevelWindows(pid) {
		if !isClaudeWindow(hwnd) || windowText(hwnd) == title {
			continue
		}
		// WM_SETTEXT (what SetWindowText sends to another process's window)
		// with a timeout, so a hung Claude can't hang the caller.
		var result uintptr
		procSendMessageTimeoutW.Call(uintptr(hwnd), wmSetText, 0, uintptr(unsafe.Pointer(t)),
			smtoAbortIfHung, setTextTimeoutMS, uintptr(unsafe.Pointer(&result)))
	}
}

// HasVisibleWindow reports whether pid shows a Claude window. Closing Claude's
// window only hides it (Claude keeps running behind its own notification-area
// icon), so a live process alone doesn't mean the window is open. A minimized
// window still counts as visible: it has a taskbar button.
func HasVisibleWindow(pid uint32) bool {
	for _, hwnd := range topLevelWindows(pid) {
		if isClaudeWindow(hwnd) && windows.IsWindowVisible(hwnd) {
			return true
		}
	}
	return false
}

// StampWindows waits for pid's Claude windows to appear and stamps each one
// with id. Electron creates (and sometimes recreates) its window
// asynchronously, so this polls until timeout or until pid exits. Idempotent;
// returns how many windows were stamped. Must not be relied on: stamping is
// cosmetic and never a reason to fail a launch.
func StampWindows(pid uint32, id WindowIdentity, timeout time.Duration) int {
	stamped := map[windows.HWND]bool{}
	_ = WithCOM(func() error {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) && ProcessAlive(pid) {
			for _, hwnd := range topLevelWindows(pid) {
				if stamped[hwnd] || !isClaudeWindow(hwnd) {
					continue
				}
				if windowAppID(hwnd) == id.AppID || setWindowIdentity(hwnd, id) == nil {
					stamped[hwnd] = true
					// Electron sometimes swaps its first window for another
					// shortly after start; keep watching a little longer only.
					if late := time.Now().Add(5 * time.Second); late.Before(deadline) {
						deadline = late
					}
				}
			}
			time.Sleep(500 * time.Millisecond)
		}
		return nil
	})
	return len(stamped)
}

// ProcessAlive reports whether pid is still running.
func ProcessAlive(pid uint32) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	ev, err := windows.WaitForSingleObject(h, 0)
	return err == nil && ev == uint32(windows.WAIT_TIMEOUT)
}
