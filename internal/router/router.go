// Package router is the claude:// login router.
//
// Browser and SSO sign-ins come back to the app through a claude:// link.
// Windows hands every such link to one registered handler, so with several
// profiles running a sign-in can land in the wrong one. The router is that
// handler: before a sign-in you "arm" it for a profile (target.txt names the
// profile's data folder), the next link is delivered to that profile, and the
// target resets to the stock profile so a later sign-in can't silently land in
// the wrong place.
//
// See docs/PROTOCOL-ROUTING.md for the delivery chain (UserChoice > MSIX
// manifest > classic key) and route.log triage.
package router

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

// Registry locations (all HKCU).
const (
	// ProgID is what the user picks in Settings > Default apps. Keep the name:
	// an existing choice stays valid across reinstalls and the move from the
	// PowerShell shim.
	ProgID          = "ClaudeShim.claude"
	progIDKey       = `Software\Classes\` + ProgID
	classicKey      = `Software\Classes\claude`
	classicCmdKey   = classicKey + `\shell\open\command`
	capabilitiesKey = `Software\ClaudeShim\Capabilities`
	appKey          = `Software\ClaudeShim`
	registeredApps  = `Software\RegisteredApplications`

	// DefaultTarget routes to the stock profile (no --user-data-dir).
	DefaultTarget = "default"
)

// Files the router keeps next to the exe.
func targetFile(binDir string) string { return filepath.Join(binDir, "target.txt") }

// LogFile is the routing log: one line per activation.
func LogFile(binDir string) string { return filepath.Join(binDir, "route.log") }

// HandlerCommand is the command Windows runs for a claude:// link.
func HandlerCommand(exe string) string { return fmt.Sprintf(`"%s" open-url "%%1"`, exe) }

func setString(path, name, value string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, value)
}

func getString(path, name string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(name)
	return v
}

// Register installs the router's ProgID and makes it choosable in Settings.
// Windows only lets the user (not a program) make it the default handler.
func Register(exe string) error {
	cmd := HandlerCommand(exe)

	// Back up a pre-existing classic-key command once (e.g. a Squirrel-era
	// leftover), so Unregister can put it back.
	if existing := getString(classicCmdKey, ""); existing != "" && existing != cmd &&
		!isOurCommand(existing) && getString(classicCmdKey, "backup") == "" {
		if err := setString(classicCmdKey, "backup", existing); err != nil {
			return err
		}
	}

	for _, v := range []struct{ path, name, value string }{
		{progIDKey, "", "URL:Claude Protocol"},
		{progIDKey, "URL Protocol", ""},
		{progIDKey + `\shell\open\command`, "", cmd},
		{capabilitiesKey, "ApplicationName", "Claude Profiles login router"},
		{capabilitiesKey, "ApplicationDescription", "Routes claude:// sign-ins to the chosen Claude profile"},
		{capabilitiesKey + `\URLAssociations`, "claude", ProgID},
		{registeredApps, "ClaudeShim", capabilitiesKey},
	} {
		if err := setString(v.path, v.name, v.value); err != nil {
			return fmt.Errorf("HKCU\\%s: %w", v.path, err)
		}
	}
	return nil
}

// isOurCommand recognises this tool's handler, including the PowerShell shim
// it replaced.
func isOurCommand(cmd string) bool {
	c := strings.ToLower(cmd)
	return strings.Contains(c, "claudeopenshim.ps1") || strings.Contains(c, "claude-profiles")
}

// Unregister removes the router and restores (or removes) the classic key.
func Unregister() []string {
	var notes []string
	_ = registry.DeleteKey(registry.CURRENT_USER, progIDKey+`\shell\open\command`)
	_ = registry.DeleteKey(registry.CURRENT_USER, progIDKey+`\shell\open`)
	_ = registry.DeleteKey(registry.CURRENT_USER, progIDKey+`\shell`)
	_ = registry.DeleteKey(registry.CURRENT_USER, progIDKey)
	_ = registry.DeleteKey(registry.CURRENT_USER, capabilitiesKey+`\URLAssociations`)
	_ = registry.DeleteKey(registry.CURRENT_USER, capabilitiesKey)
	_ = registry.DeleteKey(registry.CURRENT_USER, appKey)
	if k, err := registry.OpenKey(registry.CURRENT_USER, registeredApps, registry.SET_VALUE); err == nil {
		_ = k.DeleteValue("ClaudeShim")
		k.Close()
	}

	if backup := getString(classicCmdKey, "backup"); backup != "" {
		_ = setString(classicCmdKey, "", backup)
		if k, err := registry.OpenKey(registry.CURRENT_USER, classicCmdKey, registry.SET_VALUE); err == nil {
			_ = k.DeleteValue("backup")
			k.Close()
		}
		notes = append(notes, "restored the previous claude:// classic-key command from its backup")
	} else if isOurCommand(getString(classicCmdKey, "")) {
		for _, k := range []string{classicCmdKey, classicKey + `\shell\open`, classicKey + `\shell`, classicKey} {
			_ = registry.DeleteKey(registry.CURRENT_USER, k)
		}
		notes = append(notes, "removed the classic claude:// registration")
	}
	notes = append(notes, "claude:// routing removed; Windows falls back to the Claude app's own registration")
	return notes
}

// Arm routes the next claude:// sign-in to target (a data folder, or
// DefaultTarget), and reasserts the classic-key handler.
func Arm(binDir, exe, target string) error {
	for _, v := range []struct{ path, name, value string }{
		{classicKey, "", "URL:Claude Protocol"},
		{classicKey, "URL Protocol", ""},
		{classicCmdKey, "", HandlerCommand(exe)},
	} {
		if err := setString(v.path, v.name, v.value); err != nil {
			return err
		}
	}
	return os.WriteFile(targetFile(binDir), []byte(target+"\r\n"), 0o644)
}

// TakeTarget returns the armed target and resets it to DefaultTarget: arming
// is one-shot on purpose. A sticky target would let a re-auth weeks later
// "succeed" into the wrong profile, invisibly.
func TakeTarget(binDir string) string {
	target := DefaultTarget
	if data, err := os.ReadFile(targetFile(binDir)); err == nil {
		if t := strings.TrimSpace(strings.TrimPrefix(string(data), "\xEF\xBB\xBF")); t != "" {
			target = t
		}
	}
	_ = os.WriteFile(targetFile(binDir), []byte(DefaultTarget+"\r\n"), 0o644)
	return target
}

// Log appends one line to route.log, the first thing to check when a
// sign-in goes astray: no new line means the activation never reached the
// router; a wrong target means it was armed wrong.
func Log(binDir, line string) {
	f, err := os.OpenFile(LogFile(binDir), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  %s\r\n", time.Now().Format("2006-01-02T15:04:05"), line)
}

// Status is the registration state, for `doctor`.
type Status struct {
	ClassicCommand string
	ClassicBackup  string
	ProgIDCommand  string
	Registered     bool
	UserChoice     string
}

// ReadStatus reads the registration state.
func ReadStatus() Status {
	return Status{
		ClassicCommand: getString(classicCmdKey, ""),
		ClassicBackup:  getString(classicCmdKey, "backup"),
		ProgIDCommand:  getString(progIDKey+`\shell\open\command`, ""),
		Registered:     getString(registeredApps, "ClaudeShim") != "",
		UserChoice:     userChoice(),
	}
}

// userChoiceKeys are where Settings records the user's pick for claude://,
// newest first. Recent Windows 11 builds write UserChoiceLatest\ProgId under
// Shell\Associations and leave the classic Explorer UserChoice key unset.
var userChoiceKeys = []string{
	`Software\Microsoft\Windows\Shell\Associations\UrlAssociations\claude\UserChoiceLatest\ProgId`,
	`Software\Microsoft\Windows\Shell\Associations\UrlAssociations\claude\UserChoice`,
	`Software\Microsoft\Windows\CurrentVersion\Explorer\UrlAssociations\claude\UserChoice`,
}

// userChoice returns the ProgId the user picked in Settings, or "".
func userChoice() string {
	for _, key := range userChoiceKeys {
		if v := getString(key, "ProgId"); v != "" {
			return v
		}
	}
	return ""
}

// ErrNoURL is returned when the handler is started without a link.
var ErrNoURL = errors.New("no claude:// URL given")
