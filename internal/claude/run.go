package claude

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/bluebasher/claude-windows-multiprofile/internal/profiles"
	"github.com/bluebasher/claude-windows-multiprofile/internal/win"
)

// Instance is one running Claude Desktop (its Electron main process).
type Instance struct {
	PID     uint32
	DataDir string // the --user-data-dir, or the stock folder when none was given
	Visible bool   // shows a window; false = running in the background (window closed)
}

// State is how far a profile is running.
type State int

const (
	Stopped    State = iota // no Claude process for the profile
	Background              // Claude runs, but its window is closed (hidden)
	Open                    // a Claude window is showing
)

func (s State) String() string {
	switch s {
	case Open:
		return "open"
	case Background:
		return "in background"
	}
	return "stopped"
}

// StateFor tells whether the profile using dataDir is open, running in the
// background, or stopped.
func StateFor(instances []Instance, dataDir string) State {
	st := Stopped
	for _, in := range instances {
		if !profiles.SamePath(in.DataDir, dataDir) {
			continue
		}
		if in.Visible {
			return Open
		}
		st = Background
	}
	return st
}

// Running lists the running Claude Desktop instances.
//
// Only Electron main processes count: renderers, GPU, crashpad and utility
// helpers all carry --type=. Claude Code ships its own claude.exe under
// %APPDATA%\Claude, so processes are matched on the packaged
// ...\app\Claude.exe path, never on the image name alone. A main process with
// no --user-data-dir is the stock instance (e.g. started from the Start menu).
func Running(paths profiles.Paths) ([]Instance, error) {
	procs, err := win.Processes(func(name string) bool { return strings.EqualFold(name, "Claude.exe") })
	if err != nil {
		return nil, err
	}
	var out []Instance
	for _, p := range procs {
		if !strings.EqualFold(p.Name, "Claude.exe") || p.CommandLine == "" {
			continue
		}
		if p.ExePath != "" && !strings.HasSuffix(strings.ToLower(p.ExePath), `\app\claude.exe`) {
			continue
		}
		args := SplitCommandLine(p.CommandLine)
		if hasFlagPrefix(args, "type") {
			continue
		}
		dir, ok := flagValue(args, "user-data-dir")
		if !ok || dir == "" {
			dir = paths.StockDataDir()
		}
		out = append(out, Instance{PID: p.PID, DataDir: filepath.Clean(dir), Visible: win.HasVisibleWindow(p.PID)})
	}
	return out, nil
}

// RunningFor returns the main PIDs of instances using dataDir.
func RunningFor(instances []Instance, dataDir string) []uint32 {
	var pids []uint32
	for _, in := range instances {
		if profiles.SamePath(in.DataDir, dataDir) {
			pids = append(pids, in.PID)
		}
	}
	return pids
}

// LaunchOptions describes one launch.
type LaunchOptions struct {
	DataDir   string
	ConfigDir string // CLAUDE_CONFIG_DIR for the app and the Claude Code it spawns; "" = shared ~\.claude
	URL       string // optional claude:// link to hand to the instance
	// Taskbar identity; nil leaves the window on the stock Claude button.
	Identity *win.WindowIdentity
}

// Launch starts Claude with opts.DataDir, or hands off to the instance already
// running on it (Chromium's single-instance lock makes the second process pass
// its arguments along and exit, which brings the running window forward).
//
// It is launched directly via the exe path: MSIX shell activation does not
// reliably forward --user-data-dir.
//
// When opts.Identity is set, Launch keeps running until the window is stamped
// (up to ~30s); call it from a goroutine where that matters.
func Launch(app App, paths profiles.Paths, opts LaunchOptions) error {
	if opts.DataDir == "" {
		return errors.New("no data folder given")
	}
	if err := os.MkdirAll(opts.DataDir, 0o755); err != nil {
		return err
	}
	ClearStaleDataMarker(app, paths, opts.DataDir)

	args := []string{"--user-data-dir=" + opts.DataDir}
	if opts.URL != "" {
		args = append(args, opts.URL)
	}
	cmd := exec.Command(app.Exe, args...)
	cmd.Env = environWithConfigDir(opts.ConfigDir)
	if opts.ConfigDir != "" {
		if err := os.MkdirAll(opts.ConfigDir, 0o755); err != nil {
			return err
		}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()

	if opts.Identity != nil {
		// The process just started may have handed off to an instance that
		// was already running; find whichever main process owns the folder.
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if inst, err := Running(paths); err == nil {
				if pids := RunningFor(inst, opts.DataDir); len(pids) > 0 {
					win.StampWindows(pids[0], *opts.Identity, 30*time.Second)
					break
				}
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	return nil
}

// LaunchStock hands url to the stock instance: Claude without
// --user-data-dir, as the app's own claude:// handler would start it.
func LaunchStock(app App, url string) error {
	cmd := exec.Command(app.Exe, url)
	cmd.Env = environWithConfigDir("")
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// environWithConfigDir returns this process's environment with
// CLAUDE_CONFIG_DIR set to dir, or removed when dir is empty (so a profile
// without its own store never inherits another's).
func environWithConfigDir(dir string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "CLAUDE_CONFIG_DIR=") {
			env = append(env, kv)
		}
	}
	if dir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+dir)
	}
	return env
}

// ClearStaleDataMarker keeps a custom --user-data-dir honoured on Claude 3.x.
//
// Claude 3.x moves the stock data to %LOCALAPPDATA%\Claude-Data\<family> and
// records the move as a ".user-data-left.<family>" marker in the folder's MSIX
// package copy (%LOCALAPPDATA%\Packages\<family>\LocalCache\Roaming\<path>).
// A custom folder normally stays put ("stay_chosen_folder" in main.log) -- but
// not once such a marker exists: then the profile silently follows the stock
// data and every profile opens the same account. 2.x builds wrote the marker
// into custom profiles too, so it lingers after updating. It is renamed to
// *.bak (not deleted) so it can be restored. Folders outside %APPDATA% have no
// package copy and are immune.
func ClearStaleDataMarker(app App, paths profiles.Paths, dataDir string) {
	local := os.Getenv("LOCALAPPDATA")
	if app.FamilyName == "" || local == "" || profiles.SamePath(dataDir, paths.StockDataDir()) {
		return
	}
	rel, err := filepath.Rel(paths.AppData, filepath.Clean(dataDir))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return
	}
	copyDir := filepath.Join(local, "Packages", app.FamilyName, "LocalCache", "Roaming", rel)
	markers, _ := filepath.Glob(filepath.Join(copyDir, ".user-data-left.*"))
	for _, m := range markers {
		if !strings.EqualFold(filepath.Ext(m), ".bak") {
			_ = os.Rename(m, m+".bak")
		}
	}
}

// Quit force-ends every process of the instances using dataDir. Claude has no
// "quit" command another program can send (closing its window only hides it
// to Claude's own tray icon), so this is the only way to stop one profile
// without touching the others. Returns how many instances were stopped.
func Quit(paths profiles.Paths, dataDir string) (int, error) {
	inst, err := Running(paths)
	if err != nil {
		return 0, err
	}
	pids := RunningFor(inst, dataDir)
	if len(pids) == 0 {
		return 0, nil
	}
	all, err := win.Processes(nil)
	if err != nil {
		return 0, err
	}
	for _, pid := range pids {
		win.Terminate(win.Descendants(all, pid))
	}
	return len(pids), nil
}
