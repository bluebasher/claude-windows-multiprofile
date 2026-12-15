<#
.SYNOPSIS
    Installs isolated Claude Desktop profiles (one per account), a system-tray
    launcher to open any of them, and (optionally) a claude:// login router so
    browser-SSO callbacks land in the profile you intend.

.DESCRIPTION
    For each profile name you pass, this script:
      * binds it to a data directory (and optional Claude Code config dir):
          - the profile named by -DefaultProfile (if any) reuses the STOCK paths
            (%APPDATA%\Claude + the default ~\.claude), i.e. the account the
            normally-installed app is already signed into;
          - every other profile gets a fresh, isolated %APPDATA%\Claude-<name>
            data dir (kept under %APPDATA% so the Cowork VM works -- see the note
            in the loop below) and a ~\.claude-<name> config dir.
        Both are overridable per profile via -DataDir / -ConfigDir hashtables.
      * copies the launcher, tray + router scripts into -InstallDir\bin (so
        everything keeps working even if you delete this repo),
      * writes profiles.json into bin\ -- the profile registry the tray,
        Arm-ClaudeLogin.ps1 and Test-ClaudeRouting.ps1 read. Profiles already
        in it (e.g. added from the tray) are kept, so re-running is a refresh,
      * unless -NoTray: creates a "Claude Profiles" Start-menu shortcut for the
        tray launcher, starts it with Windows (unless -NoTrayAutostart) and
        (re)starts it now,
      * only with -DesktopShortcuts: creates a "Claude (<Name>)" desktop
        shortcut per profile (the pre-tray way of launching; pinnable),
      * unless -NoProtocolRouting: registers a chooseable claude:// handler (the
        shim), then prints the ONE manual Settings step needed to activate it.

    No baked-in assumption about which profile owns the stock paths: pass
    -DefaultProfile None (the default) and every profile is isolated, or name any
    profile to bind it to the stock login.

.PARAMETER Profile
    One or more profile names to create or refresh. Default: the profiles
    already in profiles.json, or Main, Dev on a first install. Profiles in
    profiles.json that are not named here are kept as they are.

.PARAMETER DefaultProfile
    Which declared profile (if any) binds to the STOCK paths (%APPDATA%\Claude +
    default ~\.claude). Use 'None' (default) for no such binding -- every profile
    gets its own isolated dirs. Example: -DefaultProfile Dev makes Dev
    reuse the already-signed-in account and isolates the rest.
    Default: whatever profiles.json already records, else None.

.PARAMETER ReuseDefaultForWork
    DEPRECATED compatibility alias for -DefaultProfile Main. Ignored if
    -DefaultProfile is given explicitly.

.PARAMETER InstallDir
    Where the launcher scripts (bin\) live. Default: %USERPROFILE%\ClaudeProfiles.
    NOTE: profile *data* always lives under %APPDATA%\<...>, not here -- this is
    required for the Cowork VM to start (the native VM service resolves rootfs.vhdx
    under %APPDATA% regardless of --user-data-dir).

.PARAMETER ConfigDir
    Optional hashtable mapping a profile name to a Claude Code / Cowork config
    directory (CLAUDE_CONFIG_DIR), overriding the derived ~\.claude-<name>.

.PARAMETER DataDir
    Optional hashtable mapping a profile name to a data directory, overriding the
    derived %APPDATA%\Claude-<name>. MUST stay directly under %APPDATA% or Cowork
    breaks (see the Cowork note below).

.PARAMETER NoProtocolRouting
    Skip installing/registering the claude:// login router. Use this if you
    prefer to sequence logins manually (log in one account at a time with the
    others closed).

.PARAMETER LoginShortcuts
    Also create a "Claude (<name>) - Sign in" desktop shortcut per profile that
    arms the router for that profile and opens it, ready for a browser login.
    (The tray's "Sign in" item does the same without a shortcut.)

.PARAMETER DesktopShortcuts
    Also create a "Claude (<Name>)" desktop shortcut per profile. Off by default:
    the tray replaces them.

.PARAMETER RemoveDesktopShortcuts
    Delete the "Claude (<Name>)" and "Claude (<Name>) - Sign in" desktop
    shortcuts of every profile (e.g. left over from before the tray existed),
    except the kinds this run is asked to create.

.PARAMETER NoTray
    Do not install, register or start the tray launcher.

.PARAMETER NoTrayAutostart
    Install the tray, but do not start it with Windows.

.EXAMPLE
    .\Setup.ps1
    # First run: profiles Main and Dev, no stock binding, tray installed.
    # Later runs: refreshes the profiles already in profiles.json.

.EXAMPLE
    .\Setup.ps1 -Profile Client
    # Adds (or refreshes) the Client profile; existing profiles are kept.

.EXAMPLE
    .\Setup.ps1 -RemoveDesktopShortcuts
    # Refresh, and clear the old per-profile desktop shortcuts.

.EXAMPLE
    .\Setup.ps1 -Profile Dev,Main -DefaultProfile Dev
    # Dev reuses the stock login; Main is isolated (data + config).

.EXAMPLE
    .\Setup.ps1 -Profile Dev,Client -DefaultProfile Dev `
        -ConfigDir @{ Client = "$env:USERPROFILE\.claude-client" }
#>
[CmdletBinding()]
param(
    [string[]]$Profile,
    [string]$DefaultProfile = 'None',
    [switch]$ReuseDefaultForWork,
    [string]$InstallDir = (Join-Path $env:USERPROFILE 'ClaudeProfiles'),
    [hashtable]$ConfigDir = @{},
    [hashtable]$DataDir = @{},
    [switch]$NoProtocolRouting,
    [switch]$LoginShortcuts,
    [switch]$DesktopShortcuts,
    [switch]$RemoveDesktopShortcuts,
    [switch]$NoTray,
    [switch]$NoTrayAutostart
)

$ErrorActionPreference = 'Stop'
$scriptRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
. (Join-Path $scriptRoot 'ProfileStore.ps1')

# --- existing profile registry (a re-run refreshes, never forgets) ---------
$profilesJson = Join-Path (Join-Path $InstallDir 'bin') 'profiles.json'
$store = Read-ProfileStore -Path $profilesJson
if (-not $Profile) {
    $Profile = if ($store.profiles.Count) { @($store.profiles.Keys) } else { @('Main', 'Dev') }
}
if (-not $PSBoundParameters.ContainsKey('DefaultProfile') -and -not $ReuseDefaultForWork -and
    $store.defaultProfile -and $store.defaultProfile -ne 'None') {
    $DefaultProfile = [string]$store.defaultProfile
}

# --- normalise -Profile ----------------------------------------------------
# `powershell.exe -ExecutionPolicy Bypass -File Setup.ps1 -Profile Main,Dev`
# does NOT parse its arguments: with -File every token is a literal string, so
# "Main,Dev" arrives as ONE array element and -DefaultProfile Main then looks
# like it is "not in -Profile". Split embedded commas back apart (and trim) so
# both the -File and the in-session calling styles behave identically.
$Profile = @($Profile |
    ForEach-Object { $_ -split ',' } |
    ForEach-Object { $_.Trim() } |
    Where-Object { $_ })
if (-not $Profile) { throw "-Profile resolved to no profile names." }

# --- resolve the effective "default" (stock-paths) profile -----------------
# -DefaultProfile wins; -ReuseDefaultForWork is a deprecated alias for 'Main'.
if (-not $PSBoundParameters.ContainsKey('DefaultProfile') -and $ReuseDefaultForWork) {
    $DefaultProfile = 'Main'
    Write-Warning "-ReuseDefaultForWork is deprecated; treating it as -DefaultProfile Main."
} elseif ($PSBoundParameters.ContainsKey('DefaultProfile') -and $ReuseDefaultForWork) {
    Write-Warning "-ReuseDefaultForWork ignored because -DefaultProfile was given explicitly."
}
if ($DefaultProfile -ne 'None' -and $Profile -notcontains $DefaultProfile) {
    # Case-insensitive tolerance: normalise to the declared spelling if it matches.
    # A profile already in profiles.json counts as declared too.
    $known = @($Profile) + @($store.profiles.Keys)
    $hit = $known | Where-Object { $_ -ieq $DefaultProfile } | Select-Object -First 1
    if ($hit) { $DefaultProfile = $hit }
    else { throw "-DefaultProfile '$DefaultProfile' is not in -Profile ($($known -join ', '))." }
}

# Extracts the highest-resolution icon out of an .exe into a standalone .ico.
# This is what makes shortcut icons survive app updates: the Claude .exe lives
# under C:\Program Files\WindowsApps\Claude_<version>__...\app\Claude.exe, and
# that <version> folder is DELETED whenever Claude auto-updates. A shortcut whose
# IconLocation points straight at that versioned path goes blank after the next
# update + icon-cache rebuild (typically noticed after a reboot). Copying the
# icon once to a stable file under bin\ and pointing every shortcut there avoids
# the dangling path entirely.
function Export-AppIcon {
    param([string]$ExePath, [string]$IcoPath, [int]$Size = 256)
    Add-Type -AssemblyName System.Drawing
    $sig = @'
[DllImport("user32.dll", CharSet=CharSet.Unicode)]
public static extern int PrivateExtractIcons(string lpszFile, int nIconIndex, int cxIcon, int cyIcon, IntPtr[] phicon, int[] piconid, int nIcons, int flags);
[DllImport("user32.dll")]
public static extern bool DestroyIcon(IntPtr hIcon);
'@
    $api = Add-Type -MemberDefinition $sig -Name 'IconExtract' -Namespace 'Win32Native' -PassThru

    # Writes a 32-bit, full-colour, PNG-compressed .ico (Vista+ format) from a
    # Bitmap. We deliberately do NOT use Icon.Save(): saving an Icon created from
    # an HICON drops the colour plane and writes only the 1-bit AND mask, which is
    # why the icon came out grey. Rendering to a Bitmap and packing the PNG
    # ourselves preserves colour and alpha.
    function Write-IcoFromBitmap {
        param([System.Drawing.Bitmap]$Bmp, [string]$Path)
        $ms = New-Object System.IO.MemoryStream
        $Bmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
        $png = $ms.ToArray(); $ms.Dispose()
        $fs = [System.IO.File]::Open($Path, [System.IO.FileMode]::Create)
        $bw = New-Object System.IO.BinaryWriter($fs)
        $bw.Write([uint16]0)            # reserved
        $bw.Write([uint16]1)            # type = icon
        $bw.Write([uint16]1)            # image count
        $dim = if ($Bmp.Width -ge 256) { 0 } else { [byte]$Bmp.Width }   # 0 means 256
        $bw.Write([byte]$dim)           # width
        $bw.Write([byte]$dim)           # height
        $bw.Write([byte]0)              # palette count
        $bw.Write([byte]0)              # reserved
        $bw.Write([uint16]1)            # colour planes
        $bw.Write([uint16]32)           # bits per pixel
        $bw.Write([uint32]$png.Length)  # image size
        $bw.Write([uint32]22)           # offset = 6 (dir) + 16 (entry)
        $bw.Write($png)
        $bw.Flush(); $bw.Close()
    }

    $h = New-Object IntPtr[] 1
    $id = New-Object int[] 1
    try {
        $n = $api::PrivateExtractIcons($ExePath, 0, $Size, $Size, $h, $id, 1, 0)
        if ($n -gt 0 -and $h[0] -ne [IntPtr]::Zero) {
            $ico = [System.Drawing.Icon]::FromHandle($h[0])
            $bmp = $ico.ToBitmap()       # full 32bpp colour + alpha
            Write-IcoFromBitmap -Bmp $bmp -Path $IcoPath
            $bmp.Dispose(); $ico.Dispose()
            return $true
        }
    } catch {
    } finally {
        if ($h[0] -ne [IntPtr]::Zero) { $api::DestroyIcon($h[0]) | Out-Null }
    }
    # Fallback: managed helper (lower-res, but still full colour and a stable file).
    try {
        $ico = [System.Drawing.Icon]::ExtractAssociatedIcon($ExePath)
        $bmp = $ico.ToBitmap()
        Write-IcoFromBitmap -Bmp $bmp -Path $IcoPath
        $bmp.Dispose(); $ico.Dispose()
        return $true
    } catch { return $false }
}

# --- Verify the Claude Desktop app is installed and find its icon ---------
$pkg = Get-AppxPackage -Name '*Claude*' -ErrorAction SilentlyContinue |
    Sort-Object Version -Descending | Select-Object -First 1
if (-not $pkg) {
    throw "Claude Desktop app not found. Install it from https://claude.ai/download (or the Microsoft Store) first."
}
$iconExe = Join-Path $pkg.InstallLocation 'app\Claude.exe'
Write-Host "Found Claude $($pkg.Version) at $($pkg.InstallLocation)" -ForegroundColor Green

# --- Copy launcher + router scripts to a stable location -------------------
$binDir = Join-Path $InstallDir 'bin'
New-Item -ItemType Directory -Force -Path $binDir | Out-Null
foreach ($f in 'Launch-Claude.ps1', 'launch.vbs', 'AppId.ps1', 'ProfileStore.ps1',
               'ClaudeTray.ps1', 'tray.vbs', 'ClaudeOpenShim.ps1', 'Arm-ClaudeLogin.ps1') {
    Copy-Item (Join-Path $scriptRoot $f) $binDir -Force
}
$vbs         = Join-Path $binDir 'launch.vbs'
$shimPath    = Join-Path $binDir 'ClaudeOpenShim.ps1'
$armPath     = Join-Path $binDir 'Arm-ClaudeLogin.ps1'

# --- Extract the Claude icon to a STABLE path (survives app updates) -------
# See Export-AppIcon above for why pointing IconLocation at the versioned
# WindowsApps .exe makes icons disappear after updates/reboots.
$icoPath = Join-Path $binDir 'claude.ico'
if (Export-AppIcon -ExePath $iconExe -IcoPath $icoPath) {
    $iconLocation = "$icoPath,0"
    Write-Host "Extracted stable icon to $icoPath" -ForegroundColor Green
} else {
    # Last resort: fall back to the versioned exe (may go blank after an update).
    $iconLocation = "$iconExe,0"
    Write-Warning "Could not extract a standalone icon; falling back to the app exe (icon may break after updates)."
}

# --- Per-profile taskbar identity helper -----------------------------------
# Provides Set-ShortcutAppId / Set-WindowAppId. Without it the shortcuts still
# work, they just all share one taskbar button.
. (Join-Path $binDir 'AppId.ps1')

# --- Create/refresh each profile (+ optional desktop shortcuts) ------------
$desktop = [Environment]::GetFolderPath('Desktop')
$wsh = New-Object -ComObject WScript.Shell
$profileMap = $store.profiles

# Optional "Sign in" shortcut: arm the router for a profile, then launch it.
function New-SignInShortcut {
    param([string]$Name)
    $signLnk = Join-Path $desktop "Claude ($Name) - Sign in.lnk"
    $ssc = $wsh.CreateShortcut($signLnk)
    $ssc.TargetPath = Join-Path $env:WINDIR 'System32\WindowsPowerShell\v1.0\powershell.exe'
    $ssc.Arguments = '-NoProfile -ExecutionPolicy Bypass -File "{0}" -Profile "{1}" -Launch' -f $armPath, $Name
    $ssc.IconLocation = $iconLocation
    $ssc.Description = "Arm the claude:// router for the $Name profile, then open it to sign in"
    $ssc.WorkingDirectory = $binDir
    $ssc.Save()
    Write-Host "  -> created sign-in shortcut: $signLnk" -ForegroundColor Cyan
}

# Only one profile may own the stock paths: if the default moved, re-isolate
# the previous owner (it keeps its name, gets its own Claude-<name> dirs).
foreach ($other in @($profileMap.Keys)) {
    if ($profileMap[$other].isDefault -and -not ($DefaultProfile -ne 'None' -and $other -ieq $DefaultProfile)) {
        $profileMap[$other] = Get-DerivedProfilePaths -Name $other
        Write-Warning "[$other] no longer owns the stock login; it now uses $($profileMap[$other].dataDir)."
    }
}

# NOTE: the per-profile locals below are deliberately NOT called $dataDir /
# $configDir. PowerShell variable names are case-INSENSITIVE, so those would be
# the very same variables as the [hashtable]$DataDir / $ConfigDir parameters and
# assigning a path string to them throws "Cannot convert ... to Hashtable".
foreach ($name in $Profile) {
    $isDefault = ($DefaultProfile -ne 'None' -and $name -ieq $DefaultProfile)

    if ($isDefault) {
        $profileData   = Join-Path $env:APPDATA 'Claude'
        $profileConfig = ''   # stock ~\.claude; do NOT set CLAUDE_CONFIG_DIR
        Write-Host "  [$name] reuses the stock login at $profileData"
    } elseif ($profileMap.Contains($name) -and -not $profileMap[$name].isDefault) {
        # Already registered (by an earlier run or the tray): keep its folders.
        $profileData   = $profileMap[$name].dataDir
        $profileConfig = $profileMap[$name].configDir
        Write-Host "  [$name] existing profile at $profileData"
    } else {
        # IMPORTANT: isolated profiles must live directly under %APPDATA% (NOT an
        # arbitrary folder such as -InstallDir). Claude Desktop's "Cowork" feature
        # runs its agent inside a Hyper-V VM, and the native VM service resolves
        # the VM image (rootfs.vhdx) at %APPDATA%\<dir-name>\vm_bundles -- it
        # ignores --user-data-dir. If the data dir lives elsewhere, Electron
        # provisions the VM under the data dir but the VM service looks under
        # %APPDATA% and dies with "VHDX file not found". Deriving
        # %APPDATA%\Claude-<name> satisfies this by construction.
        $derived       = Get-DerivedProfilePaths -Name $name
        $profileData   = $derived.dataDir
        $profileConfig = $derived.configDir
        Write-Host "  [$name] isolated profile at $profileData"
    }

    # Per-profile overrides.
    if ($DataDir.ContainsKey($name))   { $profileData   = $DataDir[$name] }
    if ($ConfigDir.ContainsKey($name)) { $profileConfig = $ConfigDir[$name] }

    New-Item -ItemType Directory -Force -Path $profileData | Out-Null
    if ($profileConfig) {
        New-Item -ItemType Directory -Force -Path $profileConfig | Out-Null
        Write-Host "      memory/config dir: $profileConfig"
    }

    $profileMap[$name] = [ordered]@{
        dataDir   = $profileData
        configDir = $profileConfig
        isDefault = [bool]$isDefault
    }

    if ($LoginShortcuts -and -not $NoProtocolRouting) { New-SignInShortcut -Name $name }
    if (-not $DesktopShortcuts) { continue }

    # Desktop launch shortcut. The 3rd wscript argument is the profile name,
    # which is what gives this instance its own taskbar button (see AppId.ps1);
    # the 2nd is passed empty for the stock-paths profile, which has no config dir.
    $lnkPath = Join-Path $desktop "Claude ($name).lnk"
    $sc = $wsh.CreateShortcut($lnkPath)
    $sc.TargetPath = Join-Path $env:WINDIR 'System32\wscript.exe'
    $sc.Arguments = '"{0}" "{1}" "{2}" "{3}"' -f $vbs, $profileData, $profileConfig, $name
    $sc.IconLocation = $iconLocation
    $sc.Description = "Claude Desktop - $name profile"
    $sc.WorkingDirectory = $binDir
    $sc.Save()

    # Stamp the SAME AppUserModelID the launched window will get, so pinning
    # this shortcut and running the profile produce ONE taskbar button, not two.
    $appId = 'Claude.Profile.' + ($name -replace '[^A-Za-z0-9]', '')
    try {
        Set-ShortcutAppId -Path $lnkPath -AppId $appId
        Write-Host "  -> created shortcut: $lnkPath  [taskbar id: $appId]" -ForegroundColor Cyan
    } catch {
        Write-Warning "  Shortcut created, but its taskbar identity could not be set: $_"
        Write-Host "  -> created shortcut: $lnkPath" -ForegroundColor Cyan
    }
}

# --- Write profiles.json (shared contract for tray/Arm/Test scripts) -------
$store.defaultProfile = $DefaultProfile
$store.profiles       = $profileMap
Save-ProfileStore -Store $store -Path $profilesJson
Write-Host "Wrote profile map: $profilesJson ($($profileMap.Count) profiles)"

# --- Old per-profile desktop shortcuts --------------------------------------
$leftover = @(foreach ($name in $profileMap.Keys) {
    foreach ($suffix in '', ' - Sign in') {
        $lnk = Join-Path $desktop "Claude ($name)$suffix.lnk"
        $wanted = if ($suffix) { $LoginShortcuts } else { $DesktopShortcuts }
        if ((Test-Path $lnk) -and -not $wanted) { $lnk }
    }
})
if ($RemoveDesktopShortcuts) {
    foreach ($lnk in $leftover) {
        Remove-Item $lnk -Force
        Write-Host "  removed desktop shortcut: $lnk" -ForegroundColor Yellow
    }
} elseif ($leftover -and -not $NoTray) {
    Write-Host ""
    Write-Host "The tray now launches every profile. These desktop shortcuts are no longer needed:" -ForegroundColor Yellow
    $leftover | ForEach-Object { Write-Host "  $_" }
    Write-Host "Re-run with -RemoveDesktopShortcuts to delete them (unpin taskbar copies by hand)."
}

# --- Tray launcher ----------------------------------------------------------
if (-not $NoTray) {
    New-TrayShortcut -Path (Get-TrayShortcutPath -Kind StartMenu) -BinDir $binDir
    Write-Host "Start-menu shortcut: $(Get-TrayShortcutPath -Kind StartMenu)" -ForegroundColor Cyan
    $startupLnk = Get-TrayShortcutPath -Kind Startup
    if ($NoTrayAutostart) {
        if (Test-Path $startupLnk) { Remove-Item $startupLnk -Force }
    } else {
        New-TrayShortcut -Path $startupLnk -BinDir $binDir
        Write-Host "Starts with Windows: $startupLnk" -ForegroundColor Cyan
    }

    # Restart so a refreshed ClaudeTray.ps1 takes effect. Only the tray's own
    # PowerShell process is stopped; Claude windows are untouched.
    Get-TrayProcess | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
    Start-Process -FilePath (Join-Path $env:WINDIR 'System32\wscript.exe') `
        -ArgumentList ('"{0}"' -f (Join-Path $binDir 'tray.vbs'))
    Write-Host "Tray launcher started: look for the Claude icon in the notification area (it may be under '^')." -ForegroundColor Green
}

# --- Register the claude:// login router (unless opted out) ----------------
if ($NoProtocolRouting) {
    Write-Host ""
    Write-Host "Protocol routing skipped (-NoProtocolRouting). Sequence logins manually:" -ForegroundColor Yellow
    Write-Host "  log into one account at a time with the other profiles closed."
} else {
    # Command that Windows will run for a claude:// activation. It MUST embed a
    # LITERAL expanded path -- Set-ItemProperty writes REG_SZ, which does not
    # expand %USERPROFILE%-style variables.
    $cmd = "conhost --headless powershell -NoProfile -ExecutionPolicy Bypass -File `"$shimPath`" -Url `"%1`""

    # Back up any pre-existing classic-key command ONCE, before it can be
    # overwritten later by Arm-ClaudeLogin.ps1. This preserves (e.g.) a leftover
    # Squirrel registration so Uninstall.ps1 can restore it. Idempotent: only
    # writes 'backup' if it isn't already present.
    $classicCmdKey = 'HKCU:\Software\Classes\claude\shell\open\command'
    if (Test-Path $classicCmdKey) {
        # '' names the key's default value; 'backup' is our named backup slot.
        $existing  = (Get-Item $classicCmdKey).GetValue('', $null)
        $hasBackup = (Get-Item $classicCmdKey).GetValue('backup', $null)
        if ($existing -and -not $hasBackup -and $existing -ne $cmd) {
            Set-ItemProperty $classicCmdKey 'backup' $existing
            Write-Host "Backed up existing claude:// classic-key command to its 'backup' value."
        }
    }

    # ProgId the chooser will point at.
    New-Item 'HKCU:\Software\Classes\ClaudeShim.claude\shell\open\command' -Force | Out-Null
    Set-ItemProperty 'HKCU:\Software\Classes\ClaudeShim.claude' '(Default)' 'URL:Claude Protocol'
    Set-ItemProperty 'HKCU:\Software\Classes\ClaudeShim.claude' 'URL Protocol' ''
    Set-ItemProperty 'HKCU:\Software\Classes\ClaudeShim.claude\shell\open\command' '(Default)' $cmd

    # Register an "application" exposing the claude protocol (Default Apps eligibility).
    New-Item 'HKCU:\Software\ClaudeShim\Capabilities\URLAssociations' -Force | Out-Null
    Set-ItemProperty 'HKCU:\Software\ClaudeShim\Capabilities' 'ApplicationName' 'Claude Login Router'
    Set-ItemProperty 'HKCU:\Software\ClaudeShim\Capabilities' 'ApplicationDescription' 'Routes claude:// logins to the chosen profile'
    Set-ItemProperty 'HKCU:\Software\ClaudeShim\Capabilities\URLAssociations' 'claude' 'ClaudeShim.claude'
    New-Item 'HKCU:\Software\RegisteredApplications' -Force -ErrorAction SilentlyContinue | Out-Null
    Set-ItemProperty 'HKCU:\Software\RegisteredApplications' 'ClaudeShim' 'Software\ClaudeShim\Capabilities'

    Write-Host ""
    Write-Host "============================================================" -ForegroundColor Yellow
    Write-Host " ONE MANUAL STEP to activate claude:// login routing" -ForegroundColor Yellow
    Write-Host "============================================================" -ForegroundColor Yellow
    Write-Host " Windows only lets a user (not a script) pick the default"
    Write-Host " handler for a protocol. Do this once:"
    Write-Host ""
    Write-Host "   Settings > Apps > Default apps >"
    Write-Host "     'Choose defaults by link type' > search 'claude' >"
    Write-Host "     select 'Console Window Host'."
    Write-Host ""
    Write-Host " Why 'Console Window Host'? Settings labels a handler after the"
    Write-Host " first exe in its command (here 'conhost'), not our app name."
    Write-Host " This is cosmetic -- it is still the Claude login router."
    Write-Host ""
    Write-Host " If 'claude' doesn't appear, close and reopen Settings"
    Write-Host " (it caches the registered-applications list)."
    Write-Host ""
    Write-Host " Then verify with:  scripts\Test-ClaudeRouting.ps1" -ForegroundColor Cyan
    Write-Host "============================================================" -ForegroundColor Yellow
    Write-Host ""
    Write-Host " To route a login:  bin\Arm-ClaudeLogin.ps1 -Profile <name> -Launch"
}

if ($DesktopShortcuts) {
Write-Host ""
Write-Host "============================================================" -ForegroundColor Yellow
Write-Host " Pinning to the taskbar" -ForegroundColor Yellow
Write-Host "============================================================" -ForegroundColor Yellow
Write-Host " Windows deliberately blocks scripted taskbar pinning, so this"
Write-Host " last bit is a right-click. Each shortcut now carries its own"
Write-Host " AppUserModelID, so a pinned icon and that profile's running"
Write-Host " window share ONE button instead of splitting in two:"
Write-Host ""
Write-Host "   Right-click 'Claude (<name>)' on the Desktop > Pin to taskbar"
Write-Host "   (Windows 11: 'Show more options' first, if needed)"
Write-Host ""
Write-Host " Or, with a profile already running: right-click its taskbar"
Write-Host " button > Pin to taskbar. That works too -- each window is"
Write-Host " stamped with a relaunch command for its own profile."
Write-Host "============================================================" -ForegroundColor Yellow
}
Write-Host ""
if ($NoTray) {
    Write-Host "Done. Open each profile and sign in to the matching account." -ForegroundColor Green
} else {
    Write-Host "Done. Click the Claude tray icon, pick a profile, and sign in to the matching account." -ForegroundColor Green
    Write-Host "Tip: add more profiles straight from the tray (Add profile...)."
}
Write-Host "Tip: opening a running profile again just focuses its window (single instance per profile)."
