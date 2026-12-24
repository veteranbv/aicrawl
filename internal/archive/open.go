package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openclaw/aicrawl/internal/schema"
	"github.com/openclaw/crawlkit/store"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// lockWait is how long a command waits while another one writes. An import holds the write lock
// for a whole source file, which takes minutes for the largest local transcripts.
const lockWait = 10 * time.Minute

type Archive struct {
	store *store.Store
}

func Open(ctx context.Context, path string) (*Archive, error) {
	st, err := openForWriting(ctx, path)
	if err != nil {
		return nil, err
	}
	// Set after opening, because the store sets its own shorter timeout.
	if _, err := st.DB().ExecContext(ctx, fmt.Sprintf("pragma busy_timeout = %d", lockWait.Milliseconds())); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("set busy_timeout: %w", err)
	}
	if err := schema.Migrate(ctx, st.DB()); err != nil {
		_ = st.Close()
		return nil, err
	}
	return &Archive{store: st}, nil
}

// openForWriting makes every transaction take the write lock when it starts. SQLite does not wait
// for that lock once a transaction has read something, so an import that reads first would fail at
// once while another command writes.
func openForWriting(ctx context.Context, path string) (*store.Store, error) {
	path = strings.TrimSpace(path)
	if path != "" && path != ":memory:" && !strings.HasPrefix(path, "file:") {
		// The store does this only for plain paths, not for the file: form that takes options.
		if err := ensurePrivateFile(path); err != nil {
			return nil, err
		}
		path = "file:" + path + "?_txlock=immediate"
	}
	// SQLite does not wait while another command sets up a new archive, so this does.
	for deadline := time.Now().Add(lockWait); ; {
		st, err := store.Open(ctx, store.Options{Path: path})
		if err == nil || !isBusy(err) || time.Now().After(deadline) {
			return st, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func ensurePrivateFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create archive folder: %w", err)
	}
	// Never opens an existing archive: closing it again would drop SQLite's locks in this process.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		err = file.Close()
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("create archive: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("set archive permissions: %w", err)
	}
	return nil
}

func isBusy(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_BUSY
}

func OpenReadOnly(ctx context.Context, path string) (*Archive, error) {
	st, err := store.OpenReadOnly(ctx, path)
	if err != nil {
		return nil, err
	}
	version, err := schema.UserVersion(ctx, st.DB())
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	if version > schema.Version {
		_ = st.Close()
		return nil, errors.New("database schema is newer than this aicrawl binary supports")
	}
	return &Archive{store: st}, nil
}

func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (a *Archive) SchemaVersion(ctx context.Context) (int, error) {
	if a == nil || a.store == nil {
		return 0, errors.New("archive is not open")
	}
	return schema.UserVersion(ctx, a.store.DB())
}

func (a *Archive) Close() error {
	if a == nil || a.store == nil {
		return nil
	}
	return a.store.Close()
}

func (a *Archive) DB() *sql.DB {
	if a == nil || a.store == nil {
		return nil
	}
	return a.store.DB()
}
