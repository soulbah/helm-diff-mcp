$ErrorActionPreference = 'Stop'
$root = Join-Path ([System.IO.Path]::GetTempPath()) ([System.Guid]::NewGuid().ToString())
$mock = Join-Path $root 'mock'
$fixture = Join-Path $root 'release'
$testHome = Join-Path $root 'home'
$oldPath = $env:PATH
$oldHome = $env:HOME
$oldProfile = $env:USERPROFILE
$oldFixture = $env:GH_TEST_RELEASE
try {
    foreach ($dir in @($mock, $fixture, $testHome)) {
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
    }
    $binary = Join-Path $root 'helm-diff-mcp.exe'
    [System.IO.File]::WriteAllText($binary, 'synthetic binary')
    $architecture = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
    $arch = switch ($architecture) {
        'X64' { 'amd64' }
        'Arm64' { 'arm64' }
        default { throw "Unsupported test architecture: $architecture" }
    }
    $archive = "helm-diff-mcp_windows_$arch.zip"
    $archivePath = Join-Path $fixture $archive
    Compress-Archive -Path $binary -DestinationPath $archivePath
    $hash = (Get-FileHash -Algorithm SHA256 $archivePath).Hash.ToLowerInvariant()
    [System.IO.File]::WriteAllText((Join-Path $fixture 'checksums.txt'), "$hash  $archive`n")

    if ($IsWindows) {
        $gh = Join-Path $mock 'gh.cmd'
        @'
@echo off
:parse
if "%~1"=="--dir" goto copy
shift
if "%~1"=="" exit /b 2
goto parse
:copy
shift
copy /y "%GH_TEST_RELEASE%\*.zip" "%~1\" >nul
if errorlevel 1 exit /b 1
copy /y "%GH_TEST_RELEASE%\checksums.txt" "%~1\" >nul
if errorlevel 1 exit /b 1
exit /b 0
'@ | Set-Content -Encoding ascii $gh
    } else {
        $gh = Join-Path $mock 'gh'
        @'
#!/bin/sh
while [ "$#" -gt 0 ]; do
  if [ "$1" = --dir ]; then shift; dest=$1; fi
  shift
done
cp "$GH_TEST_RELEASE"/*.zip "$GH_TEST_RELEASE/checksums.txt" "$dest/"
'@ | Set-Content -Encoding ascii $gh
        & chmod +x $gh
        if ($LASTEXITCODE -ne 0) { throw 'Cannot prepare GitHub CLI double' }
    }
    $env:PATH = "$mock$([System.IO.Path]::PathSeparator)$oldPath"
    $env:HOME = $testHome
    $env:USERPROFILE = $testHome
    $env:GH_TEST_RELEASE = $fixture
    $pwsh = (Get-Process -Id $PID).Path
    $installer = Join-Path $PSScriptRoot 'install.ps1'
    & $pwsh -NoProfile -File $installer -Tag 'v2026.1216.1'
    if ($LASTEXITCODE -ne 0) { throw 'Installer rejected a valid archive' }
    $installed = Join-Path $testHome '.local/bin/helm-diff-mcp.exe'
    if ([System.IO.File]::ReadAllText($installed) -ne 'synthetic binary') { throw 'Incorrect installed binary' }

    [System.IO.File]::WriteAllText((Join-Path $fixture 'checksums.txt'), "$('0' * 64)  $archive`n")
    & $pwsh -NoProfile -File $installer -Tag 'v2026.1216.1'
    if ($LASTEXITCODE -eq 0) { throw 'Installer accepted an invalid checksum' }
    if ([System.IO.File]::ReadAllText($installed) -ne 'synthetic binary') { throw 'Rejected archive replaced the binary' }
    $global:LASTEXITCODE = 0
    Write-Output 'Installer accepted the valid archive and rejected the invalid checksum.'
} finally {
    $env:PATH = $oldPath
    $env:HOME = $oldHome
    $env:USERPROFILE = $oldProfile
    $env:GH_TEST_RELEASE = $oldFixture
    if (Test-Path -LiteralPath $root) { Remove-Item -LiteralPath $root -Recurse -Force }
}
