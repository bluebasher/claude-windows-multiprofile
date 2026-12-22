# Manual test checklist

`go test ./...` covers the pure logic (profiles.json merging, command-line
parsing, router state). It can't exercise the tray UI, MSIX activation,
taskbar ids or the Settings default-app picker, so run this on a real machine
after changing those parts. Substitute your own values:

| Placeholder | Meaning | Example |
|---|---|---|
| `<DEFAULT>` | profile bound to the stock login | `Main` |
| `<ISOLATED>` | an isolated profile | `Dev` |
| `<ISOLATED_DIR>` | its data folder | `%APPDATA%\Claude-Dev` |
| `<BIN>` | install folder | `%USERPROFILE%\ClaudeProfiles\bin` |

Build first: `go run ./tools/build` → `dist\claude-profiles.exe` + `dist\claude-profilesw.exe`.

To try things without touching the real install, use
`dist\claude-profiles.exe setup --install-dir %TEMP%\cp-test --no-routing --no-tray`
and run that copy's exes. Only one tray runs per session, so exit the real one first.

---

## 0. Prerequisite

- [ ] `dist\claude-profiles.exe doctor --no-ping` finds the MSIX Claude package and
      shows no Squirrel-leftover warning (or you accept it).

## 1. Fresh setup / upgrade from the PowerShell version

- [ ] `dist\claude-profiles.exe setup --profile <DEFAULT>,<ISOLATED> --default-profile <DEFAULT>`
      completes without errors and without an admin prompt.
- [ ] `<BIN>` holds `claude-profiles.exe`, `claude-profilesw.exe`, `claude.ico`
      (full colour) and `profiles.json`; no `.ps1`/`.vbs` files are left.
- [ ] Upgrading: profiles from the old `profiles.json` are all still listed
      (`claude-profiles list`), and any old desktop shortcuts or taskbar pins
      now point at `claude-profilesw.exe` (setup prints "Updated old shortcut").
- [ ] The tray icon appears; Start menu has **Claude Profiles**; it is in the
      Startup folder.

## 2. Tray

- [ ] Left- and right-click both open the menu; profiles with a window are
      ticked and marked "open"; the tooltip counts them.
- [ ] Close a profile's window (X): the menu now shows it "in background",
      unticked, still under **Quit**. Clicking it brings the window back.
- [ ] Clicking a stopped profile opens it; clicking a running one brings its
      window forward (no second window).
- [ ] Each profile's window has its own taskbar button labelled
      `Claude (<name>)`; pinning it and clicking the pin reopens that profile.
- [ ] **Quit ▸ <name>** asks, then ends only that profile.
- [ ] **Add profile...** rejects `bad name` and an existing name; a good name
      creates `%APPDATA%\Claude-<name>` + `~\.claude-<name>` and offers to open it.
- [ ] **Settings ▸ Group all profiles...**: a profile opened afterwards joins
      the stock Claude taskbar button. Switch back.
- [ ] **Start with Windows** toggles the Startup shortcut.
- [ ] Restart Explorer (`Stop-Process -Name explorer`): the tray icon comes back.

## 3. Armed routing with several profiles running

- [ ] In Settings > Apps > Default apps > link type `claude`, pick
      **claude-profilesw**. `claude-profiles doctor` then shows
      `UserChoice: ClaudeShim.claude` and the ping probe logs a fresh line.
- [ ] Tray **Sign in to ▸ <ISOLATED>**, then complete a browser/SSO login.
- [ ] The callback lands in the **<ISOLATED>** window.
- [ ] `<BIN>\target.txt` reads `default` again; `route.log` ends with
      `<ISOLATED_DIR> <- claude://…`.

## 4. Unarmed = safe resting state

- [ ] Without arming, `Start-Process "claude://test/ping"` logs
      `default <- claude://test/ping`.

## 5. Spaces in the data path

- [ ] `claude-profiles add "ClientA" --data-dir "%APPDATA%\Claude Client A"`, then open it.
- [ ] `claude-profiles doctor` lists the instance with the **full** path.

## 6. Uninstall

- [ ] `claude-profiles uninstall` stops the tray and removes its shortcuts and
      the router registry entries (`HKCU\Software\Classes\ClaudeShim.claude`,
      `HKCU\Software\ClaudeShim`, `RegisteredApplications\ClaudeShim`); the
      classic `claude` key is restored from backup or removed.
- [ ] Profile data folders and `profiles.json` are still there.
- [ ] A normal `claude://` login works through the app's own registration.
- [ ] `claude-profiles uninstall --remove-data` also deletes isolated profile
      folders, but **never** `%APPDATA%\Claude` or `~\.claude`.

## 7. Updates

Needs two releases on GitHub (install the older one from its zip).

- [ ] `claude-profiles update --check` reports the newer release.
- [ ] Restart the tray: about 15 s later it exits, comes back, and a
      notification says "Now running <new> (was <old>)". `claude-profiles
      version` shows the new version; profiles, router and autostart are as
      before; open Claude windows were not touched.
- [ ] On an up-to-date install the menu shows a greyed **Up to date (<version>)**.
- [ ] A build from source (`go run ./tools/build`, installed with `setup`)
      does not update itself at startup but shows **Update to <tag>** when a
      newer release exists; clicking it updates.

## 8. Recovery: "Windows reset my UserChoice"

- [ ] Re-pick **claude-profilesw** in Settings, then `claude-profiles doctor`.
