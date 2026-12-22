// Command claude-profiles runs several Claude Desktop accounts side by side on
// Windows, each in its own --user-data-dir, launched from one tray icon.
//
// It is built twice from this source:
//
//	claude-profiles.exe   console build, for use in a terminal
//	claude-profilesw.exe  windowless build (-H windowsgui -X main.gui=true): the
//	                      tray, shortcuts, taskbar relaunch and claude:// links
//	                      run this one, so no console window ever flashes.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bluebasher/claude-windows-multiprofile/internal/claude"
	"github.com/bluebasher/claude-windows-multiprofile/internal/core"
	"github.com/bluebasher/claude-windows-multiprofile/internal/install"
	"github.com/bluebasher/claude-windows-multiprofile/internal/profiles"
	"github.com/bluebasher/claude-windows-multiprofile/internal/router"
	"github.com/bluebasher/claude-windows-multiprofile/internal/tray"
	"github.com/bluebasher/claude-windows-multiprofile/internal/update"
	"github.com/bluebasher/claude-windows-multiprofile/internal/win"
)

// Set by the build: -X main.gui=true for the windowless build, -X main.version=...
var (
	gui     = "false"
	version = "dev"
)

const usage = `claude-profiles - run several Claude Desktop accounts side by side

Usage: claude-profiles <command> [options]

Everyday
  tray                     show the tray launcher (default for claude-profilesw.exe)
  list                     profiles and which are open or in the background
  launch <name>            open a profile, or bring its window forward
  sign-in <name>           route the next browser sign-in to <name> and open it
  quit <name>              end one profile's Claude processes

Profiles
  add <name> [--data-dir D] [--config-dir C]
                           add an isolated profile (%APPDATA%\Claude-<name>, ~\.claude-<name>)
  remove <name> [--remove-data]
                           remove a profile (and delete its login + memory)

Install
  setup [options]          install or refresh (safe to re-run; keeps every profile)
      --profile A,B          profiles to create or refresh (default: existing, or Main)
      --default-profile X    profile that keeps the normal Claude login (None = isolate all)
      --data-dir N=PATH      data folder for profile N (repeatable)
      --config-dir N=PATH    Claude Code config/memory folder for profile N (repeatable)
      --install-dir DIR      default %USERPROFILE%\ClaudeProfiles
      --no-routing           do not install the claude:// login router
      --no-tray              do not install or start the tray
      --no-autostart         do not start the tray with Windows
      --desktop-shortcuts    also create a desktop shortcut per profile
      --remove-desktop-shortcuts
                             delete the per-profile desktop shortcuts
  uninstall [--remove-data] [--keep-routing] [--install-dir DIR]
  doctor [--no-ping]       check the install and claude:// routing
  update [--check]         install the latest GitHub release (the tray also does
                           this when it starts)

Internal (used by Windows)
  open-url <url>           the claude:// handler
  arm <name>               route the next claude:// sign-in to <name>
  apply-update             run by a downloaded update to install itself
  version
`

func main() {
	var out bytes.Buffer
	err := run(os.Args[1:], &out)
	if gui == "true" {
		// No console: show what there is to show.
		switch {
		case err != nil && !errors.Is(err, tray.ErrAlreadyRunning) && !errors.Is(err, core.ErrCanceled):
			win.Message(0, "Claude Profiles", strings.TrimSpace(out.String()+"\n\n"+err.Error()), win.MBIconError)
		case err == nil && out.Len() > 0:
			win.Message(0, "Claude Profiles", strings.TrimSpace(out.String()), win.MBIconInfo)
		}
	} else {
		os.Stdout.Write(out.Bytes())
		if err != nil && !errors.Is(err, core.ErrCanceled) {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
	}
	if err != nil {
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	env := core.Detect()
	if len(args) == 0 {
		if gui != "true" {
			io.WriteString(out, usage)
			return nil
		}
		return firstRunOrTray(env, out)
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "tray":
		fs := flag.NewFlagSet("tray", flag.ContinueOnError)
		fs.SetOutput(out)
		from := fs.String("updated-from", "", "")
		if _, err := parse(fs, rest); err != nil {
			return err
		}
		return tray.Run(env, tray.Options{Version: version, UpdatedFrom: *from})
	case "list":
		return list(env, out)
	case "launch", "open":
		name, err := oneName(cmd, rest)
		if err != nil {
			return err
		}
		return env.Open(name, "")
	case "sign-in":
		name, err := oneName(cmd, rest)
		if err != nil {
			return err
		}
		return env.SignIn(name)
	case "arm":
		name, err := oneName(cmd, rest)
		if err != nil {
			return err
		}
		p, err := env.Arm(name)
		if err == nil {
			fmt.Fprintf(out, "Armed: the next claude:// sign-in goes to %s.\n", p.Name)
		}
		return err
	case "quit":
		name, err := oneName(cmd, rest)
		if err != nil {
			return err
		}
		n, err := env.Quit(name)
		if err == nil && gui != "true" {
			fmt.Fprintf(out, "Stopped %d instance(s) of %s.\n", n, name)
		}
		return err
	case "open-url":
		url := ""
		if len(rest) > 0 {
			url = rest[0]
		}
		return env.HandleURL(url)
	case "add":
		return add(env, rest, out)
	case "remove":
		return remove(env, rest, out)
	case "setup":
		return setup(rest, out)
	case "uninstall":
		return uninstall(rest, out)
	case "doctor":
		return doctor(env, rest, out)
	case "update":
		return selfUpdate(env, rest, out)
	case "apply-update":
		return applyUpdate(rest, out)
	case "version":
		fmt.Fprintln(out, "claude-profiles", version)
		return nil
	case "help", "-h", "--help", "/?":
		io.WriteString(out, usage)
		return nil
	}
	return fmt.Errorf("unknown command %q (try: claude-profiles help)", cmd)
}

// firstRunOrTray: the windowless exe started with no arguments shows the tray,
// or, when started from a download that isn't installed yet, offers setup.
func firstRunOrTray(env core.Env, out io.Writer) error {
	if _, err := os.Stat(env.StorePath()); err == nil {
		self, _ := os.Executable()
		if _, err := os.Stat(env.GUIExe()); err == nil || profiles.SamePath(filepath.Dir(self), env.BinDir) {
			return tray.Run(env, tray.Options{Version: version})
		}
	}
	answer := win.Message(0, "Claude Profiles",
		"Install Claude Profiles?\n\nIt copies itself to "+env.BinDir+", adds a tray icon that starts with Windows, "+
			"and keeps your current Claude login as the 'Main' profile. Add more profiles from the tray.",
		win.MBYesNo|win.MBIconQuestion)
	if answer != win.IDYes {
		return core.ErrCanceled
	}
	r, err := install.Setup(install.Options{})
	if r != nil {
		printReport(out, r)
	}
	return err
}

func oneName(cmd string, args []string) (string, error) {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return "", fmt.Errorf("usage: claude-profiles %s <profile>", cmd)
	}
	return args[0], nil
}

// parse handles flags before and after positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return positional, nil
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// assignments collects repeated NAME=PATH flags.
type assignments map[string]string

func (a assignments) String() string { return "" }
func (a assignments) Set(v string) error {
	name, path, ok := strings.Cut(v, "=")
	if !ok || name == "" || path == "" {
		return errors.New("expected NAME=PATH")
	}
	a[name] = path
	return nil
}

func list(env core.Env, out io.Writer) error {
	store, err := env.Load()
	if err != nil {
		return err
	}
	instances, _ := claude.Running(env.Paths)
	fmt.Fprintf(out, "Profiles in %s (taskbar: %s)\n\n", env.StorePath(), store.Taskbar)
	for _, p := range store.Profiles {
		state := ""
		if st := claude.StateFor(instances, p.DataDir); st != claude.Stopped {
			state = st.String()
		}
		state = fmt.Sprintf("%-14s", state)
		note := ""
		if p.IsDefault {
			note = "  (stock login)"
		}
		fmt.Fprintf(out, "  %s %-20s %s%s\n", state, p.Name, p.DataDir, note)
		if p.ConfigDir != "" {
			fmt.Fprintf(out, "  %s %-20s memory: %s\n", strings.Repeat(" ", 14), "", p.ConfigDir)
		}
	}
	if len(store.Profiles) == 0 {
		fmt.Fprintln(out, "  (none: run `claude-profiles setup` or `claude-profiles add <name>`)")
	}
	return nil
}

func add(env core.Env, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(out)
	dataDir := fs.String("data-dir", "", "data folder (default %APPDATA%\\Claude-<name>)")
	configDir := fs.String("config-dir", "", "Claude Code config folder (default ~\\.claude-<name>)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: claude-profiles add <name> [--data-dir D] [--config-dir C]")
	}
	p, err := env.Add(pos[0], *dataDir, *configDir)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Added %s\n  data:   %s\n  memory: %s\nOpen it with: claude-profiles sign-in %s\n", p.Name, p.DataDir, p.ConfigDir, p.Name)
	return nil
}

func remove(env core.Env, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	fs.SetOutput(out)
	removeData := fs.Bool("remove-data", false, "also delete the profile's login and memory folders")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: claude-profiles remove <name> [--remove-data]")
	}
	if *removeData {
		if _, err := env.Quit(pos[0]); err != nil {
			return err
		}
	}
	notes, err := env.Remove(pos[0], *removeData)
	for _, n := range notes {
		fmt.Fprintln(out, n)
	}
	return err
}

func setup(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(out)
	o := install.Options{}
	profileList := fs.String("profile", "", "comma-separated profile names")
	fs.StringVar(&o.Merge.DefaultProfile, "default-profile", "", "profile that keeps the stock login, or None")
	dataDirs, configDirs := assignments{}, assignments{}
	fs.Var(dataDirs, "data-dir", "NAME=PATH")
	fs.Var(configDirs, "config-dir", "NAME=PATH")
	fs.StringVar(&o.InstallDir, "install-dir", "", "install folder")
	fs.BoolVar(&o.NoRouting, "no-routing", false, "")
	fs.BoolVar(&o.NoTray, "no-tray", false, "")
	fs.BoolVar(&o.NoAutostart, "no-autostart", false, "")
	fs.BoolVar(&o.DesktopShortcuts, "desktop-shortcuts", false, "")
	fs.BoolVar(&o.RemoveDesktopShortcuts, "remove-desktop-shortcuts", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("unexpected argument %q", pos[0])
	}
	for _, n := range strings.Split(*profileList, ",") {
		if n = strings.TrimSpace(n); n != "" {
			o.Merge.Names = append(o.Merge.Names, n)
		}
	}
	o.Merge.DataDirs, o.Merge.ConfigDirs = dataDirs, configDirs
	r, err := install.Setup(o)
	if r != nil {
		printReport(out, r)
	}
	if err == nil {
		fmt.Fprintln(out, "\nDone. Click the Claude icon in the notification area and pick a profile.")
	}
	return err
}

func uninstall(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(out)
	o := install.UninstallOptions{}
	fs.BoolVar(&o.RemoveData, "remove-data", false, "also delete every isolated profile's login and memory")
	fs.BoolVar(&o.KeepRouting, "keep-routing", false, "leave the claude:// router registered")
	fs.StringVar(&o.InstallDir, "install-dir", "", "install folder")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	r, err := install.Uninstall(o)
	if r != nil {
		printReport(out, r)
	}
	return err
}

func selfUpdate(env core.Env, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(out)
	check := fs.Bool("check", false, "only report whether an update is available")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	rel, err := update.Latest(context.Background(), version)
	if err != nil {
		return err
	}
	if _, ok := update.ParseVersion(version); !ok {
		fmt.Fprintf(out, "This is a development build (%s); the latest release is %s.\n"+
			"Download it from %s and run setup to switch to it.\n", version, rel.Tag, rel.PageURL)
		return nil
	}
	if !update.IsNewer(rel.Tag, version) {
		fmt.Fprintf(out, "Up to date: %s (latest release %s).\n", version, rel.Tag)
		return nil
	}
	fmt.Fprintf(out, "Update available: %s -> %s\n  %s\n", version, rel.Tag, rel.PageURL)
	if *check {
		return nil
	}
	exe, err := update.Download(context.Background(), rel, version)
	if err != nil {
		return err
	}
	if err := update.Start(exe, filepath.Dir(env.BinDir), version, 0); err != nil {
		return err
	}
	fmt.Fprintf(out, "Installing %s into %s; the tray restarts when it is done.\n", rel.Tag, env.BinDir)
	return nil
}

// applyUpdate runs from a freshly downloaded exe (update.Start) and installs it.
// It shows nothing on success: the restarted tray announces the new version.
func applyUpdate(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("apply-update", flag.ContinueOnError)
	fs.SetOutput(out)
	installDir := fs.String("install-dir", "", "install folder")
	from := fs.String("from", "", "version being replaced")
	wait := fs.Uint("wait", 0, "process to wait for")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	r, err := install.ApplyUpdate(*installDir, *from, uint32(*wait))
	if err != nil && r != nil {
		printReport(out, r)
	}
	return err
}

func printReport(out io.Writer, r *install.Report) {
	for _, l := range r.Lines {
		fmt.Fprintln(out, l)
	}
	if len(r.Manual) > 0 {
		fmt.Fprintln(out, "\nTo do:")
		for _, l := range r.Manual {
			fmt.Fprintln(out, "  "+l)
		}
	}
}

func doctor(env core.Env, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(out)
	noPing := fs.Bool("no-ping", false, "skip the live claude://test/ping probe")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	section := func(t string) { fmt.Fprintf(out, "\n=== %s ===\n", t) }

	section("Claude Desktop")
	if app, err := claude.Find(); err != nil {
		fmt.Fprintln(out, "  NOT FOUND:", err)
	} else {
		fmt.Fprintf(out, "  %s\n  %s\n", app.FullName, app.Exe)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), "AnthropicClaude")); err == nil {
		fmt.Fprintln(out, "  WARNING: an old Squirrel-era install is left in %LOCALAPPDATA%\\AnthropicClaude. It can")
		fmt.Fprintln(out, "  re-register a stale claude:// handler and cause login loops (docs/PROTOCOL-ROUTING.md).")
	}

	section("Install")
	fmt.Fprintf(out, "  folder:  %s\n  version: %s\n", env.BinDir, version)
	if err := list(env, out); err != nil {
		fmt.Fprintln(out, "  ", err)
	}

	section("claude:// registration (HKCU)")
	st := router.ReadStatus()
	show := func(label, v string) {
		if v == "" {
			v = "(not set)"
		}
		fmt.Fprintf(out, "  %-24s %s\n", label+":", v)
	}
	show("router ProgId command", st.ProgIDCommand)
	show("classic key command", st.ClassicCommand)
	if st.ClassicBackup != "" {
		show("classic key backup", st.ClassicBackup)
	}
	show("UserChoice", st.UserChoice)
	switch {
	case st.ProgIDCommand == "":
		fmt.Fprintln(out, "  The router is not installed (setup --no-routing?).")
	case st.UserChoice != router.ProgID:
		fmt.Fprintln(out, "  The router is NOT active: Settings > Apps > Default apps > 'Choose defaults by link type'")
		fmt.Fprintln(out, "  > claude > pick 'claude-profilesw'.")
	default:
		fmt.Fprintln(out, "  OK: claude:// links go to the router.")
	}

	if !*noPing {
		section("Live probe (claude://test/ping)")
		before := fileSize(router.LogFile(env.BinDir))
		if err := win.Open("claude://test/ping"); err != nil {
			fmt.Fprintln(out, "  could not open the link:", err)
		}
		time.Sleep(2 * time.Second)
		if fileSize(router.LogFile(env.BinDir)) > before {
			fmt.Fprintln(out, "  OK: the router logged the activation (see route.log). A Claude window may have come forward.")
		} else {
			fmt.Fprintln(out, "  NO new route.log line: the link went somewhere else (UserChoice not set to the router,")
			fmt.Fprintln(out, "  or the MSIX app / classic key took it). See docs/PROTOCOL-ROUTING.md.")
		}
	}

	section("Running Claude instances")
	instances, err := claude.Running(env.Paths)
	if err != nil {
		return err
	}
	if len(instances) == 0 {
		fmt.Fprintln(out, "  none")
	}
	for _, in := range instances {
		st := claude.Open
		if !in.Visible {
			st = claude.Background
		}
		fmt.Fprintf(out, "  PID %-7d %-14s %s\n", in.PID, st, in.DataDir)
	}
	return nil
}

func fileSize(path string) int64 {
	if fi, err := os.Stat(path); err == nil {
		return fi.Size()
	}
	return -1
}
