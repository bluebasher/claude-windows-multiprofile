' Starts ClaudeTray.ps1 fully hidden (no PowerShell console window).
' The .ps1 is expected to live next to this .vbs file.
'
' Usage:  wscript.exe tray.vbs

Set fso = CreateObject("Scripting.FileSystemObject")
scriptDir = fso.GetParentFolderName(WScript.ScriptFullName)
ps1 = fso.BuildPath(scriptDir, "ClaudeTray.ps1")

Set sh = CreateObject("WScript.Shell")
cmd = "powershell.exe -NoProfile -STA -ExecutionPolicy Bypass -WindowStyle Hidden -File """ & ps1 & """"

' 0 = hidden window, False = don't wait.
sh.Run cmd, 0, False
