package codexjsonl

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

func TestStreamFileParsesCodexJSONL(t *testing.T) {
	fixture := filepath.Join("..", "..", "..", "testdata", "redacted", "codex-session.fixture.jsonl")
	var conversations []archive.Conversation
	parsed, err := StreamFile(fixture, func(conversation archive.Conversation, warnings []string) error {
		conversations = append(conversations, conversation)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamFile: %v", err)
	}
	if parsed.Provider != Provider || parsed.SourceKind != SourceKind {
		t.Fatalf("parsed identity = %s/%s, want %s/%s", parsed.Provider, parsed.SourceKind, Provider, SourceKind)
	}
	if len(conversations) != 1 || len(conversations[0].Messages) != 2 {
		t.Fatalf("conversations = %+v, want one conversation with two transcript messages", conversations)
	}
	if conversations[0].Messages[0].Role != "user" || conversations[0].Messages[1].Role != "assistant" {
		t.Fatalf("message roles = %+v, want user then assistant", conversations[0].Messages)
	}
}

func TestFirstSessionMetaWithAnIDNamesTheSession(t *testing.T) {
	const message = `{"timestamp":"2026-01-01T00:00:09Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"synthetic question"}]}}`
	meta := func(id, second string) string {
		return `{"timestamp":"2026-01-01T00:00:0` + second + `Z","type":"session_meta","payload":{"id":"` + id + `"}}`
	}
	for name, tc := range map[string]struct {
		lines             []string
		wantID, wantStart string
	}{
		"own and copied":       {[]string{meta("fork", "1"), meta("parent", "2"), message}, "fork", "1"},
		"copied after a turn":  {[]string{meta("fork", "1"), message, meta("parent", "2"), message}, "fork", "1"},
		"first one has no id":  {[]string{meta("", "1"), meta("session", "2"), message}, "session", "2"},
		"none of them has one": {[]string{meta("", "1"), message}, "file-name", "1"},
	} {
		t.Run(name, func(t *testing.T) {
			conversation, _, err := parseReader(strings.NewReader(strings.Join(tc.lines, "\n")), "file-name.jsonl")
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if conversation.RawID != tc.wantID || conversation.Title != "Codex session "+tc.wantID {
				t.Errorf("id %q, title %q, want %q", conversation.RawID, conversation.Title, tc.wantID)
			}
			if want := "2026-01-01T00:00:0" + tc.wantStart + ".000000000Z"; conversation.CreatedAt != want || !strings.Contains(string(conversation.RawPayload), "00:00:0"+tc.wantStart+"Z") {
				t.Errorf("created at %q, payload %s, want both from second %s", conversation.CreatedAt, conversation.RawPayload, tc.wantStart)
			}
			for _, item := range conversation.Messages {
				if !strings.HasPrefix(item.ID, "codex:"+tc.wantID+":") || item.ConversationID != "codex:"+tc.wantID {
					t.Errorf("message %q of %q, want it in codex:%s", item.ID, item.ConversationID, tc.wantID)
				}
			}
		})
	}
}
