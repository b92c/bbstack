<div align="center">

# `bbstack`

**Local-First Context & Memory Control Plane for AI Coding Agents**

[![Release v0.2.0](https://img.shields.io/github/v/release/b92c/bbstack?color=38BDF8&label=Release)](https://github.com/b92c/bbstack/releases/tag/v0.2.0)
[![Go 1.27+](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Zero CGO](https://img.shields.io/badge/CGO-0%20(Static%20Binary)-56D364)](https://github.com/ncruces/go-sqlite3)
[![CI](https://github.com/b92c/bbstack/actions/workflows/ci.yml/badge.svg)](https://github.com/b92c/bbstack/actions/workflows/ci.yml)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)

One brain across **Claude Code**, **Antigravity**, **Gemini CLI**, and **OpenCode** — physically isolated `work` vs `personal` SQLite databases, zero `git status` pollution, local DLP scrubbing, and sub-20ms hooks.

[Quick Start](#quick-start-60-seconds) · [Skill Catalog](#built-in-skill-catalog-21-offline-presets) · [Visual Tour](#visual-tour) · [Architecture](#architecture) · [Agent Matrix](#supported-agents-matrix) · [Workflows](#developer-workflows) · [Tutorial (EN)](docs/daily-workflow.md) · [Tutorial (PT-BR)](docs/tutorial-dia-a-dia.md)

</div>

---

![bbstack end-to-end walkthrough](docs/assets/demo.gif)

> **Full Video:** Download or play the H.264 walkthrough at [`docs/assets/demo.mp4`](docs/assets/demo.mp4).

---

## Why Developers Use `bbstack`

- **One Memory Across Every Agent:** Stop repeating your architecture rules when switching between Claude Code, Antigravity, Gemini CLI, and OpenCode.
- **Physical `work` vs `personal` Isolation:** Separate SQLite databases, overrides, DLP rules, and LLM egress allowlists enforced at compile time via `*profile.Handle`. Unmatched repos fail closed into `quarantine`.
- **Zero `git status` Pollution:** Repo-specific rules and overrides live externally under `~/.config/bbstack/profiles/<profile>/overrides/` — your repositories stay completely clean.
- **Blazing-Fast & Zero-CGO:** Single static Go binary (~18–21 MB) powered by pure-Go SQLite (`ncruces/go-sqlite3` + `ext/fts5` + optional `vfs/xts` AES-XTS encryption at rest).
- **Ground-Truth Consolidation (Dream System — Beta):** Correlates captured sessions with Git signals (`git revert`, manual rewrites, retained commits) and passing test runs, staging unified diffs for human approval before touching any `SKILL.md`.

| Capability | Native Agent Memory | Cloud Memory SDKs | Manual Dotfiles | **`bbstack`** |
| :--- | :---: | :---: | :---: | :---: |
| Multi-agent (Claude, Antigravity, Gemini, OpenCode) | No | Partial | Yes | **Yes (MCP + Hooks + CLI)** |
| 100% Local-first & zero mandatory cloud | Partial | No | Yes | **Yes (SQLite + Markdown)** |
| Physical `work` vs `personal` DB & egress isolation | Weak | Manual | Weak | **Strict (`*profile.Handle`)** |
| Zero `git status` pollution in project repos | No | Yes | No | **Yes (External overrides)** |
| Ground-truth consolidation (Git reverts + test pass) | No | No | No | **Yes (Dream System Beta)** |
| Progressive disclosure & strict token budgeting | Opaque | No | Manual | **Yes (L0–L3 + `explain`)** |

---

## Quick Start (60 Seconds)

### Option A — Prebuilt Binary (`v0.2.0`, macOS & Linux `arm64`/`amd64`)

```bash
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
VER="0.2.0"
TAR="bbstack_${VER}_${OS}_${ARCH}.tar.gz"

curl -fsSLO "https://github.com/b92c/bbstack/releases/download/v${VER}/${TAR}"
curl -fsSLO "https://github.com/b92c/bbstack/releases/download/v${VER}/checksums.txt"
(sha256sum -c --ignore-missing checksums.txt 2>/dev/null || shasum -a 256 -c --ignore-missing checksums.txt)

tar -xzf "${TAR}" bbstack
sudo mv bbstack /usr/local/bin/bbstack
rm -f "${TAR}" checksums.txt
```

### Option B — Go Install (`CGO_ENABLED=0`)

```bash
CGO_ENABLED=0 go install github.com/b92c/bbstack/cmd/bbstack@v0.2.0
export PATH="$(go env GOPATH)/bin:$PATH"
```

### Initialize & Connect All Agents

```bash
# 1. Create XDG layout & isolated profiles (~/.config/bbstack, ~/.local/share/bbstack)
bbstack init --work-path "~/work/**" --personal-path "~/repos/**"

# 2. Idempotently configure MCP + lifecycle hooks for all Tier-1 agents (creates .bbstack.bak backups)
bbstack setup all

# 3. Verify isolation, SQLite health, DLP, and agent configs, then launch the TUI
bbstack doctor && bbstack dashboard
```

> **Hands-on Guides:** Follow the AI-first [Daily Workflow Guide (EN)](docs/daily-workflow.md) or [Tutorial Prático (PT-BR)](docs/tutorial-dia-a-dia.md) to let your AI configure and maintain `bbstack` for you.

---

## Built-in Skill Catalog (21 Offline Presets)

`bbstack` ships **21 curated Schema v2 skills embedded directly in the binary** (`//go:embed`, zero network calls, zero supply-chain risk). Stack presets only inject tokens when the active repo matches their `files`, `dependencies`, `globs`, or `intents`.

| Group | Skills | Default |
| :--- | :--- | :---: |
| **Core & Stack (5)** | `security-baseline` (`locked`), `code-review`, `frontend-react`, `backend-go`, `backend-python` | **Active** |
| **Engineering Roles (10)** | `bug-fixer`, `feature-developer`, `test-writer`, `refactoring-specialist`, `performance-optimizer`, `documentation-writer`, `phase-planner`, `security-auditor`, `agent-architect`, `prompt-engineer` | Opt-in |
| **Stack, Data & Workflow (6)** | `typescript-strict`, `sql-postgres`, `docker-devops`, `api-design`, `git-pr-hygiene`, `multi-agent-quality-gate` | Opt-in |

```bash
# Inspect all 21 built-in & local skills with activation status
bbstack skills catalog

# Interactive multi-select checklist (also runs during interactive 'bbstack init')
bbstack skills select                 # global defaults
bbstack skills select --profile work  # override for a single profile

# Enable, disable, inspect, or eject a built-in preset to edit locally
bbstack skills enable bug-fixer test-writer sql-postgres
bbstack skills disable backend-python --profile work
bbstack skills show frontend-react
bbstack skills customize backend-go   # writes ~/.config/bbstack/skills/backend-go/SKILL.md (0600)

# Or toggle any skill instantly with Space inside the dashboard Skills tab (press 3)
bbstack dashboard
```

---

## Visual Tour

### Styled CLI & Grouped Help (`bbstack --help`)
True-color gradient ASCII banner, grouped commands, quick start, and clickable docs links (`NO_COLOR` & non-TTY safe).

![bbstack CLI help screenshot](docs/assets/screen-cli-help.png)

### Interactive 6-View TUI Control Plane (`bbstack dashboard`)
Single-profile terminal dashboard for Overview, Memories, Skills, Overrides, Dream review, and Audit/Health — with read-only quarantine lock for untrusted repos.

![bbstack dashboard screenshot](docs/assets/screen-dashboard.png)

### Context Compiler, Ranked Memories & Clean Git (`bbstack explain`)
Inspect exact profile resolution, token budget breakdown, locked compliance rules, and ranked memories without touching a single file in your repo.

![bbstack explain screenshot](docs/assets/screen-explain.png)

### Diagnostics, Pinned Memory & Offline Evals (`doctor` · `remember` · `memory list` · `eval`)
One-command health checks across DBs, AES-XTS encryption, DLP audit trails, cross-profile isolation, and all 4 agents.

![bbstack memory and eval screenshot](docs/assets/screen-memory-eval.png)

### Human-in-the-Loop Skill Promotion (`bbstack dream review`)
The Dream worker never edits `SKILL.md` directly — approve (`a`), reject (`r`), or skip (`s`) staged unified diffs interactively.

![bbstack dream review TUI screenshot](docs/assets/screen-dream-review.png)

---

## Architecture

```mermaid
flowchart TD
    Agents["AI Agents (Claude Code · Antigravity · Gemini CLI · OpenCode · Any MCP Client)"]
    Adapters["MCP Server (stdio) · Fast-Path Lifecycle Hooks · CLI Fallback"]
    Core["bbstack Core (Zero-CGO Static Go Binary)"]
    DLP["Local DLP & Egress Policy Guard"]
    DBWork["~/.local/share/bbstack/profiles/work/memory.db (AES-XTS)"]
    DBPersonal["~/.local/share/bbstack/profiles/personal/memory.db"]
    Dream["Dream System Beta (Git Ground Truth · test_pass · TUI Diff Review)"]

    Agents --> Adapters
    Adapters --> Core
    Core --> DLP
    DLP --> DBWork
    DLP --> DBPersonal
    Dream --> Core
    Dream -.->|"Human Approval [a]"| Skills["~/.config/bbstack/profiles/*/skills/SKILL.md"]
```

---

## Supported Agents Matrix

| Agent | Setup Command | Config Updated (with `.bbstack.bak`) | MCP Server | Passive Hooks |
| :--- | :--- | :--- | :---: | :---: |
| **Claude Code** | `bbstack setup claude` | `~/.claude.json`, `~/.claude/settings.json` | Yes | `SessionStart`, `PostToolUse`, `Stop` |
| **Antigravity** | `bbstack setup antigravity --profile personal` | `~/.gemini/config/mcp_config.json`, `hooks.json` | Yes | `SessionStart`, `PostToolUse`, `Stop` |
| **Gemini CLI** | `bbstack setup gemini` | `~/.gemini/settings.json` | Yes | `SessionStart` |
| **OpenCode** | `bbstack setup opencode` | `~/.config/opencode/opencode.json` | Yes | `AGENTS.md` / MCP |
| **Any MCP Client** | `bbstack mcp serve [--profile <name>]` | Client stdio config | Yes | Optional |
| **Non-MCP Models** | `bbstack export-prompt --repo .` | None (stdout / clipboard) | Fallback | N/A |

---

## Developer Workflows

### 1. Switch Agents Mid-Task Without Losing Context

```bash
# Save an explicit architectural decision (pinned = exempt from temporal decay)
bbstack remember "Always use BEGIN IMMEDIATE in SQLite WAL write transactions" --kind rule --pin

# List, filter, and search persisted memories for the active repo
bbstack memory list --pinned --kind rule
bbstack memory search "SQLITE_BUSY WAL"
bbstack memory list --json | jq '.[].title'

# Inspect or remove a learning
bbstack memory inspect lrn-813ded66a739
bbstack forget lrn-813ded66a739
```

### 2. Strict `work` vs `personal` Isolation & Encryption at Rest

Unmatched repositories automatically fall into `quarantine` (read-only L0, zero DB writes, zero LLM egress). Explicit `BBSTACK_PROFILE` overrides and spoofed `.git/config` remotes cannot escape a `strict` profile's path boundary.

```yaml
# ~/.config/bbstack/profiles/work/profile.yaml
name: work
isolation: strict
match:
  git_remotes:
    - "github.com/acme-corp/*"
  paths:
    - "~/work/**"

encryption:
  enabled: true
  key_ref: env:BBSTACK_WORK_DB_KEY   # AES-XTS via ncruces/go-sqlite3/vfs/xts (zero CGO)

egress:
  allow_external_llms: true
  block_unlisted: true
  allowed_providers:
    - id: corp-vertex
      type: vertex_ai
      model: gemini-2.5-flash
      api_key_ref: env:CORP_VERTEX_KEY

dlp:
  enabled: true
  mode: redact_and_log
  custom_patterns:
    - name: ACME_INTERNAL_TOKEN
      regex: "acme_live_[a-zA-Z0-9]{24,}"
```

Add repo-specific notes without touching the project's `.gitignore` or `git status`:

```bash
bbstack override edit --repo .
```

### 3. Author `SKILL.md` v2 with Progressive Disclosure (`L0`–`L3`)

Place skills in `~/.config/bbstack/skills/<id>/SKILL.md` (global) or `~/.config/bbstack/profiles/<profile>/skills/<id>/SKILL.md` (profile-scoped):

```markdown
---
schema_version: 2
id: backend-go
name: Go Backend Engineering
priority: 90
roles: [backend, code-review]
match:
  files: ["go.mod", "go.work"]
  dependencies:
    any: ["google.golang.org/grpc", "github.com/gin-gonic/gin"]
  intents: ["grpc", "api", "concurrency"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1200
---

<!-- L1: SUMMARY -->
- Propagate `context.Context` as the first argument on all I/O and gRPC calls.
- Wrap domain errors with `%w`; never swallow errors silently.

<!-- L2: FULL -->
## Detailed Patterns
...
```

```bash
bbstack skills list
bbstack skills lint
```

### 4. Dream System (Beta) — Local Consolidation with Ollama

```bash
# Preview pending consolidation without modifying SQLite
bbstack dream run --profile personal --dry-run

# Drain pending sessions (flock-locked per profile, respects daily/monthly cost caps)
bbstack dream run --profile personal --all

# Review staged SKILL.md diffs interactively
bbstack dream review --profile personal

# Check backlog, provider readiness, and cost accounting
bbstack dream status --profile personal
bbstack dream report --profile personal
```

### 5. Local Embedding Models & DLP Audit

```bash
bbstack models list
bbstack models pull bge-small-en-v1.5-q8    # SHA-256 verified, lazy-loaded only in MCP/Dream
bbstack models bench bge-small-en-v1.5-q8
bbstack audit                               # Per-profile DLP redactions & egress blocks
```

### 6. Universal Fallback (Models Without MCP)

```bash
bbstack export-prompt --repo . --task "implement rate limiter" --budget 4000 | pbcopy
```

---

## MCP Interface Reference (`bbstack mcp serve`)

| Primitive | Name | Description |
| :--- | :--- | :--- |
| **Tool** | `bbstack_get_context` | Compiles L0/L1 context (override, ranked memories, suggested skills) within token budget. |
| **Tool** | `bbstack_load_skill` | Loads L1/L2/L3 skill content, resolving `requires` and flagging `conflicts_with`. |
| **Tool** | `bbstack_list_skills` | Lists L0 skills and match scores for the active repo/profile. |
| **Tool** | `bbstack_search_memory` | Hybrid FTS5 + semantic search strictly locked to the session's profile. |
| **Tool** | `bbstack_record_event` | Records a DLP-sanitized, repo-scoped `candidate` event/learning. |
| **Tool** | `bbstack_feedback_memory` | Applies `helpful`, `outdated`, or `wrong` feedback with anti-poisoning caps. |
| **Resource** | `bbstack://context/current` | Current workspace compiled Markdown context. |
| **Resource** | `bbstack://skills/{skill_id}` | Full L2 Markdown of a skill. |
| **Resource** | `bbstack://memory/{learning_id}` | Learning JSON record and provenance details. |
| **Prompt** | `bbstack:review` | Composes `code-review` + `security-baseline` + stack skills. |
| **Prompt** | `bbstack:architect` | Loads architectural decisions and patterns before designing changes. |
| **Prompt** | `bbstack:retro` | Guides session retrospective and structured learning capture. |

---

## Performance & Verification

Measured on **Apple M1 (8 cores), Go 1.27, `CGO_ENABLED=0`, SQLite 3.54.1 (`ncruces/go-sqlite3` + `ext/fts5`)**:

| Operation | Latency (p95) | Target SLO |
| :--- | :---: | :---: |
| `SessionStart` hook cold-start | **17.8–19.0 ms** | < 30 ms |
| `bbstack_get_context` (MCP stdio) | **13.1 ms** | < 50 ms |
| `bbstack_search_memory` (MCP stdio) | **0.69 ms** | < 50 ms |
| Pure-Go 10k × 384-d cosine Top-10 scan | **1.79 ms** | < 10 ms |
| Clean-room onboarding (`init` → `explain` → MCP) | **126 ms** | < 2 min |

Run all local quality, security, and evaluation gates:

```bash
make test         # CGO_ENABLED=0 go test -race ./...
make lint         # golangci-lint run (0 issues)
make size-check   # static binary < 25 MB
./bin/bbstack eval
```

---

## Docs & Community

- **[Day-in-the-Life Tutorial (PT-BR)](docs/tutorial-dia-a-dia.md)** — Practical daily workflow guide
- **[Changelog](CHANGELOG.md)** — Release history (`v0.1.0`)
- **[Security Policy](SECURITY.md)** — Threat model summary & private vulnerability reporting
- **[Contributing Guide](CONTRIBUTING.md)** — Local dev, tests, and security conventions
- **[GitHub Releases](https://github.com/b92c/bbstack/releases)** — Prebuilt static binaries & SHA-256 checksums

## License

Apache License 2.0 — see [LICENSE](LICENSE).
