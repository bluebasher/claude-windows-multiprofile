// Package claude finds the installed Claude Desktop (MSIX) app, launches it
// with a profile's --user-data-dir, and tells which profiles are running.
package claude

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// App is the installed Claude Desktop package.
type App struct {
	Exe        string // ...\WindowsApps\Claude_<version>_<arch>__<publisher>\app\Claude.exe
	FullName   string // Claude_<version>_<arch>__<publisher>
	FamilyName string // Claude_<publisher>
	Version    string
}

// ErrNotInstalled means no usable Claude Desktop package was found.
var ErrNotInstalled = errors.New("Claude Desktop is not installed (get it from https://claude.ai/download or the Microsoft Store)")

const packageRepository = `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`

// Find resolves the newest installed Claude package.
//
// The version is part of the install folder and changes on every update, and
// WindowsApps cannot be listed without admin rights, so the path is never
// hard-coded or cached: it is looked up in the per-user package repository
// (what Get-AppxPackage reads) each time. Only if that fails is WindowsApps
// globbed directly.
func Find() (App, error) {
	var candidates []App
	if k, err := registry.OpenKey(registry.CURRENT_USER, packageRepository, registry.ENUMERATE_SUB_KEYS); err == nil {
		names, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, full := range names {
			if !strings.HasPrefix(strings.ToLower(full), "claude_") {
				continue
			}
			root := ""
			if pk, err := registry.OpenKey(registry.CURRENT_USER, packageRepository+`\`+full, registry.QUERY_VALUE); err == nil {
				root, _, _ = pk.GetStringValue("PackageRootFolder")
				pk.Close()
			}
			if root == "" {
				continue
			}
			if app, ok := fromFullName(full, root); ok {
				candidates = append(candidates, app)
			}
		}
	}
	if len(candidates) == 0 {
		matches, _ := filepath.Glob(`C:\Program Files\WindowsApps\Claude_*__*\app\Claude.exe`)
		for _, exe := range matches {
			root := filepath.Dir(filepath.Dir(exe))
			if app, ok := fromFullName(filepath.Base(root), root); ok {
				candidates = append(candidates, app)
			}
		}
	}

	var best *App
	for i := range candidates {
		if _, err := os.Stat(candidates[i].Exe); err != nil {
			continue // a stale repository entry for a removed version
		}
		if best == nil || compareVersions(candidates[i].Version, best.Version) > 0 {
			best = &candidates[i]
		}
	}
	if best == nil {
		return App{}, ErrNotInstalled
	}
	return *best, nil
}

// fromFullName parses Claude_<version>_<arch>_<resource>_<publisherId>.
func fromFullName(full, root string) (App, bool) {
	parts := strings.Split(full, "_")
	if len(parts) != 5 || !strings.EqualFold(parts[0], "Claude") {
		return App{}, false
	}
	return App{
		Exe:        filepath.Join(root, "app", "Claude.exe"),
		FullName:   full,
		FamilyName: parts[0] + "_" + parts[4],
		Version:    parts[1],
	}, true
}

// compareVersions compares dotted numeric versions.
func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
