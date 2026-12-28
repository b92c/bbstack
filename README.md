# bbstack

**Local-First Context & Memory Control Plane for AI Coding Agents**

[![Go 1.27+](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Zero CGO](https://img.shields.io/badge/CGO-0%20(Static%20Binary)-56D364)](https://github.com/ncruces/go-sqlite3)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)
[![CI](https://github.com/b92c/bbstack/actions/workflows/ci.yml/badge.svg)](https://github.com/b92c/bbstack/actions/workflows/ci.yml)

`bbstack` decouples your engineering rules, skills, and evolving memory from any single AI coding agent. Instead of duplicating `.context/`, `CLAUDE.md`, `GEMINI.md`, or `AGENTS.md` across dozens of repositories — or locking institutional memory inside a vendor's cloud — `bbstack` compiles token-budgeted context locally, isolates corporate (`work`) and personal (`personal`) data into physically separate SQLite databases, scrubs secrets with a local DLP engine, and consolidates verified learnings into auditable Markdown skills via a human-in-the-loop **Dream System**.

---

## Demo

![bbstack end-to-end walkthrough](docs/assets/demo.gif)

> **Video:** Download or play the H.264 walkthrough at [`docs/assets/demo.mp4`](docs/assets/demo.mp4).

---

## Why `bbstack`?

| Capability | Native Agent Memory | Cloud Memory SDKs | Manual Dotfiles | **`bbstack`** |
| :--- | :---: | :---: | :---: | :---: |
| Provider & agent agnostic (Claude, Gemini, OpenCode, Antigravity) | No | Partial | Yes | **Yes (MCP + Hooks + CLI)** |
| 100% Local-first & zero mandatory cloud | Partial | No | Yes | **Yes (SQLite + Markdown)** |
| Physical `work` vs `personal` DB & egress isolation | Weak | Manual | Weak | **Strict (`*profile.Handle`)** |
| Zero `git status` pollution in project repos | No | Yes | No | **Yes (External overrides)** |
| Ground-truth consolidation (Git reverts + exit codes) | No | No | No | **Yes (Dream System)** |
| Progressive disclosure & strict token budgeting | Opaque | No | Manual | **Yes (L0–L3 + `explain`)** |

---

## Architecture

```mermaid
flowchart TD
    Agents["AI Agents (Claude Code · Gemini CLI · OpenCode · Antigravity · Any MCP Client)"]
    Adapters["MCP Server (stdio) · Fast-Path Lifecycle Hooks · CLI Fallback"]
    Core["bbstack Core (Zero-CGO Go Binary)"]
    DLP["Local DLP & Egress Policy Guard"]
    DBWork["~/.local/share/bbstack/profiles/work/memory.db (AES-XTS)"]
    DBPersonal["~/.local/share/bbstack/profiles/personal/memory.db"]
    Dream["Dream System (Git Ground Truth · Scoring · TUI Diff Review)"]

    Agents --> Adapters
    Adapters --> Core
    Core --> DLP
    DLP --> DBWork
    DLP --> DBPersonal
    Dream --> Core
    Dream -.->|"Human Approval [a]"| GitSkills["~/.config/bbstack/profiles/*/skills/SKILL.md"]
```

---

## Quick Start (< 2 Minutes)

### 1. Install

```bash
CGO_ENABLED=0 go install github.com/b92c/bbstack/cmd/bbstack@latest
```

Ensure `$(go env GOPATH)/bin` is in your `PATH`:

```bash
export PATH="$(go env GOPATH)/bin:$PATH"
```

### 2. Initialize & Connect Your Agents

```bash
# Create XDG layout (~/.config/bbstack, ~/.local/share/bbstack, ~/.local/state/bbstack)
bbstack init --work-path "~/work/**" --personal-path "~/personal/**"

# Verify isolation, schemas, and security invariants
bbstack doctor

# Idempotently configure MCP + lifecycle hooks for Claude Code, Gemini CLI, OpenCode, and Antigravity
bbstack setup all
```

### 3. Inspect Context Compilation Without Touching `git status`

```bash
cd ~/personal/payments-api
bbstack explain --repo . --task "refactor grpc auth middleware"
```

> **Hands-on Guide (PT-BR):** See the complete [Day-in-the-Life Developer Tutorial](docs/tutorial-dia-a-dia.md) for a step-by-step walkthrough covering `work`/`personal` isolation, switching between Claude Code/Gemini/OpenCode, active memory, and Dream System reviews.

---

## Screenshots

### Context Compiler & Token Budget (`bbstack explain`)
![bbstack explain screenshot](docs/assets/screen-explain.png)

### Diagnostics, Persistent Memory & Offline Evals (`doctor` · `remember` · `search` · `eval`)
![bbstack memory and eval screenshot](docs/assets/screen-memory-eval.png)

### Human-in-the-Loop Skill Promotion (`bbstack dream review`)
![bbstack dream review TUI screenshot](docs/assets/screen-dream-review.png)

---

## Usage Examples

### 1. Skills v2 with Progressive Disclosure (`L0`–`L3`)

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

Lint all skills for schema validity, dependency cycles, and token budgets:

```bash
bbstack skills list
bbstack skills lint
```

### 2. Strict Profile Isolation & Compliance (`profiles/work/profile.yaml`)

Each profile has its own SQLite database, override directory, DLP rules, and strict LLM egress allowlist. Unmatched repositories automatically fall into `quarantine` (read-only L0, zero DB writes, zero LLM egress).

```yaml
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

Add repo-specific notes without polluting the project's `.gitignore` or `git status`:

```bash
bbstack override edit --repo .
```

### 3. Active Memory, DLP & Local Embedding Models

```bash
# Persist an explicit, human-verified rule (pinned = exempt from temporal decay)
bbstack remember "Always use BEGIN IMMEDIATE in SQLite WAL write transactions" --pin

# List and filter persisted memories for the active repo/profile
bbstack memory list
bbstack memory list --pinned --kind rule --json

# Hybrid search (FTS5 BM25 + pure-Go cosine RRF)
bbstack memory search "SQLITE_BUSY WAL"
bbstack memory inspect lrn-813ded66a739
bbstack forget lrn-813ded66a739

# Optional lightweight local embedding models (SHA-256 verified, lazy-loaded only in MCP/Dream)
bbstack models list
bbstack models pull bge-small-en-v1.5-q8
bbstack models bench bge-small-en-v1.5-q8

# Inspect per-profile DLP redactions and policy audit trail
bbstack audit
```

### 4. Dream System (Ground-Truth Consolidation & TUI Review)

The Dream System correlates session transcripts with objective Git signals (`git revert`, manual post-session rewrites, retained commits), deduplicates learnings, applies exponential decay, and stages `SKILL.md` diffs for human approval:

```bash
# Preview consolidation without mutating SQLite
bbstack dream run --profile personal --dry-run

# Run consolidation (locked per profile via flock)
bbstack dream run --profile personal --now

# Interactively approve [a], reject [r], or skip [s] staged skill promotions
bbstack dream review --profile personal

# Inspect recent runs and token/cost accounting
bbstack dream report --profile personal
```

### 5. Interactive Terminal Dashboard (`bbstack dashboard` / `tui`)

Launch the single-profile interactive TUI control plane for the current repository:

```bash
bbstack dashboard --repo .
# alias:
bbstack tui --profile personal
```

- **6 Views (`1`-`6` or `Tab`/`Shift+Tab`)**:
  1. **Overview**: active profile, repo identity, detected stack, quarantine status, and `compiler.Compile` token budget breakdown.
  2. **Memories**: list repo/profile memories, live text filter (`/`), inspect (`Enter`), pin/unpin (`p`), and forget (`f` with `y`/`N` confirmation).
  3. **Skills**: catalog with `skills.Route` match score, lint status, and `L1`/`L2` preview toggle (`v`).
  4. **Override**: inspect external repo override and edit safely in `$EDITOR` (`e`).
  5. **Dream**: approve (`a` with `y`/`N` confirmation), reject (`r`), or skip (`s`) pending skill promotions and view recent `dream_runs`.
  6. **Audit / Health**: profile-scoped DLP audit trail and single-profile `doctor` checks.
- **Quarantine Lock**: untrusted/quarantined repos are locked to a read-only **Overview** (tabs, SQLite, overrides, audit logs, and `git status` disabled).

### 6. Universal Fallback (Models Without MCP)

```bash
bbstack export-prompt --repo . --task "implement rate limiter" --budget 4000 | pbcopy
```

---

## MCP Interface Reference (`bbstack mcp serve`)

| Primitive | Name | Description |
| :--- | :--- | :--- |
| **Tool** | `bbstack_get_context` | Compiles L0/L1 context (override, top memories, suggested skills) within token budget. |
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

## Performance & Security Verification

Benchmarked on **Apple M1 (8 cores), Go 1.27, `CGO_ENABLED=0`, SQLite 3.54.1 (`ncruces/go-sqlite3` + `ext/fts5`)** with 10,000 learnings + 384-d embeddings:

| Operation | Latency (p95) | Target SLO |
| :--- | :---: | :---: |
| `SessionStart` hook cold-start | **11.08 ms** | < 30 ms |
| `bbstack_get_context` (warm) | **2.64 ms** | < 50 ms |
| `bbstack_search_memory` FTS5 (warm) | **3.12 ms** | < 50 ms |
| Pure-Go 10k × 384-d cosine Top-10 scan | **1.79 ms** | < 10 ms |
| Multi-process WAL stress (6R + 2W procs) | **0 errors** | 0 `SQLITE_BUSY` |

Run all quality, security, and evaluation gates locally:

```bash
make test         # CGO_ENABLED=0 go test -race ./...
make lint         # golangci-lint run (0 issues)
make size-check   # static binary < 25 MB (~16.7 MB)
./bin/bbstack eval
```

---

## License

Apache License 2.0 — see [LICENSE](LICENSE).
