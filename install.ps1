# Builds and installs mcspawner on Windows, and makes the command available in
# new terminals. Safe to run again, which is also how you update.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    Write-Host "Go isn't installed. Get it from https://go.dev/dl/, open a new terminal, and try again."
    exit 1
}

Write-Host 'Building mcspawner...'
go install .
if ($LASTEXITCODE -ne 0) {
    Write-Host "It couldn't be installed. If mcspawner is open, stop the server, close the app, wait 10 seconds and try again."
    exit 1
}

$bin = go env GOBIN
if (-not $bin) { $bin = Join-Path ((go env GOPATH) -split ';')[0] 'bin' }
$app = Join-Path $bin 'mcspawner.exe'
try {
    & $app help | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "it exited with code $LASTEXITCODE" }
} catch {
    Write-Host "Installed to $app, but Windows wouldn't run it: $_"
    Write-Host 'See "Windows blocks the app" in docs/install.md.'
    exit 1
}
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
