package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestARoleNeedsNoScope(t *testing.T) {
	useTemporaryHome(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "chats.json")
	var nodes []string
	for _, role := range []string{"user", "assistant", "system", "developer", "tool"} {
		nodes = append(nodes, `"`+role+`":{"id":"`+role+`","message":{"id":"`+role+`","author":{"role":"`+role+`"},"content":{"parts":["synthetic apples"]}}}`)
	}
	writeSource(t, source, `[{"id":"one","title":"t","mapping":{`+strings.Join(nodes, ",")+`}}]`)
	if _, err := runCLI(t, "import", source, "--provider", "chatgpt"); err != nil {
		t.Fatalf("import: %v", err)
	}
	roles := func(args ...string) string {
		t.Helper()
		out, err := runCLI(t, append([]string{"search", "apples", "--path", "all"}, args...)...)
		if err != nil {
			t.Fatalf("search %q: %v", args, err)
		}
		found := []string{}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if fields := strings.Split(line, "\t"); len(fields) > 2 {
				found = append(found, fields[2])
			}
		}
		return strings.Join(found, " ")
	}
	for _, role := range []string{"user", "assistant", "system", "developer", "tool"} {
		if got := roles("--role", role); got != role {
			t.Errorf("--role %s finds %q", role, got)
		}
		out, err := runCLI(t, "export", "markdown", "--out", filepath.Join(dir, role), "--query", "apples", "--role", role)
		if files, _ := os.ReadDir(filepath.Join(dir, role)); err != nil || len(files) != 1 {
			t.Errorf("export with --role %s: %d files, %q, %v", role, len(files), out, err)
		}
	}
	for option, value := range map[string]string{"--role": "attachment", "--scope": "attachments"} {
		out, err := runCLI(t, "export", "markdown", "--out", filepath.Join(dir, value), "--query", "apples", option, value)
		if files, _ := os.ReadDir(filepath.Join(dir, value)); err != nil || len(files) != 0 {
			t.Errorf("export with %s %s: %d files, %q, %v, want none", option, value, len(files), out, err)
		}
	}
	for _, args := range [][]string{{}, {"--role", "all"}, {"--scope", "visible"}} {
		if got := roles(args...); got != "assistant user" && got != "user assistant" {
			t.Errorf("search %q finds %q, want only visible messages", args, got)
		}
	}
	if got := roles("--role", "tool", "--scope", "visible"); got != "" {
		t.Errorf("--role tool --scope visible finds %q, want nothing", got)
	}
}
