# Installs a stable setup and a feature channel's setup beside each other and checks that neither install touches the
# other. Then installs the setup under test silently, checks what it installed, runs the in-app updater's helper against
# the installed copy, uninstalls and checks that everything is gone.
# Run it on a disposable Windows runner, as the user who will own the install:
#   pwsh build/windows/installer/smoke.ps1 -Setup <setup.exe> -ExpectedExe <the Omniview.exe it should install> `
#     -Channel <its channel> -BesideSetup <a setup of the other kind> -BesideChannel <its channel>
# Of the two channels, one is a feature channel and the other is stable or nightly.
param(
  [Parameter(Mandatory)] [string] $Setup,
  [Parameter(Mandatory)] [string] $ExpectedExe,
  [Parameter(Mandatory)] [string] $Channel,
  [Parameter(Mandatory)] [string] $BesideSetup,
  [Parameter(Mandatory)] [string] $BesideChannel
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

function Fail([string] $Message) { throw "installer smoke: $Message" }
function Hash([string] $Path) { (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash }
# What runs from an install folder. CIM knows a process's image from its creation; Get-Process can report no Path for one that is still starting.
function Installed-Processes([string] $Folder) { @(Get-CimInstance Win32_Process | Where-Object { $_.ExecutablePath -and $_.ExecutablePath.StartsWith("$Folder\", [StringComparison]::OrdinalIgnoreCase) }) }

# Where the setup of a channel puts things.
function Install-Of([string] $Of) {
  $name = if ($Of -like 'feature-*') { "Omniview ($Of)" } else { 'Omniview' }
  $folder = Join-Path $env:LOCALAPPDATA "Programs\$name"
  [pscustomobject]@{
    Name        = $name
    Dir         = $folder
    Exe         = Join-Path $folder 'Omniview.exe'
    Uninstaller = Join-Path $folder 'uninstall.exe'
    Key         = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\$name"
    Shortcut    = Join-Path ([Environment]::GetFolderPath('Programs')) "$name.lnk"
  }
}

function Install([string] $Path) {
  $run = Start-Process -FilePath $Path -ArgumentList '/S' -Wait -PassThru
  if ($run.ExitCode -ne 0) { Fail "$Path exited with $($run.ExitCode)" }
}

function Assert-Installed($Install) {
  foreach ($path in $Install.Exe, $Install.Uninstaller, $Install.Shortcut, $Install.Key) {
    if (-not (Test-Path -LiteralPath $path)) { Fail "$path was not installed" }
  }
  $entry = Get-ItemProperty -LiteralPath $Install.Key
  if ($entry.DisplayName -ne $Install.Name) { Fail "DisplayName is '$($entry.DisplayName)', expected '$($Install.Name)'" }
  if ($entry.InstallLocation -ne $Install.Dir) { Fail "InstallLocation is '$($entry.InstallLocation)', expected '$($Install.Dir)'" }
  $target = (New-Object -ComObject WScript.Shell).CreateShortcut($Install.Shortcut).TargetPath
  if ($target -ne $Install.Exe) { Fail "$($Install.Shortcut) starts '$target', expected '$($Install.Exe)'" }
}

# Everything of an install that another setup or uninstaller could change.
function Snapshot($Install) {
  @(
    Hash $Install.Exe
    Hash $Install.Uninstaller
    Hash $Install.Shortcut
    Get-ItemProperty -LiteralPath $Install.Key | Select-Object -Property * -ExcludeProperty PS* | ConvertTo-Json -Compress
  ) -join "`n"
}

function Uninstall($Install) {
  $run = Start-Process -FilePath $Install.Uninstaller -ArgumentList '/S' -Wait -PassThru
  if ($run.ExitCode -ne 0) { Fail "$($Install.Uninstaller) exited with $($run.ExitCode)" }
  # The uninstaller copies itself to %TEMP% and returns at once; wait for the copy's work.
  $paths = $Install.Dir, $Install.Key, $Install.Shortcut
  $deadline = (Get-Date).AddSeconds(120)
  while ((Get-Date) -lt $deadline -and @($paths | Where-Object { Test-Path -LiteralPath $_ })) {
    Start-Sleep -Milliseconds 500
  }
  $left = @($paths | Where-Object { Test-Path -LiteralPath $_ })
  if ($left) {
    Write-Output "left after the uninstall: $($left -join ', ')"
    Get-ChildItem -LiteralPath $Install.Dir -Recurse -Force -ErrorAction SilentlyContinue | ForEach-Object { Write-Output "  file $($_.FullName)" }
    Installed-Processes $Install.Dir | ForEach-Object { Write-Output "  process $($_.ProcessId) (parent $($_.ParentProcessId)) $($_.CommandLine)" }
    Fail "$($left -join ', ') is still there after the uninstall"
  }
}

$Setup = (Resolve-Path -LiteralPath $Setup).Path
$BesideSetup = (Resolve-Path -LiteralPath $BesideSetup).Path
$expected = Hash $ExpectedExe
$underTest = Install-Of $Channel
$beside = Install-Of $BesideChannel
if (($Channel -like 'feature-*') -eq ($BesideChannel -like 'feature-*')) { Fail "one of $Channel and $BesideChannel must be a feature channel" }
if ($Channel -like 'feature-*') {
  $stable, $stableSetup, $feature, $featureSetup = $beside, $BesideSetup, $underTest, $Setup
} else {
  $stable, $stableSetup, $feature, $featureSetup = $underTest, $Setup, $beside, $BesideSetup
}

foreach ($path in $stable.Dir, $stable.Key, $stable.Shortcut, $feature.Dir, $feature.Key, $feature.Shortcut) {
  if (Test-Path -LiteralPath $path) { Fail "$path exists before the install" }
}

# Stable first, then a feature channel's setup, which must leave stable as it was.
Install $stableSetup
Assert-Installed $stable
# Both setups hold the same executable: mark stable's, so that writing over it shows.
$stream = [IO.File]::Open($stable.Exe, 'Append')
try { $stream.WriteByte(0) } finally { $stream.Dispose() }
$stableBefore = Snapshot $stable
Install $featureSetup
Assert-Installed $feature
if ((Snapshot $stable) -ne $stableBefore) { Fail "the setup of $($feature.Name) changed the stable install" }

# Uninstalling one leaves the other.
Uninstall $feature
if ((Snapshot $stable) -ne $stableBefore) { Fail "uninstalling $($feature.Name) changed the stable install" }
Install $featureSetup
$featureBefore = Snapshot $feature
Uninstall $stable
if ((Snapshot $feature) -ne $featureBefore) { Fail "uninstalling stable changed $($feature.Name)" }
Uninstall $feature

# The setup under test, through install, in-app update and uninstall.
$dir, $exe, $uninstaller, $key, $shortcut = $underTest.Dir, $underTest.Exe, $underTest.Uninstaller, $underTest.Key, $underTest.Shortcut
Install $Setup
Assert-Installed $underTest
if ((Hash $exe) -ne $expected) { Fail "$exe is not the built executable" }
$entry = Get-ItemProperty -LiteralPath $key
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
while ($running = Installed-Processes $dir) {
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

Uninstall $underTest
Write-Output "installer smoke passed: $Setup"
