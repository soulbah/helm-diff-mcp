# Read charts inside Docker Sandbox

When chart files are not shared with the host, configure the sandbox as the source for a target:

```yaml
targets:
  checkout:
    docker_sandbox:
      name: checkout-sandbox
    chart: /home/agent/workspace/charts/checkout
    values:
      - /home/agent/workspace/config/staging.yaml
    release:
      name: checkout
      namespace: staging
      context: example-context
      kubeconfig: /private/readonly-kubeconfig
```

Chart, baseline and values paths are absolute paths inside the sandbox. Release identity and kubeconfig remain on the host. The host needs the Docker Sandbox CLI and the sandbox needs `/usr/bin/tar`. Set `docker_sandbox.binary` and `docker_sandbox.home` to absolute paths if the defaults are unsuitable.

Restrict access to the server registration: the server cannot identify which client called it. Files controlled inside the sandbox are untrusted, and separate exports can observe concurrent edits. Git sources cannot be combined with a Docker Sandbox source on one target.

## Verify a synthetic gateway fixture

For a disposable integration fixture, build the gateway checker for the sandbox's operating system and architecture. For example, on a Linux ARM64 sandbox:

```sh
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o gateway-smoke ./tools/gateway-smoke
```

Run the binary inside the sandbox after the gateway is configured with a `synthetic` target comparing charts whose `data.value` changes from `baseline` to `chart`:

```sh
./gateway-smoke -endpoint http://mcp-gateway.docker.internal/mcp
```

Keep the sandbox's proxy environment when running the checker; it uses the configured HTTP proxy only for the gateway hostname, honors `NO_PROXY`, and bypasses the proxy for loopback addresses.

The checker discovers the tool and validates its advertised output schema against the filtered structured response. It also checks for exactly one text item with the expected synthetic diff. It does not test policy denials or create a sandbox, cluster, release, or chart. Run it only against an explicitly authorized fixture.

See the [main guide](../README.md) for client setup and comparison limitations.
