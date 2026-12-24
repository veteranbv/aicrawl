package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

func TestImportSeesRowsThatAreOnlyInTheWriteAheadLog(t *testing.T) {
	cases := []struct {
		provider, name string
		write          func(*testing.T, string)
		add            string
	}{
		{"hermes", "state.db", writeHermesStoreFixture, `insert into messages (session_id, role, content, timestamp) values ('hermes-store-session', 'user', ?, 1760000009)`},
		{"cursor", "store.db", writeCursorStoreFixture, `insert into blobs (id, data) values ('user-2', json_object('role', 'user', 'id', 'user-2', 'content', ?))`},
		{"cursor", "state.vscdb", writeCursorStateStoreFixture, `insert into cursorDiskKV (key, value) values ('agentKv:blob:user-2', hex(json_object('role', 'user', 'id', 'user-2', 'content', ?)))`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useTemporaryHome(t)
			source := filepath.Join(t.TempDir(), tc.name)
			tc.write(t, source)
			writer, err := sql.Open("sqlite", source)
			if err != nil {
				t.Fatalf("open source: %v", err)
			}
			defer writer.Close()
			writer.SetMaxOpenConns(1)
			if _, err := writer.Exec(`pragma journal_mode = wal; pragma wal_autocheckpoint = 0`); err != nil {
				t.Fatalf("turn on the write-ahead log: %v", err)
			}
			run := func(already bool) int {
				t.Helper()
				var stdout bytes.Buffer
				cli := New()
				cli.stdout = &stdout
				if err := cli.Run(context.Background(), []string{"import", source, "--provider", tc.provider, "--json"}); err != nil {
					t.Fatalf("import: %v", err)
				}
				var stats archive.ImportStats
				if err := json.Unmarshal(stdout.Bytes(), &stats); err != nil {
					t.Fatalf("decode report: %v", err)
				}
				if stats.AlreadyImported != already {
					t.Fatalf("already imported = %t, want %t", stats.AlreadyImported, already)
				}
				return stats.Messages
			}
			before := run(false)
			run(true)
			if _, err := writer.Exec(tc.add, "later synthetic message"); err != nil {
				t.Fatalf("add message: %v", err)
			}
			if after := run(false); after != before+1 {
				t.Fatalf("messages = %d after a new one, want %d", after, before+1)
			}
			run(true)
		})
	}
}
