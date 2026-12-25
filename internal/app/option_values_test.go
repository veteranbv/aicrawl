package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const twoChats = `[
	{"id":"one","title":"first","update_time":1767225600,"current_node":"m","mapping":{"m":{"id":"m","message":{"id":"m","author":{"role":"user"},"content":{"parts":["synthetic apples"]}}}}},
	{"id":"two","title":"second","update_time":1767225601,"current_node":"m","mapping":{"m":{"id":"m","message":{"id":"m","author":{"role":"user"},"content":{"parts":["synthetic pears"]}}}}}
]`

// importTwoChats gives the test an archive of its own with the conversations chatgpt:one and chatgpt:two.
func importTwoChats(t *testing.T) (dir string) {
	t.Helper()
	useTemporaryHome(t)
	dir = t.TempDir()
	source := filepath.Join(dir, "chats.json")
	writeSource(t, source, twoChats)
	if _, err := runCLI(t, "import", source, "--provider", "chatgpt"); err != nil {
		t.Fatalf("import: %v", err)
	}
	return dir
}

func TestAnOptionWithoutAValueIsAnError(t *testing.T) {
	dir := importTwoChats(t)
	out := filepath.Join(dir, "exported")
	for _, blank := range []string{"", " ", "\t\n"} {
		for _, args := range [][]string{
			{"export", "markdown", "--out", out, "--query"},
			{"export", "markdown", "--out", out, "--conversation"},
			{"export", "markdown", "--out", out, "--since"},
			{"conversations", "--provider"},
			{"search", "synthetic", "--role"},
			{"sync", "web", "--provider", "chatgpt", "--dry-run", "--source"},
			{"status", "--config"},
			{"status", "--format"},
		} {
			option := args[len(args)-1]
			for name, args := range map[string][]string{
				"as the next argument": append(args[:len(args):len(args)], blank),
				"after an equals sign": append(args[:len(args)-1:len(args)-1], option+"="+blank),
				"as the last argument": args,
			} {
				_, err := runCLI(t, args...)
				if err == nil || ExitCode(err) != 2 || !strings.Contains(err.Error(), option+" requires a value") {
					t.Errorf("%q, value %q %s: exit code %d, error %v", args, blank, name, ExitCode(err), err)
				}
			}
		}
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("an export without a value wrote files: %v", err)
	}
}

func TestAnOptionTakesItsValueInBothForms(t *testing.T) {
	importTwoChats(t)
	for _, args := range [][]string{
		{"search", "--limit", "1", "synthetic"},
		{"search", "--limit=1", "synthetic"},
		{"--format=text", "search", "--limit=1", "synthetic"},
	} {
		if out, err := runCLI(t, args...); err != nil || strings.Count(out, "\n") != 1 {
			t.Errorf("%q: %q, %v, want one hit", args, out, err)
		}
	}
}

func TestAMissingConfigFileIsNotTheDefaultOne(t *testing.T) {
	dir := importTwoChats(t)
	source, missing := filepath.Join(dir, "chats.json"), filepath.Join(dir, "missing.toml")
	out, other := filepath.Join(dir, "exported"), filepath.Join(dir, "other.json")
	writeSource(t, other, strings.ReplaceAll(twoChats, `"id":"one"`, `"id":"three"`))
	commands := [][]string{
		{"import", other, "--provider", "chatgpt"},
		{"reconcile", source, "--provider", "chatgpt"},
		{"sync", "web", "--provider", "chatgpt", "--source", other},
		{"sync", "web", "--provider", "chatgpt", "--dry-run"},
		{"schedule", "launchd", "--provider", "codex", "--import-path", dir, "--out", filepath.Join(dir, "agent.plist")},
		{"conversations"},
		{"messages", "--conversation", "chatgpt:one"},
		{"search", "synthetic"},
		{"sql", "select 1"},
		{"export", "markdown", "--out", out},
		{"crawlbar", "manifest", "--out", filepath.Join(dir, "manifest.json")},
	}
	refused := func(args ...string) {
		t.Helper()
		if output, err := runCLI(t, args...); err == nil || !strings.Contains(err.Error(), missing) || !strings.Contains(err.Error(), "aicrawl init") || output != "" {
			t.Errorf("%q: output %q, error %v, want one that names the config file", args, output, err)
		}
	}
	for _, args := range commands {
		refused(append([]string{"--config", missing}, args...)...)
	}
	t.Setenv(configEnv, missing)
	for _, args := range commands {
		refused(args...)
	}
	for _, args := range [][]string{{"status"}, {"doctor"}, {"metadata"}, {"import", source, "--provider", "chatgpt", "--dry-run"}} {
		if _, err := runCLI(t, args...); err != nil {
			t.Errorf("%q works before init: %v", args, err)
		}
	}
	for _, path := range []string{missing, out, filepath.Join(dir, "agent.plist"), filepath.Join(dir, "manifest.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("a refused command wrote %s: %v", filepath.Base(path), err)
		}
	}
	if _, err := runCLI(t, "init"); err != nil {
		t.Fatalf("init: %v", err)
	}
	if got := archivedConversations(t); got != 2 {
		t.Fatalf("the default archive has %d conversations, want 2", got)
	}
}

func TestAnUnknownConversationIsAnError(t *testing.T) {
	dir := importTwoChats(t)
	out := filepath.Join(dir, "exported")
	for _, args := range [][]string{
		{"messages", "--conversation"},
		{"messages", "--around", "m", "--conversation"},
		{"export", "markdown", "--out", out, "--conversation"},
		{"export", "markdown", "--out", out, "--query", "synthetic", "--conversation"},
	} {
		if output, err := runCLI(t, append(args, "chatgpt:on")...); err == nil || !strings.Contains(err.Error(), `"chatgpt:on" is not in the archive`) || output != "" {
			t.Errorf("%q: output %q, error %v", args, output, err)
		}
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("an export of nothing made its folder: %v", err)
	}
	for _, args := range [][]string{
		{"messages", "--conversation"},
		{"export", "markdown", "--out", out, "--conversation"},
		{"export", "markdown", "--out", out, "--query", "pears", "--conversation"},
	} {
		if output, err := runCLI(t, append(args, "chatgpt:one")...); err != nil || output == "" {
			t.Errorf("%q: output %q, error %v", args, output, err)
		}
	}
}

func TestAnEmptyListIsNotNullInJSON(t *testing.T) {
	importTwoChats(t)
	for _, tc := range []struct {
		field string
		args  []string
	}{
		{"", []string{"conversations", "--provider", "codex"}},
		{"", []string{"search", "nothing"}},
		{"", []string{"search", "nothing", "--group", "conversations"}},
		{"rows", []string{"sql", "select 1 where false"}},
		{"results", []string{"schedule", "launchd", "--local-defaults"}},
	} {
		out, err := runCLI(t, append(tc.args, "--json")...)
		if err != nil {
			t.Fatalf("%q: %v", tc.args, err)
		}
		list := json.RawMessage(out)
		if tc.field != "" {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(list, &fields); err != nil {
				t.Fatalf("%q: %v", tc.args, err)
			}
			list = fields[tc.field]
		}
		if got := strings.TrimSpace(string(list)); got != "[]" {
			t.Errorf("%q: %s %s, want []", tc.args, tc.field, got)
		}
	}
	if out, err := runCLI(t, "sql", "select title from conversations order by id"); err != nil || out != "title\nfirst\nsecond\n" {
		t.Errorf("sql with rows: %q, %v", out, err)
	}
}

func TestReconcileReadsAPathInTheHomeFolder(t *testing.T) {
	importTwoChats(t)
	writeSource(t, filepath.Join(os.Getenv("HOME"), "chats.json"), twoChats)
	out, err := runCLI(t, "reconcile", "~/chats.json", "--provider", "chatgpt")
	if err != nil || !strings.Contains(out, "2/2 conversations archived") {
		t.Fatalf("reconcile: %q, %v", out, err)
	}
}
