package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	codexSession = "codex-session.fixture.jsonl"
	codexFork    = "codex-fork.fixture.jsonl"
)

func copyCodexFixture(t *testing.T, name, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "redacted", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	writeSource(t, path, string(data))
	return path
}

func codexMessages(t *testing.T, id string) string {
	t.Helper()
	return mustRunCLI(t, "messages", "--conversation", "codex:"+id)
}

func assertCodexSessions(t *testing.T) {
	t.Helper()
	if got := archivedConversations(t); got != 2 {
		t.Errorf("archived conversations = %d, want the session and its fork", got)
	}
	session := codexMessages(t, "codex-session-1")
	if !strings.Contains(session, "codex jsonl fixture user phrase") || !strings.Contains(session, "codex jsonl fixture assistant phrase") {
		t.Errorf("session = %q, want both of its messages", session)
	}
	fork := codexMessages(t, "codex-session-2")
	if strings.Count(fork, "\n") != 3 || !strings.Contains(fork, "codex fork fixture assistant phrase") {
		t.Errorf("fork = %q, want its three messages", fork)
	}
}

func TestCodexForkIsItsOwnConversation(t *testing.T) {
	for name, order := range map[string][]string{
		"session first": {codexSession, codexFork},
		"fork first":    {codexFork, codexSession},
	} {
		t.Run(name, func(t *testing.T) {
			useTemporaryHome(t)
			for _, fixture := range order {
				mustRunCLI(t, "import", copyCodexFixture(t, fixture, filepath.Join(t.TempDir(), fixture)), "--provider", "codex")
			}
			assertCodexSessions(t)
			if session := codexMessages(t, "codex-session-1"); strings.Contains(session, "fork") {
				t.Errorf("session = %q, want nothing from the fork", session)
			}
		})
	}
}
