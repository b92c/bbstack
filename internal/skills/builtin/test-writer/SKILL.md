---
schema_version: 2
id: test-writer
name: Test Writer
priority: 84
scope: global
roles: [testing, qa]
match:
  globs: ["*_test.go", "*.test.ts", "*.test.tsx", "test_*.py", "*_test.py"]
  intents: ["test", "tdd", "unit", "integration", "coverage", "spec"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Write deterministic, fast, isolated tests using table-driven/parametrized cases covering happy paths, boundaries, and error modes.
- Construct secret-shaped test fixtures dynamically at runtime and never depend on hardcoded `/tmp/` paths or live external networks.

<!-- L2: FULL -->
## Testing Guidelines
1. **Determinism**: Eliminate wall-clock sleeps, random ordering, and shared mutable state; inject clocks, temp dirs (`t.TempDir()` / `tmp_path`), and fakes.
2. **Coverage Focus**: Prioritize edge cases, invalid inputs, error propagation, concurrency (`-race`), and security boundaries over trivial getter tests.
3. **Cross-OS Portability**: Never hardcode `/tmp/` exclusions when testing temp paths (macOS uses `/var/folders/...`, Linux CI uses `/tmp/...`).
4. **Secret-Scanner Safe Fixtures**: Build token, JWT, PEM/PGP, and DB URI fixtures dynamically at runtime so secret scanners never flag test suites.
5. **Clear Assertions**: Assert both expected outcomes and meaningful error types/reasons so failures immediately explain what broke.
