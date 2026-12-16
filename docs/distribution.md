# Install and update

On macOS or Linux, install the latest release:

```sh
curl -fsSL https://soulbah.github.io/helm-diff-mcp/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
```

To select a release and installation prefix, set `VERSION` to a release tag:

```sh
curl -fsSL https://soulbah.github.io/helm-diff-mcp/install.sh | sh -s -- --version "$VERSION" --prefix "$HOME/.local"
```

On Windows, run the PowerShell installer:

```powershell
Invoke-WebRequest https://soulbah.github.io/helm-diff-mcp/install.ps1 -OutFile install.ps1
.\install.ps1
```

Add `$HOME\.local\bin` to the PATH used by your MCP client. In PowerShell, set `$Version` to a release tag and use `.\install.ps1 -Version $Version -Prefix "$HOME\tools"` to choose a release and installation prefix.

The installers support Linux, macOS and Windows on AMD64 and ARM64.

See the [main guide](../README.md) to connect your MCP client.
