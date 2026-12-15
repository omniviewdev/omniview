# Installs the Windows setup silently, checks what it installed, performs the swap the
# in-app updater performs, then uninstalls and checks that everything is gone.
# Run it on a disposable Windows runner, as the user who will own the install:
#   pwsh build/windows/installer/smoke.ps1 <setup.exe> <the Omniview.exe it should install>
param(
  [Parameter(Mandatory)] [string] $Setup,
  [Parameter(Mandatory)] [string] $ExpectedExe
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

function Fail([string] $Message) { throw "installer smoke: $Message" }
function Hash([string] $Path) { (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash }

$dir = Join-Path $env:LOCALAPPDATA 'Programs\Omniview'
$exe = Join-Path $dir 'Omniview.exe'
$uninstaller = Join-Path $dir 'uninstall.exe'
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Omniview'
$shortcut = Join-Path ([Environment]::GetFolderPath('Programs')) 'Omniview.lnk'
$Setup = (Resolve-Path -LiteralPath $Setup).Path
$expected = Hash $ExpectedExe

foreach ($path in $dir, $key, $shortcut) {
  if (Test-Path -LiteralPath $path) { Fail "$path exists before the install" }
}

$run = Start-Process -FilePath $Setup -ArgumentList '/S' -Wait -PassThru
if ($run.ExitCode -ne 0) { Fail "setup exited with $($run.ExitCode)" }

if (-not (Test-Path -LiteralPath $exe)) { Fail "$exe was not installed" }
if ((Hash $exe) -ne $expected) { Fail "$exe is not the built executable" }
if (-not (Test-Path -LiteralPath $uninstaller)) { Fail "$uninstaller was not installed" }
if (-not (Test-Path -LiteralPath $shortcut)) { Fail "the Start Menu shortcut $shortcut is missing" }
if (-not (Test-Path -LiteralPath $key)) { Fail "the uninstall key $key is missing" }
$entry = Get-ItemProperty -LiteralPath $key
if ($entry.InstallLocation -ne $dir) { Fail "InstallLocation is '$($entry.InstallLocation)', expected '$dir'" }
if ($entry.QuietUninstallString -ne "`"$uninstaller`" /S") { Fail "QuietUninstallString is '$($entry.QuietUninstallString)'" }
if ($entry.PSObject.Properties.Name -contains 'DisplayVersion') { Fail 'the uninstall key has a DisplayVersion, which goes stale after an update' }

# The updater's swap, as the user: stage beside the exe, rename the running exe aside,
# move the new one into its place. Both leftovers stay for the uninstaller to remove.
$staging = Join-Path $dir 'wails-update-smoke'
New-Item -ItemType Directory -Path $staging | Out-Null
Copy-Item -LiteralPath $ExpectedExe -Destination (Join-Path $staging 'Omniview.exe')
$aside = "$exe.old.$([DateTime]::UtcNow.Ticks)"
Rename-Item -LiteralPath $exe -NewName (Split-Path -Leaf $aside)
Move-Item -LiteralPath (Join-Path $staging 'Omniview.exe') -Destination $exe
if ((Hash $exe) -ne $expected -or -not (Test-Path -LiteralPath $aside)) { Fail 'the updater-style swap did not take place' }

# An uninstall while Omniview.exe is in use must leave everything in place. _?= runs the
# uninstaller in place instead of from a %TEMP% copy, so -Wait and ExitCode are its own.
$lock = [IO.File]::Open($exe, 'Open', 'Read', 'Read')
try {
  $run = Start-Process -FilePath $uninstaller -ArgumentList "/S _?=$dir" -Wait -PassThru
} finally {
  $lock.Dispose()
}
if ($run.ExitCode -ne 67) { Fail "the uninstaller exited with $($run.ExitCode) while Omniview.exe was in use, expected 67" }
foreach ($path in $exe, $aside, $uninstaller, $key, $shortcut) {
  if (-not (Test-Path -LiteralPath $path)) { Fail "$path was removed by an uninstall that should have stopped" }
}

$run = Start-Process -FilePath $uninstaller -ArgumentList '/S' -Wait -PassThru
if ($run.ExitCode -ne 0) { Fail "the uninstaller exited with $($run.ExitCode)" }
# The uninstaller copies itself to %TEMP% and returns at once; wait for the copy's work.
$deadline = (Get-Date).AddSeconds(120)
while ((Get-Date) -lt $deadline -and ((Test-Path -LiteralPath $dir) -or (Test-Path -LiteralPath $key) -or (Test-Path -LiteralPath $shortcut))) {
  Start-Sleep -Milliseconds 500
}
foreach ($path in $dir, $key, $shortcut) {
  if (Test-Path -LiteralPath $path) { Fail "$path is still there after the uninstall" }
}
Write-Output "installer smoke passed: $Setup"
