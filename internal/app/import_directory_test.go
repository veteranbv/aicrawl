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
)

func useTemporaryHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
}

func syntheticSession(id string) string {
	return fmt.Sprintf(`{"type":"user","sessionId":%[1]q,"uuid":"%[1]s-1","timestamp":"2026-01-01T00:00:00Z","message":{"role":"user","content":"synthetic question"}}
{"type":"assistant","sessionId":%[1]q,"uuid":"%[1]s-2","timestamp":"2026-01-01T00:00:01Z","message":{"role":"assistant","content":"synthetic answer"}}
`, id)
}

func writeSource(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("make source folder: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}
}

func makeUnreadable(t *testing.T, path string, restore os.FileMode) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, restore) })
}

func TestDirectoryImportContinuesPastABadSource(t *testing.T) {
	good := syntheticSession("private-name")
	cases := []struct {
		name  string
		spoil func(t *testing.T, root string)
	}{
		{"last line cut off", func(t *testing.T, root string) {
			writeSource(t, filepath.Join(root, "b", "private-name.jsonl"), good[:len(good)-20])
		}},
		{"broken line in the middle", func(t *testing.T, root string) {
			writeSource(t, filepath.Join(root, "b", "private-name.jsonl"), strings.Replace(good, "\n", "\n{broken\n", 1))
		}},
		{"unreadable file", func(t *testing.T, root string) {
			path := filepath.Join(root, "b", "private-name.jsonl")
			writeSource(t, path, good)
			makeUnreadable(t, path, 0o600)
		}},
		{"unreadable folder", func(t *testing.T, root string) {
			path := filepath.Join(root, "b", "private-name")
			writeSource(t, filepath.Join(path, "session.jsonl"), good)
			makeUnreadable(t, path, 0o700)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useTemporaryHome(t)
			root := t.TempDir()
			for _, id := range []string{"a", "c", "d", "e"} {
				writeSource(t, filepath.Join(root, id, "session.jsonl"), syntheticSession(id))
			}
			tc.spoil(t, root)

			run := func(args ...string) (importDirectoryStats, string) {
				t.Helper()
				var stdout bytes.Buffer
				cli := New()
				cli.stdout = &stdout
				err := cli.Run(context.Background(), append([]string{"import", root, "--provider", "claude-code", "--json"}, args...))
				if err == nil || !strings.Contains(err.Error(), "1 of 5 sources") || !strings.Contains(err.Error(), "source 2 of 5: ") {
					t.Fatalf("error = %v, want it to report source 2 of 5", err)
				}
				if ExitCode(err) != 1 {
					t.Fatalf("exit code = %d, want 1", ExitCode(err))
				}
				for _, output := range []string{err.Error(), stdout.String()} {
					if strings.Contains(output, root) || strings.Contains(output, "private-name") {
						t.Fatalf("output names the source: %s", output)
					}
				}
				var stats importDirectoryStats
				if err := json.Unmarshal(stdout.Bytes(), &stats); err != nil {
					t.Fatalf("decode report: %v", err)
				}
				if stats.Sources != 5 || stats.FailedSources != 1 || stats.Conversations != 4 || stats.SkippedSources != 0 {
					t.Fatalf("report = %+v, want 4 conversations and 1 failed source of 5", stats)
				}
				if len(stats.Warnings) != 1 || !strings.Contains(stats.Warnings[0], "source 2 of 5: ") {
					t.Fatalf("warnings = %q, want the reason for source 2", stats.Warnings)
				}
				return stats, stdout.String()
			}
			run("--dry-run")
			if stats, _ := run(); stats.ImportedSources != 4 || stats.AlreadyImportedSources != 0 {
				t.Fatalf("first run = %+v, want 4 imported", stats)
			}
			if stats, _ := run(); stats.ImportedSources != 0 || stats.AlreadyImportedSources != 4 {
				t.Fatalf("second run = %+v, want 4 already imported", stats)
			}
		})
	}
}

func TestDirectoryImportReportsAnUnreadableFolderAsText(t *testing.T) {
	useTemporaryHome(t)
	root := filepath.Join(t.TempDir(), "private-name")
	writeSource(t, filepath.Join(root, "session.jsonl"), syntheticSession("a"))
	makeUnreadable(t, root, 0o700)
	for _, args := range [][]string{{"--dry-run"}, nil} {
		var stdout bytes.Buffer
		cli := New()
		cli.stdout = &stdout
		err := cli.Run(context.Background(), append([]string{"import", root, "--provider", "claude-code"}, args...))
		if err == nil || err.Error() != "1 of 1 sources could not be imported\nsource 1 of 1: open source: permission denied" {
			t.Fatalf("args %v: error = %v, want the failed source", args, err)
		}
		if !strings.Contains(stdout.String(), " 0 conversations") {
			t.Fatalf("args %v: output = %q, want the summary", args, stdout.String())
		}
	}
}

func TestDirectoryImportAlwaysReportsFailures(t *testing.T) {
	useTemporaryHome(t)
	root := t.TempDir()
	for i := 0; i <= maxReportWarnings; i++ {
		writeSource(t, filepath.Join(root, fmt.Sprintf("empty-%03d.jsonl", i)), "{}\n")
	}
	writeSource(t, filepath.Join(root, "last.jsonl"), "{broken\n")
	for _, args := range [][]string{{"--dry-run"}, nil} {
		var stdout bytes.Buffer
		cli := New()
		cli.stdout = &stdout
		if err := cli.Run(context.Background(), append([]string{"import", root, "--provider", "claude-code", "--json"}, args...)); err == nil {
			t.Fatal("import with a broken source reported success")
		}
		var stats importDirectoryStats
		if err := json.Unmarshal(stdout.Bytes(), &stats); err != nil {
			t.Fatalf("decode report: %v", err)
		}
		if stats.SkippedSources != maxReportWarnings+1 || len(stats.Warnings) == 0 || !strings.Contains(stats.Warnings[0], "source 102 of 102: ") {
			t.Fatalf("args %v: skipped %d, first warnings %q, want the failure first", args, stats.SkippedSources, stats.Warnings[:1])
		}
	}
}

func TestDirectoryImportStopsWhenTheArchiveFails(t *testing.T) {
	useTemporaryHome(t)
	root := t.TempDir()
	for _, id := range []string{"a", "b"} {
		writeSource(t, filepath.Join(root, id, "session.jsonl"), syntheticSession(id))
	}
	cli := New()
	cli.stdout = &bytes.Buffer{}
	if err := cli.Run(context.Background(), []string{"init", "--json"}); err != nil {
		t.Fatalf("init: %v", err)
	}
	rt, err := resolveRuntime("", false)
	if err != nil {
		t.Fatalf("resolve runtime: %v", err)
	}
	db, err := sql.Open("sqlite", rt.DBPath)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`drop table message_versions`); err != nil {
		t.Fatalf("damage archive: %v", err)
	}
	var stdout bytes.Buffer
	cli.stdout = &stdout
	err = cli.Run(context.Background(), []string{"import", root, "--provider", "claude-code", "--json"})
	if err == nil || !strings.HasPrefix(err.Error(), "import source 1 of 2: ") || stdout.Len() != 0 {
		t.Fatalf("error = %v, output %q, want the run to stop at source 1", err, stdout.String())
	}
}

func TestDirectoryImportReadsGeminiSessions(t *testing.T) {
	useTemporaryHome(t)
	root := t.TempDir()
	chats := filepath.Join(root, "tmp", "project", "chats")
	message := func(id, text string) string {
		return fmt.Sprintf(`{"id":%q,"type":"user","timestamp":"2026-01-01T00:00:01Z","content":%q}`, id, text)
	}
	header := func(id string) string {
		return fmt.Sprintf(`{"sessionId":%q,"projectHash":"p","startTime":"2026-01-01T00:00:00Z"}`, id)
	}
	old := message("m1", "old text")
	writeSource(t, filepath.Join(chats, "session-1.json"), `{"sessionId":"resumed","messages":[`+old+`,`+message("m0", "uncopied text")+`]}`)
	resumed := filepath.Join(chats, "session-1.jsonl")
	writeSource(t, resumed, strings.Join([]string{header("resumed"), message("m1", "new text"), message("m2", "undone text"), `{"$rewindTo":"m2"}`}, "\n"))
	writeSource(t, filepath.Join(chats, "resumed", "AGENT.JSONL"), header("agent")+"\n"+message("m1", "subagent text"))
	writeSource(t, filepath.Join(chats, "session-2.jsonl"), header("damaged")[:30]+"\n"+old)
	writeSource(t, filepath.Join(chats, "session-3.jsonl"), `{"sessionId":"empty"}`)
	writeSource(t, filepath.Join(root, "settings.json"), `{"theme":"dark"}`)
	writeSource(t, filepath.Join(root, "events.jsonl"), `{"event":"x"}`)

	run := func(args ...string) ([]byte, error) {
		var stdout bytes.Buffer
		cli := New()
		cli.stdout = &stdout
		err := cli.Run(context.Background(), args)
		return stdout.Bytes(), err
	}
	importAll := func(want importDirectoryStats) {
		t.Helper()
		output, err := run("import", root, "--provider", "gemini", "--json")
		if err == nil || !strings.Contains(err.Error(), "1 of 5 sources") || strings.Contains(err.Error(), "session-") {
			t.Fatalf("error = %v, want it to report the damaged session without its name", err)
		}
		var got importDirectoryStats
		if err := json.Unmarshal(output, &got); err != nil {
			t.Fatalf("decode report: %v", err)
		}
		if got.Sources != 5 || got.FailedSources != 1 || got.SkippedSources != 1 || got.ImportedSources != want.ImportedSources || got.AlreadyImportedSources != want.AlreadyImportedSources {
			t.Fatalf("report = %+v, want %+v", got, want)
		}
	}
	texts := func(id, path string) string {
		t.Helper()
		output, err := run("messages", "--conversation", "gemini:"+id, "--path", path, "--json")
		if err != nil {
			t.Fatalf("messages: %v", err)
		}
		var found []string
		for _, text := range []string{"old text", "uncopied text", "new text", "undone text", "subagent text", "later text"} {
			if strings.Contains(string(output), text) {
				found = append(found, text)
			}
		}
		return strings.Join(found, ", ")
	}

	importAll(importDirectoryStats{ImportedSources: 3})
	for _, want := range []struct{ id, path, texts string }{
		{"resumed", "current", "uncopied text, new text"},
		{"resumed", "all", "uncopied text, new text, undone text"},
		{"agent", "current", "subagent text"},
	} {
		if got := texts(want.id, want.path); got != want.texts {
			t.Fatalf("%s messages of %s = %q, want %q", want.path, want.id, got, want.texts)
		}
	}

	file, err := os.OpenFile(resumed, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open session: %v", err)
	}
	if _, err := file.WriteString("\n" + message("m3", "later text") + "\n"); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	importAll(importDirectoryStats{ImportedSources: 1, AlreadyImportedSources: 2})
	if got := texts("resumed", "current"); got != "uncopied text, new text, later text" {
		t.Fatalf("messages after the session went on = %q", got)
	}
}

func TestDirectoryImportDoesNotGoBackToAnOldGeminiCopy(t *testing.T) {
	useTemporaryHome(t)
	root := t.TempDir()
	const header = `{"sessionId":"s","projectHash":"p","startTime":"2026-01-01T00:00:00Z"}`
	message := func(id, text string) string {
		return fmt.Sprintf(`{"id":%q,"type":"user","timestamp":"2026-01-01T00:00:01Z","content":%q}`, id, text)
	}
	run := func(args ...string) string {
		t.Helper()
		var stdout bytes.Buffer
		cli := New()
		cli.stdout = &stdout
		if err := cli.Run(context.Background(), args); err != nil {
			t.Fatalf("%s: %v", args[0], err)
		}
		return stdout.String()
	}
	writeSource(t, filepath.Join(root, "session-1.json"), `{"sessionId":"s","messages":[`+message("m1", "old text")+`]}`)
	log := filepath.Join(root, "session-1.jsonl")
	writeSource(t, log, header+"\n"+message("m1", "new text"))

	run("import", log, "--provider", "gemini")
	for range 2 {
		output := run("import", root, "--provider", "gemini", "--json")
		if !strings.Contains(output, `"skipped_sources": 1`) || !strings.Contains(output, "newer .jsonl copy") {
			t.Fatalf("report does not say that the old copy was skipped: %s", output)
		}
		if got := run("messages", "--conversation", "gemini:s", "--path", "all"); !strings.Contains(got, "new text") || strings.Contains(got, "old text") {
			t.Fatalf("messages = %q, want the newer text", got)
		}
	}
}
