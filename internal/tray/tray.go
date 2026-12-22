// Package tray is the notification-area launcher: one icon whose menu opens,
// signs in to, or quits any profile, adds profiles and holds a few settings.
// It reads profiles.json each time the menu opens, so profiles added by
// `setup` or `add` show up without a restart.
package tray

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/bluebasher/claude-windows-multiprofile/internal/claude"
	"github.com/bluebasher/claude-windows-multiprofile/internal/core"
	"github.com/bluebasher/claude-windows-multiprofile/internal/install"
	"github.com/bluebasher/claude-windows-multiprofile/internal/profiles"
	"github.com/bluebasher/claude-windows-multiprofile/internal/win"
)

const title = "Claude Profiles"

// ErrAlreadyRunning means another tray of this user session is running.
var ErrAlreadyRunning = errors.New("the tray is already running")

// Options for Run.
type Options struct {
	Version     string // this build's version, for the update check
	UpdatedFrom string // set by apply-update: the version this one replaced
}

type trayApp struct {
	env            core.Env
	opts           Options
	hwnd           windows.HWND
	icon           windows.Handle
	taskbarCreated uint32
	actions        map[uintptr]func()
	updates        updateState
}

var app *trayApp // the window procedure needs to reach it

// Run shows the tray icon and blocks until "Exit tray".
func Run(env core.Env, opts Options) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Same name the PowerShell tray used, so the two never run side by side.
	mutex, err := windows.CreateMutex(nil, false, u16(`Local\ClaudeProfilesTray`))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return ErrAlreadyRunning
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(mutex)

	win.EnableDPIAwareness()
	app = &trayApp{env: env, opts: opts}
	if err := registerClass("ClaudeProfilesTray", windows.NewCallback(wndProc)); err != nil {
		return err
	}
	app.hwnd = createWindow(0, "ClaudeProfilesTray", title, wsOverlapped, 0, 0, 0, 0, 0, 0)
	if app.hwnd == 0 {
		return errors.New("could not create the tray window")
	}
	r, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(u16("TaskbarCreated"))))
	app.taskbarCreated = uint32(r)

	app.icon = win.LoadIcon(env.IconPath())
	if app.icon == 0 {
		h, _, _ := procLoadIconW.Call(0, 32512) // IDI_APPLICATION
		app.icon = windows.Handle(h)
	}
	app.notify(nimAdd, title)
	defer app.notify(nimDelete, "")
	go app.labelWindows()
	go app.watchUpdates()
	if opts.UpdatedFrom != "" {
		app.balloon("Claude Profiles updated", fmt.Sprintf("Now running %s (was %s).", opts.Version, opts.UpdatedFrom))
	}

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return nil
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (a *trayApp) notify(op uint32, tip string) {
	nid := notifyIconData{hwnd: a.hwnd, id: 1, flags: nifMessage | nifIcon | nifTip,
		callbackMessage: wmTrayMessage, icon: a.icon}
	nid.size = uint32(unsafe.Sizeof(nid))
	copy(nid.tip[:len(nid.tip)-1], windows.StringToUTF16(tip))
	procShellNotifyIconW.Call(uintptr(op), uintptr(unsafe.Pointer(&nid)))
}

func wndProc(hwnd windows.HWND, message uint32, wParam, lParam uintptr) uintptr {
	switch {
	case message == wmTrayMessage && (lParam == wmLButtonUp || lParam == wmRButtonUp):
		app.showMenu()
		return 0
	case message == app.taskbarCreated && message != 0:
		app.notify(nimAdd, title) // Explorer restarted: put the icon back
		return 0
	case message == wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(message), wParam, lParam)
	return r
}

// labelInterval is how often the tray re-checks window titles: how long a new
// window, or one whose title Claude reset, shows plain "Claude".
const labelInterval = 2 * time.Second

// labelWindows keeps every running profile's window title prefixed "<name> · "
// (win.LabelWindows), so taskbar thumbnails and Alt+Tab tell them apart. It
// works for profiles opened any way (tray, shortcut, claude:// link, Start
// menu for the stock one) and in both taskbar modes. Runs until the tray exits.
func (a *trayApp) labelWindows() {
	for range time.Tick(labelInterval) {
		store, err := a.env.Load()
		if err != nil {
			continue
		}
		instances, _ := claude.Running(a.env.Paths)
		for _, in := range instances {
			for _, p := range store.Profiles {
				if profiles.SamePath(in.DataDir, p.DataDir) {
					win.LabelWindows(in.PID, p.Name)
					break
				}
			}
		}
	}
}

// --- menu ----------------------------------------------------------------

type menuBuilder struct {
	a    *trayApp
	next uintptr
}

func (b *menuBuilder) item(menu uintptr, text string, flags uint32, action func()) {
	id := uintptr(0)
	if action != nil {
		b.next++
		id = b.next
		b.a.actions[id] = action
	}
	procAppendMenuW.Call(menu, uintptr(mfString|flags), id, uintptr(unsafe.Pointer(u16(text))))
}

func (b *menuBuilder) separator(menu uintptr) { procAppendMenuW.Call(menu, mfSeparator, 0, 0) }

func (b *menuBuilder) submenu(menu uintptr, text string, flags uint32) uintptr {
	sub, _, _ := procCreatePopupMenu.Call()
	procAppendMenuW.Call(menu, uintptr(mfPopup|flags), sub, uintptr(unsafe.Pointer(u16(text))))
	return sub
}

func flagIf(cond bool, flag uint32) uint32 {
	if cond {
		return flag
	}
	return 0
}

func (a *trayApp) showMenu() {
	store, err := a.env.Load()
	if err != nil {
		win.Message(a.hwnd, title, "Could not read profiles.json:\n\n"+err.Error(), win.MBIconError)
		return
	}
	states := map[string]claude.State{}
	instances, _ := claude.Running(a.env.Paths)
	open, background := 0, 0
	for _, p := range store.Profiles {
		st := claude.StateFor(instances, p.DataDir)
		states[strings.ToLower(p.Name)] = st
		switch st {
		case claude.Open:
			open++
		case claude.Background:
			background++
		}
	}
	count := open + background
	tip := title
	switch {
	case open > 0 && background > 0:
		tip = fmt.Sprintf("%s - %d open, %d in background", title, open, background)
	case open > 0:
		tip = fmt.Sprintf("%s - %d open", title, open)
	case background > 0:
		tip = fmt.Sprintf("%s - %d in background", title, background)
	}
	a.notify(nimModify, tip)

	a.actions = map[uintptr]func(){}
	b := &menuBuilder{a: a}
	menu, _, _ := procCreatePopupMenu.Call()
	defer procDestroyMenu.Call(menu)

	b.item(menu, title, mfGrayed, nil)
	b.separator(menu)
	if len(store.Profiles) == 0 {
		b.item(menu, "(no profiles yet: Add profile...)", mfGrayed, nil)
	}
	for _, p := range store.Profiles {
		name, st := p.Name, states[strings.ToLower(p.Name)]
		label := name
		if p.IsDefault {
			label += "  (stock login)"
		}
		if st != claude.Stopped {
			label += "\t" + st.String()
		}
		b.item(menu, label, flagIf(st == claude.Open, mfChecked), func() { a.open(name) })
	}
	b.separator(menu)

	signIn := b.submenu(menu, "Sign in to", flagIf(len(store.Profiles) == 0, mfGrayed))
	folders := b.submenu(menu, "Open data folder", flagIf(len(store.Profiles) == 0, mfGrayed))
	quit := b.submenu(menu, "Quit", flagIf(count == 0, mfGrayed))
	for _, p := range store.Profiles {
		name, dir := p.Name, p.DataDir
		b.item(signIn, name, 0, func() { a.signIn(name) })
		b.item(folders, name, 0, func() { _ = win.Open(dir) })
		if states[strings.ToLower(name)] != claude.Stopped {
			b.item(quit, name+"...", 0, func() { a.quit(name) })
		}
	}
	b.item(menu, "Add profile...", 0, a.add)

	settings := b.submenu(menu, "Settings", 0)
	grouped := store.Taskbar == profiles.TaskbarGrouped
	b.item(settings, "One taskbar button per profile", flagIf(!grouped, mfChecked), func() { a.setTaskbar(profiles.TaskbarSeparate) })
	b.item(settings, "Group all profiles in one taskbar button", flagIf(grouped, mfChecked), func() { a.setTaskbar(profiles.TaskbarGrouped) })
	b.separator(settings)
	_, autostart := os.Stat(install.StartupShortcut())
	b.item(settings, "Start with Windows", flagIf(autostart == nil, mfChecked), func() { a.toggleAutostart(autostart == nil) })
	b.item(settings, "Edit profiles.json", 0, func() { _ = startDetached("notepad.exe", a.env.StorePath()) })
	b.item(settings, "Open install folder", 0, func() { _ = win.Open(a.env.BinDir) })
	b.separator(menu)
	a.updateItem(b, menu)
	b.item(menu, "Exit tray", 0, func() { procDestroyWindow.Call(uintptr(a.hwnd)) })

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// Required so the menu closes when the user clicks elsewhere.
	procSetForegroundWindow.Call(uintptr(a.hwnd))
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton,
		uintptr(pt.x), uintptr(pt.y), 0, uintptr(a.hwnd), 0)
	procPostMessageW.Call(uintptr(a.hwnd), wmNull, 0, 0)
	if action, ok := a.actions[cmd]; ok && cmd != 0 {
		action()
	}
}

// --- actions -------------------------------------------------------------

func (a *trayApp) fail(what string, err error) {
	if err != nil {
		win.Message(0, title, what+":\n\n"+err.Error(), win.MBIconWarning)
	}
}

// open and signIn run in the background: they wait a few seconds for the
// window to appear so it can get its own taskbar button.
func (a *trayApp) open(name string) {
	go func() { a.fail("Could not open "+name, a.env.Open(name, "")) }()
}

func (a *trayApp) signIn(name string) {
	if !core.RouterInstalled() {
		win.Message(a.hwnd, title, "The claude:// login router is not installed (setup --no-routing).\n\n"+
			"Use 'Sign in with code' in the window that opens, or close the other profiles while you sign in.", win.MBIconInfo)
	}
	go func() { a.fail("Could not sign in to "+name, a.env.SignIn(name)) }()
}

func (a *trayApp) quit(name string) {
	answer := win.Message(a.hwnd, title, fmt.Sprintf("Quit the '%s' profile?\n\n"+
		"Claude has no clean way to be told to quit from outside, so its processes are ended. "+
		"Claude Code sessions running in this window stop; you can continue them after reopening.", name),
		win.MBOKCancel|win.MBIconQuestion)
	if answer != win.IDOK {
		return
	}
	_, err := a.env.Quit(name)
	a.fail("Could not quit "+name, err)
}

func (a *trayApp) add() {
	name, ok := prompt(a.hwnd, title+" - Add profile",
		"Name for the new profile (letters, digits, - or _).\nIt gets its own login, data folder and Claude Code memory.")
	if !ok {
		return
	}
	p, err := a.env.Add(strings.TrimSpace(name), "", "")
	if err != nil {
		a.fail("Could not add the profile", err)
		return
	}
	answer := win.Message(a.hwnd, title, fmt.Sprintf("Profile '%s' created.\n\nData:   %s\nMemory: %s\n\nOpen it now to sign in?",
		p.Name, p.DataDir, p.ConfigDir), win.MBYesNo|win.MBIconQuestion)
	if answer == win.IDYes {
		a.signIn(p.Name)
	}
}

func (a *trayApp) setTaskbar(mode string) {
	store, err := a.env.Load()
	if err != nil {
		a.fail("Could not read profiles.json", err)
		return
	}
	store.Taskbar = mode
	if err := store.Save(a.env.StorePath()); err != nil {
		a.fail("Could not save profiles.json", err)
		return
	}
	win.Message(a.hwnd, title, "Applies to profiles opened from now on; quit and reopen a running profile to move it.", win.MBIconInfo)
}

func (a *trayApp) toggleAutostart(enabled bool) {
	a.fail("Could not change 'Start with Windows'", install.SetAutostart(a.env, !enabled))
}
