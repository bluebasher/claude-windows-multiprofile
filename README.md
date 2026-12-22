# claude-windows-multiprofile

Run **several Claude Desktop accounts side by side on Windows**: *Main*, *Dev*,
*Client-X*, as many as you need. Each runs in its own window with its own login,
history, settings and (optionally) its own Claude Code memory. You open all of
them from **one tray icon**, not one shortcut per account.

The official Claude Desktop app (Microsoft Store / claude.ai) supports **one
account at a time** and refuses to open a second window. This is a small
(~8 MB) Go program that works around that. It doesn't patch or copy the app,
needs no admin rights, and has no runtime dependencies.

<p align="center"><img src="docs/tray-menu.png" alt="The tray menu: five profiles, two open and one in the background, with Sign in to, Open data folder, Quit, Add profile, Settings and the update status" width="335"></p>

## What it can do

- **Several accounts open at once.** Each profile is a separate Claude Desktop
  instance with its own login, chats and settings. Run them all at the same
  time; nothing is copied or swapped between them.
- **One tray icon for everything.** Click a profile to open it or bring its
  window forward. The menu shows which profiles are **open** and which are
  still running **in background** after you closed the window.
- **Keep your current login.** Your existing Claude account becomes the
  *stock login* profile, so nothing about it changes. Every other profile is
  isolated.
- **Add profiles in seconds.** **Add profile...** asks for a name and creates
  the folders. Sign in, and you're done.
- **Sign-ins land in the right window.** Browser and SSO logins come back
  through a `claude://` link. **Sign in to ▸** sends the next one to the
  profile you pick, even with several profiles open.
- **Separate Claude Code / Cowork memory.** Each isolated profile gets its own
  `~\.claude-<name>`, so agents in one account never read another account's
  memory or settings.
- **Tell windows apart.** Each profile can have its own taskbar button and pin
  (or share one). Window titles start with the profile name, so taskbar
  thumbnails and Alt+Tab show which is which.
- **Quit one profile** without touching the others (**Quit ▸**).
- **Updates itself.** On startup the tray installs the newest
  [GitHub release](https://github.com/bluebasher/claude-windows-multiprofile/releases).
  Later releases light up **Update to v…** in the menu.
- **Survives Claude updates.** The versioned Claude install path is looked up
  on every launch, and icons point at a stable copy.
- **Safe and small.** No admin rights, nothing in the Claude app is modified,
  one ~8 MB exe, and a command line for everything the menu does.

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

The launcher looks that path up on every launch (in the same per-user package
registry `Get-AppxPackage` reads), so app updates don't break it. Then it starts
the app with the profile's data directory:

```
Claude.exe --user-data-dir=C:\Users\<you>\AppData\Roaming\Claude-Dev
```

Everything else here is convenience around that one flag: the tray launcher, the
profile registry, per-profile taskbar buttons, the `claude://` login router and
per-profile Claude Code memory.

### Compared to account *switchers*

Tools such as [claude-desktop-swap](https://github.com/FranCalveyra/claude-desktop-swap)
and its tray front end [claude-desktop-switcher](https://github.com/cosmintrica/claude-desktop-switcher)
take the other approach: one Claude window, and a switch closes it, copies the
next account's cookies and storage into place, and restarts it. This tool never
copies session data. Each account keeps its own data folder for good, so:

- all accounts can be **open at the same time**,
- opening one never stops Claude Code sessions running in another,
- nothing depends on Claude's internal file layout beyond `--user-data-dir`.

The cost is memory: each open profile is a full Claude Desktop (roughly
1.5–2 GB).

---

## Requirements

- Windows 10/11 (x64 or ARM64)
- The official **Claude Desktop app** installed
  ([claude.ai/download](https://claude.ai/download) or the Microsoft Store)
- No admin rights. To build from source you need [Go](https://go.dev/dl/).

---

## Install

**From a release:** download `claude-profiles-<version>-windows-amd64.zip` from
[Releases](https://github.com/bluebasher/claude-windows-multiprofile/releases),
unzip it, and double-click **`claude-profilesw.exe`**. It offers to install
itself. Your current Claude login becomes the **Main** profile, and a tray icon
appears that starts with Windows.

**From source:**

```powershell
git clone https://github.com/bluebasher/claude-windows-multiprofile.git
cd claude-windows-multiprofile
go run ./tools/build                 # -> dist\claude-profiles.exe + dist\claude-profilesw.exe

# Main keeps the account the normal Claude app is signed in to;
# Dev gets its own isolated login.
dist\claude-profiles.exe setup --profile Main,Dev --default-profile Main
```

`setup` copies itself to `%USERPROFILE%\ClaudeProfiles\bin`, registers the tray
(Start menu + start with Windows) and the `claude://` login router, and starts
the tray. Then:

1. Click the **Claude icon in the notification area** (it may sit under `^`;
   drag it onto the taskbar to keep it visible).
2. Pick **Main**: your existing account opens, no new sign-in.
3. Pick **Dev**: a fresh window opens; sign in to the other account (see
   [Signing in](#signing-in-browser--sso-login-routing)).

Both windows run at the same time, fully isolated. Re-running `setup` is always
safe: it refreshes the install and keeps every profile.

> **Upgrading from the PowerShell version?** Build, then run
> `dist\claude-profiles.exe setup`. It keeps your `profiles.json` and removes
> the old `.ps1`/`.vbs` files. It also repoints any old desktop shortcuts and
> taskbar pins at the new exe, and updates the login router in place, so an
> existing Settings choice keeps working.

---

## The tray launcher

```
 Claude Profiles
 ──────────────────────────────────
 ✓ Main  (stock login)     open
   Dev                     in background
   dev-agent-001
 ──────────────────────────────────
 Sign in to          ▸  Main / Dev / dev-agent-001
 Open data folder    ▸  Main / Dev / dev-agent-001
 Quit                ▸  Main... / Dev...
 Add profile...
 Settings            ▸  One taskbar button per profile
                        Group all profiles in one taskbar button
                        Start with Windows
                        Edit profiles.json / Open install folder
 ──────────────────────────────────
 Update to v1.2.0          (greyed "Up to date (v1.1.0)" when there is none)
 Exit tray
```

- **Left- or right-click** the icon to open the menu. A profile with a window
  showing is ticked and marked **open**. **in background** means you closed its
  window but Claude is still running (closing the window only hides it behind
  Claude's own notification-area icon). The tooltip counts both.
- **Click a profile** to open it. If it's already running, open or in the
  background, its window comes to the front (Chromium's single-instance lock
  hands the second launch to the running instance).
- **Sign in to ▸** arms the `claude://` login router for that profile and opens
  it, so a browser/SSO sign-in lands in the right window.
- **Quit ▸** ends one profile's Claude processes (after asking). Claude has no
  "quit" command another program can send, and closing its window only hides it
  to Claude's own tray icon, so this is the reliable way to stop one profile
  without touching the others.
- **Add profile...** asks for a name and creates `%APPDATA%\Claude-<name>` and
  `~\.claude-<name>`, records them in `profiles.json`, and offers to open the new
  profile to sign in. Nothing else to install or pin.
- **Update to v…** installs the newest
  [GitHub release](https://github.com/bluebasher/claude-windows-multiprofile/releases).
  It is only enabled when there is a newer one. See [Updates](#updates).
- **Exit tray** closes only the tray; Claude windows keep running. Start it again
  from **Start → Claude Profiles**.

The tray reads `profiles.json` every time its menu opens, so changes made from
the command line show up right away. It uses about 17 MB of memory.

---

## Command line

`claude-profiles.exe` (console) and `claude-profilesw.exe` (windowless) are the
same program. Use the first in a terminal. Shortcuts, taskbar pins and
`claude://` links run the second, so no console window ever flashes.

| Command | What it does |
|---|---|
| `list` | profiles, their folders, which are open or in the background |
| `launch <name>` | open a profile or bring it forward |
| `sign-in <name>` | arm the login router for `<name>` and open it |
| `quit <name>` | end one profile's processes |
| `add <name> [--data-dir D] [--config-dir C]` | add an isolated profile |
| `remove <name> [--remove-data]` | remove a profile (and delete its login + memory) |
| `setup [options]` | install or refresh; `claude-profiles help` lists the options |
| `uninstall [--remove-data] [--keep-routing]` | remove tray, shortcuts, router |
| `doctor [--no-ping]` | check the install, the router and running instances |
| `update [--check]` | install the newest GitHub release (`--check`: only report) |

### Updates

The tray checks the GitHub releases 15 seconds after it starts. If there is a
newer version, it installs it right away. After that it checks every 6 hours
and turns on **Update to v…** in the menu when it finds one. An update
downloads the release zip for your CPU, checks its sha256 against the one
GitHub publishes, and runs a normal `setup` from the new exe with your current
choices (router, autostart, every profile). Then it restarts the tray, which
shows a notification with the new version. Claude windows keep running.

Only release builds (`v1.2.3`) update themselves at startup. A build from
source (`v1.2.3-4-gabcdef`) only gets the menu item, and a `dev` build never
updates. A new version reaches other machines when a `v*` tag is pushed (see
[Development](#development)).

### Profiles and `profiles.json`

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

`defaultProfile` names the one profile that reuses the app's stock paths
(`%APPDATA%\Claude` and the normal `~\.claude`). It's the same account the
regular Start-menu Claude opens. `setup --default-profile None` isolates every
profile. The order of `profiles` is the tray's menu order; edit the file to
rename or reorder.

### Per-profile Claude Code / Cowork memory

`--user-data-dir` isolates the **Claude Desktop login** only. The embedded
**Claude Code / Cowork** reads its memory and settings from `~/.claude` no matter
which window started it. To keep them separate, each isolated profile gets its
own store through `CLAUDE_CONFIG_DIR` (`configDir`, by default `~\.claude-<name>`).
The stock-login profile keeps the normal `~\.claude`. A `claude` CLI started
with the same `CLAUDE_CONFIG_DIR` shares that store.

### Desktop shortcuts (optional)

The tray replaces per-profile shortcuts. If you still want them, for example to
pin a profile you use all the time, run `setup --desktop-shortcuts`. To clear
them, run `setup --remove-desktop-shortcuts`.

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
  id and share one button, which saves space.

In both modes, while the tray runs, each profile's window title starts
with its name (`<Name> · Claude`, or `<Name> · <conversation> — Claude`), so the thumbnails you see when hovering the taskbar, and
Alt+Tab, show which window is which profile.

To keep a profile pinned anyway, right-click its running taskbar button →
**Pin to taskbar**. The window carries a relaunch command, so the pin reopens
the right profile. (Windows blocks scripted pinning, so that click is yours to
make.)

---

## Signing in (browser / SSO login routing)

Browser and SSO sign-ins return to the app through a `claude://` link. With
several profiles running, Windows hands that link to whichever profile owns the
protocol, so a work sign-in can land in the wrong window. The **login router**
fixes that: a `claude://` handler that delivers the *next* sign-in to the
profile you chose.

1. **Once, after setup**, pick the router in Settings (setup reminds you):

   > Settings → Apps → Default apps → *Choose defaults by link type* → search
   > `claude` → pick **claude-profilesw**.

   If it doesn't appear, reopen Settings.

2. **To sign in**: tray → **Sign in to ▸ <profile>**, then sign in in the window
   that opens. Or run `claude-profiles sign-in <profile>`.

   Arming is short-lived: the first sign-in link and any retries within 10
   minutes of it go to that profile. After that the router goes back to the
   stock profile, so a later re-auth can't silently land in the wrong place.

3. **Verify** anytime: `claude-profiles doctor`.

Without the router (`setup --no-routing`), use **Sign in with code** in the new
window, or sign in to one profile at a time with the others closed.

Full mechanics (the UserChoice > MSIX manifest > classic key delivery chain, the
login-loop trap, `route.log` triage) are in
**[docs/PROTOCOL-ROUTING.md](docs/PROTOCOL-ROUTING.md)**.

---

## What gets created

```
%USERPROFILE%\ClaudeProfiles\bin\
├── claude-profilesw.exe   # windowless: tray, shortcuts, taskbar, claude:// links
├── claude-profiles.exe    # console: the command line
├── profiles.json          # THE profile registry
├── claude.ico             # Claude icon copied to a stable path (survives updates)
└── target.txt, route.log  # login-router state + log (created on first use)

%LOCALAPPDATA%\ClaudeProfiles-update\  # last downloaded update (replaced each time)

Start menu\Programs\Claude Profiles.lnk            # starts the tray
Start menu\Programs\Startup\Claude Profiles.lnk    # ...at login (toggle in tray)
HKCU\Software\Classes\ClaudeShim.claude            # the claude:// router

%APPDATA%\                 # profile DATA (must live here, see Cowork below)
├── Claude\                # the stock login (the default profile)
└── Claude-<Name>\         # one isolated Chromium profile per account

%USERPROFILE%\.claude-<name>\   # per-profile Claude Code memory/settings
```

---

## Usage notes

- **App updates** are handled automatically: the exe path is looked up on every
  launch, and the icon lives at a stable path.
- **Claude 3.x data move.** Claude 3 moves the stock data to
  `%LOCALAPPDATA%\Claude-Data\<family>` and leaves a `.user-data-left.<family>`
  marker. Older builds also wrote that marker into *custom* profiles, after which
  every profile opened the stock account. Each launch renames a stale marker to
  `*.bak` first.
- **Opening the regular Start-menu Claude** uses `%APPDATA%\Claude`, the same
  login as your default profile. The tray recognises that window as that
  profile.

---

## Uninstall

```powershell
claude-profiles uninstall                 # tray, shortcuts, router; keeps logins + profiles.json
claude-profiles uninstall --remove-data   # ...and deletes every isolated profile's data + memory
claude-profiles remove Client-X --remove-data   # just one profile
```

Then delete `%USERPROFILE%\ClaudeProfiles\bin` (a running program can't delete
itself). The stock `%APPDATA%\Claude` and `~\.claude` are never deleted.
Removing the router restores stock `claude://` handling.

---

## Troubleshooting

| Symptom | Fix |
|---|---|
| No tray icon | Look under `^` in the notification area, or start it from **Start → Claude Profiles**. |
| Anything odd | `claude-profiles doctor` shows the package, registration and running instances. |
| A profile does nothing when clicked | Run `claude-profiles launch <name>` in a terminal to see the error. |
| Two profiles open the same account | Check they have **different** `dataDir`s (`claude-profiles list`). On Claude 3.x a stale `.user-data-left.*` marker causes this too; launching through the tool clears it. |
| Sign-in lands in the wrong window | Use **Sign in to ▸**, and check the router with `claude-profiles doctor`. |
| **"Failed to start Claude's workspace" / `VHDX file not found`** | The profile's data folder is **outside `%APPDATA%`**, so the Cowork VM service can't find `rootfs.vhdx`. Move it to `%APPDATA%\<name>` and update `profiles.json`. Don't use a junction for `vm_bundles`. The VM service refuses reparse points. |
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

## Development

```powershell
go vet ./... ; go test ./...   # unit tests: profiles.json, command lines, router state
go run ./tools/build           # dist\claude-profiles.exe + dist\claude-profilesw.exe
```

The code is in `cmd/claude-profiles` (commands) and `internal/`:

| Package | Purpose |
|---|---|
| `profiles` | profiles.json |
| `claude` | find, launch and quit Claude |
| `router` | `claude://` |
| `install` | setup/uninstall |
| `tray` | tray UI |
| `update` | GitHub release check, download, hand-over |
| `win` | Win32/COM |

The only dependency is `golang.org/x/sys`. The UI parts need a real machine:
see [MANUAL-TEST.md](MANUAL-TEST.md). Everything lives on `main`; pushing a
`v*` tag publishes a release.

---

## Credits

- The `--user-data-dir` technique for Claude and the prior art for computing a
  Windows `UserChoice` hash come from
  [Zoltak-Dev/ai-multi-instance](https://github.com/Zoltak-Dev/ai-multi-instance).
- Lineage: [vodongha/claude-desktop-clone](https://github.com/vodongha/claude-desktop-clone)
  (the original PowerShell launcher) →
  [fredless/claude-windows-multiprofile](https://github.com/fredless/claude-windows-multiprofile)
  (the `claude://` login router) → this fork (rewritten in Go: tray launcher,
  profile registry, per-profile taskbar buttons, Claude 3.x data-move fix).
- The tray idea was inspired by
  [claude-desktop-switcher](https://github.com/cosmintrica/claude-desktop-switcher).

## Disclaimer

An unofficial community tool. It doesn't modify, repackage or redistribute the
Claude app. It only launches the official installed app with a standard
Chromium command-line flag. Use in line with Anthropic's terms.

## License

[MIT](LICENSE)
