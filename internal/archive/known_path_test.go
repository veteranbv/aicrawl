package archive_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

func TestCurrentPathIsEmptyWhenEveryMessageIsKnownToBeOffIt(t *testing.T) {
	// Each letter is one message: c is on the current path, o is known to be off it, u is unknown.
	cases := []struct{ messages, want string }{
		{"oo", ""},
		{"uu", "0 1"},
		{"ou", "1"},
		{"co", "0"},
		{"cu", "0"},
	}
	for _, tc := range cases {
		t.Run(tc.messages, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			ar, err := archive.Open(ctx, filepath.Join(dir, "archive.db"))
			if err != nil {
				t.Fatalf("open archive: %v", err)
			}
			defer ar.Close()
			conversation := archive.Conversation{ID: "gemini:c", Provider: "gemini", RawID: "c", Title: "t"}
			for i, kind := range tc.messages {
				conversation.Messages = append(conversation.Messages, archive.Message{
					ID: fmt.Sprintf("gemini:c:%d", i), Provider: "gemini", ConversationID: "gemini:c", RawID: fmt.Sprint(i), Role: "user",
					Ordinal: i, IsCurrentPath: kind == 'c', IsPathKnown: kind != 'u', Text: fmt.Sprintf("synthetic text%d", i),
				})
			}
			source := filepath.Join(dir, "source")
			if err := os.WriteFile(source, []byte("synthetic"), 0o600); err != nil {
				t.Fatalf("write source: %v", err)
			}
			if _, err := ar.ImportStream(ctx, source, "gemini", "gemini_cli", func(emit archive.ConversationEmitter) error {
				return emit(conversation, nil)
			}); err != nil {
				t.Fatalf("import: %v", err)
			}

			rows, err := ar.Messages(ctx, "gemini:c", "current")
			if err != nil {
				t.Fatalf("messages: %v", err)
			}
			var listed []string
			for _, row := range rows {
				listed = append(listed, row.RawID)
			}
			hits, err := ar.SearchMessages(ctx, archive.SearchOptions{Query: "synthetic", PathMode: "current"})
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			if rows == nil {
				t.Fatalf("messages = nil, which is null in JSON, want an empty list")
			}
			if got := strings.Join(listed, " "); got != tc.want || len(hits) != len(rows) {
				t.Fatalf("current path has messages %q and %d search hits, want %q in both", got, len(hits), tc.want)
			}
			conversations, err := ar.SearchConversations(ctx, archive.SearchOptions{Query: "synthetic", PathMode: "current"})
			if err != nil || len(conversations) != min(len(rows), 1) {
				t.Fatalf("search found %d conversations, %v, want %d", len(conversations), err, min(len(rows), 1))
			}
		})
	}
}

func TestACopyThatKnowsItsPathLeavesTheOtherMessagesOnTheirs(t *testing.T) {
	ctx := context.Background()
	first := chatCopy("first", earlier, true, "a", "b")
	second := chatCopy("second", later, true, "a")
	second.Messages[0].IsCurrentPath = false
	ar := importCopies(t, first, second)
	rows, err := ar.Messages(ctx, "chatgpt:chat", "current")
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	if len(rows) != 1 || rows[0].RawID != "b" || !rows[0].IsCurrentPath {
		t.Fatalf("current path = %+v, want message b", rows)
	}
}

func TestReplacementPathKeepsOmittedHistory(t *testing.T) {
	ctx := context.Background()
	ar := importCopies(t, chatCopy("first", earlier, true, "m1", "deleted"), chatCopy("second", later, true, "m1", "m3"))
	rows, err := ar.Messages(ctx, "chatgpt:chat", "current")
	if err != nil || len(rows) != 2 || rows[1].RawID != "m3" {
		t.Fatalf("current rows %+v, %v", rows, err)
	}
	for mode, want := range map[string]int{"": 0, "all": 1} {
		hits, err := ar.SearchMessages(ctx, archive.SearchOptions{Query: "deleted", PathMode: mode})
		if err != nil || len(hits) != want {
			t.Errorf("path %q got %d hits, want %d, %v", mode, len(hits), want, err)
		}
	}
}
