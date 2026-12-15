# CLAUDE.md — claude-windows-multiprofile

Guidance for Claude Code (or any AI assistant) working in this repository.

## What this project is

A small Windows tool to run **multiple isolated instances of the Claude Desktop
app**, one per account. It does **not** modify or repackage the Claude app — it
only launches the officially installed MSIX app with Chromium's
`--user-data-dir` flag so each instance gets its own single-instance lock and
its own login. Profiles are opened from one system-tray launcher
(`ClaudeTray.ps1`) driven by a profile registry (`bin\profiles.json`).

Remotes: `origin` = github.com/bluebasher/claude-windows-multiprofile (this
fork), `upstream` = github.com/fredless/claude-windows-multiprofile.

## Core mechanism (do not break this)

1. **Resolve the exe dynamically.** The app is an MSIX package at
   `C:\Program Files\WindowsApps\Claude_<version>_x64__<hash>\app\Claude.exe`.
   The version segment changes on every update, and that folder is
   permission-restricted for directory listing. Always resolve the path via
   `Get-AppxPackage -Name '*Claude*'` and read `.InstallLocation`. Only fall
   back to a `WindowsApps\Claude_*__*\app\Claude.exe` glob if the Appx query
   fails. **Never hard-code the versioned path** — it will break on the next
   update.

2. **Isolation = a distinct `--user-data-dir`.** This is the entire trick. Two
   shortcuts must point at two different data directories. Don't "optimize" by
   sharing a directory — that re-merges the accounts and defeats the tool.

3. **Launch directly via the exe**, not via MSIX shell activation. MSIX
   activation (`shell:AppsFolder\...!Claude`) does not reliably forward the
   `--user-data-dir` argument; launching the exe path does.

4. **Icons must point at a stable path, never the versioned exe.** `Setup.ps1`
   extracts the Claude icon once into `bin\claude.ico` and sets every shortcut's
   `IconLocation` to that file. Setting `IconLocation` to the versioned
   `WindowsApps\Claude_<version>\...\Claude.exe` makes icons go blank after the
   next update deletes that folder. Extract via `PrivateExtractIcons` → render to
   a `Bitmap` → write a 32-bit **PNG-based `.ico`** by hand. Do **not** use
   `Icon.Save()`: saving an icon built from an `HICON` drops the colour plane and
   writes only the 1-bit mask, producing a grey icon.

5. **Claude 3.x data move vs. custom profiles.** Claude 3.x moves the stock
   data to `%LOCALAPPDATA%\Claude-Data\<family>` and records it as a
   `.user-data-left.<family>` marker in the folder's MSIX package copy
   (`%LOCALAPPDATA%\Packages\<family>\LocalCache\Roaming\<leaf>`). A custom
   `--user-data-dir` is honoured (`[user-data-move] stay_chosen_folder` in the
   profile's `main.log`) **only while no such marker exists** for it; 2.x builds
   wrote one into custom profiles too, after which every profile opened the stock
   account. `Launch-Claude.ps1` renames a stale marker to `*.bak` before launch
   -- keep that. Folders outside `%APPDATA%` have no package copy and are immune.

## Optional second isolation layer (`CLAUDE_CONFIG_DIR`)

`--user-data-dir` isolates the **Claude Desktop login** only. The embedded
**Claude Code / Cowork** still reads the shared `~/.claude` store (memory,
settings) regardless of which profile launched it. To isolate that too, a
profile can point `CLAUDE_CONFIG_DIR` at a dedicated directory:

- `Launch-Claude.ps1 -ConfigDir <path>` sets `$env:CLAUDE_CONFIG_DIR` before
  `Start-Process`. The child app (and any `claude-code` it spawns) inherits it.
- `launch.vbs` forwards an optional **2nd argument** as that config dir.
- `Setup.ps1 -ConfigDir @{ Personal = '<path>' }` (a hashtable) wires a profile's
  shortcut to pass the 3rd `wscript` argument.

This is **additive and optional** — omitting it keeps the shared `~/.claude`
store, which is the default. Don't make it mandatory or hard-code a path.

## Taskbar identity (`AppId.ps1`)

The taskbar groups windows by **AppUserModelID**, not by process or command
line. All profiles are the same packaged `Claude.exe`, so without intervention
they collapse into one taskbar button, and a pinned shortcut never lights up
(its target is `wscript.exe`). Each profile therefore gets `Claude.Profile.<Name>`
written into **both** the `.lnk` (`Setup.ps1` -> `Set-ShortcutAppId`) and the
live window (`Launch-Claude.ps1` -> `Set-WindowAppId`). **The two ids must stay
identical** -- if they diverge, a pinned icon and its running window split into
two buttons.

Notes for changes here:
- Stamping is **best-effort**: a failure must never break the launch.
- The window stamp is applied by polling, because Electron creates its window
  asynchronously; keep it idempotent.
- Windows blocks *scripted* taskbar pinning by design. Do not try to fake it by
  writing the `Taskband` registry blob -- print instructions instead.

## Tray launcher + profile registry

- `bin\profiles.json` is the **single source of truth** for which profiles
  exist (`profiles.<Name>.dataDir/configDir/isDefault`, plus top-level
  `defaultProfile` and `taskbar` = `separate|grouped`). Read/write it only via
  `ProfileStore.ps1` (`Read-ProfileStore` / `Save-ProfileStore`), which keeps
  unknown keys. `Arm-ClaudeLogin.ps1` also reads it.
- `Setup.ps1` **merges** into the registry: profiles not named in `-Profile`
  are kept, recorded folders are kept, and with no `-Profile` it refreshes the
  existing set. Never make a re-run forget tray-added profiles.
- `ClaudeTray.ps1` rebuilds its menu from the registry on every open and
  launches only through `launch.vbs` -> `Launch-Claude.ps1`, so exe resolution,
  the marker cleanup and taskbar stamping stay in one place. Don't duplicate
  launch logic in the tray.
- Running detection (`Get-RunningClaudeInstance`): Electron *main* process =
  `...\app\Claude.exe` without `--type=`; no `--user-data-dir` means the stock
  `%APPDATA%\Claude`. Match on the exe path, never just the image name: Claude
  Code ships its own `claude.exe` under `%APPDATA%\Claude`.
- WinForms handlers read their target from the item's `.Tag`. Don't use
  `.GetNewClosure()`: it moves the handler out of script scope and hides the
  script's functions.
- Windows PowerShell 5.1 leaves `$PSScriptRoot` empty in a `param()` default
  under `-File`; resolve script-relative paths in the body.

## Layout

```
scripts/
  Launch-Claude.ps1   # resolve exe + Start-Process with --user-data-dir; -ConfigDir sets CLAUDE_CONFIG_DIR; -ProfileName stamps the taskbar identity
  launch.vbs          # run the .ps1 hidden (no console window); finds the .ps1 next to itself; args: data dir, [config dir], [profile name]
  AppId.ps1           # dot-sourced helper: Set-/Get-ShortcutAppId + Set-WindowAppId (AppUserModelID via IPropertyStore)
  ProfileStore.ps1    # dot-sourced helper: profiles.json read/write, name validation, derived paths, running-instance detection, tray shortcuts
  ClaudeTray.ps1      # system-tray launcher (WinForms NotifyIcon): open/show/sign in/quit per profile, Add profile, settings
  tray.vbs            # starts ClaudeTray.ps1 hidden
  Setup.ps1           # installer: copies scripts to %USERPROFILE%\ClaudeProfiles\bin, extracts bin\claude.ico, merges profiles.json, installs + starts the tray; desktop shortcuts only with -DesktopShortcuts
  Uninstall.ps1       # full: tray, shortcuts, router (data with -RemoveData); with -Profile: just those registry entries
  Arm-ClaudeLogin.ps1, ClaudeOpenShim.ps1, Test-ClaudeRouting.ps1   # claude:// login router (docs/PROTOCOL-ROUTING.md)
  Build-Exe.ps1       # optional: wrap Launch-Claude.ps1 into an .exe via ps2exe
```

## Conventions

- **PowerShell** is the primary language. Keep scripts dependency-free — only
  built-in cmdlets and `WScript.Shell` COM. The only optional external piece is
  `ps2exe` in `Build-Exe.ps1`.
- Scripts must run **without admin rights**.
- Keep everything **idempotent**: re-running `Setup.ps1` should just refresh.
- Resolve user paths via `$env:USERPROFILE`, `$env:APPDATA`, and
  `[Environment]::GetFolderPath('Desktop')` — never hard-code `C:\Users\<name>`.
- Use comment-based help (`.SYNOPSIS` / `.PARAMETER`) on every script.
- **Never name a local the same as a typed parameter.** PowerShell variable
  names are case-insensitive, so `$dataDir = '<path>'` assigns to a
  `[hashtable]$DataDir` parameter and throws a conversion error. Prefix locals
  instead (`$profileData`, `$profileConfig`).
- **`-File` does not parse arguments.** `powershell.exe -File Setup.ps1 -Profile
  A,B` passes the literal string `"A,B"` as one element. `Setup.ps1` splits
  embedded commas back apart; keep that normalisation if you touch the params.

## Testing changes

There is no automated test suite (it's OS/GUI integration). To verify by hand:

```powershell
# 1) Resolve + launch an isolated instance:
.\scripts\Launch-Claude.ps1 -ProfileDir "$env:TEMP\claude-test"

# 2) Confirm it launched with the right flag:
Get-CimInstance Win32_Process -Filter "Name='Claude.exe'" |
    Where-Object { $_.CommandLine -like '*claude-test*' } |
    Select-Object ProcessId, CommandLine
```

A successful run shows `Claude.exe --user-data-dir=...\claude-test` and creates
a populated `claude-test` folder (Local Storage, lockfile, etc.).

To verify config isolation, add `-ConfigDir` and confirm the env var reaches the
child process:

```powershell
.\scripts\Launch-Claude.ps1 -ProfileDir "$env:TEMP\claude-test" -ConfigDir "$env:TEMP\claude-cfg-test"
# The launched process inherits CLAUDE_CONFIG_DIR=...\claude-cfg-test;
# the directory is created if missing.
```

To test Setup / the tray without touching the real install, use a throwaway
`-InstallDir` with `-NoProtocolRouting -NoTray`, then start that copy's tray
directly. A tray that dies at startup shows its error this way:

```powershell
.\scripts\Setup.ps1 -InstallDir "$env:TEMP\cp-test" -NoProtocolRouting -NoTray
powershell -NoProfile -STA -File "$env:TEMP\cp-test\bin\ClaudeTray.ps1"
```

Only one tray runs per session (named mutex), so stop the installed one first.

## Git workflow

Two long-lived branches.

```
feature/* ──┐
bug/*    ──→  develop  →  PR → develop (merged)  →  PR → master
hotfix/* ──────────────────────────────────────→  PR → master
                                                        ↓
                                          develop ← auto-synced by sync-develop.yml
```

| Branch type | Base branch | PR target | When to use |
|---|---|---|---|
| `feature/short-description` | `develop` | `develop` | New feature |
| `bug/short-description` | `develop` | `develop` | Non-urgent fix |
| `hotfix/short-description` | `master` | `master` | Urgent fix |

- **`master` is the stable branch — never commit directly.** Feature/bug work goes through
  `develop`; merge `develop → master` to release. Hotfixes branch from `master` and PR straight to
  it; `develop` picks them up via `sync-develop.yml` (merges `master → develop` after every push to
  `master`). There is no deploy — `master` is just the published, stable state.
- `ci.yml` runs **PSScriptAnalyzer** (errors only) on pushes to `develop` and PRs to `master`.
- Merge with **merge commits** (no squash/rebase). AI-assisted commits are **authored by the
  repo owner** (the configured git identity) with **Claude as the committer**:
  ```bash
  GIT_COMMITTER_NAME="Claude" GIT_COMMITTER_EMAIL="noreply@anthropic.com" git commit -m "..."
  ```

## Out of scope

- Codex / other apps (this repo is Claude-only by design).
- Modifying the Claude app's files or signing/repackaging it.
- Anything requiring admin elevation.
