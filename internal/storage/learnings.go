package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/repo"
)

type Learning struct {
	LearningID       string            `json:"learning_id"`
	Scope            string            `json:"scope"`
	RepoID           string            `json:"repo_id,omitempty"`
	Kind             string            `json:"kind"`
	Title            string            `json:"title"`
	Content          string            `json:"content"`
	Tags             []string          `json:"tags"`
	DepConstraints   map[string]string `json:"dep_constraints,omitempty"`
	Status           string            `json:"status"`
	Pinned           bool              `json:"pinned"`
	Score            float64           `json:"score"`
	Confidence       float64           `json:"confidence"`
	RetrievalCount   int               `json:"retrieval_count"`
	PositiveEvidence int               `json:"positive_evidence"`
	NegativeEvidence int               `json:"negative_evidence"`
	LastAccessedAt   string            `json:"last_accessed_at,omitempty"`
	LastValidatedAt  string            `json:"last_validated_at,omitempty"`
	CreatedAt        string            `json:"created_at"`
	UpdatedAt        string            `json:"updated_at"`
}

// UpsertRepo inserts or updates a repository record.
func (s *Store) UpsertRepo(ctx context.Context, id repo.Identity, fp repo.StackFingerprint) error {
	stackJSON, _ := json.Marshal(fp)
	now := time.Now().UTC().Format(time.RFC3339)
	return s.WithWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO repos(repo_id, display_name, canonical_remote, last_known_path, stack_json, updated_at)
			VALUES(?, ?, ?, ?, ?, ?)
			ON CONFLICT(repo_id) DO UPDATE SET
				display_name = excluded.display_name,
				canonical_remote = excluded.canonical_remote,
				last_known_path = excluded.last_known_path,
				stack_json = excluded.stack_json,
				updated_at = excluded.updated_at
		`, id.RepoID, id.DisplayName, id.CanonicalRemote, id.RootPath, string(stackJSON), now)
		return err
	})
}

// RecordEvent sanitizes summary via DLP and persists an event + optional candidate learning.
func (s *Store) RecordEvent(ctx context.Context, sessionID string, id repo.Identity, source, evType, summary string, files []string) (string, []string, error) {
	san := s.redactor.Sanitize(summary)
	if san.Blocked {
		return "", san.RedactedRules, fmt.Errorf("blocked by DLP policy (rules=%v)", san.RedactedRules)
	}
	sanFiles := make([]string, 0, len(files))
	for _, f := range files {
		sf := s.redactor.Sanitize(f)
		if sf.Blocked {
			return "", sf.RedactedRules, fmt.Errorf("file metadata blocked by DLP policy (rules=%v)", sf.RedactedRules)
		}
		sanFiles = append(sanFiles, sf.Text)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	evID := newID("evt", sessionID+"|"+id.RepoID+"|"+san.Text+"|"+now)
	filesJSON, _ := json.Marshal(sanFiles)

	err := s.WithWriteTx(ctx, func(tx *sql.Tx) error {
		if id.RepoID != "" {
			disp := id.DisplayName
			if disp == "" {
				disp = id.RepoID
			}
			_, _ = tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO repos(repo_id, display_name, stack_json, updated_at)
				VALUES(?, ?, '{}', ?)
			`, id.RepoID, disp, now)
		}
		if sessionID != "" {
			_, _ = tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO sessions(session_id, repo_id, agent_client, started_at, dream_status, content_hash)
				VALUES(?, ?, ?, ?, 'pending', ?)
			`, sessionID, id.RepoID, source, now, evID)
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO events(event_id, session_id, repo_id, source, event_type, summary, files_json, created_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		`, evID, nullIfEmpty(sessionID), nullIfEmpty(id.RepoID), source, evType, san.Text, string(filesJSON), now)
		return err
	})
	return evID, san.RedactedRules, err
}

// SaveLearning persists a learning (applying mandatory DLP redaction) and updates FTS5.
func (s *Store) SaveLearning(ctx context.Context, l Learning) (Learning, error) {
	sanTitle := s.redactor.Sanitize(l.Title)
	sanContent := s.redactor.Sanitize(l.Content)
	if sanTitle.Blocked || sanContent.Blocked {
		return l, fmt.Errorf("learning blocked by DLP policy")
	}
	l.Title = sanTitle.Text
	l.Content = sanContent.Text

	now := time.Now().UTC().Format(time.RFC3339)
	if l.LearningID == "" {
		l.LearningID = newID("lrn", l.Scope+"|"+l.RepoID+"|"+l.Title)
	}
	if l.Status == "" {
		l.Status = "candidate"
	}
	if l.CreatedAt == "" {
		l.CreatedAt = now
	}
	l.UpdatedAt = now

	sanTags := make([]string, 0, len(l.Tags))
	for _, tag := range l.Tags {
		st := s.redactor.Sanitize(tag)
		if st.Blocked {
			return l, fmt.Errorf("learning tag blocked by DLP policy")
		}
		sanTags = append(sanTags, st.Text)
	}
	l.Tags = sanTags

	if len(l.DepConstraints) > 0 {
		sanDeps := make(map[string]string, len(l.DepConstraints))
		for k, v := range l.DepConstraints {
			sk := s.redactor.Sanitize(k)
			sv := s.redactor.Sanitize(v)
			if sk.Blocked || sv.Blocked {
				return l, fmt.Errorf("learning dep_constraints blocked by DLP policy")
			}
			sanDeps[sk.Text] = sv.Text
		}
		l.DepConstraints = sanDeps
	}

	tagsJSON, _ := json.Marshal(l.Tags)
	depsJSON, _ := json.Marshal(l.DepConstraints)
	pinnedInt := 0
	if l.Pinned {
		pinnedInt = 1
	}

	err := s.WithWriteTx(ctx, func(tx *sql.Tx) error {
		if l.RepoID != "" {
			_, _ = tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO repos(repo_id, display_name, stack_json, updated_at)
				VALUES(?, ?, '{}', ?)
			`, l.RepoID, l.RepoID, now)
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO learnings(
				learning_id, scope, repo_id, kind, title, content, tags_json, dep_constraints,
				status, pinned, score, confidence, positive_evidence, negative_evidence,
				last_validated_at, created_at, updated_at
			) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(learning_id) DO UPDATE SET
				title = excluded.title,
				content = excluded.content,
				tags_json = excluded.tags_json,
				status = excluded.status,
				pinned = excluded.pinned,
				score = excluded.score,
				confidence = excluded.confidence,
				positive_evidence = excluded.positive_evidence,
				negative_evidence = excluded.negative_evidence,
				updated_at = excluded.updated_at
		`, l.LearningID, l.Scope, nullIfEmpty(l.RepoID), l.Kind, l.Title, l.Content, string(tagsJSON), string(depsJSON),
			l.Status, pinnedInt, l.Score, l.Confidence, l.PositiveEvidence, l.NegativeEvidence,
			nullIfEmpty(l.LastValidatedAt), l.CreatedAt, l.UpdatedAt)
		if err != nil {
			return err
		}
		_, _ = tx.ExecContext(ctx, `DELETE FROM learnings_fts WHERE learning_id = ?`, l.LearningID)
		_, err = tx.ExecContext(ctx, `INSERT INTO learnings_fts(learning_id, title, content, tags_json) VALUES(?, ?, ?, ?)`,
			l.LearningID, l.Title, l.Content, string(tagsJSON))
		return err
	})
	return l, err
}

// TopLearningsForContext fetches top-scored learnings using an indexed UNION ALL (Guardrail 6).
func (s *Store) TopLearningsForContext(ctx context.Context, repoID string, limit int) ([]compiler.MemorySnippet, error) {
	if limit <= 0 {
		limit = 8
	}
	rows, err := s.readerDB.QueryContext(ctx, `
		SELECT learning_id, scope, kind, title, content, score, pinned
		FROM (
			SELECT learning_id, scope, kind, title, content, score, pinned, 1 AS prio
			FROM learnings
			WHERE status IN ('active','verified','promotion_pending') AND scope = 'repo' AND repo_id = ?
			UNION ALL
			SELECT learning_id, scope, kind, title, content, score, pinned, 0 AS prio
			FROM learnings
			WHERE status IN ('active','verified','promotion_pending') AND scope IN ('profile','stack')
		)
		ORDER BY pinned DESC, prio DESC, score DESC
		LIMIT ?
	`, repoID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []compiler.MemorySnippet
	for rows.Next() {
		var m compiler.MemorySnippet
		var pinned int
		if err := rows.Scan(&m.LearningID, &m.Scope, &m.Kind, &m.Title, &m.Content, &m.Score, &pinned); err != nil {
			return nil, err
		}
		m.Pinned = pinned == 1
		out = append(out, m)
	}
	return out, rows.Err()
}

// SearchFTS5 executes a sanitized FTS5 BM25 search within the profile, isolated to repoID for repo-scoped learnings.
func (s *Store) SearchFTS5(ctx context.Context, query string, kind string, repoID string, limit int) ([]Learning, error) {
	return s.searchFTS5WithQuery(ctx, SanitizeFTS5Query(query), kind, repoID, limit)
}

// SearchFTS5Any executes an OR-joined FTS5 BM25 search for natural-language multi-word queries.
func (s *Store) SearchFTS5Any(ctx context.Context, query string, kind string, repoID string, limit int) ([]Learning, error) {
	return s.searchFTS5WithQuery(ctx, SanitizeFTS5QueryOR(query), kind, repoID, limit)
}

func (s *Store) searchFTS5WithQuery(ctx context.Context, q string, kind string, repoID string, limit int) ([]Learning, error) {
	if limit <= 0 {
		limit = 20
	}
	sqlStr := `
		SELECT l.learning_id, l.scope, COALESCE(l.repo_id, ''), l.kind, l.title, l.content, l.tags_json,
		       l.status, l.pinned, l.score, l.confidence
		FROM learnings_fts
		JOIN learnings l ON l.learning_id = learnings_fts.learning_id
		WHERE learnings_fts MATCH ?
		  AND l.status IN ('active','verified','promotion_pending')
		  AND (l.scope != 'repo' OR l.repo_id = ?)`
	args := []any{q, repoID}
	if kind != "" {
		sqlStr += ` AND l.kind = ?`
		args = append(args, kind)
	}
	sqlStr += ` ORDER BY bm25(learnings_fts) ASC, l.score DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.readerDB.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []Learning
	for rows.Next() {
		var l Learning
		var tagsRaw string
		var pinned int
		if err := rows.Scan(&l.LearningID, &l.Scope, &l.RepoID, &l.Kind, &l.Title, &l.Content, &tagsRaw,
			&l.Status, &pinned, &l.Score, &l.Confidence); err != nil {
			return nil, err
		}
		l.Pinned = pinned == 1
		_ = json.Unmarshal([]byte(tagsRaw), &l.Tags)
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) SaveEmbedding(ctx context.Context, learningID, modelID string, vec []float32) error {
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return s.WithWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO learning_embeddings(learning_id, model_id, dims, vector_blob, updated_at)
			VALUES(?, ?, ?, ?, ?)
			ON CONFLICT(learning_id) DO UPDATE SET
				model_id = excluded.model_id,
				dims = excluded.dims,
				vector_blob = excluded.vector_blob,
				updated_at = excluded.updated_at
		`, learningID, modelID, len(vec), buf, now)
		return err
	})
}

type EmbeddingEntry struct {
	Scope  string
	RepoID string
	Vec    []float32
}

func (s *Store) LoadAllEmbeddings(ctx context.Context) (map[string]EmbeddingEntry, error) {
	rows, err := s.readerDB.QueryContext(ctx, `
		SELECT e.learning_id, l.scope, COALESCE(l.repo_id, ''), e.vector_blob
		FROM learning_embeddings e
		JOIN learnings l ON l.learning_id = e.learning_id
		WHERE l.status IN ('active','verified','promotion_pending')
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]EmbeddingEntry)
	for rows.Next() {
		var id, scope, repoID string
		var blob []byte
		if err := rows.Scan(&id, &scope, &repoID, &blob); err != nil {
			return nil, err
		}
		n := len(blob) / 4
		vec := make([]float32, n)
		for i := 0; i < n; i++ {
			vec[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:]))
		}
		out[id] = EmbeddingEntry{Scope: scope, RepoID: repoID, Vec: vec}
	}
	return out, rows.Err()
}

func (s *Store) GetLearning(ctx context.Context, learningID string) (Learning, error) {
	var l Learning
	var tagsRaw string
	var pinned int
	err := s.readerDB.QueryRowContext(ctx, `
		SELECT learning_id, scope, COALESCE(repo_id, ''), kind, title, content, tags_json,
		       status, pinned, score, confidence, positive_evidence, negative_evidence, created_at, updated_at
		FROM learnings WHERE learning_id = ?
	`, learningID).Scan(&l.LearningID, &l.Scope, &l.RepoID, &l.Kind, &l.Title, &l.Content, &tagsRaw,
		&l.Status, &pinned, &l.Score, &l.Confidence, &l.PositiveEvidence, &l.NegativeEvidence, &l.CreatedAt, &l.UpdatedAt)
	if err != nil {
		return Learning{}, err
	}
	l.Pinned = pinned == 1
	_ = json.Unmarshal([]byte(tagsRaw), &l.Tags)
	return l, nil
}

func (s *Store) DeleteLearningFromSearch(ctx context.Context, learningID string) error {
	return s.WithWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE learnings SET status = 'rejected', updated_at = ? WHERE learning_id = ?`,
			time.Now().UTC().Format(time.RFC3339), learningID); err != nil {
			return err
		}
		_, _ = tx.ExecContext(ctx, `DELETE FROM learnings_fts WHERE learning_id = ?`, learningID)
		_, _ = tx.ExecContext(ctx, `DELETE FROM learning_embeddings WHERE learning_id = ?`, learningID)
		return nil
	})
}

// ListFilter configures filtered listing of learnings with strict repo isolation.
type ListFilter struct {
	RepoID     string
	Kind       string
	Scope      string
	PinnedOnly bool
	Status     string
	Limit      int
}

func isValidLearningKind(kind string) bool {
	switch kind {
	case "rule", "decision", "anti_pattern", "pitfall", "preference":
		return true
	default:
		return false
	}
}

func isValidLearningScope(scope string) bool {
	switch scope {
	case "repo", "profile", "stack":
		return true
	default:
		return false
	}
}

func isValidLearningStatus(status string) bool {
	switch status {
	case "candidate", "active", "verified", "needs_revalidation",
		"promotion_pending", "promoted", "superseded", "deprecated", "rejected":
		return true
	default:
		return false
	}
}

// ListLearnings returns persisted learnings matching f while strictly isolating repo-scoped rows to f.RepoID.
func (s *Store) ListLearnings(ctx context.Context, f ListFilter) ([]Learning, error) {
	if f.Kind != "" && !isValidLearningKind(f.Kind) {
		return nil, fmt.Errorf("invalid kind %q (expected rule|decision|anti_pattern|pitfall|preference)", f.Kind)
	}
	if f.Scope != "" && !isValidLearningScope(f.Scope) {
		return nil, fmt.Errorf("invalid scope %q (expected repo|profile|stack)", f.Scope)
	}
	if f.Status != "" && f.Status != "all" && !isValidLearningStatus(f.Status) {
		return nil, fmt.Errorf("invalid status %q", f.Status)
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 50
	} else if limit > 500 {
		limit = 500
	}

	sqlStr := `
		SELECT learning_id, scope, COALESCE(repo_id, ''), kind, title, content, tags_json,
		       COALESCE(dep_constraints, ''), status, pinned, score, confidence,
		       retrieval_count, positive_evidence, negative_evidence,
		       COALESCE(last_accessed_at, ''), COALESCE(last_validated_at, ''),
		       created_at, updated_at
		FROM learnings
		WHERE (scope != 'repo' OR repo_id = ?)`
	args := []any{f.RepoID}

	switch f.Status {
	case "":
		sqlStr += ` AND status IN ('active','verified','promotion_pending')`
	case "all":
		// Include all statuses
	default:
		sqlStr += ` AND status = ?`
		args = append(args, f.Status)
	}

	if f.Kind != "" {
		sqlStr += ` AND kind = ?`
		args = append(args, f.Kind)
	}
	if f.Scope != "" {
		sqlStr += ` AND scope = ?`
		args = append(args, f.Scope)
	}
	if f.PinnedOnly {
		sqlStr += ` AND pinned = 1`
	}

	sqlStr += ` ORDER BY pinned DESC, score DESC, updated_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.readerDB.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []Learning{}
	for rows.Next() {
		var l Learning
		var tagsRaw, depsRaw string
		var pinned int
		if err := rows.Scan(
			&l.LearningID, &l.Scope, &l.RepoID, &l.Kind, &l.Title, &l.Content, &tagsRaw,
			&depsRaw, &l.Status, &pinned, &l.Score, &l.Confidence,
			&l.RetrievalCount, &l.PositiveEvidence, &l.NegativeEvidence,
			&l.LastAccessedAt, &l.LastValidatedAt, &l.CreatedAt, &l.UpdatedAt,
		); err != nil {
			return nil, err
		}
		l.Pinned = pinned == 1
		_ = json.Unmarshal([]byte(tagsRaw), &l.Tags)
		if depsRaw != "" && depsRaw != "null" {
			_ = json.Unmarshal([]byte(depsRaw), &l.DepConstraints)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetPinned toggles the pinned flag for a learning, enforcing repo-scope isolation.
func (s *Store) SetPinned(ctx context.Context, learningID, repoID string, pinned bool) error {
	pinnedInt := 0
	if pinned {
		pinnedInt = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return s.WithWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE learnings
			SET pinned = ?, updated_at = ?
			WHERE learning_id = ? AND (scope != 'repo' OR repo_id = ?)
		`, pinnedInt, now, learningID, repoID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("learning %q not found or belongs to another repository", learningID)
		}
		return nil
	})
}

// DeleteLearningForRepo soft-deletes (rejects) a learning and purges its search indices, enforcing repo-scope isolation.
func (s *Store) DeleteLearningForRepo(ctx context.Context, learningID, repoID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	return s.WithWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE learnings
			SET status = 'rejected', updated_at = ?
			WHERE learning_id = ? AND (scope != 'repo' OR repo_id = ?)
		`, now, learningID, repoID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("learning %q not found or belongs to another repository", learningID)
		}
		_, _ = tx.ExecContext(ctx, `DELETE FROM learnings_fts WHERE learning_id = ?`, learningID)
		_, _ = tx.ExecContext(ctx, `DELETE FROM learning_embeddings WHERE learning_id = ?`, learningID)
		return nil
	})
}

func (s *Store) AddEvidence(ctx context.Context, learningID, sessionID, eventID, signalType string, weight float64, note string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	evID := newID("evd", learningID+"|"+signalType+"|"+now)
	san := s.redactor.Sanitize(note)
	if san.Blocked {
		return fmt.Errorf("evidence note blocked by DLP policy (rules=%v)", san.RedactedRules)
	}
	return s.WithWriteTx(ctx, func(tx *sql.Tx) error {
		effectiveWeight := weight
		if signalType == "agent_applied" && effectiveWeight > 0 {
			var existingBoost float64
			_ = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(weight), 0) FROM learning_evidence WHERE learning_id = ? AND signal_type = 'agent_applied' AND weight > 0`, learningID).Scan(&existingBoost)
			rem := 10.0 - existingBoost
			if rem <= 0 {
				effectiveWeight = 0
			} else if effectiveWeight > rem {
				effectiveWeight = rem
			}
		}

		_, err := tx.ExecContext(ctx, `
			INSERT INTO learning_evidence(evidence_id, learning_id, session_id, event_id, signal_type, weight, note, created_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		`, evID, learningID, nullIfEmpty(sessionID), nullIfEmpty(eventID), signalType, effectiveWeight, san.Text, now)
		if err != nil {
			return err
		}
		posInc, negInc := 0, 0
		if effectiveWeight > 0 {
			posInc = 1
		} else if effectiveWeight < 0 {
			negInc = 1
		}
		// Prevent unverified agent contradictions from zeroing out pinned/verified learnings below 50.0
		if signalType == "agent_contradicted" {
			_, err = tx.ExecContext(ctx, `
				UPDATE learnings
				SET score = CASE WHEN (pinned = 1 OR status = 'verified') THEN MAX(50.0, score + ?) ELSE MIN(100.0, MAX(0.0, score + ?)) END,
				    positive_evidence = positive_evidence + ?,
				    negative_evidence = negative_evidence + ?,
				    updated_at = ?
				WHERE learning_id = ?
			`, effectiveWeight, effectiveWeight, posInc, negInc, now, learningID)
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE learnings
			SET score = MIN(100.0, MAX(0.0, score + ?)),
			    positive_evidence = positive_evidence + ?,
			    negative_evidence = negative_evidence + ?,
			    updated_at = ?
			WHERE learning_id = ?
		`, effectiveWeight, posInc, negInc, now, learningID)
		return err
	})
}

// EvidenceStats summarizes session-joined evidence metrics for a learning.
type EvidenceStats struct {
	DistinctSessions int
	DistinctDays     int
	PositiveEvidence int
	NegativeEvidence int
}

// GetLearningEvidenceStats computes distinct positive-weight sessions and distinct days
// (joined with sessions.started_at so historical sessions are not collapsed onto ingestion day).
func (s *Store) GetLearningEvidenceStats(ctx context.Context, learningID string) (EvidenceStats, error) {
	var stats EvidenceStats
	err := s.readerDB.QueryRowContext(ctx, `
		SELECT
			COUNT(DISTINCT CASE WHEN le.session_id IS NOT NULL AND le.session_id != '' AND le.weight > 0 THEN le.session_id END),
			COUNT(DISTINCT CASE WHEN le.session_id IS NOT NULL AND le.session_id != '' AND le.weight > 0 THEN substr(COALESCE(NULLIF(s.started_at, ''), le.created_at), 1, 10) END),
			COALESCE(SUM(CASE WHEN le.weight > 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN le.weight < 0 THEN 1 ELSE 0 END), 0)
		FROM learning_evidence le
		LEFT JOIN sessions s ON s.session_id = le.session_id
		WHERE le.learning_id = ?
	`, learningID).Scan(&stats.DistinctSessions, &stats.DistinctDays, &stats.PositiveEvidence, &stats.NegativeEvidence)
	return stats, err
}

// UpdateLearningConfidenceAndStatus updates a learning's confidence and lifecycle status.
func (s *Store) UpdateLearningConfidenceAndStatus(ctx context.Context, learningID string, confidence float64, status string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	return s.WithWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			UPDATE learnings
			SET confidence = ?, status = ?, updated_at = ?
			WHERE learning_id = ?
		`, confidence, status, now, learningID)
		return err
	})
}

func newID(prefix, seed string) string {
	sum := sha256.Sum256([]byte(seed + "|" + time.Now().UTC().Format(time.RFC3339Nano)))
	return prefix + "-" + hex.EncodeToString(sum[:6])
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
