// Package install is `setup` and `uninstall`: copy the exes to the install
// folder, keep profiles.json up to date, register the tray and the claude://
// router, and move an older PowerShell-based install over.
package install

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"github.com/bluebasher/claude-windows-multiprofile/internal/claude"
	"github.com/bluebasher/claude-windows-multiprofile/internal/core"
	"github.com/bluebasher/claude-windows-multiprofile/internal/profiles"
	"github.com/bluebasher/claude-windows-multiprofile/internal/router"
	"github.com/bluebasher/claude-windows-multiprofile/internal/win"
)

// Options for Setup.
type Options struct {
	InstallDir             string // default %USERPROFILE%\ClaudeProfiles
	Merge                  profiles.MergeOptions
	NoRouting              bool
	NoTray                 bool
	NoAutostart            bool
	DesktopShortcuts       bool
	RemoveDesktopShortcuts bool
	TrayArgs               []string // arguments for the tray Setup starts
}

// Report is what Setup did, line by line, plus anything the user must do.
type Report struct {
	Lines  []string
	Manual []string
}

func (r *Report) add(format string, a ...any) { r.Lines = append(r.Lines, fmt.Sprintf(format, a...)) }

// Files the PowerShell version installed into bin\; removed on setup.
var legacyFiles = []string{
	"Launch-Claude.ps1", "launch.vbs", "AppId.ps1", "ProfileStore.ps1",
	"ClaudeTray.ps1", "tray.vbs", "ClaudeOpenShim.ps1", "Arm-ClaudeLogin.ps1",
}

// Setup installs or refreshes. Re-running it is always safe.
func Setup(o Options) (*Report, error) {
	r := &Report{}
	if o.InstallDir == "" {
		o.InstallDir = core.DefaultInstallDir()
	}
	env := core.Env{BinDir: filepath.Join(o.InstallDir, "bin"), Paths: core.UserPaths()}
	if err := os.MkdirAll(env.BinDir, 0o755); err != nil {
		return r, err
	}

	app, err := claude.Find()
	if err != nil {
		return r, err
	}
	r.add("Found Claude %s at %s", app.Version, filepath.Dir(filepath.Dir(app.Exe)))

	// Stop our tray (and the old PowerShell one) so the exes can be replaced.
	if n := StopTray(env.BinDir); n > 0 {
		r.add("Stopped %d running tray launcher(s)", n)
	}

	if err := copyExes(env.BinDir, r); err != nil {
		return r, err
	}
	if err := win.ExtractIconToICO(app.Exe, env.IconPath(), 256); err != nil {
		r.add("WARNING: could not extract the Claude icon (%v); icons fall back to the app exe", err)
	} else {
		r.add("Icon copied to %s", env.IconPath())
	}

	// --- profiles ---------------------------------------------------------
	store, err := env.Load()
	if err != nil {
		return r, err
	}
	notes, err := store.Merge(env.Paths, o.Merge)
	if err != nil {
		return r, err
	}
	for _, n := range notes {
		r.add("  %s", n)
	}
	for _, p := range store.Profiles {
		for _, dir := range []string{p.DataDir, p.ConfigDir} {
			if dir != "" {
				_ = os.MkdirAll(dir, 0o755)
			}
		}
	}
	if err := store.Save(env.StorePath()); err != nil {
		return r, err
	}
	r.add("Wrote %s (%d profiles)", env.StorePath(), len(store.Profiles))

	// --- older installs ---------------------------------------------------
	migrateShortcuts(env, store, r)
	for _, f := range legacyFiles {
		if err := os.Remove(filepath.Join(env.BinDir, f)); err == nil {
			r.add("Removed old script %s", f)
		}
	}

	// --- desktop shortcuts ------------------------------------------------
	desktop, _ := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	for _, p := range store.Profiles {
		lnk := filepath.Join(desktop, "Claude ("+p.Name+").lnk")
		switch {
		case o.DesktopShortcuts:
			if err := win.WriteShortcut(lnk, profileShortcut(env, p)); err != nil {
				r.add("WARNING: %s: %v", lnk, err)
			} else {
				r.add("Desktop shortcut: %s", lnk)
			}
		case o.RemoveDesktopShortcuts:
			for _, l := range []string{lnk, filepath.Join(desktop, "Claude ("+p.Name+") - Sign in.lnk")} {
				if os.Remove(l) == nil {
					r.add("Removed desktop shortcut %s", l)
				}
			}
		}
	}

	// --- claude:// router -------------------------------------------------
	if !o.NoRouting {
		if err := router.Register(env.GUIExe()); err != nil {
			return r, err
		}
		r.add("Registered the claude:// login router")
		if router.ReadStatus().UserChoice != router.ProgID {
			r.Manual = append(r.Manual,
				"Activate the claude:// login router (Windows only lets you do this by hand):",
				"  Settings > Apps > Default apps > 'Choose defaults by link type' > search 'claude'",
				"  > pick 'claude-profilesw' (reopen Settings if it isn't listed).",
				"  Check it any time with: claude-profiles doctor")
		}
	}

	// --- tray -------------------------------------------------------------
	if !o.NoTray {
		start := StartMenuShortcut()
		if err := win.WriteShortcut(start, trayShortcut(env)); err != nil {
			r.add("WARNING: %s: %v", start, err)
		} else {
			r.add("Start menu: %s", start)
		}
		if o.NoAutostart {
			_ = os.Remove(StartupShortcut())
		} else if err := win.WriteShortcut(StartupShortcut(), trayShortcut(env)); err == nil {
			r.add("Starts with Windows: %s", StartupShortcut())
		}
		if err := startDetached(env.GUIExe(), o.TrayArgs...); err != nil {
			r.add("WARNING: could not start the tray: %v", err)
		} else {
			r.add("Tray launcher started (look for the Claude icon in the notification area, maybe under '^')")
		}
	}
	return r, nil
}

// ApplyUpdate installs the running (newly downloaded) exe over the install in
// installDir. It is `setup` with the choices the install already has: the
// claude:// router stays registered only if it was, autostart stays as it is,
// and every profile is kept. waitPID is the tray that started the update; it
// exits by itself and is waited for so its exe can be replaced.
func ApplyUpdate(installDir, from string, waitPID uint32) (*Report, error) {
	if installDir == "" {
		installDir = core.DefaultInstallDir()
	}
	if waitPID != 0 && !win.WaitExit(waitPID, 15*time.Second) {
		win.Terminate([]uint32{waitPID})
		win.WaitExit(waitPID, 5*time.Second)
	}
	// Keep the router and autostart only where they point at this install, so
	// updating a second (test) install never takes them from the real one.
	binDir := filepath.Join(installDir, "bin")
	ours := func(s string) bool { return strings.Contains(strings.ToLower(s), strings.ToLower(binDir+`\`)) }
	owns := func(lnk string) bool {
		target, _, _, err := win.ReadShortcut(lnk)
		return err == nil && ours(target)
	}
	trayArgs := []string{"tray", "--updated-from", from}
	o := Options{
		InstallDir: installDir,
		NoRouting:  !ours(router.ReadStatus().ProgIDCommand),
		// Setup rewrites the Start menu shortcut and adds or deletes the
		// Startup one; leave both alone unless they are this install's.
		NoTray:      !owns(StartMenuShortcut()),
		NoAutostart: !owns(StartupShortcut()),
		TrayArgs:    trayArgs,
	}
	r, err := Setup(o)
	gui := filepath.Join(binDir, core.GUIExe)
	switch {
	case err != nil:
		// The old tray is gone: bring back whichever version is installed.
		_ = startDetached(gui)
	case o.NoTray:
		_ = startDetached(gui, trayArgs...)
	}
	return r, err
}

// copyExes copies both builds from the running exe's folder into binDir.
// A running exe cannot be overwritten but can be renamed, so an old copy is
// moved aside first; leftovers are cleaned up on the next run.
func copyExes(binDir string, r *Report) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	srcDir := filepath.Dir(self)
	old, _ := filepath.Glob(filepath.Join(binDir, "*.exe.old"))
	for _, f := range old {
		_ = os.Remove(f)
	}
	if profiles.SamePath(srcDir, binDir) {
		return nil // running the installed copy: nothing to copy
	}
	copied := 0
	for _, name := range []string{core.GUIExe, core.ConsoleExe} {
		src := filepath.Join(srcDir, name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		dst := filepath.Join(binDir, name)
		if _, err := os.Stat(dst); err == nil {
			if err := os.Remove(dst); err != nil {
				if err := os.Rename(dst, dst+".old"); err != nil {
					return fmt.Errorf("cannot replace %s: %w", dst, err)
				}
			}
		}
		if err := copyFile(src, dst); err != nil {
			return err
		}
		copied++
	}
	if copied == 0 {
		return fmt.Errorf("%s not found next to %s", core.GUIExe, self)
	}
	r.add("Installed to %s", binDir)
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func startDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// StartMenuShortcut / StartupShortcut are the tray's shortcuts.
func StartMenuShortcut() string {
	return filepath.Join(knownFolder(windows.FOLDERID_Programs), "Claude Profiles.lnk")
}
func StartupShortcut() string {
	return filepath.Join(knownFolder(windows.FOLDERID_Startup), "Claude Profiles.lnk")
}

// SetAutostart adds or removes the Startup-folder shortcut of the tray.
func SetAutostart(env core.Env, on bool) error {
	if !on {
		if err := os.Remove(StartupShortcut()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return win.WriteShortcut(StartupShortcut(), trayShortcut(env))
}

func knownFolder(id *windows.KNOWNFOLDERID) string {
	p, _ := windows.KnownFolderPath(id, 0)
	return p
}

func trayShortcut(env core.Env) win.Shortcut {
	return win.Shortcut{
		Target: env.GUIExe(), WorkingDir: env.BinDir, IconPath: env.IconPath(),
		Description: "Claude Profiles: open any Claude Desktop profile from the system tray",
	}
}

func profileShortcut(env core.Env, p profiles.Profile) win.Shortcut {
	return win.Shortcut{
		Target: env.GUIExe(), Arguments: fmt.Sprintf(`launch "%s"`, p.Name), WorkingDir: env.BinDir,
		IconPath: env.IconPath(), Description: "Claude Desktop - " + p.Name + " profile",
		// Same id the window gets, so a pinned shortcut and its running window
		// share one taskbar button.
		AppID: profiles.AppID(p.Name),
	}
}

// migrateShortcuts repoints shortcuts made by the PowerShell version (wscript
// launch.vbs / tray.vbs, powershell Arm-ClaudeLogin.ps1) at the new exe, so
// desktop icons and taskbar pins keep working after the scripts are removed.
func migrateShortcuts(env core.Env, store *profiles.Store, r *Report) {
	folders := []string{
		knownFolder(windows.FOLDERID_Desktop),
		knownFolder(windows.FOLDERID_Programs),
		knownFolder(windows.FOLDERID_Startup),
		filepath.Join(env.Paths.AppData, `Microsoft\Internet Explorer\Quick Launch\User Pinned\TaskBar`),
	}
	bin := strings.ToLower(env.BinDir)
	for _, folder := range folders {
		links, _ := filepath.Glob(filepath.Join(folder, "*.lnk"))
		for _, lnk := range links {
			_, args, _, err := win.ReadShortcut(lnk)
			if err != nil || !strings.Contains(strings.ToLower(args), bin) {
				continue
			}
			argv := claude.SplitCommandLine(args)
			var sc *win.Shortcut
			switch lower := strings.ToLower(args); {
			case strings.Contains(lower, "launch.vbs") && len(argv) >= 4:
				// wscript launch.vbs <dataDir> <configDir> <name>
				if p, ok := store.Find(argv[3]); ok {
					s := profileShortcut(env, *p)
					sc = &s
				} else if p, ok := store.FindByDataDir(argv[1]); ok {
					s := profileShortcut(env, *p)
					sc = &s
				}
			case strings.Contains(lower, "tray.vbs"):
				s := trayShortcut(env)
				sc = &s
			case strings.Contains(lower, "arm-claudelogin.ps1"):
				for i, a := range argv {
					if strings.EqualFold(a, "-Profile") && i+1 < len(argv) {
						if p, ok := store.Find(argv[i+1]); ok {
							s := profileShortcut(env, *p)
							s.Arguments = fmt.Sprintf(`sign-in "%s"`, p.Name)
							s.AppID = ""
							sc = &s
						}
					}
				}
			}
			if sc == nil {
				continue
			}
			if err := win.WriteShortcut(lnk, *sc); err != nil {
				r.add("WARNING: could not update %s: %v", lnk, err)
			} else {
				r.add("Updated old shortcut %s", lnk)
			}
		}
	}
}

// StopTray ends running tray launchers of this install (and the PowerShell
// tray it replaced). Claude itself is untouched.
func StopTray(binDir string) int {
	self := uint32(os.Getpid())
	procs, err := win.Processes(func(name string) bool {
		n := strings.ToLower(name)
		return n == strings.ToLower(core.GUIExe) || n == "powershell.exe" || n == "pwsh.exe"
	})
	if err != nil {
		return 0
	}
	var pids []uint32
	for _, p := range procs {
		if p.PID == self || p.CommandLine == "" {
			continue
		}
		argv := claude.SplitCommandLine(p.CommandLine)
		switch strings.ToLower(p.Name) {
		case strings.ToLower(core.GUIExe):
			// Only the tray of this install (no arguments, or "tray").
			if profiles.SamePath(filepath.Dir(p.ExePath), binDir) &&
				(len(argv) <= 1 || strings.EqualFold(argv[1], "tray")) {
				pids = append(pids, p.PID)
			}
		default:
			cl := strings.ToLower(p.CommandLine)
			if strings.Contains(cl, strings.ToLower(filepath.Join(binDir, "ClaudeTray.ps1"))) {
				pids = append(pids, p.PID)
			}
		}
	}
	win.Terminate(pids)
	return len(pids)
}

// UninstallOptions for Uninstall.
type UninstallOptions struct {
	InstallDir  string
	RemoveData  bool
	KeepRouting bool
}

// Uninstall removes the tray, shortcuts and router; with RemoveData also every
// isolated profile's folders and profiles.json. The stock %APPDATA%\Claude and
// ~\.claude are never deleted.
func Uninstall(o UninstallOptions) (*Report, error) {
	r := &Report{}
	if o.InstallDir == "" {
		o.InstallDir = core.DefaultInstallDir()
	}
	env := core.Env{BinDir: filepath.Join(o.InstallDir, "bin"), Paths: core.UserPaths()}
	store, err := env.Load()
	if err != nil {
		return r, err
	}

	if n := StopTray(env.BinDir); n > 0 {
		r.add("Stopped the tray launcher")
	}
	desktop := knownFolder(windows.FOLDERID_Desktop)
	links := []string{StartMenuShortcut(), StartupShortcut()}
	for _, p := range store.Profiles {
		links = append(links,
			filepath.Join(desktop, "Claude ("+p.Name+").lnk"),
			filepath.Join(desktop, "Claude ("+p.Name+") - Sign in.lnk"))
	}
	for _, l := range links {
		if os.Remove(l) == nil {
			r.add("Removed shortcut %s", l)
		}
	}

	if !o.KeepRouting {
		r.Lines = append(r.Lines, router.Unregister()...)
		for _, f := range []string{"target.txt", "route.log"} {
			_ = os.Remove(filepath.Join(env.BinDir, f))
		}
	}

	if o.RemoveData {
		for _, p := range store.Profiles {
			r.Lines = append(r.Lines, core.RemoveProfileData(env.Paths, p)...)
		}
		if os.Remove(env.StorePath()) == nil {
			r.add("Removed %s", env.StorePath())
		}
	} else {
		r.add("Kept %s and every profile's login (re-run setup to restore everything)", env.StorePath())
	}
	_ = os.Remove(env.IconPath())
	r.Manual = append(r.Manual, "Delete "+env.BinDir+" to remove the program itself (it cannot delete itself while running).")
	return r, nil
}
