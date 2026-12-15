// Package core holds the operations the tray and the command line share:
// open, sign in, quit, add and remove profiles, and handle claude:// links.
package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bluebasher/claude-windows-multiprofile/internal/claude"
	"github.com/bluebasher/claude-windows-multiprofile/internal/profiles"
	"github.com/bluebasher/claude-windows-multiprofile/internal/router"
	"github.com/bluebasher/claude-windows-multiprofile/internal/win"
)

// Executable names. The "w" build is windowless (GUI subsystem): it is what
// shortcuts, the taskbar, the tray and claude:// links run, so no console
// window ever flashes. The other is for use from a terminal.
const (
	GUIExe     = "claude-profilesw.exe"
	ConsoleExe = "claude-profiles.exe"
	IconFile   = "claude.ico"
	StoreFile  = "profiles.json"
)

// Env is where things live for this user.
type Env struct {
	BinDir string // install folder: exes, profiles.json, claude.ico, router state
	Paths  profiles.Paths
}

// DefaultInstallDir is %USERPROFILE%\ClaudeProfiles.
func DefaultInstallDir() string {
	return filepath.Join(os.Getenv("USERPROFILE"), "ClaudeProfiles")
}

// UserPaths reads %APPDATA% and %USERPROFILE%.
func UserPaths() profiles.Paths {
	return profiles.Paths{AppData: os.Getenv("APPDATA"), UserProfile: os.Getenv("USERPROFILE")}
}

// Detect uses the folder of the running exe when it holds a profiles.json (an
// installed copy), else the default install folder (e.g. when running a
// freshly built exe from dist\).
func Detect() Env {
	env := Env{BinDir: filepath.Join(DefaultInstallDir(), "bin"), Paths: UserPaths()}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if _, err := os.Stat(filepath.Join(dir, StoreFile)); err == nil {
			env.BinDir = dir
		}
	}
	return env
}

func (e Env) StorePath() string { return filepath.Join(e.BinDir, StoreFile) }
func (e Env) GUIExe() string    { return filepath.Join(e.BinDir, GUIExe) }
func (e Env) IconPath() string  { return filepath.Join(e.BinDir, IconFile) }

// Load reads profiles.json.
func (e Env) Load() (*profiles.Store, error) { return profiles.Load(e.StorePath()) }

// Profile looks a profile up by name.
func (e Env) Profile(name string) (*profiles.Store, profiles.Profile, error) {
	store, err := e.Load()
	if err != nil {
		return nil, profiles.Profile{}, err
	}
	p, ok := store.Find(name)
	if !ok {
		var known []string
		for _, q := range store.Profiles {
			known = append(known, q.Name)
		}
		return store, profiles.Profile{}, fmt.Errorf("unknown profile %q (known: %s)", name, strings.Join(known, ", "))
	}
	return store, *p, nil
}

// Identity is the taskbar identity of a profile's window, or nil in grouped
// mode. The relaunch command is what a pinned taskbar button runs.
func (e Env) Identity(store *profiles.Store, p profiles.Profile) *win.WindowIdentity {
	if store.Taskbar == profiles.TaskbarGrouped {
		return nil
	}
	icon := e.IconPath() + ",0"
	return &win.WindowIdentity{
		AppID:           profiles.AppID(p.Name),
		RelaunchCommand: fmt.Sprintf(`"%s" launch "%s"`, e.GUIExe(), p.Name),
		DisplayName:     "Claude (" + p.Name + ")",
		IconResource:    icon,
	}
}

// Open starts a profile, or brings its window forward when it is running.
// It blocks while the window is being stamped (a few seconds); run it in a
// goroutine from UI code.
func (e Env) Open(name, url string) error {
	store, p, err := e.Profile(name)
	if err != nil {
		return err
	}
	app, err := claude.Find()
	if err != nil {
		return err
	}
	return claude.Launch(app, e.Paths, claude.LaunchOptions{
		DataDir: p.DataDir, ConfigDir: p.ConfigDir, URL: url, Identity: e.Identity(store, p),
	})
}

// RouterInstalled reports whether setup registered the claude:// router.
func RouterInstalled() bool { return router.ReadStatus().ProgIDCommand != "" }

// Arm routes the next claude:// sign-in to the named profile.
func (e Env) Arm(name string) (profiles.Profile, error) {
	_, p, err := e.Profile(name)
	if err != nil {
		return p, err
	}
	target := p.DataDir
	if p.IsDefault {
		target = router.DefaultTarget // the stock profile is reached without --user-data-dir
	}
	return p, router.Arm(e.BinDir, e.GUIExe(), target)
}

// SignIn arms the router for the profile (when it is installed) and opens it.
func (e Env) SignIn(name string) error {
	if RouterInstalled() {
		if _, err := e.Arm(name); err != nil {
			return err
		}
	}
	return e.Open(name, "")
}

// Quit force-ends one profile's processes.
func (e Env) Quit(name string) (int, error) {
	_, p, err := e.Profile(name)
	if err != nil {
		return 0, err
	}
	return claude.Quit(e.Paths, p.DataDir)
}

// Add creates a new isolated profile with the conventional folders.
func (e Env) Add(name, dataDir, configDir string) (profiles.Profile, error) {
	store, err := e.Load()
	if err != nil {
		return profiles.Profile{}, err
	}
	if err := store.ValidateNewName(name); err != nil {
		return profiles.Profile{}, err
	}
	p := e.Paths.Derived(name)
	if dataDir != "" {
		p.DataDir = dataDir
	}
	if configDir != "" {
		p.ConfigDir = configDir
	}
	for _, dir := range []string{p.DataDir, p.ConfigDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return p, err
		}
	}
	store.Put(p)
	return p, store.Save(e.StorePath())
}

// Remove drops a profile from the registry, and with removeData deletes its
// folders too. The stock folders are never deleted.
func (e Env) Remove(name string, removeData bool) ([]string, error) {
	store, err := e.Load()
	if err != nil {
		return nil, err
	}
	p, ok := store.Remove(name)
	if !ok {
		return nil, fmt.Errorf("unknown profile %q", name)
	}
	if store.DefaultProfile != profiles.NoDefault && strings.EqualFold(store.DefaultProfile, p.Name) {
		store.DefaultProfile = profiles.NoDefault
	}
	notes := []string{fmt.Sprintf("removed %q from %s", p.Name, e.StorePath())}
	if removeData {
		notes = append(notes, RemoveProfileData(e.Paths, p)...)
	}
	return notes, store.Save(e.StorePath())
}

// RemoveProfileData deletes an isolated profile's data and config folders.
func RemoveProfileData(paths profiles.Paths, p profiles.Profile) []string {
	if p.IsDefault || profiles.SamePath(p.DataDir, paths.StockDataDir()) {
		return []string{fmt.Sprintf("kept %s: it is the stock login", p.DataDir)}
	}
	var notes []string
	for _, dir := range []string{p.DataDir, p.ConfigDir} {
		if dir == "" || profiles.SamePath(dir, filepath.Join(paths.UserProfile, ".claude")) {
			continue
		}
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			notes = append(notes, fmt.Sprintf("could not delete %s: %v", dir, err))
		} else {
			notes = append(notes, "deleted "+dir)
		}
	}
	return notes
}

// HandleURL is the claude:// handler: deliver the link to the armed profile.
func (e Env) HandleURL(url string) error {
	if url == "" {
		router.Log(e.BinDir, "ERROR: no URL supplied on activation")
		return router.ErrNoURL
	}
	target := router.TakeTarget(e.BinDir)
	router.Log(e.BinDir, target+" <- "+url)

	app, err := claude.Find()
	if err != nil {
		// Deliberately no fallback to an old Squirrel-era claude.exe:
		// launching a stale exe into a current profile risks corrupting it.
		router.Log(e.BinDir, "ERROR: "+err.Error())
		return err
	}
	if target == router.DefaultTarget {
		// The stock profile: no --user-data-dir at all, exactly like the
		// Claude app's own handler.
		return claude.LaunchStock(app, url)
	}
	store, _ := e.Load()
	if store != nil {
		if p, ok := store.FindByDataDir(target); ok {
			return claude.Launch(app, e.Paths, claude.LaunchOptions{
				DataDir: p.DataDir, ConfigDir: p.ConfigDir, URL: url, Identity: e.Identity(store, *p),
			})
		}
	}
	return claude.Launch(app, e.Paths, claude.LaunchOptions{DataDir: target, URL: url})
}

// ErrCanceled means the user backed out.
var ErrCanceled = errors.New("canceled")
