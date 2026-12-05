package archive

import (
	"strings"
	"testing"
)

func TestMarkdownFilenameStaysWithinFilesystemLimit(t *testing.T) {
	name := markdownFilename(ConversationRow{
		Provider: "claude-code",
		Title:    strings.Repeat("a", 200),
		ID:       strings.Repeat("b", 200),
	})
	if len(name) > 255 || !strings.HasSuffix(name, ".md") {
		t.Fatalf("filename length = %d, name = %q, want at most 255 bytes", len(name), name)
	}
}
