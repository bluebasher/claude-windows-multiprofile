package tray

import (
	"os/exec"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// prompt shows a small modal "enter a name" window and returns the text.
// Win32 has no ready-made input box, so this builds one: a label, an edit
// box and OK/Cancel, run in its own message loop. IsDialogMessage gives it
// dialog keyboard handling (Tab, Enter = OK, Esc = Cancel).
func prompt(owner windows.HWND, caption, label string) (string, bool) {
	p := &promptState{}
	activePrompt = p
	defer func() { activePrompt = nil }()

	if !promptClassRegistered {
		if registerClass("ClaudeProfilesPrompt", windows.NewCallback(promptProc)) != nil {
			return "", false
		}
		promptClassRegistered = true
	}

	dpi := systemDPI()
	s := func(v int32) int32 { return v * dpi / 96 }
	width, height := s(380), s(170)
	sw, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	sh, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN

	hwnd := createWindow(wsExDlgModal|wsExTopmost, "ClaudeProfilesPrompt", caption,
		wsOverlapped|wsCaption|wsSysMenu, (int32(sw)-width)/2, (int32(sh)-height)/2, width, height, owner, 0)
	if hwnd == 0 {
		return "", false
	}
	p.hwnd = hwnd

	font, _, _ := procCreateFontW.Call(uintptr(-s(12)), 0, 0, 0, 400, 0, 0, 0, 1 /* DEFAULT_CHARSET */, 0, 0,
		5 /* CLEARTYPE_QUALITY */, 0, uintptr(unsafe.Pointer(u16("Segoe UI"))))
	defer procDeleteObject.Call(font)

	lines := strings.Count(label, "\n") + 1
	children := []windows.HWND{
		createWindow(0, "STATIC", label, wsChild|wsVisible, s(12), s(10), s(340), s(17)*int32(lines), hwnd, 0),
	}
	p.edit = createWindow(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esAutoHScroll,
		s(12), s(14)+s(17)*int32(lines), s(340), s(24), hwnd, 100)
	children = append(children, p.edit,
		createWindow(0, "BUTTON", "OK", wsChild|wsVisible|wsTabStop|bsDefPushButton, s(186), s(92), s(80), s(26), hwnd, idOK),
		createWindow(0, "BUTTON", "Cancel", wsChild|wsVisible|wsTabStop, s(272), s(92), s(80), s(26), hwnd, idCancel))
	for _, c := range children {
		procSendMessageW.Call(uintptr(c), wmSetFont, font, 1)
	}

	procShowWindow.Call(uintptr(hwnd), swShow)
	procSetForegroundWindow.Call(uintptr(hwnd))
	procSetFocus.Call(uintptr(p.edit))

	var m msg
	for !p.done {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			// WM_QUIT belongs to the outer loop: hand it back.
			procPostQuitMessage.Call(m.wParam)
			break
		}
		if handled, _, _ := procIsDialogMessageW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&m))); handled == 0 {
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	procDestroyWindow.Call(uintptr(hwnd))
	return p.text, p.ok
}

type promptState struct {
	hwnd, edit windows.HWND
	text       string
	ok, done   bool
}

var (
	activePrompt          *promptState
	promptClassRegistered bool
)

func promptProc(hwnd windows.HWND, message uint32, wParam, lParam uintptr) uintptr {
	p := activePrompt
	if p != nil && hwnd == p.hwnd {
		switch message {
		case wmCommand:
			switch wParam & 0xFFFF {
			case idOK:
				p.text, p.ok, p.done = windowText(p.edit), true, true
				return 0
			case idCancel:
				p.done = true
				return 0
			}
		case wmClose:
			p.done = true
			return 0
		}
	}
	r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(message), wParam, lParam)
	return r
}

func startDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
