package archive_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

func TestImportStreamTellsSourceFromArchiveErrors(t *testing.T) {
	ctx := context.Background()
	broken := errors.New("broken source")
	conversation := archive.Conversation{ID: "chatgpt:c", Provider: "chatgpt", RawID: "c"}
	emitted := func(change func(*archive.Conversation)) func(archive.ConversationEmitter) error {
		return func(emit archive.ConversationEmitter) error {
			c := conversation
			change(&c)
			return emit(c, nil)
		}
	}
	cases := []struct {
		name    string
		damage  string
		missing bool
		parse   func(archive.ConversationEmitter) error
		source  bool
	}{
		{name: "unreadable file", missing: true, parse: emitted(func(*archive.Conversation) {}), source: true},
		{name: "parse error", parse: func(archive.ConversationEmitter) error { return broken }, source: true},
		{name: "missing id", parse: emitted(func(c *archive.Conversation) { c.ID = "" }), source: true},
		{name: "row the archive refuses", parse: emitted(func(c *archive.Conversation) { c.AccountID = "missing" }), source: true},
		{name: "damaged archive", damage: `drop table conversations`, parse: emitted(func(*archive.Conversation) {}), source: false},
		{name: "damaged import ledger", damage: `drop table import_warnings`, parse: emitted(func(*archive.Conversation) {}), source: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ar, err := archive.Open(ctx, filepath.Join(dir, "archive.db"))
			if err != nil {
				t.Fatalf("open archive: %v", err)
			}
			defer ar.Close()
			if tc.damage != "" {
				if _, err := ar.DB().Exec(`pragma foreign_keys = 0; ` + tc.damage + `; pragma foreign_keys = 1`); err != nil {
					t.Fatalf("damage archive: %v", err)
				}
			}
			source := filepath.Join(dir, "source.json")
			if !tc.missing {
				if err := os.WriteFile(source, []byte("{}"), 0o600); err != nil {
					t.Fatalf("write source: %v", err)
				}
			}
			_, err = ar.ImportStream(ctx, source, "chatgpt", "test_stream", tc.parse)
			var sourceErr *archive.SourceError
			if err == nil || errors.As(err, &sourceErr) != tc.source {
				t.Fatalf("error = %v, source error = %t, want %t", err, sourceErr != nil, tc.source)
			}
			if tc.name == "parse error" && (!errors.Is(err, broken) || err.Error() != broken.Error()) {
				t.Fatalf("error = %v, want the parser's own error", err)
			}
		})
	}
}
