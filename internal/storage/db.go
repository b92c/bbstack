package storage

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/ncruces/go-sqlite3"
	_ "github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	_ "github.com/ncruces/go-sqlite3/vfs/xts"
)

func init() {
	sqlite3.AutoExtension(fts5.Register)
}

//go:embed sql/001_init.sql
var migration001 string

// Store manages an isolated profile's SQLite dual-pool connection and mandatory DLP redactor.
type Store struct {
	handle   *profile.Handle
	readerDB *sql.DB
	writerDB *sql.DB
	redactor *dlp.Redactor
}

// Open opens the profile-isolated SQLite database in WAL mode with dual reader/writer pools.
// Refuses quarantined profiles.
func Open(h *profile.Handle) (*Store, error) {
	if h == nil {
		return nil, fmt.Errorf("storage.Open: nil profile handle")
	}
	if h.IsQuarantined() {
		return nil, fmt.Errorf("storage.Open refused: profile %q is quarantined (%s)", h.Name(), h.Reason())
	}

	dbPath := h.DBPath()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, err
	}

	q := url.Values{}
	if h.Config().Encryption.Enabled && h.Config().Encryption.KeyRef != "" {
		// Optional AES-XTS encryption at rest via ncruces/go-sqlite3/vfs/xts (must come before other PRAGMAs)
		if envKey, ok := strings.CutPrefix(h.Config().Encryption.KeyRef, "env:"); ok {
			if secret := os.Getenv(envKey); secret != "" {
				q.Add("vfs", "xts")
				q.Add("_pragma", "textkey('"+strings.ReplaceAll(secret, "'", "''")+"')")
			}
		}
	}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "temp_store(MEMORY)")
	q.Add("_pragma", "cache_size(-16000)")

	u := &url.URL{Scheme: "file", Path: dbPath}
	wq := url.Values{}
	for k, vals := range q {
		for _, v := range vals {
			wq.Add(k, v)
		}
	}
	wq.Set("_txlock", "immediate")
	u.RawQuery = wq.Encode()
	writerDSN := u.String()

	rq := url.Values{}
	for k, vals := range q {
		for _, v := range vals {
			rq.Add(k, v)
		}
	}
	rq.Add("_pragma", "query_only(ON)")
	u.RawQuery = rq.Encode()
	readerDSN := u.String()

	writerDB, err := sql.Open("sqlite3", writerDSN)
	if err != nil {
		return nil, err
	}
	writerDB.SetMaxOpenConns(1)
	writerDB.SetMaxIdleConns(1)

	if err := runMigrations(writerDB, h.Paths().ProfileBackupsDir(h.Name()), dbPath); err != nil {
		_ = writerDB.Close()
		return nil, err
	}

	readerDB, err := sql.Open("sqlite3", readerDSN)
	if err != nil {
		_ = writerDB.Close()
		return nil, err
	}
	readerDB.SetMaxOpenConns(8)
	readerDB.SetMaxIdleConns(8)

	redactor := dlp.NewRedactor(h.Name(), h.Config().DLP, h.Paths().AuditLogPath())

	return &Store{
		handle:   h,
		readerDB: readerDB,
		writerDB: writerDB,
		redactor: redactor,
	}, nil
}

func (s *Store) Close() error {
	var err1, err2 error
	if s.readerDB != nil {
		err1 = s.readerDB.Close()
	}
	if s.writerDB != nil {
		err2 = s.writerDB.Close()
	}
	if err1 != nil {
		return err1
	}
	return err2
}

func (s *Store) Handle() *profile.Handle { return s.handle }
func (s *Store) Reader() *sql.DB         { return s.readerDB }
func (s *Store) Redactor() *dlp.Redactor { return s.redactor }

// WithWriteTx executes fn inside a BEGIN IMMEDIATE transaction with exponential backoff + jitter on SQLITE_BUSY.
func (s *Store) WithWriteTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	var lastErr error
	for attempt := 0; attempt < 6; attempt++ {
		tx, err := s.writerDB.BeginTx(ctx, nil)
		if err != nil {
			lastErr = err
			if isSQLiteBusy(err) {
				sleepWithJitter(attempt)
				continue
			}
			return err
		}

		err = fn(tx)
		if err != nil {
			_ = tx.Rollback()
			lastErr = err
			if isSQLiteBusy(err) {
				sleepWithJitter(attempt)
				continue
			}
			return err
		}
		if err := tx.Commit(); err != nil {
			lastErr = err
			if isSQLiteBusy(err) {
				sleepWithJitter(attempt)
				continue
			}
			return err
		}
		return nil
	}
	return lastErr
}

func isSQLiteBusy(err error) bool {
	if err == nil {
		return false
	}
	u := strings.ToUpper(err.Error())
	return strings.Contains(u, "BUSY") || strings.Contains(u, "LOCKED")
}

func sleepWithJitter(attempt int) {
	base := time.Duration(5*(1<<attempt)) * time.Millisecond
	jitter := time.Duration(rand.IntN(10)) * time.Millisecond
	time.Sleep(base + jitter)
}

func runMigrations(db *sql.DB, backupsDir, dbPath string) error {
	const latestSchemaVersion = 1
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	var current int
	_ = db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current)
	if current >= latestSchemaVersion {
		return nil
	}
	// Create backup if DB already had data prior to migration
	if info, err := os.Stat(dbPath); err == nil && info.Size() > 0 && current > 0 {
		_ = os.MkdirAll(backupsDir, 0o700)
		if raw, err := os.ReadFile(dbPath); err == nil {
			_ = os.WriteFile(filepath.Join(backupsDir, fmt.Sprintf("memory-v%d-%d.db", current, time.Now().Unix())), raw, 0o600)
		}
	}
	if _, err := db.ExecContext(ctx, migration001); err != nil {
		return fmt.Errorf("apply migration 001: %w", err)
	}
	_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES(1, ?)`, time.Now().UTC().Format(time.RFC3339))
	return err
}
