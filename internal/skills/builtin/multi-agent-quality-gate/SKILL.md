---
schema_version: 2
id: multi-agent-quality-gate
name: Multi-Agent Quality Gate
priority: 88
scope: global
roles: [architecture, code-review, security, release]
match:
  intents: ["plan", "critique", "pentest", "release", "launch", "audit", "hardening"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Run a 4-stage delivery gate: (1) Plan + adversarial critique, (2) Branch implementation + deterministic checks + dynamic secret fixtures, (3) Independent code review + security pentest remediating CRITICAL/HIGH/MEDIUM, (4) PO release readiness check.

<!-- L2: FULL -->
## Stage 1 — Plan & Architectural Criticism
1. Break work into an ordered plan/backlog and critique edge cases, performance, macOS/Linux CI portability, and security boundaries before coding.

## Stage 2 — Branch Implementation & Deterministic Gates
1. Work on a feature/fix branch (never direct to `main`), run linter, `-race` tests, build/size checks, and domain evals, and assemble secret-shaped test fixtures dynamically at runtime.

## Stage 3 — Independent Code Review & Security Pentest
1. Audit isolation/profile bypasses, SSRF/DNS rebinding, prompt/XML delimiter escaping, `Lstat`/`O_NOFOLLOW` + `0600` file perms, and DLP redaction; remediate all `CRITICAL`/`HIGH`/`MEDIUM` findings and re-run Stage 2 gates.

## Stage 4 — PO Launch Readiness (Releases)
1. Verify README/docs showcase, visual asset inspection, OSS governance (`LICENSE`, `SECURITY.md`, `CONTRIBUTING.md`, `CHANGELOG.md`), `--version`, and green CI/release workflows before tagging.
