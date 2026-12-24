package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func mustRunCLI(t *testing.T, args ...string) string {
	t.Helper()
	out, err := runCLI(t, args...)
	if err != nil {
		t.Fatalf("aicrawl %s: %v", strings.Join(args, " "), err)
	}
	return out
}

func chatGPTNode(id, parent, role, text string) string {
	return fmt.Sprintf(`%[1]q:{"id":%[1]q,"parent":%[2]q,"children":[],"message":{"id":%[1]q,"author":{"role":%[3]q},"content":{"content_type":"text","parts":[%[4]q]}}}`, id, parent, role, text)
}

func chatGPTConversation(title string, updated int, current string, nodes ...string) string {
	return fmt.Sprintf(`{"id":"chat","title":%q,"create_time":1760000000,"update_time":%d,"current_node":%q,"mapping":{"root":{"id":"root","parent":null,"children":[],"message":null},%s}}`,
		title, updated, current, strings.Join(nodes, ","))
}

// The user had an answer finished, edited the question and renamed the chat after the export was made.
func TestAnOlderExportDoesNotUndoANewerSync(t *testing.T) {
	dir := t.TempDir()
	export := filepath.Join(dir, "conversations.json")
	writeSource(t, export, "["+chatGPTConversation("Old title", 1760000100, "a1",
		chatGPTNode("q1", "root", "user", "first question"),
		chatGPTNode("a1", "q1", "assistant", "partial"),
		chatGPTNode("a0", "q1", "assistant", "removed answer"),
	)+"]")
	web := filepath.Join(dir, "web.json")
	writeSource(t, web, chatGPTConversation("New title", 1760009000, "a2",
		chatGPTNode("q1", "root", "user", "first question"),
		chatGPTNode("a1", "q1", "assistant", "finished answer"),
		chatGPTNode("q2", "root", "user", "edited question"),
		chatGPTNode("a2", "q2", "assistant", "new answer"),
	))
	sync := []string{"sync", "web", "--provider", "chatgpt", "--source", web}
	importExport := []string{"import", export, "--provider", "chatgpt"}

	for _, tc := range []struct {
		name  string
		steps [][]string
	}{
		{"export after the sync", [][]string{sync, importExport}},
		{"export before the sync", [][]string{importExport, sync}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useTemporaryHome(t)
			for _, step := range tc.steps {
				mustRunCLI(t, step...)
			}

			if out := mustRunCLI(t, "conversations"); !strings.Contains(out, "New title") || strings.Contains(out, "Old title") {
				t.Errorf("conversations = %q, want the new title", out)
			}
			current := mustRunCLI(t, "messages", "--conversation", "chatgpt:chat")
			for text, want := range map[string]bool{"edited question": true, "new answer": true, "first question": false, "finished answer": false, "removed answer": false} {
				if strings.Contains(current, text) != want {
					t.Errorf("current path has %q = %t, want %t:\n%s", text, !want, want, current)
				}
			}
			all := mustRunCLI(t, "messages", "--conversation", "chatgpt:chat", "--path", "all")
			for text, want := range map[string]bool{"finished answer": true, "removed answer": true, "partial": false} {
				if strings.Contains(all, text) != want {
					t.Errorf("all messages have %q = %t, want %t:\n%s", text, !want, want, all)
				}
			}
			if out := mustRunCLI(t, "search", "finished", "--path", "all"); !strings.Contains(out, "[finished] answer") {
				t.Errorf("search = %q, want the finished answer", out)
			}
		})
	}
}

func TestReconcileDoesNotAdviseGoingBackToAnOlderCopy(t *testing.T) {
	useTemporaryHome(t)
	dir := t.TempDir()
	question := chatGPTNode("q1", "root", "user", "first question")
	copyOf := func(name string, updated int, nodes ...string) string {
		path := filepath.Join(dir, name)
		writeSource(t, path, "["+chatGPTConversation("Chat", updated, "a1", append(nodes, question)...)+"]")
		return path
	}
	reconcile := func(path string) reconcileReport {
		t.Helper()
		var report reconcileReport
		if err := json.Unmarshal([]byte(mustRunCLI(t, "reconcile", path, "--provider", "chatgpt", "--json")), &report); err != nil {
			t.Fatalf("decode report: %v", err)
		}
		return report
	}
	mustRunCLI(t, "import", copyOf("archived.json", 1760005000, chatGPTNode("a1", "q1", "assistant", "finished answer")), "--provider", "chatgpt")

	older := copyOf("older.json", 1760000100, chatGPTNode("a1", "q1", "assistant", "partial"))
	if report := reconcile(older); report.OlderConversations != 1 || report.DivergentMessages != 0 || report.NextStep != "" {
		t.Errorf("older export: %+v, want one older conversation and nothing to do", report)
	}
	if out := mustRunCLI(t, "reconcile", older, "--provider", "chatgpt"); !strings.Contains(out, "newer copy of 1 conversations") {
		t.Errorf("text report = %q, want a line about the older copy", out)
	}

	more := copyOf("older-with-more.json", 1760000100, chatGPTNode("a1", "q1", "assistant", "partial"), chatGPTNode("a0", "q1", "assistant", "removed answer"))
	if report := reconcile(more); report.MissingMessages != 1 || report.NextStep == "" {
		t.Errorf("older export with a message the archive lacks: %+v, want advice to import it", report)
	}
	mustRunCLI(t, "import", more, "--provider", "chatgpt")
	if report := reconcile(more); report.MissingMessages != 0 || report.NextStep != "" {
		t.Errorf("after the import: %+v, want nothing to do", report)
	}

	newer := copyOf("newer.json", 1760009000, chatGPTNode("a1", "q1", "assistant", "rewritten answer"))
	if report := reconcile(newer); report.OlderConversations != 0 || report.DivergentMessages != 1 || report.NextStep == "" {
		t.Errorf("newer export: %+v, want one divergent message and advice to import it", report)
	}
}
