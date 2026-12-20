package archive

import (
	"path/filepath"
	"strings"
	"testing"
)

func FuzzMarkdownExportSanitization(f *testing.F) {
	f.Add("claude", "Normal Title", "raw-1", "claude:raw-1")
	f.Add("../escape", "Title", "raw-1", "id-1")
	f.Add("a/b\\c", "Title\n## Injected Heading", "raw-2", "id-2")
	f.Add(strings.Repeat("p", 100), strings.Repeat("a", 200), "raw-3", strings.Repeat("b", 200))
	f.Add("...", "...", "...", "...")
	f.Add("", "", "", "")
	f.Add("chatgpt", "# Heading #2\r\nNext line", "raw-4", "chatgpt:id\x00null")
	f.Add("claude-code", "a"+strings.Repeat("-", 90)+"b", "raw-5", "claude-code:"+strings.Repeat("x", 150))

	outDir := filepath.Join("tmp", "markdown-export")

	f.Fuzz(func(t *testing.T, provider, title, rawID, id string) {
		if len(provider)+len(title)+len(rawID)+len(id) > 16*1024 {
			return
		}
		row := ConversationRow{
			Provider: provider,
			Title:    title,
			RawID:    rawID,
			ID:       id,
		}
		name := markdownFilename(row)
		name2 := markdownFilename(row)
		if name != name2 {
			t.Fatalf("markdownFilename not deterministic: %q vs %q", name, name2)
		}
		if !strings.HasSuffix(name, ".md") {
			t.Fatalf("markdownFilename(%+v) = %q, missing .md suffix", row, name)
		}
		if len(name) <= len(".md") || len(name) > 255 {
			t.Fatalf("markdownFilename(%+v) = %q (len=%d), want 4..255 bytes", row, name, len(name))
		}
		if strings.ContainsAny(name, "/\\\x00") {
			t.Fatalf("markdownFilename(%+v) = %q contains path separator or NUL", row, name)
		}
		if name == "." || name == ".." || strings.HasPrefix(name, ".") {
			t.Fatalf("markdownFilename(%+v) = %q is dot-prefixed or traversal", row, name)
		}
		if filepath.Base(name) != name || filepath.Clean(name) != name {
			t.Fatalf("markdownFilename(%+v) = %q is not a clean single basename", row, name)
		}
		joined := filepath.Join(outDir, name)
		if filepath.Dir(joined) != filepath.Clean(outDir) {
			t.Fatalf("markdownFilename(%+v) = %q escaped output directory: %q", row, name, joined)
		}
		for i := 0; i < len(name); i++ {
			b := name[i]
			valid := ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z') || ('0' <= b && b <= '9') || b == '.' || b == '_' || b == '-'
			if !valid {
				t.Fatalf("markdownFilename(%+v) = %q contains unsafe byte %q at index %d", row, name, b, i)
			}
		}

		heading := escapeMarkdownHeading(title)
		if strings.ContainsAny(heading, "\r\n") {
			t.Fatalf("escapeMarkdownHeading(%q) = %q contains newline", title, heading)
		}
		for i := 0; i < len(heading); i++ {
			if heading[i] == '#' && (i == 0 || heading[i-1] != '\\') {
				t.Fatalf("escapeMarkdownHeading(%q) = %q contains unescaped # at index %d", title, heading, i)
			}
		}
	})
}
