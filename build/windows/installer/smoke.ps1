# Installs the Windows setup silently, checks what it installed, runs the in-app updater's
# helper against the installed copy, then uninstalls and checks that everything is gone.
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
# What runs from the install folder. CIM knows a process's image from its creation; Get-Process can report no Path for one that is still starting.
function Installed-Processes { @(Get-CimInstance Win32_Process | Where-Object { $_.ExecutablePath -and $_.ExecutablePath.StartsWith("$dir\", [StringComparison]::OrdinalIgnoreCase) }) }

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

# The in-app updater's own Wails helper, run from the installed copy as the user: it must
# exit 0 (swapped and relaunched), leave the staged exe in place of the installed one, and
# remove its wails-update-* staging folder. The Omniview it relaunched is stopped afterwards.
$staging = Join-Path $dir 'wails-update-smoke'
New-Item -ItemType Directory -Path $staging | Out-Null
$staged = Join-Path $staging 'Omniview.exe'
Copy-Item -LiteralPath $ExpectedExe -Destination $staged
$helperLog = Join-Path ([IO.Path]::GetTempPath()) 'omniview-helper-smoke.log'
$ready = Join-Path ([IO.Path]::GetTempPath()) 'omniview-helper-smoke.ready'
$helperEnv = @{
  WAILS_UPDATER_HELPER        = '1'
  WAILS_UPDATER_HELPER_TARGET = $exe
  WAILS_UPDATER_HELPER_NEW    = $staged
  WAILS_UPDATER_HELPER_PID    = '0'
  WAILS_UPDATER_HELPER_LOG    = $helperLog
  WAILS_UPDATER_HELPER_READY  = $ready
}
foreach ($name in $helperEnv.Keys) { Set-Item -LiteralPath "Env:$name" -Value $helperEnv[$name] }
try {
  $helper = Start-Process -FilePath $exe -PassThru
  $null = $helper.Handle
} finally {
  foreach ($name in $helperEnv.Keys) { Remove-Item -LiteralPath "Env:$name" }
}
if (-not $helper.WaitForExit(120000)) { Fail 'the updater helper did not finish within 120 s' }
if ($helper.ExitCode -ne 0) { Fail "the updater helper exited with $($helper.ExitCode): $(Get-Content -Raw -LiteralPath $helperLog -ErrorAction SilentlyContinue)" }
if ((Hash $exe) -ne $expected) { Fail 'the updater helper did not install the staged executable' }
if (Test-Path -LiteralPath $staging) { Fail 'the updater helper left its staging folder' }
# The relaunched Omniview starts processes of its own exe (the warm confirmation window). Stop until none is left: an uninstall
# that meets one stops, and without _?= nobody is told.
$deadline = (Get-Date).AddSeconds(60)
while ($running = Installed-Processes) {
  if ((Get-Date) -gt $deadline) { Fail "still running from $dir after 60 s: $($running.CommandLine -join '; ')" }
  foreach ($one in $running) {
    $process = Get-Process -Id $one.ProcessId -ErrorAction SilentlyContinue
    if ($process) { Stop-Process -InputObject $process -Force -ErrorAction SilentlyContinue; $null = $process.WaitForExit(30000) }
  }
}

# An uninstall while Omniview.exe is in use must leave everything in place. _?= runs the
# uninstaller in place instead of from a %TEMP% copy, so -Wait and ExitCode are its own.
$lock = [IO.File]::Open($exe, 'Open', 'Read', 'Read')
try {
  $run = Start-Process -FilePath $uninstaller -ArgumentList "/S _?=$dir" -Wait -PassThru
} finally {
  $lock.Dispose()
}
if ($run.ExitCode -ne 67) { Fail "the uninstaller exited with $($run.ExitCode) while Omniview.exe was in use, expected 67" }
foreach ($path in $exe, $uninstaller, $key, $shortcut) {
  if (-not (Test-Path -LiteralPath $path)) { Fail "$path was removed by an uninstall that should have stopped" }
}

$run = Start-Process -FilePath $uninstaller -ArgumentList '/S' -Wait -PassThru
if ($run.ExitCode -ne 0) { Fail "the uninstaller exited with $($run.ExitCode)" }
# The uninstaller copies itself to %TEMP% and returns at once; wait for the copy's work.
$deadline = (Get-Date).AddSeconds(120)
while ((Get-Date) -lt $deadline -and ((Test-Path -LiteralPath $dir) -or (Test-Path -LiteralPath $key) -or (Test-Path -LiteralPath $shortcut))) {
  Start-Sleep -Milliseconds 500
}
$left = @($dir, $key, $shortcut | Where-Object { Test-Path -LiteralPath $_ })
if ($left) {
  Write-Output "left after the uninstall: $($left -join ', ')"
  Get-ChildItem -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue | ForEach-Object { Write-Output "  file $($_.FullName)" }
  Installed-Processes | ForEach-Object { Write-Output "  process $($_.ProcessId) (parent $($_.ParentProcessId)) $($_.CommandLine)" }
  Fail "$($left -join ', ') is still there after the uninstall"
}
Write-Output "installer smoke passed: $Setup"
