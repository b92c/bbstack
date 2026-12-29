---
schema_version: 2
id: code-review
name: Engineering Code Review
priority: 85
scope: global
roles: [code-review]
match:
  intents: ["review", "pr", "diff", "refactor"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Prioritize correctness, edge-case guards, concurrency safety, and clear error propagation.
- Flag duplicated logic, silent error swallowing, and missing tests for failure paths.

<!-- L2: FULL -->
## Code Review Checklist
1. Correctness and invariants first; style second.
2. Check boundary conditions, nil/empty inputs, timeouts, and resource cleanup.
3. Verify concurrency safety (locks, cancellation, race conditions, goroutine/task leaks).
4. Verify security: injection, path traversal, secret exposure, and authz checks.
5. Confirm tests cover both happy paths and failure modes introduced by the diff.
