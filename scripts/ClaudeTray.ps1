<#
.SYNOPSIS
    System-tray launcher for every Claude Desktop profile: one tray icon instead
    of one desktop/taskbar shortcut per account.

.DESCRIPTION
    Reads bin\profiles.json (written by Setup.ps1) every time the menu opens, so
    profiles added by Setup.ps1 or by "Add profile..." show up without a restart.

    Menu:
      * one row per profile, ticked when it is running. Click it to open that
        profile (or bring its window forward -- Chromium's single-instance lock
        hands a second launch to the running window). Its submenu adds
        "Sign in (route browser login here)", "Open data folder" and
        "Quit this profile".
      * Add profile...   creates %APPDATA%\Claude-<name> + ~\.claude-<name>,
                         records it in profiles.json and opens it to sign in.
      * Settings         taskbar grouping, start with Windows, edit profiles.json.
      * Exit tray        closes the tray only; Claude windows keep running.

    Launching always goes through launch.vbs -> Launch-Claude.ps1, so exe
    resolution, the stale-marker cleanup and taskbar identity stay in one place.

    Run it hidden via tray.vbs (Setup.ps1 creates Start-menu and Startup
    shortcuts for that). Only one tray runs per user session.

.PARAMETER BinDir
    Folder holding profiles.json, launch.vbs and claude.ico. Default: the folder
    this script is in.

.EXAMPLE
    wscript.exe "$env:USERPROFILE\ClaudeProfiles\bin\tray.vbs"
#>
[CmdletBinding()]
param(
    [string]$BinDir
)

$ErrorActionPreference = 'Stop'
# Not a param default: Windows PowerShell 5.1 leaves $PSScriptRoot empty there
# when the script is started with -File (which is how tray.vbs starts it).
if (-not $BinDir) { $BinDir = Split-Path -Parent $MyInvocation.MyCommand.Path }

# --- single instance --------------------------------------------------------
$createdNew = $false
$mutex = New-Object System.Threading.Mutex($true, 'Local\ClaudeProfilesTray', [ref]$createdNew)
if (-not $createdNew) { return }

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
Add-Type -AssemblyName Microsoft.VisualBasic
[System.Windows.Forms.Application]::EnableVisualStyles()

. (Join-Path $BinDir 'ProfileStore.ps1')

$script:ProfilesJson = Join-Path $BinDir 'profiles.json'
$script:LaunchVbs    = Join-Path $BinDir 'launch.vbs'
$script:ArmScript    = Join-Path $BinDir 'Arm-ClaudeLogin.ps1'
$script:IconPath     = Join-Path $BinDir 'claude.ico'
$script:Title        = 'Claude Profiles'

function Show-TrayMessage {
    param([string]$Text, [string]$Icon = 'Information')
    [System.Windows.Forms.MessageBox]::Show($Text, $script:Title, 'OK', $Icon) | Out-Null
}

function Get-TrayIcon {
    # ExtractAssociatedIcon goes through the shell, which reads the PNG-based
    # claude.ico Setup.ps1 writes and hands back a tray-sized bitmap.
    if (Test-Path $script:IconPath) {
        try { return [System.Drawing.Icon]::ExtractAssociatedIcon($script:IconPath) }
        catch { Write-Verbose "Could not load ${script:IconPath}: $_" }
    }
    return [System.Drawing.SystemIcons]::Application
}

function Start-ClaudeProfile {
    param([string]$Name)
    $store = Read-ProfileStore -Path $script:ProfilesJson
    $entry = $store.profiles[$Name]
    if (-not $entry) { Show-TrayMessage "Profile '$Name' is no longer in profiles.json." 'Warning'; return }

    # Grouped mode: no profile name -> no per-profile AppUserModelID, so every
    # window shares the stock Claude taskbar button.
    $taskbarName = if ($store.taskbar -eq 'grouped') { '' } else { $Name }
    $vbsArgs = '"{0}" "{1}" "{2}" "{3}"' -f $script:LaunchVbs, $entry.dataDir, $entry.configDir, $taskbarName
    Start-Process -FilePath (Join-Path $env:WINDIR 'System32\wscript.exe') -ArgumentList $vbsArgs
}

function Start-ClaudeSignIn {
    param([string]$Name)
    if (-not (Test-Path $script:ArmScript)) {
        Show-TrayMessage "The claude:// login router is not installed (Setup.ps1 -NoProtocolRouting).`n`nOpen the profile and use 'Sign in with code' instead, or close the other profiles while you sign in." 'Information'
        Start-ClaudeProfile $Name
        return
    }
    try {
        & $script:ArmScript -Profile $Name | Out-Null
    } catch {
        Show-TrayMessage "Could not arm the login router for '$Name':`n`n$_" 'Warning'
        return
    }
    Start-ClaudeProfile $Name
}

function Stop-ClaudeProfile {
    param([string]$Name, [int[]]$ProcessIds)
    $answer = [System.Windows.Forms.MessageBox]::Show(
        "Quit the '$Name' profile?`n`nClaude has no clean way to be told to quit from outside, so its processes are ended. Claude Code sessions running in this window stop; you can continue them after reopening.",
        $script:Title, 'OKCancel', 'Question')
    if ($answer -ne 'OK') { return }
    foreach ($id in $ProcessIds) {
        & taskkill.exe /PID $id /T /F 2>&1 | Out-Null
    }
}

function Add-ClaudeProfile {
    $store = Read-ProfileStore -Path $script:ProfilesJson
    $name = [Microsoft.VisualBasic.Interaction]::InputBox(
        "Name for the new profile (letters, digits, - or _).`n`nIt gets its own login, data folder and Claude Code memory store.",
        "$($script:Title) - Add profile", '')
    if (-not $name) { return }
    $name = $name.Trim()

    $problem = Test-ProfileName -Name $name -Store $store
    if ($problem) { Show-TrayMessage $problem 'Warning'; return }

    $entry = Get-DerivedProfilePaths -Name $name
    New-Item -ItemType Directory -Force -Path $entry.dataDir, $entry.configDir | Out-Null
    $store.profiles[$name] = $entry
    Save-ProfileStore -Store $store -Path $script:ProfilesJson

    $answer = [System.Windows.Forms.MessageBox]::Show(
        "Profile '$name' created.`n`nData:   $($entry.dataDir)`nMemory: $($entry.configDir)`n`nOpen it now to sign in?",
        $script:Title, 'YesNo', 'Question')
    if ($answer -eq 'Yes') { Start-ClaudeSignIn $name }
}

function Set-TaskbarMode {
    param([string]$Mode)
    $store = Read-ProfileStore -Path $script:ProfilesJson
    $store.taskbar = $Mode
    Save-ProfileStore -Store $store -Path $script:ProfilesJson
    Show-TrayMessage "Taskbar mode set to '$Mode'. It applies to profiles opened from now on; restart a running profile to move it."
}

function Switch-Autostart {
    $lnk = Get-TrayShortcutPath -Kind Startup
    if (Test-Path $lnk) { Remove-Item $lnk -Force }
    else { New-TrayShortcut -Path $lnk -BinDir $BinDir }
}

# --- menu -------------------------------------------------------------------
# Handlers read their target from the item's Tag instead of capturing loop
# variables: GetNewClosure() would move the handler out of this script's scope
# and hide the functions above.
function New-MenuItem {
    param([string]$Text, [scriptblock]$OnClick, $Tag, [switch]$Checked, [switch]$Disabled)
    $item = New-Object System.Windows.Forms.ToolStripMenuItem($Text)
    $item.Tag = $Tag
    $item.Checked = [bool]$Checked
    $item.Enabled = -not $Disabled
    if ($OnClick) { $item.add_Click($OnClick) }
    return $item
}

function Update-TrayMenu {
    param([System.Windows.Forms.ContextMenuStrip]$Menu)

    $store   = Read-ProfileStore -Path $script:ProfilesJson
    $running = @(Get-RunningClaudeInstance)
    $Menu.Items.Clear()

    $header = New-MenuItem -Text $script:Title -Disabled
    $header.Font = New-Object System.Drawing.Font($Menu.Font, [System.Drawing.FontStyle]::Bold)
    [void]$Menu.Items.Add($header)
    [void]$Menu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator))

    if ($store.profiles.Count -eq 0) {
        [void]$Menu.Items.Add((New-MenuItem -Text '(no profiles yet - run Setup.ps1 or Add profile...)' -Disabled))
    }

    $runningCount = 0
    foreach ($name in $store.profiles.Keys) {
        $entry = $store.profiles[$name]
        $dir   = ConvertTo-NormalizedDir $entry.dataDir
        $pids  = @($running | Where-Object { $_.DataDir -ieq $dir } | ForEach-Object { $_.ProcessId })
        $isRunning = $pids.Count -gt 0
        if ($isRunning) { $runningCount++ }

        $label = if ($entry.isDefault) { "$name  (stock login)" } else { $name }
        $item = New-MenuItem -Text $label -Tag $name -Checked:$isRunning -OnClick {
            param($src)
            # A row with a submenu keeps the menu open when clicked; close it.
            $src.Owner.Close()
            Start-ClaudeProfile $src.Tag
        }
        $item.ShortcutKeyDisplayString = if ($isRunning) { 'running' } else { '' }
        if ($isRunning) { $item.Font = New-Object System.Drawing.Font($Menu.Font, [System.Drawing.FontStyle]::Bold) }
        $item.ToolTipText = $entry.dataDir

        $openText = if ($isRunning) { 'Show window' } else { 'Open' }
        [void]$item.DropDownItems.Add((New-MenuItem -Text $openText -Tag $name -OnClick {
            param($src) Start-ClaudeProfile $src.Tag }))
        [void]$item.DropDownItems.Add((New-MenuItem -Text 'Sign in (route browser login here)' -Tag $name -OnClick {
            param($src) Start-ClaudeSignIn $src.Tag }))
        [void]$item.DropDownItems.Add((New-MenuItem -Text 'Open data folder' -Tag $entry.dataDir -OnClick {
            param($src) Start-Process explorer.exe -ArgumentList ('"{0}"' -f $src.Tag) }))
        [void]$item.DropDownItems.Add((New-Object System.Windows.Forms.ToolStripSeparator))
        [void]$item.DropDownItems.Add((New-MenuItem -Text 'Quit this profile...' -Tag @{ Name = $name; Pids = $pids } -Disabled:(-not $isRunning) -OnClick {
            param($src) Stop-ClaudeProfile -Name $src.Tag.Name -ProcessIds $src.Tag.Pids }))

        [void]$Menu.Items.Add($item)
    }

    [void]$Menu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator))
    [void]$Menu.Items.Add((New-MenuItem -Text 'Add profile...' -OnClick { Add-ClaudeProfile }))

    $settings = New-MenuItem -Text 'Settings'
    $grouped = $store.taskbar -eq 'grouped'
    [void]$settings.DropDownItems.Add((New-MenuItem -Text 'One taskbar button per profile' -Checked:(-not $grouped) -OnClick {
        Set-TaskbarMode 'separate' }))
    [void]$settings.DropDownItems.Add((New-MenuItem -Text 'Group all profiles in one taskbar button' -Checked:$grouped -OnClick {
        Set-TaskbarMode 'grouped' }))
    [void]$settings.DropDownItems.Add((New-Object System.Windows.Forms.ToolStripSeparator))
    [void]$settings.DropDownItems.Add((New-MenuItem -Text 'Start with Windows' -Checked:(Test-Path (Get-TrayShortcutPath -Kind Startup)) -OnClick {
        Switch-Autostart }))
    [void]$settings.DropDownItems.Add((New-MenuItem -Text 'Edit profiles.json' -OnClick {
        Start-Process notepad.exe -ArgumentList ('"{0}"' -f $script:ProfilesJson) }))
    [void]$settings.DropDownItems.Add((New-MenuItem -Text 'Open install folder' -OnClick {
        Start-Process explorer.exe -ArgumentList ('"{0}"' -f $BinDir) }))
    [void]$Menu.Items.Add($settings)

    [void]$Menu.Items.Add((New-MenuItem -Text 'Exit tray' -OnClick {
        $script:Notify.Visible = $false
        [System.Windows.Forms.Application]::Exit() }))

    $script:Notify.Text = if ($runningCount) { "$($script:Title) - $runningCount running" } else { $script:Title }
}

# --- tray icon --------------------------------------------------------------
$menu = New-Object System.Windows.Forms.ContextMenuStrip
$menu.ShowItemToolTips = $true
# A ContextMenuStrip with no items refuses to open, so seed one; the Opening
# handler replaces it with the live menu every time.
[void]$menu.Items.Add('...')
$menu.add_Opening({
    param($src, $e)
    try { Update-TrayMenu -Menu $src } catch { Write-Verbose "Menu build failed: $_" }
    $e.Cancel = $false
})

$script:Notify = New-Object System.Windows.Forms.NotifyIcon
$script:Notify.Icon = Get-TrayIcon
$script:Notify.Text = $script:Title
$script:Notify.ContextMenuStrip = $menu
$script:Notify.Visible = $true

# Left-click opens the same menu as right-click (NotifyIcon only does that for
# the right button; ShowContextMenu is the internal method it uses).
$showMenu = [System.Windows.Forms.NotifyIcon].GetMethod('ShowContextMenu',
    [System.Reflection.BindingFlags]'Instance,NonPublic')
$script:Notify.add_MouseUp({
    param($src, $e)
    if ($e.Button -eq [System.Windows.Forms.MouseButtons]::Left -and $showMenu) {
        $showMenu.Invoke($src, $null) | Out-Null
    }
})

try {
    [System.Windows.Forms.Application]::Run()
} finally {
    $script:Notify.Visible = $false
    $script:Notify.Dispose()
    $mutex.ReleaseMutex()
    $mutex.Dispose()
}
