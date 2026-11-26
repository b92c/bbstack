CREATE TABLE IF NOT EXISTS schema_migrations (
    version     INTEGER PRIMARY KEY,
    applied_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS repos (
    repo_id          TEXT PRIMARY KEY,
    display_name     TEXT NOT NULL,
    canonical_remote TEXT,
    last_known_path  TEXT,
    stack_json       TEXT NOT NULL,
    updated_at       TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
    session_id      TEXT PRIMARY KEY,
    repo_id         TEXT REFERENCES repos(repo_id),
    agent_client    TEXT NOT NULL,
    provider        TEXT,
    model           TEXT,
    started_at      TEXT NOT NULL,
    ended_at        TEXT,
    git_head_before TEXT,
    git_head_after  TEXT,
    files_changed   TEXT,
    summary_raw     TEXT,
    outcome_signal  TEXT DEFAULT 'unknown',
    dream_status    TEXT NOT NULL DEFAULT 'pending',
    content_hash    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS events (
    event_id      TEXT PRIMARY KEY,
    session_id    TEXT REFERENCES sessions(session_id),
    repo_id       TEXT REFERENCES repos(repo_id),
    source        TEXT NOT NULL,
    event_type    TEXT NOT NULL,
    summary       TEXT NOT NULL,
    files_json    TEXT,
    metadata_json TEXT,
    created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS learnings (
    learning_id       TEXT PRIMARY KEY,
    scope             TEXT NOT NULL,
    repo_id           TEXT REFERENCES repos(repo_id),
    kind              TEXT NOT NULL,
    title             TEXT NOT NULL,
    content           TEXT NOT NULL,
    tags_json         TEXT NOT NULL,
    dep_constraints   TEXT,
    status            TEXT NOT NULL DEFAULT 'candidate',
    pinned            INTEGER NOT NULL DEFAULT 0,
    score             REAL NOT NULL DEFAULT 50.0,
    confidence        REAL NOT NULL DEFAULT 0.4,
    retrieval_count   INTEGER NOT NULL DEFAULT 0,
    positive_evidence INTEGER NOT NULL DEFAULT 0,
    negative_evidence INTEGER NOT NULL DEFAULT 0,
    last_accessed_at  TEXT,
    last_validated_at TEXT,
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_learnings_repo_status
    ON learnings(status, repo_id, score DESC);

CREATE INDEX IF NOT EXISTS idx_learnings_scope_status
    ON learnings(status, scope, score DESC);

CREATE TABLE IF NOT EXISTS learning_evidence (
    evidence_id   TEXT PRIMARY KEY,
    learning_id   TEXT NOT NULL REFERENCES learnings(learning_id) ON DELETE CASCADE,
    session_id    TEXT REFERENCES sessions(session_id),
    event_id      TEXT REFERENCES events(event_id),
    signal_type   TEXT NOT NULL,
    weight        REAL NOT NULL,
    note          TEXT,
    created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS learning_supersedes (
    new_learning_id TEXT NOT NULL REFERENCES learnings(learning_id),
    old_learning_id TEXT NOT NULL REFERENCES learnings(learning_id),
    reason          TEXT NOT NULL,
    created_at      TEXT NOT NULL,
    PRIMARY KEY (new_learning_id, old_learning_id)
);

CREATE TABLE IF NOT EXISTS dream_runs (
    run_id             TEXT PRIMARY KEY,
    started_at         TEXT NOT NULL,
    finished_at        TEXT,
    status             TEXT NOT NULL,
    provider_used      TEXT NOT NULL,
    model_used         TEXT NOT NULL,
    sessions_ingested  INTEGER DEFAULT 0,
    learnings_created  INTEGER DEFAULT 0,
    learnings_merged   INTEGER DEFAULT 0,
    learnings_decayed  INTEGER DEFAULT 0,
    promotions_staged  INTEGER DEFAULT 0,
    input_tokens       INTEGER DEFAULT 0,
    output_tokens      INTEGER DEFAULT 0,
    estimated_cost_usd REAL DEFAULT 0.0,
    report_json        TEXT
);

CREATE TABLE IF NOT EXISTS promotion_proposals (
    proposal_id       TEXT PRIMARY KEY,
    learning_id       TEXT NOT NULL REFERENCES learnings(learning_id),
    target_skill_path TEXT NOT NULL,
    proposed_diff     TEXT NOT NULL,
    rationale         TEXT NOT NULL,
    status            TEXT NOT NULL DEFAULT 'pending',
    reviewed_at       TEXT,
    created_at        TEXT NOT NULL
);

CREATE VIRTUAL TABLE IF NOT EXISTS learnings_fts USING fts5(
    learning_id UNINDEXED,
    title,
    content,
    tags_json,
    tokenize = 'unicode61 tokenchars ''_-./'''
);

CREATE TABLE IF NOT EXISTS learning_embeddings (
    learning_id TEXT PRIMARY KEY REFERENCES learnings(learning_id) ON DELETE CASCADE,
    model_id    TEXT NOT NULL,
    dims        INTEGER NOT NULL,
    vector_blob BLOB NOT NULL,
    updated_at  TEXT NOT NULL
);
