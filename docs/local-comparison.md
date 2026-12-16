# Compare two local charts

Use a local baseline when you want to compare two chart directories without a deployed release. Paths refer to files on the server's host.

```yaml
targets:
  checkout_local:
    baseline: /charts/baseline
    chart: /charts/candidate
    values:
      - /config/common.yaml
      - /config/staging.yaml
```

Call `helm_diff` with `{"target":"checkout_local"}`. Both charts use the candidate target's values files, in the listed order; later files take precedence. Values are applied after chart defaults.

The comparison reads files as they exist on disk, including uncommitted edits. Files are copied sequentially, so avoid editing them during a comparison. See the [main guide](../README.md) for installation, client setup and result limitations.
