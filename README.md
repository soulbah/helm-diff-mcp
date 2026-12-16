# Helm Diff MCP

Ask your agent what would change in a Helm release before you commit or deploy.

Helm Diff MCP includes the [helm-diff](https://github.com/databus23/helm-diff) comparison engine in a single binary.

```diff
- image: nginx:1.27.4-alpine
+ image: nginx:1.27.5-alpine
```

## Install

On macOS or Linux:

```sh
curl -fsSL https://soulbah.github.io/helm-diff-mcp/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
```

See [installation options](docs/distribution.md) for Windows, choosing a version and changing the installation directory.

## Connect your client

Create a configuration file at an absolute path, replacing the example paths and release identity:

```yaml
targets:
  checkout:
    chart: /workspace/checkout/charts/checkout
    values:
      - /workspace/checkout/values/default.yaml
    release:
      name: checkout
      namespace: default
      context: example-context
      kubeconfig: /private/readonly-kubeconfig
```

The release reader needs read-only access to the release's Kubernetes Secrets. It supports the Helm Secret storage driver.

For VS Code, add the server to `.vscode/mcp.json`:

```json
{
  "servers": {
    "helm-diff": {
      "type": "stdio",
      "command": "helm-diff-mcp",
      "args": ["-config", "/absolute/path/config.yaml"]
    }
  }
}
```

Reconnect the client and call `helm_diff`:

```json
{"target":"checkout"}
```

The host configuration chooses the chart, values and release. A client cannot pass arbitrary paths, flags or commands.

## Interpret the result

The diff compares your local chart with the last deployed Helm manifest, not the live cluster. The candidate uses chart defaults and the configured values, not values from the deployed release.

### Security

Helm Diff masks Kubernetes Secret data by default. Values in ConfigMaps and annotations remain visible.

[Douve](https://github.com/soulbah/douve) can redact sensitive values from the diff before it reaches your agent.

## More comparisons

- [Compare two local charts](docs/local-comparison.md).
- [Compare an authorized Git commit to a release](docs/git-comparison.md).
- [Read files inside Docker Sandbox](docs/docker-sandbox.md).

## Project

See [contributing](CONTRIBUTING.md) and [security reporting](SECURITY.md). Helm Diff MCP is distributed under the [MIT license](LICENSE); third-party components have their own terms.
