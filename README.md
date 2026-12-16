# helm-diff-mcp

Compare Helm charts and deployed releases through an MCP stdio server without deploying changes. The host chooses the charts, values, releases and authorized Git commits; clients select a configured target without providing paths or commands.

## Setup

Install from a private release. You need repository access and the [GitHub CLI](https://cli.github.com/) authenticated with that access. Clone the private repository to obtain the installation scripts, then select an existing release tag:

```sh
git clone https://github.com/soulbah/helm-diff-mcp.git
cd helm-diff-mcp
sh scripts/install.sh v2026.1216.1
```

On Windows, run from the cloned repository:

```powershell
.\scripts\install.ps1 -Tag v2026.1216.1
```

Replace the example tag with an available release. Both scripts verify the archive's SHA-256 checksum and install to `~/.local/bin` (`$HOME\.local\bin` on Windows). Add that directory to the PATH available to your MCP client. For example, configure VS Code in `.vscode/mcp.json`:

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

Create a configuration file in a private location using the following example, replacing its paths and identities. The default source is the host filesystem:

```yaml
targets:
  checkout_local:
    baseline: /charts/baseline
    chart: /charts/candidate
    values:
      - /config/common.yaml
      - /config/staging.yaml
  checkout_staging:
    chart: /repositories/example/charts/checkout
    values:
      - /repositories/example/config/common.yaml
      - /repositories/example/config/staging.yaml
    release:
      name: checkout
      namespace: staging
      context: example-context
      kubeconfig: /private/readonly-kubeconfig
```

Configuration is a single strict YAML document. `timeout_seconds` defaults to 30 and, when specified, must be between 1 and 120. Chart and values paths are absolute; up to 32 values files are applied in order, with later files taking precedence. A target uses either `baseline` for a local comparison or `release` for a deployed release.

To enable Git comparisons for a release target, add this under its `release` configuration:

```yaml
git:
  repository: /repositories/example
  chart: charts/checkout
  allowed_commits:
    - "0123456789abcdef0123456789abcdef01234567"
```

Git defaults to `/usr/bin/git` on macOS and Linux; set `binary` to another absolute path if needed.

Chart rendering runs in a separate Go worker with CPU, memory, wall-time, input and output limits, and a minimal environment. This is process-level fault containment, not an operating-system sandbox: the worker runs as the server user, and the operating system does not restrict its file or network access. The render request contains no Kubernetes client or kubeconfig; DNS and the Helm template functions `env` and `expandenv` are disabled. JSON Schema references are limited to the same schema document; external file, HTTP, HTTPS and URN references are rejected. Chart dependencies must already be present in the chart snapshot; the renderer does not download them or run post-renderers. The release reader remains a separate operation and requires read-only access to the relevant release Secrets; it supports the Kubernetes Secret storage driver.

## Compare charts

Call the `helm_diff` tool with the target name:

```json
{"target":"checkout_local"}
```

This compares the configured baseline and candidate charts. The candidate's configured values files apply to both charts.

To compare a local chart with the configured deployed release:

```json
{"target":"checkout_staging"}
```

The configured values apply to the candidate; the release side uses its stored rendered manifest. Candidate rendering uses chart defaults and configured values, not previously deployed values or live cluster capabilities.

To compare an authorized Git commit with the configured release:

```json
{"target":"checkout_staging","source":"git","commit":"0123456789abcdef0123456789abcdef01234567"}
```

The commit must be a complete ID listed in `allowed_commits`. The chart and values files are read from that commit; values paths must be inside the configured repository. Git does not fetch remote changes.

## Files inside Docker Sandbox

If chart or values files are not shared with the host and exist inside a Docker Sandbox, add `docker_sandbox.name` to the target:

```yaml
timeout_seconds: 30
targets:
  checkout_staging:
    docker_sandbox:
      name: checkout-sandbox
    chart: /home/agent/workspace/chart-repo/charts/checkout
    values:
      - /home/agent/workspace/config-repo/base.yaml
    release:
      name: checkout
      namespace: staging
      context: example-context
      kubeconfig: /private/readonly-kubeconfig
```

Chart, baseline and values paths then refer to absolute paths inside that sandbox; the release configuration remains on the host. The sandbox needs `/usr/bin/tar`, and the host needs the Docker Sandbox CLI. The server searches standard CLI locations and uses the host user's home; `docker_sandbox.binary` and `docker_sandbox.home` can optionally specify absolute paths. Git sources cannot be combined with a Docker Sandbox source on the same target. See `config.sandbox.example.yaml` for another example.

Restrict access to the server registration: the server cannot identify which client called it. Files controlled inside the sandbox are untrusted, and separate file exports can observe concurrent edits.

## Results and limitations

The single text content is the built-in, non-colored helm-diff Go library output, including its resource headers, full manifest context and line ordering. Secret values use the library's default redaction; `show-secrets` is never enabled. Other manifest values and resource names can appear in the diff.

`structuredContent` separately reports whether resources changed, counts of additions, modifications and removals, numbered resource actions, and the release revision when applicable. It contains no second copy of the diff. Resource names and container names are not included in this structured summary; `fields_omitted` indicates details omitted from its resource metadata.

This is a two-state comparison, not a live drift check or a three-way upgrade simulation. Rendering uses offline default Kubernetes capabilities, includes hooks except test hooks, excludes CRDs from `crds/`, and does not download dependencies or run post-renderers. Avoid editing source files during a comparison because snapshots are not atomic.

Release access has been validated against a synthetic release in a disposable local kind cluster. Docker Sandbox export has not been verified end to end. No operating-system isolation is provided.
