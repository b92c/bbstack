# Contributing to `bbstack`

Thank you for contributing!

## Requirements
- Go (version specified in [`go.mod`](go.mod))
- [`golangci-lint`](https://golangci-lint.run/)

## Local Development & Verification

```bash
# Lint
golangci-lint run

# Run all tests with race detector (zero-CGO)
CGO_ENABLED=0 go test -count=1 -race ./...

# Build static binary and enforce < 25 MB size gate
make size-check

# Run offline evaluation harness
./bin/bbstack eval
```

## Security & Test Guidelines
- Never commit literal API keys, JWTs, DB URIs with passwords, or high-entropy secrets in tests or docs — synthesize fixtures at runtime.
- Always preserve profile isolation (`*profile.Handle`) and fail-closed defaults (`quarantine`).
- Use `BBSTACK_HOME=$(mktemp -d)` in tests so developer config/memory directories are never touched.
- Use `Lstat`/`O_NOFOLLOW` for sensitive file reads/writes (DBs, audit logs, overrides, skills).
