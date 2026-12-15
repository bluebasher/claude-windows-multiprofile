package win

import (
	"golang.org/x/sys/windows"
)

// MessageBox flags and results.
const (
	MBOK           = 0x0
	MBOKCancel     = 0x1
	MBYesNo        = 0x4
	MBIconError    = 0x10
	MBIconQuestion = 0x20
	MBIconWarning  = 0x30
	MBIconInfo     = 0x40

	IDOK  = 1
	IDYes = 6
)

// Message shows a message box and returns the button pressed.
func Message(owner windows.HWND, title, text string, flags uint32) int {
	r, _ := windows.MessageBox(owner, u16(text), u16(title), flags|0x10000 /* MB_SETFOREGROUND */)
	return int(r)
}

// Open hands target (a folder, file or URL) to the shell.
func Open(target string) error {
	return windows.ShellExecute(0, u16("open"), u16(target), nil, nil, windows.SW_SHOWNORMAL)
}

var (
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
)

// EnableDPIAwareness makes menus, dialogs and message boxes render crisply on
// scaled displays. Best effort.
func EnableDPIAwareness() {
	if procSetProcessDpiAwarenessContext.Find() == nil {
		// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
		if r, _, _ := procSetProcessDpiAwarenessContext.Call(^uintptr(3)); r != 0 {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		procSetProcessDPIAware.Call()
	}
}
