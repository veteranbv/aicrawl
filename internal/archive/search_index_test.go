package archive_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

func importCopy(t *testing.T, ar *archive.Archive, conversations ...archive.Conversation) error {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.fixture.json")
	if err := os.WriteFile(path, []byte(path), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}
	_, err := ar.ImportParsed(context.Background(), path, archive.ParsedSource{Provider: "chatgpt", SourceKind: "chatgpt_export", Conversations: conversations})
	return err
}

func queryLines(t *testing.T, ar *archive.Archive, query string) []string {
	t.Helper()
	result, err := ar.Query(context.Background(), query)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	lines := []string{}
	for _, row := range result.Rows {
		lines = append(lines, fmt.Sprint(row...))
	}
	return lines
}

// The index cannot look up a conversation, so a delete reads all of it. Here the index is a view that
// takes new rows and refuses every delete.
func TestAnImportLooksThroughTheSearchIndexOnlyForChangedText(t *testing.T) {
	ar := importCopies(t)
	for _, stmt := range []string{
		`drop table messages_fts`,
		`create table indexed(message_id, conversation_id, provider, role, body)`,
		`create view messages_fts as select * from indexed`,
		`create trigger add_to_index instead of insert on messages_fts begin
			insert into indexed values (new.message_id, new.conversation_id, new.provider, new.role, new.body);
		end`,
	} {
		if _, err := ar.DB().Exec(stmt); err != nil {
			t.Fatalf("replace the index: %v", err)
		}
	}
	chat := chatCopy("first", earlier, true, "a", "b")
	if err := importCopy(t, ar, chat); err != nil {
		t.Fatalf("import a new conversation: %v", err)
	}
	chat.Title, chat.UpdatedAt, chat.RawPayload = "other title", later, []byte(`{}`)
	if err := importCopy(t, ar, chat); err != nil {
		t.Fatalf("import the same text again: %v", err)
	}
	if err := importCopy(t, ar, chatCopy("older", earlier, true, "a", "b")); err != nil {
		t.Fatalf("import an older copy: %v", err)
	}
	if rows := queryLines(t, ar, `select message_id, role, body from messages_fts`); len(rows) != 3 {
		t.Fatalf("index = %q, want two messages and a file", rows)
	}
	chat.Messages[0].Text = "changed"
	if err := importCopy(t, ar, chat); err == nil || !strings.Contains(err.Error(), "clear FTS") {
		t.Fatalf("import of a changed text = %v, want it to take the old text out of the index", err)
	}
}

func TestSearchFindsTheTextOfTheLastImport(t *testing.T) {
	const index = `select message_id, conversation_id, provider, role, body from messages_fts order by 1, 4, 5`
	cases := map[string]func(*archive.Conversation){
		"nothing":           func(*archive.Conversation) {},
		"text of a message": func(c *archive.Conversation) { c.Messages[1].Text = "changed" },
		"no text any more":  func(c *archive.Conversation) { c.Messages[1].Text = "" },
		"no text at all": func(c *archive.Conversation) {
			c.Messages[0].Text, c.Messages[1].Text, c.Attachments[0].Text = "", "", ""
		},
		"role of a message": func(c *archive.Conversation) { c.Messages[1].Role = "tool" },
		"two texts swapped": func(c *archive.Conversation) {
			c.Messages[0].Text, c.Messages[1].Text = c.Messages[1].Text, c.Messages[0].Text
		},
		"text of a file":     func(c *archive.Conversation) { c.Attachments[0].Text = "changed" },
		"message of a file":  func(c *archive.Conversation) { c.Attachments[0].MessageID = c.Messages[1].ID },
		"file of no message": func(c *archive.Conversation) { c.Attachments[0].MessageID = "" },
		"another message": func(c *archive.Conversation) {
			c.Messages = append(c.Messages, chatCopy("new", later, true, "c").Messages...)
		},
		"another file": func(c *archive.Conversation) {
			file := c.Attachments[0]
			file.ID, file.Text = "chatgpt:chat:file2", "another file"
			c.Attachments = append(c.Attachments, file)
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			neighbor := chatCopy("neighbor", earlier, true, "n")
			neighbor.ID, neighbor.RawID = "chatgpt:neighbor", "neighbor"
			neighbor.Messages[0].ID, neighbor.Messages[0].ConversationID = "chatgpt:neighbor:n", "chatgpt:neighbor"
			neighbor.Attachments = nil
			changed := chatCopy("text", earlier, true, "a", "b")
			change(&changed)

			fresh, ar := importCopies(t, neighbor, changed), importCopies(t, neighbor, chatCopy("text", earlier, true, "a", "b"))
			for range 2 {
				if err := importCopy(t, ar, changed); err != nil {
					t.Fatalf("import: %v", err)
				}
				if got, want := queryLines(t, ar, index), queryLines(t, fresh, index); !slices.Equal(got, want) {
					t.Fatalf("index = %q, want %q", got, want)
				}
				if empty := queryLines(t, ar, `select message_id from messages_fts where body = ''`); len(empty) != 0 {
					t.Fatalf("index has rows without text: %q", empty)
				}
			}
		})
	}
}
