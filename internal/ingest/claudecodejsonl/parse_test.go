package claudecodejsonl

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

func TestStreamFileParsesClaudeCodeJSONL(t *testing.T) {
	fixture := filepath.Join("..", "..", "..", "testdata", "redacted", "claude-code-session.fixture.jsonl")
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
	if len(conversations) != 1 {
		t.Fatalf("conversation count = %d, want 1", len(conversations))
	}
	conversation := conversations[0]
	if conversation.ID != "claude-code:cc-session-fixture" {
		t.Fatalf("conversation ID = %q, want stable session ID", conversation.ID)
	}
	if len(conversation.Messages) != 3 {
		t.Fatalf("messages = %+v, want three visible transcript messages", conversation.Messages)
	}
	if conversation.Messages[0].Role != "user" || conversation.Messages[1].Role != "assistant" || conversation.Messages[2].Role != "user" {
		t.Fatalf("message roles = %+v, want user, assistant, user", conversation.Messages)
	}
	if conversation.Messages[1].Text != "claude code jsonl fixture assistant phrase" {
		t.Fatalf("assistant text = %q", conversation.Messages[1].Text)
	}
	for _, message := range conversation.Messages {
		if message.Text == "private tool output that should not be indexed" || message.Text == "thinking text that should not be indexed" {
			t.Fatalf("non-visible Claude Code content was indexed: %+v", conversation.Messages)
		}
	}
}

func TestTheFirstTranscriptRowTellsWhetherAFileIsASubagent(t *testing.T) {
	const (
		plain = `{"type":"user","sessionId":"s","uuid":"m1","message":{"content":"hello"}}`
		agent = `{"type":"user","sessionId":"s","agentId":"a","uuid":"m2","parentUuid":"m1","message":{"content":"task"}}`
		state = `{"type":"agent-state","sessionId":"s","agentId":"a"}`
		tool  = `{"type":"assistant","sessionId":"s","agentId":"a","uuid":"m0","message":{"content":[{"type":"tool_use"}]}}`
	)
	cases := []struct {
		name string
		rows []string
		want string
	}{
		{"session", []string{plain}, "claude-code:s"},
		{"subagent", []string{agent}, "claude-code:s:agent-a"},
		{"subagent that starts with a tool call", []string{tool, agent}, "claude-code:s:agent-a"},
		{"session with a state row about an agent", []string{state, plain}, "claude-code:s"},
		{"session with rows of an agent in between", []string{plain, agent}, "claude-code:s"},
		{"subagent without a session id", []string{`{"type":"user","agentId":"a","uuid":"m2","message":{"content":"task"}}`, plain}, "claude-code:file:agent-a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conversation, _, err := parseReader(strings.NewReader(strings.Join(tc.rows, "\n")), "file.jsonl")
			if err != nil {
				t.Fatal(err)
			}
			if conversation.ID != tc.want || conversation.ID != "claude-code:"+conversation.RawID {
				t.Errorf("conversation = %q (raw ID %q), want %q", conversation.ID, conversation.RawID, tc.want)
			}
			for _, message := range conversation.Messages {
				if message.ConversationID != tc.want || message.ID != tc.want+":"+message.RawID {
					t.Errorf("message = %q in %q, want it in %q", message.ID, message.ConversationID, tc.want)
				}
				if message.ParentID != "" && message.ParentID != tc.want+":m1" {
					t.Errorf("parent = %q, want it in %q", message.ParentID, tc.want)
				}
			}
		})
	}
}
