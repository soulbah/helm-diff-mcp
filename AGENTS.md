# Project guidance

Keep the MCP interface host-configured and closed to arbitrary paths, flags, and commands. Preserve Secret redaction, and return diff text once with structured metadata separately. Treat chart contents and external output as untrusted.

Use synthetic fixtures and injected doubles for development. Do not put credentials, kubeconfigs, private charts, or cluster data in contributions. Read the relevant documentation and preserve unrelated changes.

For each defect, find or open an issue, fix the cause, and add focused regression coverage. Run targeted checks during development and `make check` before completion. Describe results and limitations in the pull request; keep documentation concise and verifiable.

Use `type/description` branch names. Write commit subjects and pull request titles as `type(scope): subject`, for example `fix(mcp): reject invalid input`. Reference issues in the pull request and use the protected review and merge process. See CONTRIBUTING.md and SECURITY.md.
