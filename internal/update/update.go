// Package update finds a newer release of this program on GitHub, downloads
// it and hands over to it. The downloaded exe installs itself with
// `apply-update`, which is a regular `setup` that keeps the current settings,
// so an update can never forget a profile.
package update

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Repo is the GitHub repository whose releases are installed.
const Repo = "bluebasher/claude-windows-multiprofile"

// Executable names inside a release zip (same as core.GUIExe / core.ConsoleExe;
// repeated here so this package stays free of the rest of the program).
const (
	guiExe     = "claude-profilesw.exe"
	consoleExe = "claude-profiles.exe"
)

// Release is a published version with the zip for this machine.
type Release struct {
	Tag     string // e.g. v1.2.0
	PageURL string // the release page on GitHub
	Asset   Asset
}

// Asset is one downloadable file of a release.
type Asset struct {
	Name   string
	URL    string
	Digest string // "sha256:<hex>" when GitHub provides it
	Size   int64
}

// Version is a parsed vMAJOR.MINOR.PATCH. Clean is false for builds that are
// not exactly a release (git describe adds "-<n>-g<hash>[-dirty]").
type Version struct {
	Parts [3]int
	Clean bool
}

// ParseVersion accepts v1.2.3, 1.2.3 and git describe forms such as
// v1.2.3-4-gabcdef-dirty. ok is false for anything else ("dev", a bare hash).
func ParseVersion(s string) (v Version, ok bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	core, rest, _ := strings.Cut(s, "-")
	fields := strings.Split(core, ".")
	if len(fields) != 3 {
		return Version{}, false
	}
	for i, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return Version{}, false
		}
		v.Parts[i] = n
	}
	v.Clean = rest == ""
	return v, true
}

// Compare returns -1, 0 or 1 for a < b, a == b, a > b (ignoring Clean).
func (a Version) Compare(b Version) int {
	for i := range a.Parts {
		switch {
		case a.Parts[i] < b.Parts[i]:
			return -1
		case a.Parts[i] > b.Parts[i]:
			return 1
		}
	}
	return 0
}

// IsNewer reports whether the release tag latest is newer than the running
// version current. A build ahead of a tag (v1.2.3-4-g...) counts as that tag,
// so it is offered the next release but never the one it was built after.
func IsNewer(latest, current string) bool {
	l, ok := ParseVersion(latest)
	if !ok || !l.Clean {
		return false
	}
	c, ok := ParseVersion(current)
	return ok && l.Compare(c) > 0
}

// AutoInstallable reports whether the running version may update itself
// without being asked: only exact release builds, never a local build.
func AutoInstallable(current string) bool {
	v, ok := ParseVersion(current)
	return ok && v.Clean
}

// AssetName is the zip release.yml publishes for a tag and architecture.
func AssetName(tag, arch string) string {
	return fmt.Sprintf("claude-profiles-%s-windows-%s.zip", tag, arch)
}

// githubRelease is the part of the GitHub API answer that is used.
type githubRelease struct {
	TagName    string        `json:"tag_name"`
	HTMLURL    string        `json:"html_url"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"`
	Size               int64  `json:"size"`
}

// pick turns an API answer into a Release for arch, or explains why not.
func pick(gr githubRelease, arch string) (*Release, error) {
	if gr.Draft || gr.Prerelease || gr.TagName == "" {
		return nil, errors.New("no published release")
	}
	want := AssetName(gr.TagName, arch)
	for _, a := range gr.Assets {
		if strings.EqualFold(a.Name, want) {
			return &Release{Tag: gr.TagName, PageURL: gr.HTMLURL, Asset: Asset{
				Name: a.Name, URL: a.BrowserDownloadURL, Digest: a.Digest, Size: a.Size,
			}}, nil
		}
	}
	return nil, fmt.Errorf("release %s has no %s", gr.TagName, want)
}

func userAgent(current string) string { return "claude-profiles/" + current }

// Latest asks GitHub for the newest published release.
func Latest(ctx context.Context, current string) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://api.github.com/repos/"+Repo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", userAgent(current))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach GitHub: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errors.New("no release published yet")
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var gr githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&gr); err != nil {
		return nil, fmt.Errorf("unexpected answer from GitHub: %w", err)
	}
	return pick(gr, runtime.GOARCH)
}

// StageDir is where a downloaded update is unpacked. It is emptied on every
// download; the previous update's exe has finished by then.
func StageDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "ClaudeProfiles-update")
}

// Download fetches the release zip, checks its sha256 when GitHub published
// one, and unpacks both exes into StageDir. It returns the windowless exe.
func Download(ctx context.Context, rel *Release, current string) (string, error) {
	dir := StageDir()
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("could not clear %s: %w", dir, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	zipPath := filepath.Join(dir, rel.Asset.Name)
	if err := fetch(ctx, rel.Asset, zipPath, current); err != nil {
		return "", err
	}
	if err := unpack(zipPath, dir); err != nil {
		return "", err
	}
	_ = os.Remove(zipPath)
	return filepath.Join(dir, guiExe), nil
}

func fetch(ctx context.Context, a Asset, dst, current string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent(current))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", resp.Status)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 256<<20))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	if algo, want, ok := strings.Cut(a.Digest, ":"); ok && strings.EqualFold(algo, "sha256") {
		if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
			return fmt.Errorf("%s is damaged (sha256 %s, expected %s)", a.Name, got, want)
		}
	}
	return nil
}

// unpack extracts only the two exes, by base name, so a zip entry can never
// write outside dir.
func unpack(zipPath, dir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("could not open the update: %w", err)
	}
	defer zr.Close()
	found := false
	for _, f := range zr.File {
		name := filepath.Base(filepath.FromSlash(f.Name))
		if !strings.EqualFold(name, guiExe) && !strings.EqualFold(name, consoleExe) {
			continue
		}
		if err := extract(f, filepath.Join(dir, strings.ToLower(name))); err != nil {
			return err
		}
		found = found || strings.EqualFold(name, guiExe)
	}
	if !found {
		return fmt.Errorf("the update has no %s", guiExe)
	}
	return nil
}

func extract(f *zip.File, dst string) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(in, 128<<20))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// Start runs the downloaded exe's `apply-update`, detached. waitPID is a
// process (the tray) that will exit and must be gone before the exes are
// replaced; 0 for none.
func Start(stagedExe, installDir, from string, waitPID int) error {
	args := []string{"apply-update", "--install-dir", installDir, "--from", from}
	if waitPID > 0 {
		args = append(args, "--wait", strconv.Itoa(waitPID))
	}
	cmd := exec.Command(stagedExe, args...)
	cmd.Dir = filepath.Dir(stagedExe)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
