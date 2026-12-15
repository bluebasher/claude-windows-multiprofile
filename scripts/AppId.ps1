<#
.SYNOPSIS
    Helpers for stamping a Windows AppUserModelID (AUMID) onto shortcuts and
    onto a running app's window, so each Claude profile gets its OWN taskbar
    button instead of all profiles merging into one.

.DESCRIPTION
    Dot-source this file; it defines Set-ShortcutAppId and Set-WindowAppId.

    WHY THIS EXISTS
    The taskbar groups windows by AppUserModelID, NOT by process or by
    command line. Every Claude profile runs the same MSIX-packaged Claude.exe,
    so without intervention all profiles inherit the one package AUMID and
    collapse into a single taskbar button -- and a pinned shortcut never lights
    up, because its target is wscript.exe, which is a different app again.

    The fix is the same one Chrome and Edge use for their profile shortcuts:
    give each profile a distinct AUMID and put that SAME id on both
      * the .lnk  (so the pinned icon is its own app), and
      * the live window (so its taskbar button merges into that pinned icon).

    Setting an explicit AUMID on a window also makes the shell's own
    "Pin to taskbar" on the running button work: the RelaunchCommand /
    RelaunchDisplayName / RelaunchIcon properties tell Windows what to pin and
    how to relaunch it, which is what makes a tray-launched Electron window
    pinnable at all.

    All of this is per-user and needs no admin rights.
#>

Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;

[StructLayout(LayoutKind.Sequential, Pack = 4)]
public struct PROPERTYKEY { public Guid fmtid; public uint pid; }

// 24 bytes on x64 -- matches the real PROPVARIANT; we only ever store VT_LPWSTR.
[StructLayout(LayoutKind.Sequential)]
public struct PROPVARIANT { public ushort vt; public ushort r1, r2, r3; public IntPtr p; public IntPtr p2; }

[ComImport, Guid("886d8eeb-8cf2-4446-8d02-cdba1dbdcf99"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IPropertyStore {
    int GetCount(out uint count);
    int GetAt(uint index, out PROPERTYKEY key);
    int GetValue(ref PROPERTYKEY key, out PROPVARIANT value);
    int SetValue(ref PROPERTYKEY key, ref PROPVARIANT value);
    int Commit();
}

[ComImport, Guid("0000010b-0000-0000-C000-000000000046"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IPersistFile {
    void GetClassID(out Guid classID);
    [PreserveSig] int IsDirty();
    void Load([MarshalAs(UnmanagedType.LPWStr)] string fileName, uint mode);
    void Save([MarshalAs(UnmanagedType.LPWStr)] string fileName, [MarshalAs(UnmanagedType.Bool)] bool remember);
    void SaveCompleted([MarshalAs(UnmanagedType.LPWStr)] string fileName);
    void GetCurFile([MarshalAs(UnmanagedType.LPWStr)] out string fileName);
}

[ComImport, Guid("00021401-0000-0000-C000-000000000046")]
public class ShellLink { }

public static class ClaudeAppId {
    [DllImport("shell32.dll")]
    static extern int SHGetPropertyStoreForWindow(IntPtr hwnd, ref Guid iid, out IPropertyStore store);
    [DllImport("ole32.dll")] static extern int PropVariantClear(ref PROPVARIANT pv);
    [DllImport("user32.dll")] static extern bool EnumWindows(EnumProc cb, IntPtr lparam);
    [DllImport("user32.dll")] static extern int GetWindowThreadProcessId(IntPtr hwnd, out uint pid);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetWindowTextW(IntPtr h, StringBuilder s, int n);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetClassNameW(IntPtr h, StringBuilder s, int n);
    delegate bool EnumProc(IntPtr hwnd, IntPtr lparam);

    static Guid IID_IPropertyStore = new Guid("886d8eeb-8cf2-4446-8d02-cdba1dbdcf99");

    // PKEY_AppUserModel_* -- all share one format id, and differ only by pid.
    static readonly Guid FMTID_AppUserModel = new Guid("9F4C2855-9F79-4B39-A8D0-E1D42DE1D5F3");
    public const uint PID_ID                = 5;  // System.AppUserModel.ID
    public const uint PID_RelaunchCommand   = 2;  // System.AppUserModel.RelaunchCommand
    public const uint PID_RelaunchIcon      = 3;  // System.AppUserModel.RelaunchIconResource
    public const uint PID_RelaunchDisplay   = 4;  // System.AppUserModel.RelaunchDisplayNameResource

    static PROPERTYKEY Key(uint pid) { return new PROPERTYKEY { fmtid = FMTID_AppUserModel, pid = pid }; }

    static int SetString(IPropertyStore store, uint pid, string value) {
        var pv = new PROPVARIANT { vt = 31 /* VT_LPWSTR */, p = Marshal.StringToCoTaskMemUni(value) };
        var key = Key(pid);
        int hr = store.SetValue(ref key, ref pv);
        PropVariantClear(ref pv);
        return hr;
    }

    static string GetString(IPropertyStore store, uint pid) {
        PROPVARIANT pv; var key = Key(pid);
        if (store.GetValue(ref key, out pv) != 0) return null;
        string s = (pv.vt == 31 && pv.p != IntPtr.Zero) ? Marshal.PtrToStringUni(pv.p) : null;
        PropVariantClear(ref pv);
        return s;
    }

    /// <summary>Reads the explicit AUMID of a window (null when it has none).</summary>
    public static string GetWindowId(IntPtr hwnd) {
        IPropertyStore store;
        if (SHGetPropertyStoreForWindow(hwnd, ref IID_IPropertyStore, out store) != 0 || store == null) return null;
        try { return GetString(store, PID_ID); } finally { Marshal.ReleaseComObject(store); }
    }

    /// <summary>
    /// Stamps a window with an explicit AUMID plus the relaunch metadata the
    /// shell needs to pin it. Returns true on success.
    /// </summary>
    public static bool SetWindowId(IntPtr hwnd, string appId, string relaunchCommand, string displayName, string iconResource) {
        IPropertyStore store;
        if (SHGetPropertyStoreForWindow(hwnd, ref IID_IPropertyStore, out store) != 0 || store == null) return false;
        try {
            if (SetString(store, PID_ID, appId) != 0) return false;
            if (!string.IsNullOrEmpty(relaunchCommand)) SetString(store, PID_RelaunchCommand, relaunchCommand);
            if (!string.IsNullOrEmpty(displayName))     SetString(store, PID_RelaunchDisplay, displayName);
            if (!string.IsNullOrEmpty(iconResource))    SetString(store, PID_RelaunchIcon, iconResource);
            return store.Commit() == 0;
        } finally { Marshal.ReleaseComObject(store); }
    }

    /// <summary>Writes an AUMID into a .lnk file's property store.</summary>
    public static void SetShortcutId(string lnkPath, string appId) {
        object link = new ShellLink();
        try {
            ((IPersistFile)link).Load(lnkPath, 0x00000002 /* STGM_READWRITE */);
            var store = (IPropertyStore)link;
            int hr = SetString(store, PID_ID, appId);
            if (hr != 0) throw new COMException("SetValue(AppUserModel.ID) failed", hr);
            hr = store.Commit();
            if (hr != 0) throw new COMException("IPropertyStore.Commit failed", hr);
            ((IPersistFile)link).Save(null, true);
        } finally { Marshal.ReleaseComObject(link); }
    }

    /// <summary>Reads the AUMID stored in a .lnk (null when it has none).</summary>
    public static string GetShortcutId(string lnkPath) {
        object link = new ShellLink();
        try {
            ((IPersistFile)link).Load(lnkPath, 0 /* STGM_READ */);
            return GetString((IPropertyStore)link, PID_ID);
        } finally { Marshal.ReleaseComObject(link); }
    }

    /// <summary>Top-level windows of a process, newest handles last.</summary>
    public static IntPtr[] WindowsOfProcess(uint targetPid, string className, string title) {
        var found = new System.Collections.Generic.List<IntPtr>();
        EnumWindows(delegate (IntPtr hwnd, IntPtr l) {
            uint pid; GetWindowThreadProcessId(hwnd, out pid);
            if (pid != targetPid) return true;
            var cls = new StringBuilder(256); GetClassNameW(hwnd, cls, 256);
            if (className != null && !cls.ToString().StartsWith(className, StringComparison.Ordinal)) return true;
            var txt = new StringBuilder(512); GetWindowTextW(hwnd, txt, 512);
            if (title != null && txt.ToString() != title) return true;
            found.Add(hwnd);
            return true;
        }, IntPtr.Zero);
        return found.ToArray();
    }
}
'@ -ErrorAction Stop

function Set-ShortcutAppId {
    <#
    .SYNOPSIS
        Writes System.AppUserModel.ID into an existing .lnk so the shortcut (and
        anything pinned from it) counts as its own app on the taskbar.
    .PARAMETER Path
        Path to the .lnk file. It must already exist.
    .PARAMETER AppId
        The AppUserModelID, e.g. 'Claude.Profile.Dev'. Max 128 chars, no spaces.
    #>
    param(
        [Parameter(Mandatory = $true)][string]$Path,
        [Parameter(Mandatory = $true)][string]$AppId
    )
    [ClaudeAppId]::SetShortcutId((Resolve-Path -LiteralPath $Path).ProviderPath, $AppId)
}

function Get-ShortcutAppId {
    <#
    .SYNOPSIS
        Reads back the AppUserModelID stored in a .lnk. Returns $null if unset.
    .PARAMETER Path
        Path to the .lnk file.
    #>
    param([Parameter(Mandatory = $true)][string]$Path)
    [ClaudeAppId]::GetShortcutId((Resolve-Path -LiteralPath $Path).ProviderPath)
}

function Set-WindowAppId {
    <#
    .SYNOPSIS
        Waits for a process's main window to appear and stamps it with an AUMID
        (plus relaunch command/name/icon), so it gets its own taskbar button.
    .DESCRIPTION
        Electron creates its window asynchronously and may recreate it, so this
        polls for up to -TimeoutSeconds and stamps every matching window it sees
        that is not already stamped. Stamping is idempotent.
    .PARAMETER ProcessId
        PID of the app's browser (main) process.
    .PARAMETER AppId
        The AppUserModelID to apply.
    .PARAMETER RelaunchCommand
        Full command line the shell should run when the user pins this window's
        taskbar button and later clicks it.
    .PARAMETER DisplayName
        Label for the pinned item, e.g. 'Claude (Dev)'.
    .PARAMETER IconResource
        Icon for the pinned item, as '<path>,<index>'.
    .PARAMETER TimeoutSeconds
        How long to keep watching for windows to stamp. Default 30.
    #>
    param(
        [Parameter(Mandatory = $true)][int]$ProcessId,
        [Parameter(Mandatory = $true)][string]$AppId,
        [string]$RelaunchCommand,
        [string]$DisplayName,
        [string]$IconResource,
        [int]$TimeoutSeconds = 30,
        [string]$WindowTitle = 'Claude'
    )

    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    $stamped  = @{}

    while ((Get-Date) -lt $deadline) {
        if (-not (Get-Process -Id $ProcessId -ErrorAction SilentlyContinue)) { break }

        # Chrome_WidgetWin_1 is Chromium's top-level window class; filtering on
        # the title keeps us off the hidden IME/DDE helper windows Electron also
        # creates with that class.
        foreach ($hwnd in [ClaudeAppId]::WindowsOfProcess($ProcessId, 'Chrome_WidgetWin_', $WindowTitle)) {
            if ($stamped.ContainsKey([int64]$hwnd)) { continue }
            if ([ClaudeAppId]::SetWindowId($hwnd, $AppId, $RelaunchCommand, $DisplayName, $IconResource)) {
                $stamped[[int64]$hwnd] = $true
            }
        }
        Start-Sleep -Milliseconds 500
    }
    return $stamped.Count
}
