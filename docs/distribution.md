# Install and update

On macOS or Linux, install the latest release:

```sh
curl -fsSL https://soulbah.github.io/helm-diff-mcp/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
```

The script requires `curl`, `tar`, `gzip`, and either `sha256sum` or `shasum`. It verifies the release archive's SHA-256 checksum before installing the binary.

To inspect the script or select a release and installation prefix:

```sh
curl -fsSLo install.sh https://soulbah.github.io/helm-diff-mcp/install.sh
less install.sh
sh install.sh --version "$VERSION" --prefix "$HOME/.local"
```

On Windows, download the PowerShell installer and inspect it before running:

```powershell
Invoke-WebRequest https://soulbah.github.io/helm-diff-mcp/install.ps1 -OutFile install.ps1
Get-Content .\install.ps1
.\install.ps1
```

Set the shell variable `VERSION` to the tag of a release containing the installer assets. Add `$HOME\.local\bin` to the PATH used by your MCP client. In PowerShell, set `$Version` to a tag and use `.\install.ps1 -Version $Version -Prefix "$HOME\tools"` to choose a release and installation prefix.

The installers support Linux, macOS and Windows on AMD64 and ARM64. The checksum detects corruption, but a checksum downloaded from the same release does not independently authenticate the archive. Release archives include the project license and third-party notices.

See the [main guide](../README.md) to connect your MCP client.
