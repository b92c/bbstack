package storage

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"io"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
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
	dbDir := filepath.Dir(dbPath)
	if linfo, err := os.Lstat(dbDir); err == nil && linfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("storage.Open refused: database directory %q must not be a symlink", dbDir)
	}
	if err := os.MkdirAll(dbDir, 0o700); err != nil {
		return nil, err
	}
	if dirInfo, err := os.Lstat(dbDir); err != nil {
		return nil, err
	} else if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return nil, fmt.Errorf("storage.Open refused: database directory %q must be a real directory", dbDir)
	}
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		linfo, err := os.Lstat(p)
		if err == nil {
			if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
				return nil, fmt.Errorf("storage.Open refused: %q must be a regular non-symlink file", p)
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}

	encrypted := h.Config().Encryption.Enabled
	var secret string
	if encrypted {
		var err error
		secret, err = config.ResolveSecret(context.Background(), h.Config().Encryption.KeyRef)
		if err != nil {
			return nil, fmt.Errorf("storage.Open: resolve encryption key: %w", err)
		}
		if secret == "" || strings.ContainsRune(secret, '\x00') {
			return nil, fmt.Errorf("storage.Open: encryption key is empty or contains NUL byte")
		}
	}

	u := &url.URL{Scheme: "file", Path: dbPath}
	wq := url.Values{}
	if encrypted {
		wq.Set("vfs", "xts")
	}
	wq.Set("_txlock", "immediate")
	u.RawQuery = wq.Encode()
	writerDSN := u.String()

	rq := url.Values{}
	if encrypted {
		rq.Set("vfs", "xts")
	}
	u.RawQuery = rq.Encode()
	readerDSN := u.String()

	initConn := func(readOnly bool) func(*sqlite3.Conn) error {
		return func(conn *sqlite3.Conn) error {
			if encrypted {
				escaped := strings.ReplaceAll(secret, "'", "''")
				if err := conn.Exec("PRAGMA textkey='" + escaped + "'"); err != nil {
					return fmt.Errorf("apply textkey: %w", err)
				}
			}
			pragmas := []string{
				"PRAGMA busy_timeout = 5000",
			}
			if !readOnly {
				pragmas = append(pragmas, "PRAGMA journal_mode = WAL")
			}
			pragmas = append(pragmas,
				"PRAGMA synchronous = NORMAL",
				"PRAGMA foreign_keys = ON",
				"PRAGMA temp_store = MEMORY",
				"PRAGMA cache_size = -16000",
			)
			if readOnly {
				pragmas = append(pragmas, "PRAGMA query_only = ON")
			}
			for _, p := range pragmas {
				if err := conn.Exec(p); err != nil {
					return fmt.Errorf("exec %s: %w", p, err)
				}
			}
			return nil
		}
	}

	writerDB, err := driver.Open(writerDSN, initConn(false))
	if err != nil {
		return nil, err
	}
	writerDB.SetMaxOpenConns(1)
	writerDB.SetMaxIdleConns(1)

	if err := runMigrations(writerDB, h.Paths().ProfileBackupsDir(h.Name()), dbPath); err != nil {
		_ = writerDB.Close()
		return nil, err
	}
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if linfo, err := os.Lstat(p); err == nil && linfo.Mode()&os.ModeSymlink == 0 && linfo.Mode().IsRegular() {
			_ = os.Chmod(p, 0o600)
		}
	}

	readerDB, err := driver.Open(readerDSN, initConn(true))
	if err != nil {
		_ = writerDB.Close()
		return nil, err
	}
	readerDB.SetMaxOpenConns(8)
	readerDB.SetMaxIdleConns(8)

	redactor := dlp.NewRedactor(h.Name(), h.Config().DLP, h.Paths().ProfileAuditLogPath(h.Name()))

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
	// Create backup if DB already had data prior to migration (checkpoint WAL first so backup is consistent)
	if info, err := os.Lstat(dbPath); err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() && info.Size() > 0 && current > 0 {
		_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
		_ = os.MkdirAll(backupsDir, 0o700)
		if f, _, oErr := dlp.OpenRegularNoFollow(dbPath); oErr == nil {
			raw, rErr := io.ReadAll(f)
			_ = f.Close()
			if rErr == nil {
				bakTarget := filepath.Join(backupsDir, fmt.Sprintf("memory-v%d-%d.db", current, time.Now().Unix()))
				if tmp, err := os.CreateTemp(backupsDir, ".tmp-bak-*"); err == nil {
					tmpName := tmp.Name()
					if _, wErr := tmp.Write(raw); wErr == nil {
						_ = tmp.Chmod(0o600)
						if cErr := tmp.Close(); cErr == nil {
							_ = os.Rename(tmpName, bakTarget)
						} else {
							_ = os.Remove(tmpName)
						}
					} else {
						_ = tmp.Close()
						_ = os.Remove(tmpName)
					}
				}
			}
		}
	}
	if _, err := db.ExecContext(ctx, migration001); err != nil {
		return fmt.Errorf("apply migration 001: %w", err)
	}
	_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES(1, ?)`, time.Now().UTC().Format(time.RFC3339))
	return err
}
