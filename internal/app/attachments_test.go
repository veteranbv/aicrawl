package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

func TestMessagesAndMarkdownShowAttachments(t *testing.T) {
	useTemporaryHome(t)
	dir := t.TempDir()
	pasted := "Clause 7\n\n    indented\n````\n# not a heading"
	encoded, err := json.Marshal(pasted)
	if err != nil {
		t.Fatalf("encode text: %v", err)
	}
	var many []string
	for i := range 11 {
		many = append(many, fmt.Sprintf(`{"file_name":"n%d.txt","extracted_content":"part %d"}`, i, i))
	}
	source := filepath.Join(dir, "conversations.json")
	writeSource(t, source, `[{"uuid":"c","name":"t","chat_messages":[
		{"uuid":"paste","sender":"human","text":"","attachments":[{"file_name":"","extracted_content":`+string(encoded)+`}]},
		{"uuid":"file","parent_message_uuid":"paste","sender":"human","text":"look at this","files":[{"file_name":"a\n# b.png"}],"attachments":[{"file_name":"b.txt","text":"typed"}]},
		{"uuid":"many","parent_message_uuid":"file","sender":"human","text":"parts","attachments":[`+strings.Join(many, ",")+`]},
		{"uuid":"empty","parent_message_uuid":"many","sender":"assistant","text":""}]}]`)
	if _, err := runCLI(t, "import", source, "--provider", "claude"); err != nil {
		t.Fatalf("import: %v", err)
	}

	out, err := runCLI(t, "messages", "--conversation", "claude:c")
	if want := "[user] \n[attachment] " + pasted + "\n[user] look at this\n[attachment b.txt] typed\n[attachment a\n# b.png] \n[user] parts\n[attachment n0.txt] part 0\n"; err != nil || !strings.HasPrefix(out, want) {
		t.Errorf("messages = %q, %v, want it to start with %q", out, err, want)
	}
	if !strings.HasSuffix(out, "[attachment n9.txt] part 9\n[attachment n10.txt] part 10\n[assistant] \n") {
		t.Errorf("messages = %q, want the attachments in their order", out)
	}

	out, err = runCLI(t, "messages", "--conversation", "claude:c", "--json")
	var rows []archive.MessageRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 4 {
		t.Fatalf("decode %d messages: %v", len(rows), err)
	}
	if err != nil || len(rows[0].Attachments) != 1 || rows[0].Attachments[0] != (archive.AttachmentRow{ID: "claude:c:paste:attachments:0", Kind: "attachments", Text: pasted}) {
		t.Errorf("attachments = %+v, %v, want the pasted text", rows[0].Attachments, err)
	}
	if len(rows[3].Attachments) != 0 || strings.Count(out, `"attachments": [`) != 3 {
		t.Errorf("attachments of a message without any = %+v", rows[3].Attachments)
	}

	for name, args := range map[string][]string{"all": nil, "found": {"--query", "clause"}} {
		folder := filepath.Join(dir, name)
		if _, err := runCLI(t, append([]string{"export", "markdown", "--out", folder}, args...)...); err != nil {
			t.Fatalf("export: %v", err)
		}
		files, err := filepath.Glob(filepath.Join(folder, "*.md"))
		if err != nil || len(files) != 1 {
			t.Fatalf("exported %d files, %v, want 1", len(files), err)
		}
		data, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatalf("read export: %v", err)
		}
		for _, want := range []string{
			"c:paste -->\n\n### Attachment\n\n`````\n" + pasted + "\n`````\n\n## user",
			"look at this\n\n### Attachment b.txt\n\n```\ntyped\n```\n\n### Attachment a \\# b.png\n\n## user",
			"c:many -->\n\n_No text payload._\n\n",
		} {
			if !strings.Contains(string(data), want) {
				t.Errorf("export has no %q:\n%s", want, data)
			}
		}
		if strings.Count(string(data), "_No text payload._") != 1 {
			t.Errorf("a message with an attachment has no text payload:\n%s", data)
		}
	}
}
