package schema

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestMigrateWhenAnotherCommandUpgradesFirst(t *testing.T) {
	ctx := context.Background()
	dsn := "file:" + filepath.Join(t.TempDir(), "archive.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
	open := func() *sql.DB {
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatalf("open database: %v", err)
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	first, second := open(), open()
	for current := 0; current < Version; current++ {
		tx, err := first.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		result := make(chan error, 1)
		go func() { result <- Migrate(ctx, second) }()
		time.Sleep(100 * time.Millisecond) // second has read the old version and waits for the lock
		for _, stmt := range append(migrationStatements(current+1), fmt.Sprintf("pragma user_version = %d", current+1)) {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				t.Fatalf("upgrade to v%d: %v", current+1, err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatalf("commit: %v", err)
		}
		if err := <-result; err != nil {
			t.Fatalf("second command, starting at v%d: %v", current, err)
		}
		if version, err := UserVersion(ctx, second); err != nil || version != Version {
			t.Fatalf("version = %d, %v, want %d", version, err, Version)
		}
		if current+1 == Version {
			break
		}
		// Start over with a new database at the next version.
		dsn = "file:" + filepath.Join(t.TempDir(), "archive.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
		first, second = open(), open()
		for v := 1; v <= current+1; v++ {
			for _, stmt := range append(migrationStatements(v), fmt.Sprintf("pragma user_version = %d", v)) {
				if _, err := first.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("prepare v%d: %v", v, err)
				}
			}
		}
	}
}
