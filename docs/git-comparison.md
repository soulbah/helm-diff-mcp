# Compare a Git commit with a release

Configure a release target and explicitly allow the full commit IDs that clients may request:

```yaml
targets:
  checkout:
    chart: /repositories/example/charts/checkout
    values:
      - /repositories/example/config/staging.yaml
    release:
      name: checkout
      namespace: staging
      context: example-context
      kubeconfig: /private/readonly-kubeconfig
      git:
        repository: /repositories/example
        chart: charts/checkout
        allowed_commits:
          - "0123456789abcdef0123456789abcdef01234567"
```

Call `helm_diff` with `{"target":"checkout","source":"git","commit":"0123456789abcdef0123456789abcdef01234567"}`. The chart and configured values are read from that commit, and values paths must be inside the repository. The server does not fetch remote changes.

The server resolves `git` from its PATH when a Git comparison is requested; set `git.binary` to an absolute path if needed. Git and Docker Sandbox sources cannot be combined on one target. See the [main guide](../README.md) for release access and comparison limitations.
