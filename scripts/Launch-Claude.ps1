<#
.SYNOPSIS
    Launches the Claude Desktop (Windows MSIX) app with an isolated profile.

.DESCRIPTION
    The Claude Desktop app is built on Electron/Chromium, which accepts the
    standard `--user-data-dir` flag. Each distinct data directory gets its own
    Chromium "singleton" lock, so multiple instances — each signed into a
    different account — can run side by side.

    This script resolves the MSIX executable dynamically via Get-AppxPackage so
    it keeps working after the app updates (the WindowsApps path contains a
    version number that changes on every update).

.PARAMETER ProfileDir
    Absolute path to the data directory for this instance. A fresh directory =
    a fresh, isolated login. Point it at "$env:APPDATA\Claude" to reuse the
    account that the normally-installed app is already signed into.

.PARAMETER ProfileName
    Optional display name for this instance ("Dev", "Main", ...). When given,
    the launched window is stamped with its own AppUserModelID
    ("Claude.Profile.<Name>") so the taskbar shows ONE BUTTON PER PROFILE
    instead of merging every profile into a single Claude button, and so the
    button can be pinned and relaunch the right profile. See AppId.ps1.

.PARAMETER NoTaskbarIdentity
    Skip the per-profile taskbar identity stamping described above.

.EXAMPLE
    .\Launch-Claude.ps1 -ProfileDir "$env:USERPROFILE\ClaudeProfiles\personal"

.EXAMPLE
    .\Launch-Claude.ps1 -ProfileDir "$env:APPDATA\Claude-Dev" -ProfileName Dev
    # Same, but the window gets its own taskbar button labelled "Claude (Dev)".
#>
param(
    [Parameter(Mandatory = $true)]
    [string]$ProfileDir,

    # Optional: give this instance its own Claude Code / Cowork config + memory
    # store by pointing CLAUDE_CONFIG_DIR at a dedicated directory. Useful to
    # keep a personal profile's memory separate from a work one.
    [string]$ConfigDir,

    # Give this instance its own taskbar button (see AppId.ps1 for the why).
    [string]$ProfileName,
    [switch]$NoTaskbarIdentity
)

function Show-Error {
    param([string]$Message)
    try {
        Add-Type -AssemblyName PresentationFramework -ErrorAction Stop
        [System.Windows.MessageBox]::Show($Message, 'claude-desktop-clone', 'OK', 'Error') | Out-Null
    } catch {
        Write-Error $Message
    }
}

# 1) Preferred: resolve via the Appx package (robust against version changes).
$exe = $null
try {
    $pkg = Get-AppxPackage -Name '*Claude*' -ErrorAction Stop |
        Sort-Object Version -Descending | Select-Object -First 1
    if ($pkg) {
        $candidate = Join-Path $pkg.InstallLocation 'app\Claude.exe'
        if (Test-Path $candidate) { $exe = $candidate }
    }
} catch { }

# 2) Fallback: scan WindowsApps directly (newest version first).
if (-not $exe) {
    $exe = Get-ChildItem 'C:\Program Files\WindowsApps\Claude_*__*\app\Claude.exe' -ErrorAction SilentlyContinue |
        Sort-Object FullName -Descending | Select-Object -First 1 -ExpandProperty FullName
}

if (-not $exe -or -not (Test-Path $exe)) {
    Show-Error "Claude Desktop app was not found.`n`nInstall it from the Microsoft Store / claude.ai/download first, then run again."
    exit 1
}

# Ensure the isolated data directory exists.
New-Item -ItemType Directory -Force -Path $ProfileDir | Out-Null

# Clear a stale "data moved out" marker so a custom --user-data-dir is honoured.
# Claude 3.x moves the stock data to %LOCALAPPDATA%\Claude-Data\<family> and
# records the move as `.user-data-left.<family>` in the folder's MSIX package
# copy (%LOCALAPPDATA%\Packages\<family>\LocalCache\Roaming\<leaf>). A custom
# folder normally stays put ("stay_chosen_folder"), but NOT once that marker
# exists -- then the profile silently follows the stock data and every profile
# opens the same account. Older builds (2.x) wrote the marker into custom
# profiles too, so it lingers after updating. Renamed, not deleted, so it can
# be restored. Only folders under %APPDATA% have a package copy.
if ($pkg -and $env:APPDATA -and $env:LOCALAPPDATA) {
    $roaming = $env:APPDATA.TrimEnd('\') + '\'
    $resolved = [IO.Path]::GetFullPath($ProfileDir).TrimEnd('\')
    if ($resolved.StartsWith($roaming, [StringComparison]::OrdinalIgnoreCase) -and
        $resolved -ine (Join-Path $env:APPDATA 'Claude')) {
        $packageCopy = Join-Path $env:LOCALAPPDATA ("Packages\{0}\LocalCache\Roaming\{1}" -f
            $pkg.PackageFamilyName, (Split-Path -Leaf $resolved))
        Get-ChildItem -LiteralPath $packageCopy -Force -Filter '.user-data-left.*' -ErrorAction SilentlyContinue |
            Where-Object { $_.Extension -ne '.bak' } |
            ForEach-Object {
                $marker = $_.FullName
                try { Move-Item -LiteralPath $marker -Destination "$marker.bak" -Force -ErrorAction Stop }
                catch { Write-Verbose "Could not set aside ${marker}: $_" }
            }
    }
}

# Optionally isolate Claude Code / Cowork config + memory for this instance.
# Start-Process inherits this process's environment, so the launched app (and
# any claude-code it spawns) picks up CLAUDE_CONFIG_DIR.
if ($ConfigDir) {
    New-Item -ItemType Directory -Force -Path $ConfigDir | Out-Null
    $env:CLAUDE_CONFIG_DIR = $ConfigDir
}

# Launch. Different --user-data-dir => separate singleton lock => parallel instance.
$proc = Start-Process -FilePath $exe -ArgumentList "--user-data-dir=$ProfileDir" -PassThru

if (-not $ProfileName -or $NoTaskbarIdentity) { return }

# --- Per-profile taskbar identity ------------------------------------------
# All profiles are the same packaged Claude.exe, so the shell would group them
# under one taskbar button. Stamping each window with its own AppUserModelID
# splits them apart. Best-effort: never let this fail the launch itself.
$appIdHelper = Join-Path (Split-Path -Parent $MyInvocation.MyCommand.Path) 'AppId.ps1'
if (-not (Test-Path $appIdHelper)) { return }

try {
    . $appIdHelper

    # Chromium's singleton: if this profile was already running, the process we
    # just started hands off and exits. Fall back to the live browser process
    # for this profile -- the one carrying --user-data-dir but no --type=.
    if (-not $proc -or $proc.HasExited) {
        $deadline = (Get-Date).AddSeconds(10)
        do {
            $owner = Get-CimInstance Win32_Process -Filter "Name='Claude.exe'" |
                Where-Object {
                    $_.CommandLine -and
                    $_.CommandLine -notlike '*--type=*' -and
                    $_.CommandLine -like "*--user-data-dir=$ProfileDir*"
                } | Select-Object -First 1
            if ($owner) { break }
            Start-Sleep -Milliseconds 300
        } while ((Get-Date) -lt $deadline)
        if (-not $owner) { return }
        $targetPid = [int]$owner.ProcessId
    } else {
        $targetPid = $proc.Id
    }

    $binDir  = Split-Path -Parent $appIdHelper
    $vbsPath = Join-Path $binDir 'launch.vbs'
    $icoPath = Join-Path $binDir 'claude.ico'

    # What the shell runs when this window's taskbar button is pinned + clicked.
    $relaunch = '"{0}" "{1}" "{2}" "{3}" "{4}"' -f `
        (Join-Path $env:WINDIR 'System32\wscript.exe'), $vbsPath, $ProfileDir, $ConfigDir, $ProfileName

    Set-WindowAppId -ProcessId $targetPid `
        -AppId ('Claude.Profile.' + ($ProfileName -replace '[^A-Za-z0-9]', '')) `
        -RelaunchCommand $relaunch `
        -DisplayName "Claude ($ProfileName)" `
        -IconResource $(if (Test-Path $icoPath) { "$icoPath,0" } else { "$exe,0" }) | Out-Null
} catch {
    # A failed stamp only costs the separate taskbar button, not the instance.
    Write-Verbose "Taskbar identity stamping failed: $_"
}
