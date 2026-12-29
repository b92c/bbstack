---
schema_version: 2
id: backend-go
name: Go Backend Engineering
priority: 90
scope: global
roles: [backend, code-review]
match:
  files: ["go.mod", "go.work"]
  globs: ["*.go"]
  intents: ["go", "golang", "api", "grpc", "http", "backend"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1200
---

<!-- L1: SUMMARY -->
- Propagate `context.Context` with explicit deadlines across I/O boundaries and wrap errors with `%w`.
- Close resources deterministically (`rows.Close()`, `rows.Err()`, file closes) and keep concurrency race-free.

<!-- L2: FULL -->
## Go Backend Guidelines
1. **Errors**: Return explicit errors wrapped with `fmt.Errorf("...: %w", err)` to preserve `errors.Is` / `errors.As`. Never silently swallow write or close errors.
2. **Context & Timeouts**: Accept `ctx context.Context` as the first parameter for I/O, DB, and RPC calls; enforce timeouts on outbound HTTP/gRPC clients.
3. **Resources**: Always `defer` cleanup (`resp.Body.Close()`, `rows.Close()`), and check `rows.Err()` after iterating `sql.Rows`.
4. **Concurrency**: Bound goroutine lifetimes with `context` cancellation and `sync.WaitGroup` / `errgroup`; verify with `go test -race ./...`.
5. **Safety**: Use parameterized SQL queries, validate file paths canonically, and construct secret-shaped test fixtures dynamically at runtime.
