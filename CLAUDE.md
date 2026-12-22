# CLAUDE.md — claude-windows-multiprofile

Guidance for Claude Code (or any AI assistant) working in this repository.

## What this project is

A small Windows tool (Go, one program built as two exes) to run **multiple
isolated instances of the Claude Desktop app**, one per account. It does **not**
modify or repackage the Claude app. It only launches the officially installed
MSIX app with Chromium's `--user-data-dir` flag, so each instance gets its own
single-instance lock and its own login. Profiles are opened from one tray icon
and listed in a registry, `bin\profiles.json`.

Remotes: `origin` = github.com/bluebasher/claude-windows-multiprofile (this
fork), `upstream` = github.com/fredless/claude-windows-multiprofile (still the
PowerShell version).

## Core mechanism (do not break this)

1. **Resolve the exe dynamically** (`internal/claude/app.go`). The app lives at
   `C:\Program Files\WindowsApps\Claude_<version>_x64__<hash>\app\Claude.exe`.
   The version changes on every update and WindowsApps can't be listed without
   admin. Look it up on **every** launch in the per-user package repository
   (`HKCU\Software\Classes\Local Settings\...\AppModel\Repository\Packages`,
   `PackageRootFolder`); glob WindowsApps only as a fallback. **Never hard-code
   or cache the versioned path.**

2. **Isolation = a distinct `--user-data-dir`.** Two profiles must never share
   a data folder. That re-merges the accounts.

3. **Launch the exe directly** (`os/exec`), not via MSIX shell activation
   (`shell:AppsFolder\...!Claude`), which doesn't reliably forward
   `--user-data-dir`. Pass arguments separately so `os/exec` quotes paths with
   spaces; a split path makes Chromium create a profile at the truncated path.

4. **Icons point at a stable path, never the versioned exe.** `setup` extracts
   the Claude icon once into `bin\claude.ico` (`win.ExtractIconToICO`: HICON →
   colour bitmap via `GetDIBits` → one 32-bit PNG inside a hand-written `.ico`).
   Pointing anything at the versioned `WindowsApps\Claude_<version>\...\Claude.exe`
   goes blank after the next update deletes that folder. Saving an HICON through
   a "save icon" API keeps only the 1-bit mask (grey icon); don't.

5. **Claude 3.x data move vs. custom profiles.** Claude 3.x moves the stock data
   to `%LOCALAPPDATA%\Claude-Data\<family>` and records it as a
   `.user-data-left.<family>` marker in the folder's MSIX package copy
   (`%LOCALAPPDATA%\Packages\<family>\LocalCache\Roaming\<path>`). A custom
   `--user-data-dir` is honoured (`[user-data-move] stay_chosen_folder` in the
   profile's `main.log`) **only while no such marker exists** for it; 2.x builds
   wrote one into custom profiles too, after which every profile opened the stock
   account. `claude.ClearStaleDataMarker` renames a stale marker to `*.bak`
   before each launch: keep that. Folders outside `%APPDATA%` are immune.

6. **Profile data stays directly under `%APPDATA%`** (`Claude-<name>`): the
   Cowork VM service looks for `rootfs.vhdx` at `%APPDATA%\<folder>\vm_bundles`
   regardless of `--user-data-dir`.

## Second isolation layer (`CLAUDE_CONFIG_DIR`)

`--user-data-dir` isolates the **Claude Desktop login** only. The embedded
Claude Code / Cowork reads `~/.claude` regardless. A profile's `configDir` is
passed as `CLAUDE_CONFIG_DIR` in the launched app's environment (the Claude
Code it spawns inherits it). A profile **without** one gets the variable
**removed** from the environment, so it never inherits another's store. The
stock-login profile has no `configDir` (normal `~\.claude`).

## Taskbar identity

The taskbar groups by **AppUserModelID**. All profiles are the same packaged
`Claude.exe`, so each window is stamped `Claude.Profile.<alnum name>` with a
relaunch command (`claude-profilesw.exe launch "<name>"`), display name and icon
(`win.StampWindows`, via `SHGetPropertyStoreForWindow`). Desktop shortcuts get
the same id (`win.WriteShortcut` with `AppID`). The two **must stay identical**,
and `profiles.AppIDSuffix` must not change: existing pins are keyed on it.

- Stamping is **best-effort** and must never fail a launch.
- Electron creates its window asynchronously: stamping polls, is idempotent,
  and stops ~5 s after the first stamp.
- Grouped mode (`"taskbar": "grouped"`) skips stamping.
- Window **titles** are separate from the id and apply in both modes: the tray
  prefixes every running profile's window title with `<name> · ` every 2 s
  (`win.LabelWindows`, `WM_SETTEXT` with a timeout), keeping Claude's own
  title (`Claude`, or `<conversation> — Claude` once a chat is open), so
  taskbar thumbnails and Alt+Tab tell profiles apart. Window detection
  (`isClaudeWindow`) must keep accepting `Claude`, `* — Claude` and
  `* · Claude`: a window it rejects is neither labelled nor counted as open.
- Windows blocks scripted pinning by design; don't fake it via the `Taskband`
  registry blob.

## Tray + profile registry

- `profiles.json` is the **single source of truth** for which profiles exist.
  Read/write it only through `internal/profiles`, which keeps profile order (the
  menu order), matches names case-insensitively, accepts a UTF-8 BOM (written by
  the PowerShell version) and keeps unknown top-level keys.
- `setup` **merges** (`Store.Merge`): profiles it isn't told about are kept,
  recorded folders are kept, no `--profile` means "refresh what's there". Never
  make a re-run forget a profile.
- Running detection (`claude.Running`): an Electron *main* process =
  `...\app\Claude.exe` without `--type=`; no `--user-data-dir` means the stock
  `%APPDATA%\Claude`. Match on the exe path, never only the image name: Claude
  Code ships its own `claude.exe` under `%APPDATA%\Claude`. Closing Claude's
  window only hides it, so `Instance.Visible` (a visible `Chrome_WidgetWin_*`
  window with a Claude title) separates **open** from **in background**
  (`claude.StateFor`).
- The tray builds its menu fresh on every click (`TrackPopupMenu` with
  `TPM_RETURNCMD`), runs launches in goroutines (they wait for stamping), and
  re-adds its icon on the `TaskbarCreated` message (Explorer restart). One tray
  per session via the named mutex `Local\ClaudeProfilesTray` (the name the
  PowerShell tray used).
- `install.StopTray` stops only trays of **its own** install folder.

## Self-update (`internal/update`)

- The tray checks `releases/latest` of `update.Repo` 15 s after it starts and
  **installs** a newer release then; later checks (every 6 h) only enable the
  **Update to v…** menu item. `claude-profiles update` does the same by hand.
- Only clean release versions (`vX.Y.Z`) auto-install; `git describe` builds get
  the menu item only, `dev` never updates. A release is what `release.yml`
  publishes for a `v*` tag; the asset name (`claude-profiles-<tag>-windows-<arch>.zip`)
  is shared between the two, so keep them in step.
- Hand-over: the tray downloads into `%LOCALAPPDATA%\ClaudeProfiles-update`
  (sha256 checked against GitHub's asset digest), starts the **new** exe's
  `apply-update --wait <tray pid>`, then closes itself. `install.ApplyUpdate`
  waits for it, then runs `Setup` with the install's current choices and
  restarts the tray with `--updated-from` (a balloon). It keeps the router,
  autostart and Start menu shortcut only where they already point at **this**
  install, so updating a test copy never takes them from the real one. On
  failure it restarts the installed tray.
- `apply-update` must stay a command of every future build: the previous
  version always runs the next version's exe with it.

## Two builds of one program

`tools/build` builds `cmd/claude-profiles` twice:
- `claude-profilesw.exe`: `-H windowsgui -X main.gui=true`. It's what
  shortcuts, the Startup entry, taskbar relaunch and the `claude://` handler
  run. It never shows a console. Errors and output go to a message box.
- `claude-profiles.exe`: the console build for terminals.

Started with no arguments, the windowless build runs the tray, or (from a
download that isn't installed yet) offers to run `setup`.

## Conventions

- Go, standard library + `golang.org/x/sys` only. No cgo, no UI frameworks.
- Win32/COM lives in `internal/win` (and the tray's own window code in
  `internal/tray/winapi.go`). COM vtable calls go through `iface.call`, marked
  `//go:uintptrescapes`; convert pointers **inline** in the call
  (`uintptr(unsafe.Pointer(p))`), never in a helper that returns a `uintptr`.
- Keep the pure logic (profiles, command-line parsing, router state) free of
  Win32 calls and unit-tested.
- Must work **without admin rights**: HKCU only, per-user folders only.
- Resolve user folders via `%APPDATA%`, `%USERPROFILE%`, `%LOCALAPPDATA%` and
  known-folder ids. Never hard-code `C:\Users\<name>`.
- Everything idempotent: re-running `setup` just refreshes.
- `gofmt`, `go vet` and `go test` must be clean (CI enforces it).

## Testing changes

```powershell
go vet ./... ; go test ./...
go run ./tools/build
dist\claude-profiles.exe doctor --no-ping        # finds Claude, lists running instances
```

Try setup without touching the real install:

```powershell
dist\claude-profiles.exe setup --install-dir $env:TEMP\cp-test --no-routing --no-tray
& $env:TEMP\cp-test\bin\claude-profiles.exe add zz-test --data-dir $env:TEMP\zz-data --config-dir $env:TEMP\zz-cfg
& $env:TEMP\cp-test\bin\claude-profiles.exe launch zz-test    # opens a signed-out window
& $env:TEMP\cp-test\bin\claude-profiles.exe quit zz-test
```

Do not `arm`, `sign-in` or run `setup` without `--no-routing` from a test copy:
that repoints the user's real `claude://` registration at the test exe. The
tray UI, Settings picker and real sign-ins are covered by
[MANUAL-TEST.md](MANUAL-TEST.md).

## Git workflow

One branch: **`main`**. Commit straight to it; there is no `develop`. Use a
short-lived topic branch + PR only when a change wants review first.

- `ci.yml` (windows-latest): gofmt, vet, test, build, upload the exes.
- `release.yml`: pushing a `v*` tag builds amd64 + arm64 and publishes a GitHub
  release with zips.
- AI-assisted commits are **authored by the repo owner** (the configured git
  identity) with **Claude as the committer**:
  ```bash
  GIT_COMMITTER_NAME="Claude" GIT_COMMITTER_EMAIL="noreply@anthropic.com" git commit -m "..."
  ```

## Out of scope

- Codex / other apps (this repo is Claude-only by design).
- Modifying the Claude app's files or signing/repackaging it.
- Copying session data between profiles (account *switching*): profiles stay
  side by side.
- Anything requiring admin elevation.
