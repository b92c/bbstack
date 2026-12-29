---
schema_version: 2
id: git-pr-hygiene
name: Git & PR Hygiene
priority: 75
scope: global
roles: [workflow]
match:
  intents: ["commit", "pr", "pull request", "branch", "rebase", "release", "changelog"]
budget:
  summary_max_tokens: 120
  full_max_tokens: 800
---

<!-- L1: SUMMARY -->
- Work on focused feature/fix branches with Conventional Commits, clean diffs free of stray files or secrets, and verified checks before merging.
- For stacked PRs, retarget the child PR base to `main` before merging after the parent PR lands.

<!-- L2: FULL -->
## Git & PR Guidelines
1. **Branches & Commits**: Keep PRs small and single-purpose; use Conventional Commits (`feat:`, `fix:`, `docs:`, `chore:`).
2. **Clean Diffs**: Inspect `git status` and `git diff` before committing; keep local scratch files and secret-shaped fixtures out of Git.
3. **Stacked PR Safety**: When merging stacked PRs, retarget downstream PRs to `main` and verify `git log origin/main` includes every expected commit.
4. **Release Prep**: Verify CI green, update `CHANGELOG.md`, and run automated release builds from signed/tagged commits.
