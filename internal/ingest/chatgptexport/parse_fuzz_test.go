package chatgptexport

import (
	"bytes"
	"testing"
	"time"

	"github.com/openclaw/aicrawl/internal/archive"
	"github.com/openclaw/aicrawl/internal/textnorm"
)

const strictSortableUTCLayout = "2006-01-02T15:04:05.000000000Z"

func FuzzParseChatGPTData(f *testing.F) {
	seeds := []string{
		`{"id":"conv-1","title":"Simple","create_time":1760000000,"update_time":"1760000060","current_node":"n2","mapping":{"n1":{"id":"n1","parent":null,"children":["n2"],"message":{"author":{"role":"user"},"create_time":1760000000,"content":{"parts":["hi"]}}},"n2":{"id":"n2","parent":"n1","children":[],"message":{"author":{"role":"assistant"},"create_time":1760000060,"content":{"parts":["hello"]}}}}}`,
		`{"id":"conv-cycle","current_node":"a","mapping":{"a":{"id":"a","parent":"b","children":["b"]},"b":{"id":"b","parent":"a","children":["a"]}}}`,
		`{"id":"conv-self","current_node":"a","mapping":{"a":{"id":"a","parent":"a","children":["a"]}}}`,
		`{"id":"conv-nan","create_time":"NaN","update_time":"Inf","mapping":{"n1":{"id":"n1","message":{"create_time":"-Inf","update_time":"1e300","content":{"parts":["x"]}}}}}`,
		`{"id":"conv-missing-current","current_node":"ghost","mapping":{"n1":{"id":"n1","parent":null,"children":[]}}}`,
		`[{"id":"conv-arr","mapping":{"n1":{"id":"n1","message":{"author":{"role":"user"},"content":{"parts":["arr"]}}}}}]`,
		`{"conversations":[{"id":"conv-wrap","mapping":{}}]}`,
		`[]`,
		`{}`,
		`not json`,
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64*1024 {
			return
		}
		parsed, err := parseData(data)
		if err == nil {
			assertParsedChatGPTInvariants(t, parsed)
		}

		// Also verify streaming reader produces equivalent well-formed conversations.
		var streamed archive.ParsedSource
		header, streamErr := parseReader(bytes.NewReader(data), func(conversation archive.Conversation, warnings []string) error {
			streamed.Conversations = append(streamed.Conversations, conversation)
			streamed.Warnings = append(streamed.Warnings, warnings...)
			return nil
		})
		if streamErr == nil {
			streamed.Provider = header.Provider
			streamed.SourceKind = header.SourceKind
			assertParsedChatGPTInvariants(t, streamed)
		}
	})
}

func assertParsedChatGPTInvariants(t *testing.T, parsed archive.ParsedSource) {
	t.Helper()
	if parsed.Provider != "chatgpt" {
		t.Fatalf("Provider = %q, want chatgpt", parsed.Provider)
	}
	for _, conv := range parsed.Conversations {
		if conv.Provider != "chatgpt" || conv.RawID == "" || conv.ID != "chatgpt:"+conv.RawID {
			t.Fatalf("invalid conversation identity: id=%q provider=%q raw_id=%q", conv.ID, conv.Provider, conv.RawID)
		}
		assertValidTimestampOrEmpty(t, conv.CreatedAt, "conversation.CreatedAt")
		assertValidTimestampOrEmpty(t, conv.UpdatedAt, "conversation.UpdatedAt")

		anyPathKnown := false
		anyCurrentPath := false
		for i, msg := range conv.Messages {
			if msg.Provider != "chatgpt" || msg.ConversationID != conv.ID || msg.RawID == "" || msg.ID == "" {
				t.Fatalf("invalid message identity: %+v", msg)
			}
			if msg.Ordinal != i {
				t.Fatalf("message ordinal = %d, want %d", msg.Ordinal, i)
			}
			if msg.Role == "" {
				t.Fatalf("message %q has empty role", msg.ID)
			}
			if textnorm.Normalize(msg.Text) != msg.Text {
				t.Fatalf("message %q text is not normalized: %q", msg.ID, msg.Text)
			}
			assertValidTimestampOrEmpty(t, msg.CreatedAt, "message.CreatedAt")
			assertValidTimestampOrEmpty(t, msg.UpdatedAt, "message.UpdatedAt")
			if msg.IsPathKnown {
				anyPathKnown = true
			}
			if msg.IsCurrentPath {
				anyCurrentPath = true
			}
		}
		if anyCurrentPath && !anyPathKnown {
			t.Fatalf("conversation %q marked current path messages with IsPathKnown=false", conv.ID)
		}
		if anyPathKnown && !anyCurrentPath {
			t.Fatalf("conversation %q marked IsPathKnown=true with zero current-path messages", conv.ID)
		}

		seenEdges := make(map[string]bool, len(conv.Edges))
		for _, edge := range conv.Edges {
			if edge.RawParentID == "" || edge.RawChildID == "" {
				t.Fatalf("conversation %q emitted edge with empty endpoint: %+v", conv.ID, edge)
			}
			key := edge.RawParentID + "\x00" + edge.RawChildID
			if seenEdges[key] {
				t.Fatalf("conversation %q emitted duplicate edge %s -> %s", conv.ID, edge.RawParentID, edge.RawChildID)
			}
			seenEdges[key] = true
		}
	}
}

func assertValidTimestampOrEmpty(t *testing.T, ts, field string) {
	t.Helper()
	if ts == "" {
		return
	}
	if len(ts) != len(strictSortableUTCLayout) {
		t.Fatalf("%s = %q does not match fixed-width UTC layout length", field, ts)
	}
	if _, err := time.Parse(strictSortableUTCLayout, ts); err != nil {
		t.Fatalf("%s = %q is not a valid RFC3339 UTC timestamp: %v", field, ts, err)
	}
}
