param(
    [string]$Version = '',
    [string]$Prefix = (Join-Path $HOME '.local')
)
$ErrorActionPreference = 'Stop'
$release = 'https://github.com/soulbah/helm-diff-mcp/releases'
if (-not $Version) {
    $Version = (Invoke-RestMethod -Uri 'https://api.github.com/repos/soulbah/helm-diff-mcp/releases/latest').tag_name
}
if ($Version -notmatch '^v[0-9]{4}\.(1[0-2]|[1-9])(0[1-9]|[12][0-9]|3[01])\.[1-9][0-9]*$') {
    throw 'Invalid release tag'
}
if (-not $Prefix) { throw 'A prefix is required' }
$arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
    'X64' { 'amd64' }
    'Arm64' { 'arm64' }
    default { throw 'Unsupported architecture' }
}
$archive = "helm-diff-mcp_windows_$arch.zip"
$temp = Join-Path ([System.IO.Path]::GetTempPath()) ([System.Guid]::NewGuid().ToString())
New-Item -ItemType Directory -Path $temp | Out-Null
try {
    foreach ($asset in @('SHA256SUMS', $archive)) {
        Invoke-WebRequest -Uri "$release/download/$Version/$asset" -OutFile (Join-Path $temp $asset) -TimeoutSec 120
    }
    if ((Get-Item (Join-Path $temp 'SHA256SUMS')).Length -gt 65536) { throw 'Checksum file too large' }
    $lines = @(Get-Content (Join-Path $temp 'SHA256SUMS') | Where-Object { $_ -match "^[0-9a-f]{64}  $([regex]::Escape($archive))$" })
    if ($lines.Count -ne 1) { throw 'Missing or ambiguous checksum' }
    $archivePath = Join-Path $temp $archive
    if ((Get-Item $archivePath).Length -gt 134217728) { throw 'Archive too large' }
    if ((Get-FileHash -Algorithm SHA256 $archivePath).Hash -ne $lines[0].Substring(0, 64)) { throw 'Checksum mismatch' }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [System.IO.Compression.ZipFile]::OpenRead($archivePath)
    try {
        $entries = @($zip.Entries | Where-Object { $_.FullName -eq 'helm-diff-mcp.exe' })
        if ($entries.Count -ne 1) { throw 'Missing or ambiguous binary' }
        if ($entries[0].Length -gt 134217728 -or $entries[0].Length -eq 0) { throw 'Invalid binary size' }
        [System.IO.Compression.ZipFileExtensions]::ExtractToFile($entries[0], (Join-Path $temp 'helm-diff-mcp.exe'))
    } finally { $zip.Dispose() }
    $destination = Join-Path $Prefix 'bin'
    New-Item -ItemType Directory -Path $destination -Force | Out-Null
    $staged = Join-Path $destination ('.helm-diff-mcp-' + [System.Guid]::NewGuid().ToString())
    try {
        [System.IO.File]::Copy((Join-Path $temp 'helm-diff-mcp.exe'), $staged)
        [System.IO.File]::Move($staged, (Join-Path $destination 'helm-diff-mcp.exe'), $true)
    } finally {
        if (Test-Path -LiteralPath $staged) { Remove-Item -LiteralPath $staged -Force }
    }
    Write-Output "Installed to $destination\helm-diff-mcp.exe"
} finally {
    Remove-Item -LiteralPath $temp -Recurse -Force
}
