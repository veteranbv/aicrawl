package app

import (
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
