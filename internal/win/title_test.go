package win

import "testing"

func TestClaudeTitles(t *testing.T) {
	if got := ProfileTitle("dev-agent-001"); got != "dev-agent-001 · Claude" {
		t.Errorf("ProfileTitle = %q", got)
	}
	for title, want := range map[string]bool{
		"Claude":                 true, // not labelled (yet)
		ProfileTitle("main"):     true,
		"":                       false, // Electron's hidden helper windows
		"Claude Code":            false,
		"MSCTFIME UI":            false,
		"Something about Claude": false,
	} {
		if isClaudeTitle(title) != want {
			t.Errorf("isClaudeTitle(%q) != %v", title, want)
		}
	}
}
