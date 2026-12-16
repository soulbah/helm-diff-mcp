param(
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^[a-zA-Z0-9._-]+$')]
    [string]$Tag
)
$ErrorActionPreference = 'Stop'
$architecture = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
switch ($architecture) {
    'X64' { $arch = 'amd64' }
    'Arm64' { $arch = 'arm64' }
    default { throw "Unsupported architecture: $architecture" }
}
$archive = "helm-diff-mcp_windows_$arch.zip"
$temp = Join-Path ([System.IO.Path]::GetTempPath()) ([System.Guid]::NewGuid().ToString())
New-Item -ItemType Directory -Path $temp | Out-Null
try {
    & gh release download $Tag --repo soulbah/helm-diff-mcp --pattern $archive --pattern checksums.txt --dir $temp
    if ($LASTEXITCODE -ne 0) { throw 'Release download failed' }
    $lines = @(Get-Content (Join-Path $temp 'checksums.txt') | Where-Object { $_ -match "^[0-9a-f]{64}  $([regex]::Escape($archive))$" })
    if ($lines.Count -ne 1) { throw 'Missing or ambiguous checksum' }
    $expected = $lines[0].Substring(0, 64)
    $archivePath = Join-Path $temp $archive
    if ((Get-FileHash -Algorithm SHA256 $archivePath).Hash -ne $expected) { throw 'Checksum mismatch' }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [System.IO.Compression.ZipFile]::OpenRead($archivePath)
    try {
        $entries = @($zip.Entries | Where-Object { $_.FullName -eq 'helm-diff-mcp.exe' })
        if ($entries.Count -ne 1) { throw 'Missing or ambiguous binary' }
        [System.IO.Compression.ZipFileExtensions]::ExtractToFile($entries[0], (Join-Path $temp 'helm-diff-mcp.exe'))
    } finally { $zip.Dispose() }
    $destination = Join-Path $HOME '.local/bin'
    New-Item -ItemType Directory -Path $destination -Force | Out-Null
    Copy-Item (Join-Path $temp 'helm-diff-mcp.exe') (Join-Path $destination 'helm-diff-mcp.exe') -Force
    Write-Output "Installed to $destination\helm-diff-mcp.exe"
} finally {
    Remove-Item -LiteralPath $temp -Recurse -Force
}
