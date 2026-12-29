---
schema_version: 2
id: phase-planner
name: Phase Planner
priority: 83
scope: global
roles: [planning, architecture]
match:
  intents: ["plan", "phase", "backlog", "breakdown", "spec", "milestone", "roadmap"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Break specs and phases into small, ordered, testable tasks before editing code; surface risks, dependencies, and open decisions early.
- Define explicit acceptance criteria and verification commands for every phase.

<!-- L2: FULL -->
## Phase Planning Workflow
1. **Gather Ground Truth**: Read the relevant spec, ADRs, existing code, and memory rules before drafting tasks.
2. **Small Executable Tasks**: Split work into incremental steps that another engineer or agent can execute without guessing.
3. **Dependencies & Risk First**: Order schema/contract changes before callers; call out security, isolation, migration, and cross-OS CI risks.
4. **Verification Gate**: Attach concrete checks (unit tests, `-race`, linters, evals, manual smoke test) to every phase.
5. **Review Before Coding**: Highlight open product/design trade-offs clearly so the user can approve before execution begins.
