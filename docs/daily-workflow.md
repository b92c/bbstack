# Practical Guide: Using `bbstack` Daily (AI-First Workflow)

> [Leia este guia em Português](tutorial-dia-a-dia.md)

You **don't need to memorize CLI flags or commands** to get value from `bbstack`. The fastest way to use it every day is simply to **ask your AI coding agent** (**Antigravity**, **Claude Code**, **OpenCode**, or **Gemini CLI**) to configure, recall, record, and update your context — while everything stays **100% local and private** on your machine with strict physical isolation between `work` and `personal`.

---

## Step 0 — Install & Let Your AI Set Everything Up

### 1. Install the binary (one time)

```bash
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
TAR="bbstack_0.1.0_${OS}_${ARCH}.tar.gz"
curl -fsSLO "https://github.com/b92c/bbstack/releases/download/v0.1.0/${TAR}"
curl -fsSLO "https://github.com/b92c/bbstack/releases/download/v0.1.0/checksums.txt"
sha256sum -c --ignore-missing checksums.txt 2>/dev/null \
  || shasum -a 256 -c --ignore-missing checksums.txt
tar -xzf "${TAR}" bbstack && sudo mv bbstack /usr/local/bin/bbstack
rm -f "${TAR}" checksums.txt
```

*(Or via Go: `CGO_ENABLED=0 go install github.com/b92c/bbstack/cmd/bbstack@v0.1.0`)*

### 2. Paste this prompt into your AI agent

Open **Antigravity**, **Claude Code**, or **OpenCode** and send:

> **"Set up `bbstack` on this machine for me. Every repository under `~/work/**` belongs to the `work` profile (`isolation: strict`) and everything under `~/repos/**` belongs to `personal`. Run `bbstack init`, wire up all my agents (`bbstack setup all`), add agent instruction rules so you always consult and update context via MCP, and verify everything with `bbstack doctor`."**

Your AI will automatically:
- Create physically isolated SQLite databases under `~/.local/share/bbstack/profiles/{work,personal}/memory.db`;
- Create `.bbstack.bak` backups and register the MCP server + lifecycle hooks in **Claude Code**, **Antigravity**, **Gemini CLI**, and **OpenCode**;
- Add instruction rules (such as `GEMINI.md`, `CLAUDE.md`, `AGENTS.md`) so future sessions use `bbstack` automatically;
- Verify health, cross-profile isolation, and zero literal secrets via `bbstack doctor`.

> **Privacy by default:** never paste raw secrets into YAML configs. To enable encryption at rest for work projects, ask: *"Enable AES-XTS encryption on the `work` profile using an environment variable reference (`env:BBSTACK_WORK_DB_KEY`)."*

---

## Everyday Usage (Copy-Paste Prompts)

### 1. Starting a task in any repository

When you open a project, lifecycle hooks (`SessionStart`) inject minimal context automatically — without touching your `git status`. To make sure your AI checks everything first:

> **"Before starting, query `bbstack` for this repository's context and memories relevant to: `<describe your task>`."**

Under the hood, the agent calls `bbstack_get_context` and loads only the relevant skills (`bbstack_load_skill`) inside your token budget.

### 2. Saving decisions, rules, and pitfalls straight from chat

Hit a subtle bug, team convention, or architectural decision? Just tell your AI:

> **"Record in `bbstack` that this repository always uses `BEGIN IMMEDIATE` on SQLite WAL write transactions to avoid `SQLITE_BUSY`."**

> **"Save a pinned rule (`--pin`) in my `personal` profile noting that this machine has 8 GB RAM, so always prefer lightweight local models like `qwen2.5:3b`."**

- Your agent stores it via `bbstack_record_event` (or `bbstack remember --pin` for permanent rules), running **local DLP scrubbing** to strip tokens, JWTs, PEM/PGP blocks, and DB URIs with passwords before anything hits disk.

### 3. Switching agents mid-task

Hit a quota limit in Claude Code and switching to **Antigravity** or **OpenCode**? Open the other agent in the same directory and ask:

> **"Check `bbstack` for our recent architectural decisions and known pitfalls in this repository before continuing the refactor."**

Both agents read from the **same local database** for the active profile — zero repeated explanations.

### 4. Updating or retiring outdated rules

Switched libraries or replaced an old convention? Tell your AI directly:

> **"Update `bbstack`: the old rule about using `gorm.Preload` is outdated because we migrated to `sqlc`. Mark it `outdated` and record the new pattern."**

Your AI calls `bbstack_feedback_memory` (`verdict="outdated"`) or `bbstack forget` and records the replacement.

### 5. Automatic isolation: `work` ↔ `personal` ↔ `quarantine`

You never have to switch profiles manually:
- `~/work/**` → opens the isolated **`work`** database (`isolation: strict`);
- `~/repos/**` → opens the isolated **`personal`** database;
- Any unknown temporary clone → automatically enters **`quarantine`** (read-only L0 manifest, **zero DB writes**, and **zero external LLM egress**).

To inspect what your AI actually receives:

> **"Run `bbstack explain` in this repository and show me the active profile, recalled memories, and token budget breakdown."**

### 6. Consolidating learnings (Dream System & Dashboard)

At the end of the week, ask your AI:

> **"Run `bbstack dream run --profile personal` using my local Ollama model and tell me if there are staged diffs to review."**

Then open the interactive TUI to approve (`a`), reject (`r`), or skip (`s`) any proposed change before any `SKILL.md` is modified:

```bash
bbstack dream review
# or inspect everything in one dashboard:
bbstack dashboard
```

---

## CLI Quick Reference (Optional)

For times when you prefer running commands directly in the terminal:

| Action | Command |
| :--- | :--- |
| Initialize profiles | `bbstack init --work-path "~/work/**" --personal-path "~/repos/**"` |
| Connect all Tier-1 agents | `bbstack setup all` |
| Check health & isolation | `bbstack doctor` |
| Inspect active profile & token budget | `bbstack explain --repo . --task "<task>"` |
| Save a pinned rule | `bbstack remember "<rule>" --kind rule --pin` |
| List / search memories | `bbstack memory list` · `bbstack memory search "<query>"` |
| Remove a memory | `bbstack forget <id>` |
| Open interactive TUI dashboard | `bbstack dashboard` |
| Review staged Dream diffs | `bbstack dream review` |
| Export prompt (non-MCP web chats) | `bbstack export-prompt --repo . --task "<task>" \| pbcopy` |
| Run offline eval suites | `bbstack eval` |
