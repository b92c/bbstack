# Changelog

All notable changes to `bbstack` are documented in this file.

## [0.2.0] - 2026-12-28

### Added
- **Built-in Skill Catalog (21 Offline Presets):** Embedded Schema v2 skills via `//go:embed` (`internal/skills/builtin_catalog.go`), zero network calls and non-destructive upgrades.
  - **5 active by default:** `security-baseline` (`locked`), `code-review`, `frontend-react`, `backend-go`, `backend-python`.
  - **10 engineering role playbooks (opt-in):** `bug-fixer`, `feature-developer`, `test-writer`, `refactoring-specialist`, `performance-optimizer`, `documentation-writer`, `phase-planner`, `security-auditor`, `agent-architect`, `prompt-engineer`.
  - **6 complementary presets (opt-in):** `typescript-strict`, `sql-postgres`, `docker-devops`, `api-design`, `git-pr-hygiene`, `multi-agent-quality-gate`.
- Backwards-compatible `skills` configuration blocks in `config.yaml` (`catalog_defaults`, `enabled`, `disabled`) and `profile.yaml` (`enable`, `disable`), with matching JSON Schema updates.
- New CLI commands: `bbstack skills catalog [--json]`, `bbstack skills select [--profile]`, `bbstack skills enable`, `bbstack skills disable` (refuses `locked`), `bbstack skills show`, and `bbstack skills customize` (`0600`).
- `bbstack init` flags `--skills <csv>` and `--no-presets`, plus interactive Bubble Tea multi-select picker in TTY mode.
- **Dashboard Skills tab (`Tab 3`) toggle:** Lists active (`[x]`) and inactive (`[ ]`) catalog skills and toggles activation directly with **Spacebar**, persisting to the active profile `profile.yaml` while protecting `locked` skills.
- Privacy-first single-page product showcase site (`site/`) with vector terminal brain logo/favicon and AI-first bilingual tutorials (`docs/daily-workflow.md`, `docs/tutorial-dia-a-dia.md`).

## [0.1.0] - 2026-12-28

### Added
- Local-first context & memory control plane (`CGO_ENABLED=0` static Go binary, < 25 MB) with XDG isolation and `*profile.Handle` physical separation (`work` vs `personal`).
- `SKILL.md` v2 parser, DAG validator, router, and 4-layer token-budgeted context compiler (`bbstack explain`, `bbstack export-prompt`, `bbstack override`).
- MCP server over stdio (`bbstack mcp serve`) with session profile pinning, resources, and prompts.
- Tier-1 adapters for **Claude Code**, **Gemini CLI**, **OpenCode**, and **Antigravity** (`bbstack setup`).
- Zero-CGO SQLite (`ncruces/go-sqlite3`) with `ext/fts5`, optional `vfs/xts` AES-XTS encryption at rest, local DLP redaction, and SHA-256-verified embedding model catalog.
- Passive lifecycle hooks with fast-path sub-30ms cold-start, child-repo attribution, and read-only noise filtering.
- Interactive TUI dashboard (`bbstack dashboard`) with 6 views (Overview, Memories, Skills, Override, Dream, Audit/Health) and `bbstack memory list`.
- **Dream System (Beta):** Git ground-truth correlator (`git_retained`, `git_reverted`, `user_manual_rewrite`), objective `test_pass` verification, XML-escaped critic prompts, Ollama `qwen2.5:3b` flat schema support, and TUI promotion review (`bbstack dream review`).
- Styled true-color gradient ASCII banner, grouped `--help`, `--version`/`-v` flag, and GitHub docs links.
- GoReleaser configuration (`.goreleaser.yaml`) and GitHub Actions release workflow.

### Security
- Enforced `Lstat` non-symlink checks and `0600` permissions in `storage.Open` and migration backups.
- Prevented `BBSTACK_PROFILE` and spoofed `.git/config` remote bypasses of `isolation: strict` profile paths.
- Restricted Dream `test_pass` ground truth to trusted hook-captured shell executions (preventing `AgentAppliedMaxBoost` spoofing).
- Added external-provider SSRF/DNS-rebinding IP blocking, fail-closed budget cap queries, and `max_tokens`/`maxOutputTokens` caps.
- Switched DLP and egress audit log appends to `O_NOFOLLOW` (`AppendLineNoFollow`), hardened DLP regexes (username-less DB URIs, PGP/truncated PEM keys, 12+ char special-char passwords), and fixed rune-based Shannon entropy.
- Added XML delimiter escaping in Dream critic prompts and literal-secret scanning across non-ref YAML fields.
