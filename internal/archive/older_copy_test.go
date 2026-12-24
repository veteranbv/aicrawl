package archive_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

const (
	earlier = "2026-01-01T00:00:00.000000000Z"
	later   = "2026-01-02T00:00:00.000000000Z"
)

// chatCopy is a copy of one conversation. Every text and the title name the copy.
func chatCopy(name, updatedAt string, pathKnown bool, messageIDs ...string) archive.Conversation {
	conversation := archive.Conversation{
		ID:            "chatgpt:chat",
		Provider:      "chatgpt",
		RawID:         "chat",
		Title:         name,
		UpdatedAt:     updatedAt,
		CurrentNodeID: name,
		RawPayload:    []byte(fmt.Sprintf(`{"copy":%q}`, name)),
	}
	for i, id := range messageIDs {
		conversation.Messages = append(conversation.Messages, archive.Message{
			ID:             "chatgpt:chat:" + id,
			Provider:       "chatgpt",
			ConversationID: "chatgpt:chat",
			RawID:          id,
			Role:           "user",
			Ordinal:        i,
			IsCurrentPath:  true,
			IsPathKnown:    pathKnown,
			Text:           name + " " + id,
			RawPayload:     []byte(fmt.Sprintf(`{"copy":%q}`, name)),
		})
	}
	conversation.Attachments = []archive.Attachment{{
		ID:             "chatgpt:chat:file",
		Provider:       "chatgpt",
		ConversationID: "chatgpt:chat",
		MessageID:      "chatgpt:chat:" + messageIDs[0],
		Kind:           "file",
		Text:           name + " file",
	}}
	return conversation
}

func importCopies(t *testing.T, copies ...archive.Conversation) *archive.Archive {
	t.Helper()
	ctx := context.Background()
	ar, err := archive.Open(ctx, filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	t.Cleanup(func() { _ = ar.Close() })
	for i, conversation := range copies {
		path := filepath.Join(t.TempDir(), "source.fixture.json")
		if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"source":%d}`, i)), 0o600); err != nil {
			t.Fatalf("write source: %v", err)
		}
		source := archive.ParsedSource{Provider: "chatgpt", SourceKind: "chatgpt_export", Conversations: []archive.Conversation{conversation}}
		if _, err := ar.ImportParsed(ctx, path, source); err != nil {
			t.Fatalf("import copy %d: %v", i, err)
		}
	}
	return ar
}

func messageTexts(t *testing.T, ar *archive.Archive, path string) []string {
	t.Helper()
	rows, err := ar.Messages(context.Background(), "chatgpt:chat", path)
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	texts := []string{}
	for _, row := range rows {
		texts = append(texts, row.Text)
	}
	slices.Sort(texts)
	return texts
}

func TestOnlyAnOlderCopyLeavesTheArchivedOneAlone(t *testing.T) {
	cases := []struct {
		name          string
		first, second string
		want          string
	}{
		{"second copy is older", later, earlier, "first"},
		{"second copy is newer", earlier, later, "second"},
		{"same time", later, later, "second"},
		{"archived copy has no time", "", earlier, "second"},
		{"second copy has no time", later, "", "second"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ar := importCopies(t, chatCopy("first", tc.first, true, "m1"), chatCopy("second", tc.second, true, "m1"))

			var title, node, raw, file string
			if err := ar.DB().QueryRow(`select title, current_node_id, conversations.raw_payload, attachments.text
				from conversations join attachments on attachments.conversation_id = conversations.id`).Scan(&title, &node, &raw, &file); err != nil {
				t.Fatalf("read conversation: %v", err)
			}
			if want := fmt.Sprintf(`{"copy":%q}`, tc.want); title != tc.want || node != tc.want || raw != want || file != tc.want+" file" {
				t.Errorf("title %q, node %q, payload %s, attachment %q, want all from the %s copy", title, node, raw, file, tc.want)
			}
			if got := messageTexts(t, ar, "all"); !slices.Equal(got, []string{tc.want + " m1"}) {
				t.Errorf("messages = %q, want the text of the %s copy", got, tc.want)
			}
			var versions int
			if err := ar.DB().QueryRow(`select count(*) from message_versions`).Scan(&versions); err != nil || versions != 2 {
				t.Errorf("message versions = %d (%v), want both texts", versions, err)
			}
		})
	}
}

func TestOlderCopyAddsWhatIsMissing(t *testing.T) {
	cases := []struct {
		name      string
		pathKnown bool
		current   []string
	}{
		// The newer copy says which messages are current, and this one is not among them.
		{"path known", true, []string{"newer m1"}},
		{"path not known", false, []string{"newer m1", "older m2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ar := importCopies(t, chatCopy("newer", later, tc.pathKnown, "m1"), chatCopy("older", earlier, tc.pathKnown, "m1", "m2"))

			if got := messageTexts(t, ar, "all"); !slices.Equal(got, []string{"newer m1", "older m2"}) {
				t.Errorf("messages = %q, want the missing one added", got)
			}
			if got := messageTexts(t, ar, "current"); !slices.Equal(got, tc.current) {
				t.Errorf("current messages = %q, want %q", got, tc.current)
			}
			conversations, err := ar.Conversations(context.Background(), "all", 10)
			if err != nil || len(conversations) != 1 || conversations[0].MessageCount != 2 {
				t.Errorf("conversations = %+v (%v), want one with 2 messages", conversations, err)
			}
			hits, err := ar.Search(context.Background(), "older", "all", 10)
			if err != nil || len(hits) != len(tc.current)-1 {
				t.Errorf("search for the added message on the current path = %d hits (%v), want %d", len(hits), err, len(tc.current)-1)
			}
		})
	}
}
