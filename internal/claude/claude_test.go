package claude

import (
	"reflect"
	"testing"
)

func TestSplitCommandLine(t *testing.T) {
	cases := map[string][]string{
		`"C:\Program Files\WindowsApps\Claude_1_x64__p\app\Claude.exe" --user-data-dir=C:\Users\u\AppData\Roaming\Claude-Dev`: {
			`C:\Program Files\WindowsApps\Claude_1_x64__p\app\Claude.exe`, `--user-data-dir=C:\Users\u\AppData\Roaming\Claude-Dev`},
		`Claude.exe --user-data-dir="C:\a b\c" "claude://login?x=1"`: {`Claude.exe`, `--user-data-dir=C:\a b\c`, `claude://login?x=1`},
		`a "--user-data-dir=C:\a b"`:                                 {`a`, `--user-data-dir=C:\a b`},
		`a \\server\share b`:                                         {`a`, `\\server\share`, `b`},
		`a "x\"y" "z\\"`:                                             {`a`, `x"y`, `z\`},
		`  a   ""  b `:                                               {`a`, ``, `b`},
	}
	for in, want := range cases {
		if got := SplitCommandLine(in); !reflect.DeepEqual(got, want) {
			t.Errorf("SplitCommandLine(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestFlagValue(t *testing.T) {
	args := []string{"Claude.exe", "--type=renderer", "--User-Data-Dir=C:\\x"}
	if v, ok := flagValue(args, "user-data-dir"); !ok || v != `C:\x` {
		t.Errorf("flagValue = %q %v", v, ok)
	}
	if !hasFlagPrefix(args, "type") || hasFlagPrefix(args, "foo") {
		t.Error("hasFlagPrefix wrong")
	}
}

func TestFromFullName(t *testing.T) {
	app, ok := fromFullName("Claude_19.9903.1.0_x64__pzs8sxrjxfjjc", `C:\Program Files\WindowsApps\Claude_19.9903.1.0_x64__pzs8sxrjxfjjc`)
	if !ok || app.FamilyName != "Claude_pzs8sxrjxfjjc" || app.Version != "19.9903.1.0" ||
		app.Exe != `C:\Program Files\WindowsApps\Claude_19.9903.1.0_x64__pzs8sxrjxfjjc\app\Claude.exe` {
		t.Errorf("fromFullName = %+v %v", app, ok)
	}
	if _, ok := fromFullName("ClaudeHelper_1_x64__p", "x"); ok {
		t.Error("other packages must not match")
	}
}

func TestCompareVersions(t *testing.T) {
	if compareVersions("19.10.0.0", "19.9903.1.0") >= 0 || compareVersions("3.2", "3.2.0") != 0 {
		t.Error("compareVersions wrong")
	}
}

func TestStateFor(t *testing.T) {
	instances := []Instance{
		{PID: 1, DataDir: `C:\Users\u\AppData\Roaming\Claude-Dev`, Visible: false},
		{PID: 2, DataDir: `C:\Users\u\AppData\Roaming\Claude`, Visible: true},
		// A launch hands off to the running instance; while both live, a
		// visible one wins.
		{PID: 3, DataDir: `C:\Users\u\AppData\Roaming\Claude-Work`, Visible: false},
		{PID: 4, DataDir: `c:\users\u\appdata\roaming\claude-work\`, Visible: true},
	}
	for dir, want := range map[string]State{
		`C:\Users\u\AppData\Roaming\Claude-Dev`:  Background,
		`C:\Users\u\AppData\Roaming\Claude`:      Open,
		`C:\Users\u\AppData\Roaming\Claude-Work`: Open,
		`C:\Users\u\AppData\Roaming\Claude-X`:    Stopped,
	} {
		if got := StateFor(instances, dir); got != want {
			t.Errorf("StateFor(%s) = %v, want %v", dir, got, want)
		}
	}
	if Background.String() != "in background" || Open.String() != "open" {
		t.Error("State.String")
	}
}
