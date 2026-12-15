<#
.SYNOPSIS
    Removes the tray launcher, desktop shortcuts and claude:// login router
    created by Setup.ps1, returning the machine to stock protocol handling.
    Optionally deletes the profile data (logins/history) too.

.DESCRIPTION
    Undoes Setup.ps1 symmetrically:
      * without -Profile: stops the tray launcher and removes its Start-menu
        and Startup shortcuts,
      * with -Profile: removes just those profiles from profiles.json (the tray
        stops listing them) and leaves the tray and routing in place,
      * removes the "Claude (<name>)" and "Claude (<name>) - Sign in" shortcuts,
      * removes the router registry entries (ProgId, RegisteredApplications
        entry, Capabilities), and either restores the classic claude:// key's
        previous value from the backup Setup saved, or deletes the key,
      * removes only the router files Setup installed into bin\
        (ClaudeOpenShim.ps1, Arm-ClaudeLogin.ps1, target.txt, route.log) --
        never touches artifacts it did not create,
      * keeps profiles.json (so a later Setup.ps1 restores the same profiles)
        unless -RemoveData, which also deletes it on a full uninstall.

    After cleanup, Windows falls back to the Claude MSIX package's own manifest
    registration for claude:// (stock behaviour returns automatically), and the
    Settings default-app choice self-clears once the ProgId is gone.

.PARAMETER Profile
    Profile names to remove. Default: every profile in profiles.json (a full
    uninstall). Naming profiles removes only those and keeps the tray + routing.

.PARAMETER InstallDir
    Where the launcher scripts (bin\) were installed. Default:
    %USERPROFILE%\ClaudeProfiles.

.PARAMETER RemoveData
    Also delete each profile's isolated data dir (%APPDATA%\Claude-<name>) and
    config dir (~\.claude-<name>). Signs you out and erases local history. The
    stock %APPDATA%\Claude / default ~\.claude paths are never deleted.

.PARAMETER KeepRouting
    Leave the claude:// router registration and files in place; only remove
    shortcuts (and data, if -RemoveData).
#>
[CmdletBinding()]
param(
    [string[]]$Profile,
    [string]$InstallDir = (Join-Path $env:USERPROFILE 'ClaudeProfiles'),
    [switch]$RemoveData,
    [switch]$KeepRouting
)

$desktop      = [Environment]::GetFolderPath('Desktop')
$binDir       = Join-Path $InstallDir 'bin'
$profilesJson = Join-Path $binDir 'profiles.json'

# --- figure out which profiles + directories to act on ---------------------
$profileInfo = @{}
if (Test-Path $profilesJson) {
    try {
        $cfg = Get-Content $profilesJson -Raw | ConvertFrom-Json
        foreach ($p in $cfg.profiles.PSObject.Properties) {
            $profileInfo[$p.Name] = $p.Value
        }
    } catch {
        Write-Warning "Could not parse $profilesJson; falling back to name-based defaults."
    }
}
$fullUninstall = -not $Profile
if ($fullUninstall) {
    $Profile = if ($profileInfo.Count) { @($profileInfo.Keys) } else { @('Work', 'Personal') }
} else {
    $KeepRouting = $true   # removing a few profiles must not break the others' logins
}

# `powershell.exe -File Uninstall.ps1 -Profile A,B` passes "A,B" as ONE literal
# string (with -File no argument parsing happens), so split it back apart.
$Profile = @($Profile |
    ForEach-Object { $_ -split ',' } |
    ForEach-Object { $_.Trim() } |
    Where-Object { $_ })

foreach ($name in $Profile) {
    foreach ($suffix in '', ' - Sign in') {
        $lnk = Join-Path $desktop "Claude ($name)$suffix.lnk"
        if (Test-Path $lnk) {
            Remove-Item $lnk -Force
            Write-Host "Removed shortcut: $lnk" -ForegroundColor Yellow
        }
    }

    if ($RemoveData) {
        # Prefer the recorded dirs; else derive the Setup.ps1 convention.
        if ($profileInfo.ContainsKey($name)) {
            $info      = $profileInfo[$name]
            $dataDir   = $info.dataDir
            $configDir = $info.configDir
            $isDefault = [bool]$info.isDefault
        } else {
            $dataDir   = Join-Path $env:APPDATA "Claude-$name"
            $configDir = Join-Path $env:USERPROFILE (".claude-" + $name.ToLower())
            $isDefault = $false
        }

        $stockData = Join-Path $env:APPDATA 'Claude'
        if ($isDefault -or $dataDir -ieq $stockData) {
            Write-Host "Skipping data removal for '$name' (stock/shared main login)." -ForegroundColor DarkYellow
        } else {
            if ($dataDir -and (Test-Path $dataDir)) {
                Remove-Item $dataDir -Recurse -Force
                Write-Host "Removed profile data: $dataDir" -ForegroundColor Yellow
            }
            if ($configDir -and (Test-Path $configDir)) {
                Remove-Item $configDir -Recurse -Force
                Write-Host "Removed config dir:   $configDir" -ForegroundColor Yellow
            }
        }
    }
}

# --- profile registry -------------------------------------------------------
$storeHelper = Join-Path $binDir 'ProfileStore.ps1'
if (-not $fullUninstall -and (Test-Path $profilesJson) -and (Test-Path $storeHelper)) {
    . $storeHelper
    $store = Read-ProfileStore -Path $profilesJson
    foreach ($name in $Profile) {
        $key = @($store.profiles.Keys) | Where-Object { $_ -ieq $name } | Select-Object -First 1
        if ($key) {
            $store.profiles.Remove($key)
            Write-Host "Removed '$key' from $profilesJson" -ForegroundColor Yellow
        }
    }
    Save-ProfileStore -Store $store -Path $profilesJson
} elseif ($fullUninstall -and $RemoveData -and (Test-Path $profilesJson)) {
    Remove-Item $profilesJson -Force
    Write-Host "Removed profile registry: $profilesJson" -ForegroundColor Yellow
}

# --- tray launcher -----------------------------------------------------------
if ($fullUninstall) {
    Get-CimInstance Win32_Process -Filter "Name='powershell.exe' OR Name='pwsh.exe'" -ErrorAction SilentlyContinue |
        Where-Object { $_.CommandLine -like '*ClaudeTray.ps1*' } |
        ForEach-Object {
            Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue
            Write-Host "Stopped the tray launcher (PID $($_.ProcessId))." -ForegroundColor Yellow
        }
    foreach ($folder in [Environment]::GetFolderPath('Programs'), [Environment]::GetFolderPath('Startup')) {
        $lnk = Join-Path $folder 'Claude Profiles.lnk'
        if (Test-Path $lnk) {
            Remove-Item $lnk -Force
            Write-Host "Removed shortcut: $lnk" -ForegroundColor Yellow
        }
    }
}

# --- remove the claude:// router (registry + files) ------------------------
if (-not $KeepRouting) {
    # ProgId + application registration.
    Remove-Item 'HKCU:\Software\Classes\ClaudeShim.claude' -Recurse -Force -ErrorAction SilentlyContinue
    Remove-Item 'HKCU:\Software\ClaudeShim' -Recurse -Force -ErrorAction SilentlyContinue
    if (Test-Path 'HKCU:\Software\RegisteredApplications') {
        Remove-ItemProperty 'HKCU:\Software\RegisteredApplications' 'ClaudeShim' -ErrorAction SilentlyContinue
    }

    # Classic claude:// key: restore the backed-up command, or delete the key.
    $classicKey    = 'HKCU:\Software\Classes\claude'
    $classicCmdKey = "$classicKey\shell\open\command"
    if (Test-Path $classicCmdKey) {
        $backup = (Get-Item $classicCmdKey).GetValue('backup', $null)
        if ($backup) {
            Set-ItemProperty $classicCmdKey '(Default)' $backup
            Remove-ItemProperty $classicCmdKey 'backup' -ErrorAction SilentlyContinue
            Write-Host "Restored the classic claude:// command from its backup value." -ForegroundColor Yellow
        } else {
            Remove-Item $classicKey -Recurse -Force -ErrorAction SilentlyContinue
            Write-Host "Removed the classic claude:// registration." -ForegroundColor Yellow
        }
    }

    # Router files Setup installed into bin\ (only these known names).
    foreach ($f in 'ClaudeOpenShim.ps1', 'Arm-ClaudeLogin.ps1', 'target.txt', 'route.log') {
        $path = Join-Path $binDir $f
        if (Test-Path $path) {
            Remove-Item $path -Force -ErrorAction SilentlyContinue
            Write-Host "Removed router file: $path" -ForegroundColor Yellow
        }
    }

    Write-Host ""
    Write-Host "claude:// routing removed. Windows will now fall back to the Claude" -ForegroundColor Green
    Write-Host "MSIX app's own protocol registration (stock behaviour). If you had"
    Write-Host "picked the router in Settings, that choice self-clears now that its"
    Write-Host "ProgId is gone."
}

Write-Host "Done."
