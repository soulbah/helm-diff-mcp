# Contributing

Changes and focused bug reports are welcome. Explain the behavior you expect and include a minimal example without credentials, private chart contents or cluster data.

To check a source checkout, install the Go version specified in `go.mod`, then run:

```sh
make check
```

The checks use synthetic fixtures and do not require a cluster. Do not include kubeconfigs or secrets in a contribution. Run `make build` when you need a local binary in `bin/`.

Open a pull request with a concise explanation of the change and its verification. See [security reporting](SECURITY.md) for suspected vulnerabilities and the [main guide](README.md) for usage.

For a release, generate notes with `go run ./tools/release-notes <tag>`, review and edit the result, then provide the reviewed text to the release workflow. The notes include features, user-visible fixes and breaking changes with migration instructions. A release requires a successful full CI run on the exact `main` commit, including native Windows ARM64. If its push ran documentation-only checks, run the CI workflow manually on `main` and wait for all platform checks before starting the release workflow.
