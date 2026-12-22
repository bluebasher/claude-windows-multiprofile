package update

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestParseVersion(t *testing.T) {
	cases := []struct {
		in    string
		parts [3]int
		clean bool
		ok    bool
	}{
		{"v1.2.3", [3]int{1, 2, 3}, true, true},
		{"1.10.0", [3]int{1, 10, 0}, true, true},
		{"v1.0.0-6-ge5140c8", [3]int{1, 0, 0}, false, true},
		{"v1.0.0-6-ge5140c8-dirty", [3]int{1, 0, 0}, false, true},
		{"dev", [3]int{}, false, false},
		{"e5140c8", [3]int{}, false, false},
		{"v1.2", [3]int{}, false, false},
	}
	for _, c := range cases {
		v, ok := ParseVersion(c.in)
		if ok != c.ok || (ok && (v.Parts != c.parts || v.Clean != c.clean)) {
			t.Errorf("ParseVersion(%q) = %+v, %v", c.in, v, ok)
		}
	}
}

func TestIsNewer(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"v1.1.0", "v1.0.0", true},
		{"v1.0.0", "v1.0.0", false},
		{"v1.0.0", "v1.1.0", false},
		{"v1.10.0", "v1.9.9", true},
		{"v2.0.0", "v1.99.99", true},
		{"v1.0.0", "v1.0.0-6-ge5140c8", false}, // built after the tag
		{"v1.0.1", "v1.0.0-6-ge5140c8-dirty", true},
		{"v1.0.1", "dev", false},
		{"v1.0.1-rc1", "v1.0.0", false},
	}
	for _, c := range cases {
		if got := IsNewer(c.latest, c.current); got != c.want {
			t.Errorf("IsNewer(%q, %q) = %v", c.latest, c.current, got)
		}
	}
}

func TestAutoInstallable(t *testing.T) {
	for in, want := range map[string]bool{"v1.0.0": true, "v1.0.0-1-gabc": false, "dev": false} {
		if got := AutoInstallable(in); got != want {
			t.Errorf("AutoInstallable(%q) = %v", in, got)
		}
	}
}

func TestPick(t *testing.T) {
	var gr githubRelease
	gr.TagName = "v1.1.0"
	gr.Assets = append(gr.Assets,
		githubAsset{Name: "claude-profiles-v1.1.0-windows-arm64.zip", BrowserDownloadURL: "arm"},
		githubAsset{Name: "claude-profiles-v1.1.0-windows-amd64.zip", BrowserDownloadURL: "x64"},
	)
	rel, err := pick(gr, "amd64")
	if err != nil || rel.Asset.URL != "x64" || rel.Tag != "v1.1.0" {
		t.Fatalf("pick amd64 = %+v, %v", rel, err)
	}
	if _, err := pick(gr, "386"); err == nil {
		t.Error("pick 386: want an error")
	}
	gr.Prerelease = true
	if _, err := pick(gr, "amd64"); err == nil {
		t.Error("prerelease: want an error")
	}
}

func TestUnpackOnlyTakesTheExes(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "u.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, name := range []string{"claude-profilesw.exe", "sub/claude-profiles.exe", "../evil.exe", "README.md"} {
		w, _ := zw.Create(name)
		w.Write([]byte(name))
	}
	zw.Close()
	f.Close()

	out := filepath.Join(dir, "out")
	os.Mkdir(out, 0o755)
	if err := unpack(zipPath, out); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(out)
	if len(entries) != 2 {
		t.Errorf("unpacked %d files, want the 2 exes", len(entries))
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.exe")); err == nil {
		t.Error("an entry escaped the folder")
	}
}
