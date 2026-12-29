---
schema_version: 2
id: typescript-strict
name: Strict TypeScript
priority: 84
scope: global
roles: [frontend, backend, code-review]
match:
  files: ["tsconfig.json"]
  globs: ["*.ts", "*.tsx"]
  intents: ["typescript", "types", "tsconfig", "type safety"]
budget:
  summary_max_tokens: 120
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Prefer `unknown` with runtime narrowing over `any`, enable `strict` compiler flags, and use discriminated unions for domain states.
- Validate external JSON/API payloads at runtime before trusting TypeScript types.

<!-- L2: FULL -->
## Strict TypeScript Guidelines
1. **No `any` Escape Hatches**: Use `unknown` and type guards or schema validators (Zod/Valibot) at I/O boundaries.
2. **Model States Explicitly**: Use discriminated unions and exhaustive `switch` checks instead of bags of optional booleans.
3. **Null Safety**: Respect `strictNullChecks` and `noUncheckedIndexedAccess`; handle missing values cleanly without `!` assertions.
4. **Type-Only Imports**: Use `import type` for types to keep bundles lean and avoid circular runtime imports.
