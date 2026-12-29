---
schema_version: 2
id: bug-fixer
name: Bug Fixer
priority: 86
scope: global
roles: [bugfix, backend, frontend]
match:
  intents: ["bug", "fix", "error", "panic", "crash", "debug", "regression"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Reproduce the failure first, isolate root cause before editing, apply the smallest safe fix, and add a regression test.
- Never mask symptoms with broad catches, silent fallbacks, or unrelated refactors.

<!-- L2: FULL -->
## Bug Fixing Workflow
1. **Reproduce**: Capture the exact failing input, command, log, or stack trace before changing code.
2. **Isolate Root Cause**: Trace state and boundary conditions to the originating defect rather than patching downstream symptoms.
3. **Minimal Safe Fix**: Change only what is required to fix the defect and preserve existing contracts and invariants.
4. **Regression Test**: Add a focused automated test that fails before the fix and passes after.
5. **Verify**: Re-run the affected test suite (plus `-race` for concurrent code) and inspect the diff for unintended changes.
