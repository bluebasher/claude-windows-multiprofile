package profiles

import (
	"strings"
	"testing"
)

var testPaths = Paths{AppData: `C:\Users\u\AppData\Roaming`, UserProfile: `C:\Users\u`}

// What the PowerShell Setup.ps1 wrote (BOM, odd indentation included).
const legacyJSON = "\xEF\xBB\xBF" + `{
    "defaultProfile":  "Main",
    "generated":  "2026-12-09T09:13:16",
    "profiles":  {
                     "Main":  { "dataDir":  "C:\\Users\\u\\AppData\\Roaming\\Claude", "configDir":  "", "isDefault":  true },
                     "Dev":  { "dataDir":  "C:\\Users\\u\\AppData\\Roaming\\Claude-Dev", "configDir":  "C:\\Users\\u\\.claude-dev", "isDefault":  false },
                     "dev-agent-001":  { "dataDir":  "C:\\Users\\u\\AppData\\Roaming\\Claude-dev-agent-001", "configDir":  "C:\\Users\\u\\.claude-dev-agent-001", "isDefault":  false }
                 },
    "someFutureKey": {"a": 1}
}`

func names(s *Store) string {
	var n []string
	for _, p := range s.Profiles {
		n = append(n, p.Name)
	}
	return strings.Join(n, ",")
}

func TestParseLegacyKeepsOrderAndDefaults(t *testing.T) {
	s, err := Parse([]byte(legacyJSON))
	if err != nil {
		t.Fatal(err)
	}
	if got := names(s); got != "Main,Dev,dev-agent-001" {
		t.Errorf("order = %s", got)
	}
	if s.DefaultProfile != "Main" || s.Taskbar != TaskbarSeparate {
		t.Errorf("defaultProfile=%q taskbar=%q", s.DefaultProfile, s.Taskbar)
	}
	if p, ok := s.Find("DEV"); !ok || p.ConfigDir != `C:\Users\u\.claude-dev` {
		t.Errorf("case-insensitive Find failed: %+v", p)
	}
}

func TestRoundTripKeepsUnknownKeysAndOrder(t *testing.T) {
	s, _ := Parse([]byte(legacyJSON))
	s.Taskbar = TaskbarGrouped
	out, err := s.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatalf("re-parse: %v\n%s", err, out)
	}
	if names(back) != names(s) || back.Taskbar != TaskbarGrouped {
		t.Errorf("round trip changed store:\n%s", out)
	}
	if !strings.Contains(string(out), `"someFutureKey"`) {
		t.Errorf("unknown key dropped:\n%s", out)
	}
}

func TestEmptyStoreMarshals(t *testing.T) {
	out, err := New().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(out); err != nil {
		t.Fatalf("empty store output does not parse: %v\n%s", err, out)
	}
}

func TestValidateNewName(t *testing.T) {
	s, _ := Parse([]byte(legacyJSON))
	for name, wantErr := range map[string]bool{
		"client-x":     false,
		"dev":          true, // exists (case-insensitive)
		"dev_agent001": true, // same taskbar id as dev-agent-001
		"bad name":     true,
		"":             true,
		"-leading":     true,
	} {
		if err := s.ValidateNewName(name); (err != nil) != wantErr {
			t.Errorf("ValidateNewName(%q) = %v, want error %v", name, err, wantErr)
		}
	}
}

func TestAppIDMatchesPowerShellStripping(t *testing.T) {
	if got := AppID("dev-agent-001"); got != "Claude.Profile.devagent001" {
		t.Errorf("AppID = %s", got)
	}
}

func TestMergeRefreshKeepsEverything(t *testing.T) {
	s, _ := Parse([]byte(legacyJSON))
	s.Put(Profile{Name: "Extra", DataDir: `D:\x`, ConfigDir: `D:\y`})
	if _, err := s.Merge(testPaths, MergeOptions{}); err != nil {
		t.Fatal(err)
	}
	if names(s) != "Main,Dev,dev-agent-001,Extra" || s.DefaultProfile != "Main" {
		t.Errorf("got %s default=%s", names(s), s.DefaultProfile)
	}
	if p, _ := s.Find("Extra"); p.DataDir != `D:\x` {
		t.Errorf("recorded folder replaced: %+v", p)
	}
}

func TestMergeAddOneKeepsStoredDefault(t *testing.T) {
	s, _ := Parse([]byte(legacyJSON))
	if _, err := s.Merge(testPaths, MergeOptions{Names: []string{"Client"}}); err != nil {
		t.Fatal(err)
	}
	p, ok := s.Find("Client")
	if !ok || p.DataDir != `C:\Users\u\AppData\Roaming\Claude-Client` || p.ConfigDir != `C:\Users\u\.claude-client` {
		t.Errorf("Client = %+v", p)
	}
	if m, _ := s.Find("Main"); !m.IsDefault || s.DefaultProfile != "Main" {
		t.Errorf("stock binding lost: %+v", m)
	}
}

func TestMergeMovingDefaultReisolatesOldOwner(t *testing.T) {
	s, _ := Parse([]byte(legacyJSON))
	if _, err := s.Merge(testPaths, MergeOptions{DefaultProfile: "dev"}); err != nil {
		t.Fatal(err)
	}
	main, _ := s.Find("Main")
	dev, _ := s.Find("Dev")
	if main.IsDefault || main.DataDir != `C:\Users\u\AppData\Roaming\Claude-Main` {
		t.Errorf("Main = %+v", main)
	}
	if !dev.IsDefault || dev.DataDir != testPaths.StockDataDir() || dev.ConfigDir != "" || s.DefaultProfile != "Dev" {
		t.Errorf("Dev = %+v default=%s", dev, s.DefaultProfile)
	}
}

func TestMergeFreshInstall(t *testing.T) {
	s := New()
	if _, err := s.Merge(testPaths, MergeOptions{}); err != nil {
		t.Fatal(err)
	}
	if names(s) != "Main" || s.DefaultProfile != "Main" || !s.Profiles[0].IsDefault {
		t.Errorf("fresh install: %s default=%s", names(s), s.DefaultProfile)
	}
}

func TestMergeUnknownDefaultFails(t *testing.T) {
	s := New()
	if _, err := s.Merge(testPaths, MergeOptions{Names: []string{"A"}, DefaultProfile: "B"}); err == nil {
		t.Error("expected an error for a default that is not a profile")
	}
}

func TestMergeOverrides(t *testing.T) {
	s := New()
	_, err := s.Merge(testPaths, MergeOptions{
		Names: []string{"A"}, DefaultProfile: NoDefault,
		DataDirs: map[string]string{"a": `E:\data`}, ConfigDirs: map[string]string{"A": `E:\cfg`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Find("A"); p.DataDir != `E:\data` || p.ConfigDir != `E:\cfg` || p.IsDefault {
		t.Errorf("A = %+v", p)
	}
}

func TestSamePath(t *testing.T) {
	if !SamePath(`C:\Users\U\AppData\Roaming\Claude\`, `c:\users\u\appdata\roaming\claude`) {
		t.Error("expected equal")
	}
	if SamePath(`C:\a`, "") {
		t.Error("empty path must never match")
	}
}
