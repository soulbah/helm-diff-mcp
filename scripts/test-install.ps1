$ErrorActionPreference = 'Stop'
$root = Join-Path ([System.IO.Path]::GetTempPath()) ([System.Guid]::NewGuid().ToString())
$fixture = Join-Path $root 'release'
$prefix = Join-Path $root 'prefix'
try {
    New-Item -ItemType Directory -Path $fixture -Force | Out-Null
    $binary = Join-Path $root 'helm-diff-mcp.exe'
    [System.IO.File]::WriteAllText($binary, 'synthetic binary')
    $arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
        'X64' { 'amd64' }
        'Arm64' { 'arm64' }
        default { throw 'Unsupported test architecture' }
    }
    $archive = "helm-diff-mcp_windows_$arch.zip"
    $archivePath = Join-Path $fixture $archive
    Compress-Archive -Path $binary -DestinationPath $archivePath
    $hash = (Get-FileHash -Algorithm SHA256 $archivePath).Hash.ToLowerInvariant()
    [System.IO.File]::WriteAllText((Join-Path $fixture 'SHA256SUMS'), "$hash  $archive`n")
    function Invoke-RestMethod { param($Uri) return @{ tag_name = 'v2026.1216.1' } }
    function Invoke-WebRequest {
        param($Uri, $OutFile, $TimeoutSec)
        if ($Uri -notmatch '^https://github\.com/soulbah/helm-diff-mcp/releases/download/v2026\.1216\.1/([^/]+)$') {
            throw 'Unexpected download URL'
        }
        Copy-Item -LiteralPath (Join-Path $fixture $Matches[1]) -Destination $OutFile
    }
    & (Join-Path $PSScriptRoot 'install.ps1') -Prefix $prefix
    $installed = Join-Path $prefix 'bin/helm-diff-mcp.exe'
    if ([System.IO.File]::ReadAllText($installed) -ne 'synthetic binary') { throw 'Incorrect installed binary' }
    [System.IO.File]::WriteAllText((Join-Path $fixture 'SHA256SUMS'), "$('0' * 64)  $archive`n")
    $rejected = $false
    try { & (Join-Path $PSScriptRoot 'install.ps1') -Version 'v2026.1216.1' -Prefix $prefix }
    catch {
        if ($_.Exception.Message -ne 'Checksum mismatch') { throw }
        $rejected = $true
    }
    if (-not $rejected) { throw 'Installer accepted an invalid checksum' }
    if ([System.IO.File]::ReadAllText($installed) -ne 'synthetic binary') { throw 'Rejected archive replaced the binary' }
    Write-Output 'Installer accepted the valid archive and rejected the invalid checksum.'
} finally {
    if (Test-Path -LiteralPath $root) { Remove-Item -LiteralPath $root -Recurse -Force }
}
