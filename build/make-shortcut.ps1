# Creates a desktop shortcut to build\bin\BloxFarmBot.exe.
param([string]$Exe = (Join-Path $PSScriptRoot "bin\BloxFarmBot.exe"))
if (-not (Test-Path $Exe)) { Write-Error "Not found: $Exe  (run 'wails build' first)"; exit 1 }
$desktop = [Environment]::GetFolderPath("Desktop")
$lnk = Join-Path $desktop "BloxFarmBot.lnk"
$sh = New-Object -ComObject WScript.Shell
$s = $sh.CreateShortcut($lnk)
$s.TargetPath = (Resolve-Path $Exe).Path
$s.WorkingDirectory = Split-Path (Resolve-Path $Exe).Path
$s.Description = "BloxFarmBot"
$s.Save()
Write-Host "Shortcut created: $lnk"
