package win

import "testing"

func TestProfileTitle(t *testing.T) {
	for _, c := range []struct{ name, current, want string }{
		{"dev-agent-001", "Claude", "dev-agent-001 · Claude"},
		{"dev-agent-003", "⚡ GitHub Issue auto implement — Claude", "dev-agent-003 · ⚡ GitHub Issue auto implement — Claude"},
		{"main", "main · Claude", "main · Claude"},                         // already labelled
		{"main", "main · Some chat — Claude", "main · Some chat — Claude"}, // already labelled
		{"main", "mainframe — Claude", "main · mainframe — Claude"},        // name is only a prefix of the chat
	} {
		if got := ProfileTitle(c.name, c.current); got != c.want {
			t.Errorf("ProfileTitle(%q, %q) = %q, want %q", c.name, c.current, got, c.want)
		}
	}
}

func TestClaudeTitles(t *testing.T) {
	for title, want := range map[string]bool{
		"Claude":                       true, // not labelled (yet), nothing open
		"Pulsar #4772 task — Claude":   true, // Claude's own title with a conversation open
		ProfileTitle("main", "Claude"): true,
		ProfileTitle("main", "Pulsar #4772 task — Claude"): true,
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
