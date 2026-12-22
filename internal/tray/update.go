package tray

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/bluebasher/claude-windows-multiprofile/internal/update"
)

const (
	firstCheckDelay = 15 * time.Second // let the network come up after logon
	checkInterval   = 6 * time.Hour
	retryInterval   = 15 * time.Minute // after a failed check
)

// updateState is what the update checker last found; the menu reads it.
type updateState struct {
	mu         sync.Mutex
	checked    bool
	err        error
	latest     *update.Release // newer than this build; nil when up to date
	installing bool
}

func (s *updateState) snapshot() (checked bool, err error, latest *update.Release, installing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checked, s.err, s.latest, s.installing
}

// watchUpdates checks GitHub for a newer release shortly after the tray
// starts and installs it automatically; after that it checks every few hours
// and only offers it in the menu. Development builds are never updated.
func (a *trayApp) watchUpdates() {
	if _, ok := update.ParseVersion(a.opts.Version); !ok {
		return
	}
	time.Sleep(firstCheckDelay)
	atStartup := true
	for {
		rel, err := a.checkUpdate()
		if err != nil {
			time.Sleep(retryInterval)
			continue
		}
		if atStartup && rel != nil && update.AutoInstallable(a.opts.Version) {
			a.installUpdate(rel, false)
		}
		atStartup = false
		time.Sleep(checkInterval)
	}
}

// checkUpdate asks GitHub once and records the answer. It returns the release
// when it is newer than this build.
func (a *trayApp) checkUpdate() (*update.Release, error) {
	rel, err := update.Latest(context.Background(), a.opts.Version)
	if err == nil && !update.IsNewer(rel.Tag, a.opts.Version) {
		rel = nil
	}
	s := &a.updates
	s.mu.Lock()
	s.checked, s.err = true, err
	if err == nil {
		s.latest = rel
	}
	s.mu.Unlock()
	return rel, err
}

// updateItem adds the update entry: enabled only when a newer release is known.
func (a *trayApp) updateItem(b *menuBuilder, menu uintptr) {
	checked, err, latest, installing := a.updates.snapshot()
	_, isRelease := update.ParseVersion(a.opts.Version)
	switch {
	case installing && latest != nil:
		b.item(menu, "Installing "+latest.Tag+"...", mfGrayed, nil)
	case latest != nil:
		rel := latest
		b.item(menu, "Update to "+rel.Tag, 0, func() { go a.installUpdate(rel, true) })
	case !isRelease:
		b.item(menu, "Updates: development build ("+a.opts.Version+")", mfGrayed, nil)
	case !checked:
		b.item(menu, "Checking for updates...", mfGrayed, nil)
	case err != nil:
		b.item(menu, "Update check failed ("+a.opts.Version+")", mfGrayed, nil)
	default:
		b.item(menu, "Up to date ("+a.opts.Version+")", mfGrayed, nil)
	}
}

// installUpdate downloads rel, starts its apply-update and closes this tray
// so its exe can be replaced; the new version starts a fresh tray.
func (a *trayApp) installUpdate(rel *update.Release, asked bool) {
	s := &a.updates
	s.mu.Lock()
	if s.installing {
		s.mu.Unlock()
		return
	}
	s.installing = true
	s.mu.Unlock()

	exe, err := update.Download(context.Background(), rel, a.opts.Version)
	if err == nil {
		err = update.Start(exe, filepath.Dir(a.env.BinDir), a.opts.Version, os.Getpid())
	}
	if err != nil {
		s.mu.Lock()
		s.installing = false
		s.mu.Unlock()
		if asked {
			a.fail("Could not update to "+rel.Tag, err)
		} else {
			a.balloon("Claude Profiles update failed", "Could not install "+rel.Tag+": "+err.Error()+
				"\nTry again from the tray menu.")
		}
		return
	}
	procPostMessageW.Call(uintptr(a.hwnd), wmClose, 0, 0)
}

// balloon shows a notification from the tray icon.
func (a *trayApp) balloon(heading, text string) {
	nid := notifyIconData{hwnd: a.hwnd, id: 1, flags: nifInfo, infoFlags: niifInfo}
	nid.size = uint32(unsafe.Sizeof(nid))
	copy(nid.infoTitle[:len(nid.infoTitle)-1], windows.StringToUTF16(heading))
	copy(nid.info[:len(nid.info)-1], windows.StringToUTF16(text))
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}
