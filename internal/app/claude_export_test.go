package app

import (
	"path/filepath"
	"strings"
	"testing"
)

const claudeBlocks = "../../testdata/redacted/claude-export-blocks.fixture.json"

func TestClaudeExportShowsEachTextOnceAndNoToolOutput(t *testing.T) {
	useTemporaryHome(t)
	mustRunCLI(t, "import", filepath.FromSlash(claudeBlocks), "--provider", "claude")
	messages := mustRunCLI(t, "messages", "--conversation", "claude:blocks", "--json")
	for text, want := range map[string]int{
		"claude blocks fixture question":                             1,
		`claude blocks fixture start\n\n    indented fixture answer`: 1,
		"fixture thinking": 0,
		"tool output":      0,
		"not supported on": 0,
	} {
		if got := strings.Count(messages, text); got != want {
			t.Errorf("messages show %q %d times, want %d", text, got, want)
		}
	}
	for query, want := range map[string]bool{"indented": true, "attachment": true, "thinking": false, "output": false, "device": false} {
		if got := strings.Contains(mustRunCLI(t, "search", query, "--scope", "all"), "claude:blocks"); got != want {
			t.Errorf("search finds %q: %t, want %t", query, got, want)
		}
	}
}

// An export does not say which branch is the current one, so none is left out.
func TestClaudeConversationWithBranchesHasNoKnownPath(t *testing.T) {
	useTemporaryHome(t)
	mustRunCLI(t, "import", filepath.FromSlash(claudeBlocks), "--provider", "claude")
	for id, want := range map[string]struct{ messages, current int }{"claude:blocks": {2, 2}, "claude:edited": {4, 0}} {
		messages := mustRunCLI(t, "messages", "--conversation", id, "--path", "current", "--json")
		if got := strings.Count(messages, `"raw_id"`); got != want.messages {
			t.Errorf("%s shows %d messages, want %d", id, got, want.messages)
		}
		if got := strings.Count(messages, `"is_current_path": true`); got != want.current {
			t.Errorf("%s has %d messages on the current path, want %d", id, got, want.current)
		}
	}
	edited := mustRunCLI(t, "messages", "--conversation", "claude:edited", "--json")
	for parent, want := range map[string]int{`"parent_id": "claude:edited:q1"`: 1, `"parent_id": "claude:edited:q2"`: 1, `"parent_id"`: 2} {
		if got := strings.Count(edited, parent); got != want {
			t.Errorf("messages have %s %d times, want %d", parent, got, want)
		}
	}
}

// A message that only the first copy has must not hide the messages of the later one.
func TestOnlyTheLatestCopyTellsWhetherThePathIsKnown(t *testing.T) {
	root := t.TempDir()
	first, second := filepath.Join(root, "1.json"), filepath.Join(root, "2.json")
	writeSource(t, first, `[{"uuid":"c","updated_at":"2026-01-01T00:00:00Z","chat_messages":[{"uuid":"a","text":"one"},{"uuid":"gone","text":"two","parent_message_uuid":"a"}]}]`)
	writeSource(t, second, `[{"uuid":"c","updated_at":"2026-01-02T00:00:00Z","chat_messages":[{"uuid":"a","text":"one"},{"uuid":"b","text":"three","parent_message_uuid":"a"},{"uuid":"d","text":"four","parent_message_uuid":"a"}]}]`)
	branch := filepath.Join(root, "0.json")
	writeSource(t, branch, `[{"uuid":"c","updated_at":"2025-12-31T00:00:00Z","chat_messages":[{"uuid":"a","text":"one"},{"uuid":"old","text":"five","parent_message_uuid":"root"}]}]`)
	for name, tc := range map[string]struct {
		sources           []string
		messages, current int
	}{
		"later copy has a branch": {[]string{first, second}, 4, 0},
		"older copy has a branch": {[]string{first, branch}, 2, 2},
	} {
		t.Run(name, func(t *testing.T) {
			useTemporaryHome(t)
			for _, source := range tc.sources {
				mustRunCLI(t, "import", source, "--provider", "claude")
			}
			messages := mustRunCLI(t, "messages", "--conversation", "claude:c", "--path", "current", "--json")
			if got := strings.Count(messages, `"raw_id"`); got != tc.messages {
				t.Errorf("messages = %d, want %d", got, tc.messages)
			}
			if got := strings.Count(messages, `"is_current_path": true`); got != tc.current {
				t.Errorf("messages on the current path = %d, want %d", got, tc.current)
			}
		})
	}
}
