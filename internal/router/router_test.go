package router

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTakeTargetIsOneShot(t *testing.T) {
	dir := t.TempDir()
	if got := TakeTarget(dir); got != DefaultTarget {
		t.Errorf("no target file: got %q", got)
	}
	// PowerShell's Set-Content wrote ASCII; a BOM or CRLF must not matter.
	if err := os.WriteFile(filepath.Join(dir, "target.txt"), []byte("\xEF\xBB\xBFC:\\Users\\u\\AppData\\Roaming\\Claude-Dev\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := TakeTarget(dir); got != `C:\Users\u\AppData\Roaming\Claude-Dev` {
		t.Errorf("armed target: got %q", got)
	}
	if got := TakeTarget(dir); got != DefaultTarget {
		t.Errorf("second activation must fall back to default, got %q", got)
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
