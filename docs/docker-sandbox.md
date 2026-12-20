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

See the [main guide](../README.md) for client setup and comparison limitations.
