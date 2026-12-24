package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

const layoutText = "    indented first line\n\n```python\ndef f(x):\n    if x:\n        return 1\n\n    return 2\n```\n\nSecond paragraph.\n\n- item\n  - nested item"

func TestMessagesAndMarkdownKeepTheLayoutOfEveryProvider(t *testing.T) {
	encoded, err := json.Marshal("\n" + layoutText + "\n\n")
	if err != nil {
		t.Fatalf("encode text: %v", err)
	}
	text := string(encoded)
	file := func(format string) func(*testing.T, string) {
		return func(t *testing.T, path string) { writeSource(t, path, strings.ReplaceAll(format, "TEXT", text)) }
	}
	database := func(write func(*testing.T, string), statement string, value any) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			write(t, path)
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatalf("open source: %v", err)
			}
			defer db.Close()
			if _, err := db.Exec(statement, value); err != nil {
				t.Fatalf("change source: %v", err)
			}
		}
	}
	cases := []struct {
		provider, name string
		write          func(*testing.T, string)
	}{
		{"chatgpt", "conversations.json", file(`[{"id":"c","title":"t","current_node":"m","mapping":{"m":{"id":"m","parent":null,"children":[],"message":{"id":"m","author":{"role":"assistant"},"content":{"content_type":"text","parts":[TEXT]}}}}}]`)},
		{"claude", "conversations.json", file(`[{"uuid":"c","name":"t","chat_messages":[{"uuid":"m","sender":"assistant","text":TEXT}]}]`)},
		{"claude", "blocks.json", file(`[{"uuid":"c","name":"t","chat_messages":[{"uuid":"m","sender":"assistant","text":"","content":[{"type":"text","text":TEXT}]}]}]`)},
		{"claude-code", "session.jsonl", file(`{"type":"assistant","sessionId":"c","uuid":"m","message":{"role":"assistant","content":[{"type":"text","text":TEXT}]}}`)},
		{"codex", "session.jsonl", file(`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":TEXT}]}}`)},
		{"openclaw", "session.jsonl", file(`{"type":"message","id":"m","message":{"role":"assistant","content":[{"type":"text","text":TEXT}]}}`)},
		{"gemini", "session-1.json", file(`{"sessionId":"c","messages":[{"id":"m","type":"gemini","content":TEXT}]}`)},
		{"gemini", "session-1.jsonl", file(`{"sessionId":"c"}` + "\n" + `{"id":"m","type":"gemini","content":[{"text":"private","thought":true},{"text":TEXT}]}`)},
		{"hermes", "session_1.json", file(`{"session_id":"c","messages":[{"id":"m","role":"assistant","content":TEXT}]}`)},
		{"hermes", "session.jsonl", file(`{"id":"m","role":"assistant","content":TEXT}`)},
		{"hermes", "state.db", database(writeHermesStoreFixture, `update messages set content = ? where role = 'assistant'`, "\n"+layoutText+"\n\n")},
		{"cursor", "store.db", database(writeCursorStoreFixture, `update blobs set data = ? where id = 'assistant-1'`, []byte(`{"role":"assistant","id":"assistant-1","content":[{"type":"text","text":`+text+`}]}`))},
	}
	for _, tc := range cases {
		t.Run(tc.provider+" "+tc.name, func(t *testing.T) {
			useTemporaryHome(t)
			source := filepath.Join(t.TempDir(), tc.name)
			tc.write(t, source)
			run := func(args ...string) []byte {
				t.Helper()
				var stdout bytes.Buffer
				cli := New()
				cli.stdout = &stdout
				if err := cli.Run(context.Background(), args); err != nil {
					t.Fatalf("%s: %v", args[0], err)
				}
				return stdout.Bytes()
			}
			run("import", source, "--provider", tc.provider)

			var hits []archive.SearchHit
			if err := json.Unmarshal(run("search", "Second paragraph. - item - nested item", "--json"), &hits); err != nil || len(hits) != 1 {
				t.Fatalf("search found %d messages, %v, want 1", len(hits), err)
			}
			var rows []archive.MessageRow
			if err := json.Unmarshal(run("messages", "--conversation", hits[0].ConversationID, "--json"), &rows); err != nil {
				t.Fatalf("decode messages: %v", err)
			}
			found := false
			for _, row := range rows {
				found = found || row.Role == "assistant" && row.Text == layoutText
			}
			if !found {
				t.Fatalf("messages = %+v, want one with the original layout", rows)
			}
			for i, args := range [][]string{{}, {"--query", "nested item"}} {
				out := filepath.Join(t.TempDir(), fmt.Sprint(i))
				run(append([]string{"export", "markdown", "--out", out}, args...)...)
				files, err := filepath.Glob(filepath.Join(out, "*.md"))
				if err != nil || len(files) != 1 {
					t.Fatalf("exported %d files, %v, want 1", len(files), err)
				}
				data, err := os.ReadFile(files[0])
				if err != nil {
					t.Fatalf("read export: %v", err)
				}
				if !strings.Contains(string(data), "-->\n\n"+layoutText+"\n\n") {
					t.Fatalf("export lost the layout:\n%s", data)
				}
			}
		})
	}
}
