---
schema_version: 2
id: documentation-writer
name: Documentation Writer
priority: 74
scope: global
roles: [docs]
match:
  globs: ["*.md", "docs/**"]
  intents: ["docs", "documentation", "readme", "guide", "tutorial", "changelog", "docstring"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 900
---

<!-- L1: SUMMARY -->
- Write concise, user-focused docs with verified, copy-pasteable examples kept in sync with real CLI flags and API contracts.
- Never put real credentials, tokens, or unverified commands in READMEs, tutorials, or code comments.

<!-- L2: FULL -->
## Documentation Guidelines
1. **Start with Value & Quick Start**: Explain what the tool solves in one sentence and get the reader to a working outcome fast.
2. **Verify Every Example**: Confirm CLI flags, paths, env vars, and code snippets match the actual codebase.
3. **Visual Asset Check**: Inspect every generated or updated screenshot, diagram, or GIF before committing.
4. **Scannable Structure**: Use short paragraphs, tables for comparisons/flags, and clear links instead of walls of text.
5. **Safe Fixtures**: Always use placeholder env refs (`env:API_KEY`), never realistic literal tokens or secrets.
