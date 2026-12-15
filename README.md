# claude-windows-multiprofile

Run **several Claude Desktop accounts side by side on Windows**: *Main*, *Dev*,
*Client-X*, as many as you need. Each runs in its own window with its own login,
history, settings and (optionally) its own Claude Code memory. You open all of
them from **one tray icon**, not one shortcut per account.

The official Claude Desktop app (Microsoft Store / claude.ai) supports **one
account at a time** and refuses to open a second window. This repo works around
that with a small, dependency-free PowerShell launcher. It doesn't patch or copy
the app and needs no admin rights.

---

## How it works

Claude Desktop is an **Electron / Chromium** app. Chromium accepts the standard
`--user-data-dir` flag and keys its *single-instance lock* on that directory:

> **Different `--user-data-dir` → different lock → another instance runs,
> signed in to a different account.**

The app ships as an **MSIX package**, so its executable lives under a versioned,
permission-restricted path:

```
C:\Program Files\WindowsApps\Claude_<version>_x64__<hash>\app\Claude.exe
```

The launcher resolves that path each time via `Get-AppxPackage` (so app updates
don't break it) and starts it with the profile's data directory:

```powershell
Claude.exe --user-data-dir="C:\Users\<you>\AppData\Roaming\Claude-Dev"
```

Everything else here is convenience around that one flag: the tray launcher, the
profile registry, per-profile taskbar buttons, the `claude://` login router and
per-profile Claude Code memory.

### Compared to account *switchers*

Tools such as [claude-desktop-swap](https://github.com/FranCalveyra/claude-desktop-swap)
and its tray front end [claude-desktop-switcher](https://github.com/cosmintrica/claude-desktop-switcher)
take the other approach: one Claude window, and a switch closes it, copies the
next account's cookies and storage into place, and restarts it. This repo never
copies session data. Each account keeps its own data folder for good, so:

- all accounts can be **open at the same time**,
- opening one never stops Claude Code sessions running in another,
- nothing depends on Claude's internal file layout beyond `--user-data-dir`.

The cost is memory: each open profile is a full Claude Desktop (roughly
1.5–2 GB).

---

## Requirements

- Windows 10/11
- The official **Claude Desktop app** installed
  ([claude.ai/download](https://claude.ai/download) or the Microsoft Store)
- No admin rights, no Python, no extra dependencies (built-in Windows PowerShell 5.1)

---

## Quick start

```powershell
git clone https://github.com/bluebasher/claude-windows-multiprofile.git
cd claude-windows-multiprofile

# Profiles Main + Dev. -DefaultProfile Main keeps the account the normal Claude
# app is already signed in to; every other profile gets its own isolated login.
powershell -ExecutionPolicy Bypass -File scripts\Setup.ps1 -Profile Main,Dev -DefaultProfile Main
```

Setup installs everything into `%USERPROFILE%\ClaudeProfiles\bin`, registers the
tray launcher (Start menu + start with Windows) and starts it. Then:

1. Click the **Claude icon in the notification area** (it may sit under `^`;
   drag it onto the taskbar to keep it visible).
2. Pick **Main**: your existing account opens, no new sign-in.
3. Pick **Dev**: a fresh window opens; sign in to the other account.

Both windows run at the same time, fully isolated.

> **Which profile owns the stock login?** `-DefaultProfile <name>` names the one
> profile that reuses the app's stock paths (`%APPDATA%\Claude` + the default
> `~\.claude`). It's the same account the regular Start-menu Claude opens. Use
> `-DefaultProfile None` (the default on a first install) to isolate *every*
> profile.

---

## The tray launcher

```
 Claude Profiles
 ───────────────────────────────
 ✓ Main  (stock login)    running ▸
 ✓ Dev                    running ▸
   dev-agent-001                  ▸   Open
   Client-X                       ▸   Sign in (route browser login here)
 ───────────────────────────────      Open data folder
 Add profile...                       ─────────────
 Settings                         ▸   Quit this profile...
 Exit tray
```

- **Left- or right-click** the icon to open the menu. Profiles that are running
  are ticked and bold, and the tooltip shows how many are open.
- **Click a profile** to open it. If it's already running, its window comes to the
  front (Chromium's single-instance lock hands the second launch to the running
  window).
- **Sign in (route browser login here)** arms the `claude://` login router for
  that profile and opens it, so a browser/SSO sign-in lands in the right window.
  See [Signing in](#signing-in-browser--sso-login-routing).
- **Open data folder** opens the profile's `%APPDATA%\Claude-<name>` folder.
- **Quit this profile...** ends that one profile's Claude processes (after
  asking). Claude has no "quit" command another program can send, and closing its
  window only hides it to Claude's own tray icon, so this is the reliable way to
  stop one profile without touching the others.
- **Add profile...** asks for a name and creates `%APPDATA%\Claude-<name>` and
  `~\.claude-<name>`, records them in `profiles.json`, and offers to open the new
  profile to sign in. Nothing else to install or pin.
- **Settings**
  - *One taskbar button per profile* / *Group all profiles in one taskbar
    button*: see [Taskbar](#taskbar).
  - *Start with Windows*: toggles the Startup-folder shortcut.
  - *Edit profiles.json* and *Open install folder*.
- **Exit tray** closes only the tray; Claude windows keep running. Start it again
  from **Start → Claude Profiles**.

The tray reads `profiles.json` every time its menu opens, so a profile added by
`Setup.ps1` shows up without a restart. Only one tray runs per user session.

---

## Managing profiles

All profiles live in one registry, `%USERPROFILE%\ClaudeProfiles\bin\profiles.json`:

```json
{
  "defaultProfile": "Main",
  "taskbar": "separate",
  "profiles": {
    "Main": { "dataDir": "C:\\Users\\you\\AppData\\Roaming\\Claude",     "configDir": "",                            "isDefault": true },
    "Dev":  { "dataDir": "C:\\Users\\you\\AppData\\Roaming\\Claude-Dev", "configDir": "C:\\Users\\you\\.claude-dev", "isDefault": false }
  }
}
```

| Task | How |
|---|---|
| Add a profile | Tray → **Add profile...**, or `Setup.ps1 -Profile <Name>` |
| Refresh after pulling a new version | `Setup.ps1` with no arguments: re-copies the scripts and keeps every profile and setting |
| Remove a profile | `Uninstall.ps1 -Profile <Name>` (add `-RemoveData` to delete its login + memory too) |
| Rename / repoint | Tray → Settings → **Edit profiles.json** |

Re-running `Setup.ps1` never forgets a profile: profiles that aren't named on
the command line are kept as they are.

### Per-profile Claude Code / Cowork memory

`--user-data-dir` isolates the **Claude Desktop login** only. The embedded
**Claude Code / Cowork** reads its memory and settings from `~/.claude` no matter
which window started it. To keep them separate, each isolated profile gets its
own store via `CLAUDE_CONFIG_DIR`. By default that's `~\.claude-<name>`, and
the stock-login profile keeps the normal `~\.claude`. To use a different folder:

```powershell
# A real hashtable, so call the script directly (not via -File):
& .\scripts\Setup.ps1 -Profile Dev -ConfigDir @{ Dev = "$env:USERPROFILE\.claude-dev" }
```

That's also the store a separate `claude` CLI uses if you start it with the same
`CLAUDE_CONFIG_DIR`.

### Desktop shortcuts (optional)

The tray replaces per-profile shortcuts. If you still want them, for example to
pin a profile you use all the time, add `-DesktopShortcuts`. To clear shortcuts
left over from an older install, add `-RemoveDesktopShortcuts`.

---

## Taskbar

The taskbar groups windows by **AppUserModelID (AUMID)**, not by process. Every
profile runs the same packaged `Claude.exe`, so out of the box they'd all fall
into one Claude button. There are two modes, under tray → **Settings**:

- **One taskbar button per profile** (default). Each window is stamped with its
  own id, `Claude.Profile.<Name>`, and labelled `Claude (<Name>)`. A profile
  only takes taskbar space **while it is open**, and you can tell the windows
  apart at a glance.
- **Group all profiles in one taskbar button.** Windows keep the normal Claude
  id and share one button. That saves space, but the thumbnails all read
  "Claude".

A mode change applies to profiles opened afterwards; restart a running profile
to move it.

To keep a profile pinned anyway, right-click its running taskbar button →
**Pin to taskbar**. The window carries a relaunch command, so the pin reopens
the right profile. (Windows blocks scripted pinning, so that click is yours to
make.) With `-DesktopShortcuts`, each `.lnk` gets the same id as its window, so
a pinned shortcut and its running window share one button.

---

## Signing in (browser / SSO login routing)

Browser and SSO sign-ins return to the app through a `claude://` link. With
several profiles running, Windows hands that link to whichever profile owns the
protocol, so a work sign-in can land in the wrong window. The **login router**
fixes that: a `claude://` handler that delivers the *next* sign-in to the
profile you chose.

1. **Once, after Setup**, pick the router in Settings (Setup prints this step):

   > Settings → Apps → Default apps → *Choose defaults by link type* → search
   > `claude` → select **Console Window Host**.

   It's labelled "Console Window Host" because Windows names a handler after the
   first program in its command. If `claude` doesn't appear, reopen Settings.

2. **To sign in**: tray → profile → **Sign in (route browser login here)**, then
   sign in in the window that opens. From a terminal:

   ```powershell
   & "$env:USERPROFILE\ClaudeProfiles\bin\Arm-ClaudeLogin.ps1" -Profile Dev -Launch
   ```

   Arming is one-shot: after the sign-in arrives, the router goes back to the
   stock profile, so a later re-auth can't silently land in the wrong place.

3. **Verify** anytime: `powershell -ExecutionPolicy Bypass -File scripts\Test-ClaudeRouting.ps1`

Without the router (`Setup.ps1 -NoProtocolRouting`), use **Sign in with code**
in the new window, or sign in to one profile at a time with the others closed.

Full mechanics (the UserChoice > MSIX manifest > classic key delivery chain, the
login-loop trap, `route.log` triage) are in
**[docs/PROTOCOL-ROUTING.md](docs/PROTOCOL-ROUTING.md)**.

---

## What gets created

```
%USERPROFILE%\ClaudeProfiles\bin\
├── ClaudeTray.ps1        # the tray launcher
├── tray.vbs              # starts the tray hidden (no console window)
├── ProfileStore.ps1      # reads/writes profiles.json, finds running profiles
├── profiles.json         # THE profile registry (names, folders, settings)
├── Launch-Claude.ps1     # resolves the MSIX exe, launches with --user-data-dir
├── launch.vbs            # runs Launch-Claude.ps1 hidden
├── AppId.ps1             # per-profile taskbar identity (AppUserModelID)
├── ClaudeOpenShim.ps1    # claude:// login router
├── Arm-ClaudeLogin.ps1   # arms the router for the next sign-in
├── target.txt, route.log # router state + log (created on first use)
└── claude.ico            # Claude icon copied to a stable path (survives updates)

Start menu\Programs\Claude Profiles.lnk     # starts the tray
Start menu\Programs\Startup\Claude Profiles.lnk   # ...at login (toggle in tray)

%APPDATA%\                 # profile DATA (must live here, see Cowork below)
├── Claude\                # the stock login (the -DefaultProfile profile)
└── Claude-<Name>\         # one isolated Chromium profile per account

%USERPROFILE%\.claude-<name>\   # per-profile Claude Code memory/settings
```

Everything runs from the copied `bin\`, so you can delete the cloned repo
afterwards.

---

## Usage notes

- **App updates** are handled automatically: the exe path is resolved on every
  launch, and the icon lives at a stable path.
- **Claude 3.x data move.** Claude 3 moves the stock data to
  `%LOCALAPPDATA%\Claude-Data\<family>` and leaves a `.user-data-left.<family>`
  marker. Older builds also wrote that marker into *custom* profiles, after which
  every profile opened the stock account. `Launch-Claude.ps1` renames a stale
  marker to `*.bak` before each launch.
- **Opening the regular Start-menu Claude** uses `%APPDATA%\Claude`, the same
  login as your `-DefaultProfile` profile. The tray recognises that window as
  that profile.

---

## Uninstall

```powershell
# Remove the tray, shortcuts and claude:// router; keep logins + profiles.json:
powershell -ExecutionPolicy Bypass -File scripts\Uninstall.ps1

# ...and delete every isolated profile's data + memory (signs you out):
powershell -ExecutionPolicy Bypass -File scripts\Uninstall.ps1 -RemoveData

# Remove just one profile (tray and router stay):
powershell -ExecutionPolicy Bypass -File scripts\Uninstall.ps1 -Profile Client-X -RemoveData
```

The stock `%APPDATA%\Claude` and `~\.claude` are never deleted. Removing the
router restores stock `claude://` handling, and the Settings choice clears
itself. Pass `-KeepRouting` to leave the router in place.

---

## Troubleshooting

| Symptom | Fix |
|---|---|
| No tray icon | Look under `^` in the notification area. Start it from **Start → Claude Profiles**, or run `powershell -STA -File "$env:USERPROFILE\ClaudeProfiles\bin\ClaudeTray.ps1"` to see errors. |
| "Claude Desktop app not found" | Install it from [claude.ai/download](https://claude.ai/download) and run `Setup.ps1` again. |
| A profile does nothing when clicked | Run `bin\Launch-Claude.ps1 -ProfileDir <dataDir>` in PowerShell to see the error. |
| Two profiles open the same account | Check they have **different** `dataDir`s in `profiles.json`. On Claude 3.x a stale `.user-data-left.*` marker causes this too; launching through the tray clears it. |
| Sign-in lands in the wrong window | Use the tray's **Sign in** item, or check the router with `Test-ClaudeRouting.ps1`. |
| Icon blank or grey | Re-run `Setup.ps1`. If a stale icon lingers: `ie4uinit.exe -show`. |
| **"Failed to start Claude's workspace" / `VHDX file not found`** | The profile's data dir is **outside `%APPDATA%`**, so the Cowork VM service can't find `rootfs.vhdx`. Move it to `%APPDATA%\<name>` and update `profiles.json`. Don't use a junction for `vm_bundles`. The VM service refuses reparse points. |
| **Cowork won't start while another profile has it running** (`HYPERVISOR_SERVICE_ERROR`) | Expected. Only one Cowork VM runs at a time (see below). |

---

## Cowork VM limitations

Claude Desktop's **Cowork** (agentic workspace, scheduled tasks) runs inside a
per-machine **Hyper-V VM**. Two consequences:

1. **Profile data must live directly under `%APPDATA%`.** The VM service
   resolves `rootfs.vhdx` at `%APPDATA%\<dir-name>\vm_bundles` and ignores
   `--user-data-dir`. That's why profiles are `%APPDATA%\Claude-<name>`.
2. **Only one Cowork VM runs at a time.** It isn't scoped per profile, so a
   second profile's Cowork fails while another's VM is up. Chat and login
   isolation are unaffected.

---

## Building a real `.exe` (optional)

```powershell
powershell -ExecutionPolicy Bypass -File scripts\Build-Exe.ps1
# -> dist\ClaudeLauncher.exe  (takes -ProfileDir "<path>")
```

Uses [`ps2exe`](https://github.com/MScholtes/PS2EXE). Unsigned ps2exe binaries
can trip SmartScreen/antivirus, so the `.vbs` launchers are the default.

---

## Credits

- The `--user-data-dir` technique for Claude and the prior art for computing a
  Windows `UserChoice` hash come from
  [Zoltak-Dev/ai-multi-instance](https://github.com/Zoltak-Dev/ai-multi-instance).
- Lineage: [vodongha/claude-desktop-clone](https://github.com/vodongha/claude-desktop-clone)
  (the PowerShell + VBScript launcher) →
  [fredless/claude-windows-multiprofile](https://github.com/fredless/claude-windows-multiprofile)
  (the `claude://` login router) → this fork (tray launcher, profile registry,
  per-profile taskbar buttons, Claude 3.x data-move fix).
- The tray idea was inspired by
  [claude-desktop-switcher](https://github.com/cosmintrica/claude-desktop-switcher).

## Disclaimer

An unofficial community tool. It doesn't modify, repackage or redistribute the
Claude app. It only launches the official installed app with a standard
Chromium command-line flag. Use in line with Anthropic's terms.

## Contributing

`develop` is the integration branch and `master` the stable one. Branch
`feature/*` or `bug/*` off `develop` and open a PR into `develop`. Branch
`hotfix/*` off `master` for urgent fixes. Merging `develop → master` releases,
and `sync-develop.yml` merges `master` back into `develop`. CI runs
PSScriptAnalyzer. See [CLAUDE.md](CLAUDE.md#git-workflow).

## License

[MIT](LICENSE)
