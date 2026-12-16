package router

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTakeTargetKeepsTargetForOneSignIn(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 16, 7, 28, 0, 0, time.UTC)
	if got := takeTarget(dir, start); got != DefaultTarget {
		t.Errorf("no target file: got %q", got)
	}
	// PowerShell's Set-Content wrote ASCII; a BOM or CRLF must not matter.
	if err := os.WriteFile(filepath.Join(dir, "target.txt"), []byte("\xEF\xBB\xBFC:\\Users\\u\\AppData\\Roaming\\Claude-Dev\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const dev = `C:\Users\u\AppData\Roaming\Claude-Dev`
	// Arming waits for the first link however long it takes; the window
	// starts there, and retries inside it go to the same profile.
	first := start.Add(time.Hour)
	for i, at := range []time.Time{first, first.Add(30 * time.Second), first.Add(SignInWindow - time.Second)} {
		if got := takeTarget(dir, at); got != dev {
			t.Errorf("link %d: got %q, want %q", i, got, dev)
		}
	}
	if got := takeTarget(dir, first.Add(SignInWindow)); got != DefaultTarget {
		t.Errorf("after the window: got %q, want default", got)
	}
	if got := takeTarget(dir, first.Add(SignInWindow+time.Second)); got != DefaultTarget {
		t.Errorf("target must stay reset, got %q", got)
	}
}

func TestArmRestartsTheWindow(t *testing.T) {
	dir := t.TempDir()
	const dev = `C:\Users\u\AppData\Roaming\Claude-Dev`
	file := filepath.Join(dir, "target.txt")
	start := time.Date(2026, 12, 16, 7, 28, 0, 0, time.UTC)
	_ = os.WriteFile(file, []byte(dev+"\r\n"), 0o644)
	takeTarget(dir, start)
	// Re-arming (what Arm writes) drops the "used" line, so a new sign-in
	// long after the old window gets a fresh one.
	_ = os.WriteFile(file, []byte(dev+"\r\n"), 0o644)
	if got := takeTarget(dir, start.Add(time.Hour)); got != dev {
		t.Errorf("re-armed: got %q", got)
	}
}

func TestHandlerCommandQuotesPathAndURL(t *testing.T) {
	got := HandlerCommand(`C:\Users\A B\ClaudeProfiles\bin\claude-profilesw.exe`)
	want := `"C:\Users\A B\ClaudeProfiles\bin\claude-profilesw.exe" open-url "%1"`
	if got != want {
		t.Errorf("HandlerCommand = %s", got)
	}
}

func TestIsOurCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		`conhost --headless powershell -File "C:\x\ClaudeOpenShim.ps1" -Url "%1"`: true,
		`"C:\x\claude-profilesw.exe" open-url "%1"`:                               true,
		`"C:\Users\u\AppData\Local\AnthropicClaude\claude.exe" "%1"`:              false,
	} {
		if isOurCommand(cmd) != want {
			t.Errorf("isOurCommand(%s) != %v", cmd, want)
		}
	}
}

func TestLogAppends(t *testing.T) {
	dir := t.TempDir()
	Log(dir, "one")
	Log(dir, "two")
	data, _ := os.ReadFile(LogFile(dir))
	if strings.Count(string(data), "\r\n") != 2 || !strings.Contains(string(data), "two") {
		t.Errorf("route.log = %q", data)
	}
}
