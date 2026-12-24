package app

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenClawToolResultsAreInternal(t *testing.T) {
	useTemporaryHome(t)
	path := filepath.Join(t.TempDir(), "session.jsonl")
	writeSource(t, path, `{"type":"session","id":"tools","timestamp":"2025-10-09T08:53:20Z"}
{"type":"message","id":"m1","message":{"role":"user","content":"question phrase"}}
{"type":"message","id":"m2","message":{"role":"toolResult","toolCallId":"c1","toolName":"read","content":[{"type":"text","text":"file contents phrase"}]}}
{"type":"message","id":"m3","message":{"role":"assistant","content":[{"type":"text","text":"answer phrase"}]}}
`)
	mustRunCLI(t, "import", path, "--provider", "openclaw")
	for scope, want := range map[string][]string{
		"visible":  {"question", "answer"},
		"internal": {"contents"},
	} {
		got := mustRunCLI(t, "search", "phrase", "--scope", scope, "--json")
		for _, word := range []string{"question", "answer", "contents"} {
			expected := strings.Contains(strings.Join(want, " "), word)
			if strings.Contains(got, word) != expected {
				t.Errorf("--scope %s finds %q: %t, want %t", scope, word, !expected, expected)
			}
		}
	}
	if got := mustRunCLI(t, "search", "phrase", "--role", "tool", "--scope", "all"); !strings.Contains(got, "contents") {
		t.Errorf("--role tool = %q, want the tool result", got)
	}
}
