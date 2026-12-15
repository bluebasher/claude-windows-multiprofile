<#
.SYNOPSIS
    Dot-sourced helper: reads/writes the profile registry (bin\profiles.json),
    derives the default paths for a new profile, and finds which profiles are
    running.

.DESCRIPTION
    profiles.json is the single source of truth for "which Claude profiles
    exist". Setup.ps1 writes it, ClaudeTray.ps1 reads it every time its menu
    opens (and appends to it from "Add profile..."), Arm-ClaudeLogin.ps1 and
    Test-ClaudeRouting.ps1 read it to route logins.

    Shape:
        {
          "defaultProfile": "Main" | "None",
          "taskbar":        "separate" | "grouped",
          "generated":      "<timestamp>",
          "profiles": {
            "<Name>": { "dataDir": "...", "configDir": "...", "isDefault": false }
          }
        }

    Unknown top-level keys are preserved on save, so older readers keep working.
#>

function Read-ProfileStore {
    <#
    .SYNOPSIS
        Loads profiles.json into an ordered hashtable. Returns an empty store
        (no profiles) if the file is missing or unreadable.
    #>
    param([Parameter(Mandatory)][string]$Path)

    $store = [ordered]@{
        defaultProfile = 'None'
        taskbar        = 'separate'
        profiles       = [ordered]@{}
    }
    if (-not (Test-Path -LiteralPath $Path)) { return $store }

    try {
        $raw = Get-Content -LiteralPath $Path -Raw -ErrorAction Stop | ConvertFrom-Json -ErrorAction Stop
    } catch {
        Write-Warning "Could not parse ${Path}: $_"
        return $store
    }

    foreach ($prop in $raw.PSObject.Properties) {
        if ($prop.Name -eq 'profiles') { continue }
        $store[$prop.Name] = $prop.Value
    }
    if ($raw.profiles) {
        foreach ($p in $raw.profiles.PSObject.Properties) {
            $store.profiles[$p.Name] = [ordered]@{
                dataDir   = [string]$p.Value.dataDir
                configDir = [string]$p.Value.configDir
                isDefault = [bool]$p.Value.isDefault
            }
        }
    }
    if ($store.taskbar -notin 'separate', 'grouped') { $store.taskbar = 'separate' }
    return $store
}

function Save-ProfileStore {
    <#
    .SYNOPSIS
        Writes the store back to profiles.json (atomically: temp file + move).
    #>
    param(
        [Parameter(Mandatory)][System.Collections.IDictionary]$Store,
        [Parameter(Mandatory)][string]$Path
    )
    $Store['generated'] = (Get-Date -Format s)
    $dir = Split-Path -Parent $Path
    if ($dir) { New-Item -ItemType Directory -Force -Path $dir | Out-Null }
    $tmp = "$Path.tmp"
    $Store | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath $tmp -Encoding UTF8
    Move-Item -LiteralPath $tmp -Destination $Path -Force
}

function Get-ProfileAppIdSuffix {
    <#
    .SYNOPSIS
        The part of the taskbar id that comes from the name. Must match the
        stripping in Setup.ps1 and Launch-Claude.ps1 (Claude.Profile.<suffix>).
    #>
    param([Parameter(Mandatory)][string]$Name)
    return ($Name -replace '[^A-Za-z0-9]', '')
}

function Test-ProfileName {
    <#
    .SYNOPSIS
        Returns $null if Name is usable for a new profile, else a reason string.
    #>
    param(
        [Parameter(Mandatory)][AllowEmptyString()][string]$Name,
        [System.Collections.IDictionary]$Store
    )
    if (-not $Name) { return 'The name is empty.' }
    if ($Name -notmatch '^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$') {
        return 'Use 1-40 letters, digits, "-" or "_", starting with a letter or digit.'
    }
    if ($Store) {
        $suffix = Get-ProfileAppIdSuffix $Name
        foreach ($existing in $Store.profiles.Keys) {
            if ($existing -ieq $Name) { return "A profile named '$existing' already exists." }
            if ((Get-ProfileAppIdSuffix $existing) -ieq $suffix) {
                return "'$Name' would share a taskbar id with the existing profile '$existing'."
            }
        }
    }
    return $null
}

function Get-DerivedProfilePaths {
    <#
    .SYNOPSIS
        The conventional data + config directories for an isolated profile.

    .DESCRIPTION
        Data MUST stay directly under %APPDATA%: the Cowork VM service resolves
        its image at %APPDATA%\<dir-name>\vm_bundles regardless of
        --user-data-dir (see Setup.ps1).
    #>
    param([Parameter(Mandatory)][string]$Name)
    [ordered]@{
        dataDir   = Join-Path $env:APPDATA "Claude-$Name"
        configDir = Join-Path $env:USERPROFILE (".claude-" + $Name.ToLower())
        isDefault = $false
    }
}

function ConvertTo-NormalizedDir {
    param([string]$Path)
    if (-not $Path) { return '' }
    try { return [IO.Path]::GetFullPath($Path).TrimEnd('\') } catch { return $Path.TrimEnd('\') }
}

function Get-RunningClaudeInstance {
    <#
    .SYNOPSIS
        Lists the running Claude Desktop main processes and the data dir each
        one was started with.

    .DESCRIPTION
        Only the Electron *main* process of each instance is returned: the one
        whose command line has no --type= (renderers, GPU, crashpad, utility
        helpers all carry one). Claude Code ships its own claude.exe under
        %APPDATA%\Claude, so processes are matched on the packaged
        ...\app\Claude.exe path, not on the image name.

        A main process with no --user-data-dir is the stock instance (started
        from the Start menu); it is reported with the stock %APPDATA%\Claude.
    #>
    $stock = ConvertTo-NormalizedDir (Join-Path $env:APPDATA 'Claude')
    $procs = Get-CimInstance Win32_Process -Filter "Name='Claude.exe'" -ErrorAction SilentlyContinue
    foreach ($p in $procs) {
        if (-not $p.CommandLine) { continue }
        if ($p.ExecutablePath -and $p.ExecutablePath -notlike '*\app\Claude.exe') { continue }
        if ($p.CommandLine -match '--type=') { continue }

        $dir = $stock
        if ($p.CommandLine -match '--user-data-dir=(?:"([^"]+)"|(\S+))') {
            $dir = ConvertTo-NormalizedDir ($(if ($Matches[1]) { $Matches[1] } else { $Matches[2] }))
        }
        [pscustomobject]@{ ProcessId = [int]$p.ProcessId; DataDir = $dir }
    }
}

function Get-TrayShortcutPath {
    <#
    .SYNOPSIS
        Where the tray's Start-menu and Startup shortcuts live.
    #>
    param([ValidateSet('StartMenu', 'Startup')][string]$Kind)
    $folder = if ($Kind -eq 'Startup') { [Environment]::GetFolderPath('Startup') }
              else { [Environment]::GetFolderPath('Programs') }
    Join-Path $folder 'Claude Profiles.lnk'
}

function New-TrayShortcut {
    <#
    .SYNOPSIS
        Creates a shortcut that starts the tray (hidden, via tray.vbs).
    #>
    param(
        [Parameter(Mandatory)][string]$Path,
        [Parameter(Mandatory)][string]$BinDir
    )
    $wsh = New-Object -ComObject WScript.Shell
    $sc = $wsh.CreateShortcut($Path)
    $sc.TargetPath = Join-Path $env:WINDIR 'System32\wscript.exe'
    $sc.Arguments = '"{0}"' -f (Join-Path $BinDir 'tray.vbs')
    $ico = Join-Path $BinDir 'claude.ico'
    if (Test-Path $ico) { $sc.IconLocation = "$ico,0" }
    $sc.Description = 'Claude Profiles - open any Claude Desktop profile from the system tray'
    $sc.WorkingDirectory = $BinDir
    $sc.Save()
}

function Get-TrayProcess {
    <#
    .SYNOPSIS
        Running PowerShell processes hosting ClaudeTray.ps1.
    #>
    Get-CimInstance Win32_Process -Filter "Name='powershell.exe' OR Name='pwsh.exe'" -ErrorAction SilentlyContinue |
        Where-Object { $_.CommandLine -like '*ClaudeTray.ps1*' -and $_.ProcessId -ne $PID }
}
