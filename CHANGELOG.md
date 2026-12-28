# Changelog

All notable changes to `bbstack` are documented in this file.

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
