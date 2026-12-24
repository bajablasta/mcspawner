# Builds and installs mcspawner on Windows, and makes the command available in
# new terminals. Safe to run again, which is also how you update.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    Write-Host "Go isn't installed. Get it from https://go.dev/dl/, open a new terminal, and try again."
    exit 1
}

$bin = go env GOBIN
if (-not $bin) { $bin = Join-Path ((go env GOPATH) -split ';')[0] 'bin' }
New-Item -ItemType Directory -Force $bin | Out-Null
$app = Join-Path $bin 'mcspawner.exe'
$new = Join-Path $bin 'mcspawner.new.exe'

Write-Host 'Building mcspawner...'
go build -o $new .
if ($LASTEXITCODE -ne 0) {
    Write-Host "It couldn't be built, so nothing was changed."
    exit 1
}

# Swap the new build in only once it has run, so that one Windows blocks can't
# replace a copy that works.
try {
    & $new help | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "it exited with code $LASTEXITCODE" }
} catch {
    Remove-Item $new -ErrorAction SilentlyContinue
    Write-Host "Windows wouldn't run the new version, so nothing was changed: $_"
    Write-Host 'See "Windows blocks the app" in docs/install.md.'
    exit 1
}

# A program that's running can be renamed but not replaced. Its old file goes
# the next time this runs.
Get-ChildItem $bin | Where-Object { $_.Name -like 'mcspawner.old-*.exe' -or $_.Name -eq 'mcspawner.exe~' } |
    Remove-Item -ErrorAction SilentlyContinue
$old = Join-Path $bin "mcspawner.old-$(Get-Date -Format yyyyMMddHHmmss).exe"
if (Test-Path $app) { Move-Item $app $old }
try {
    Move-Item $new $app
} catch {
    if (Test-Path $old) { Move-Item $old $app }
    throw
}
Remove-Item $old -ErrorAction SilentlyContinue
Write-Host "Installed to $app"

function Test-OnPath([string]$list) {
    foreach ($entry in $list -split ';') {
        if ([Environment]::ExpandEnvironmentVariables($entry).TrimEnd('\') -eq $bin.TrimEnd('\')) { return $true }
    }
    return $false
}

$machine = [Environment]::GetEnvironmentVariable('Path', 'Machine')
# Read the raw value, so that entries such as %USERPROFILE%\bin stay as they are.
$key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
$user = [string]$key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
if (-not (Test-OnPath $user) -and -not (Test-OnPath $machine)) {
    $new = (@($user.TrimEnd(';'), $bin) | Where-Object { $_ }) -join ';'
    $key.SetValue('Path', $new, 'ExpandString')
    # Changing any variable this way tells Windows to reload them all.
    [Environment]::SetEnvironmentVariable('MCSPAWNER_INSTALLER', $null, 'User')
    Write-Host "Added $bin to your PATH"
}
$key.Close()

if (Test-OnPath $env:Path) {
    Write-Host 'Run it with: mcspawner'
} else {
    Write-Host 'Open a new terminal, then run: mcspawner'
}
