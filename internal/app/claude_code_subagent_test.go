package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeCodeSubagentIsItsOwnConversation(t *testing.T) {
	const session = "cc-session-fixture"
	files := map[string]string{
		"claude-code-session.fixture.jsonl":  session + ".jsonl",
		"claude-code-subagent.fixture.jsonl": filepath.Join(session, "subagents", "agent-a1b2c3.jsonl"),
	}
	folder := filepath.Join(t.TempDir(), "project")
	for fixture, name := range files {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "redacted", fixture))
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		writeSource(t, filepath.Join(folder, name), string(data))
	}
	main := filepath.Join(folder, session+".jsonl")
	subagent := filepath.Join(folder, files["claude-code-subagent.fixture.jsonl"])

	for name, imports := range map[string][]string{
		"folder":         {folder},
		"session first":  {main, subagent},
		"subagent first": {subagent, main},
	} {
		t.Run(name, func(t *testing.T) {
			useTemporaryHome(t)
			for _, path := range imports {
				mustRunCLI(t, "import", path, "--provider", "claude-code")
			}
			if got := archivedConversations(t); got != 2 {
				t.Errorf("archived conversations = %d, want the session and its subagent", got)
			}
			got := mustRunCLI(t, "messages", "--conversation", "claude-code:"+session)
			if strings.Contains(got, "subagent") || !strings.Contains(got, "fixture user phrase") || !strings.Contains(got, "follow up phrase") {
				t.Errorf("session = %q, want its own messages only", got)
			}
			got = mustRunCLI(t, "messages", "--conversation", "claude-code:"+session+":agent-a1b2c3")
			if !strings.Contains(got, "subagent fixture task phrase") || !strings.Contains(got, "subagent fixture answer phrase") || strings.Contains(got, "follow up") {
				t.Errorf("subagent = %q, want its own messages only", got)
			}
			got = mustRunCLI(t, "sql", "select substr(created_at, 12, 8) || ' to ' || substr(updated_at, 12, 8) as times, title from conversations order by id", "--json")
			for _, want := range []string{
				"09:00:01 to 09:00:06", "Claude Code session " + session + `"`,
				"09:00:04 to 09:00:05", "Claude Code subagent a1b2c3 of session " + session + `"`,
			} {
				if !strings.Contains(got, want) {
					t.Errorf("conversations = %s, want %q", got, want)
				}
			}
		})
	}
}
