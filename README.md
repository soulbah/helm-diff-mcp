# Helm Diff MCP

See how an uncommitted chart change compares with a deployed Helm release, without deploying it.

![A local chart and a deployed release are compared by the MCP server.](docs/assets/comparison.svg)

For example, after changing the checkout image locally, `helm_diff` returns the native diff:

```diff
default, checkout, Deployment (apps) has changed:
  # Source: checkout/templates/resource.yaml
  apiVersion: apps/v1
  kind: Deployment
  metadata:
    name: checkout
    namespace: default
  spec:
    replicas: 1
    template:
      metadata:
        labels:
          app: checkout
      spec:
        containers:
          - name: app
-           image: example.invalid/checkout:v1
+           image: example.invalid/checkout:v2
```

The comparison reads the files currently on disk, including uncommitted edits. It does not change the release.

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

The text response is the native, non-colored diff. Secret values are redacted by default, but resource names and values from other kinds can appear, so treat the response as sensitive. Structured content separately reports change counts, resource actions and the release revision.

The release side uses the stored rendered manifest. The candidate uses chart defaults and the configured values, not previously deployed values or live cluster capabilities. This is a two-state comparison, not a drift check or a three-way upgrade simulation.

Rendering uses offline default Kubernetes capabilities, includes hooks except test hooks, excludes CRDs from `crds/`, and does not download dependencies or run post-renderers. Files are read sequentially rather than atomically; avoid editing them during a comparison.

The rendering worker runs as the server user without operating-system filesystem or network isolation. Only use charts and configuration from sources you trust.

## More comparisons

- [Compare two local charts](docs/local-comparison.md).
- [Compare an authorized Git commit to a release](docs/git-comparison.md).
- [Read files inside Docker Sandbox](docs/docker-sandbox.md).

## Project

See [contributing](CONTRIBUTING.md) and [security reporting](SECURITY.md). Helm Diff MCP is distributed under the [MIT license](LICENSE); third-party components have their own terms.
