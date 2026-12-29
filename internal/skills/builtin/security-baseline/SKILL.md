---
schema_version: 2
id: security-baseline
name: Security Baseline
priority: 95
locked: true
scope: global
roles: [security, code-review]
match:
  intents: ["auth", "security", "token", "secret", "sql"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Never log or persist raw secrets, tokens, or credentials; use parameterized queries and canonical path checks.
- Validate all untrusted input at boundaries and keep profile isolation fail-closed.

<!-- L2: FULL -->
## Security Baseline (Locked)
1. Validate and sanitize all untrusted inputs at boundaries (CLI, HTTP, MCP, hooks).
2. Never hardcode credentials or commit literal high-entropy tokens, JWTs, PEM/PGP blocks, or DB URIs with passwords.
3. Enforce strict path prefix checks after `filepath.Clean` / `EvalSymlinks`; use `Lstat` / `O_NOFOLLOW` for sensitive local files.
4. Use parameterized queries everywhere; never interpolate untrusted strings into SQL, shell commands, or prompts.
5. Keep authorization and profile isolation fail-closed.
