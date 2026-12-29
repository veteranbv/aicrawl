package app

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestClaudeZipShards(t *testing.T) {
	for _, tc := range []struct {
		name, end string
		want      int
	}{
		{"complete", "]", 2}, {"broken", ",", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useTemporaryHome(t)
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			for _, entry := range []struct{ name, data string }{
				{"a.json", `[{"uuid":"one","chat_messages":[]}` + tc.end},
				{"b.json", `[{"uuid":"two","chat_messages":[]}]`},
				{"metadata.json", `{"other":true}`},
			} {
				w, err := z.Create(entry.name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := w.Write([]byte(entry.data)); err != nil {
					t.Fatal(err)
				}
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "shards.fixture.zip")
			if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := runCLI(t, "import", path, "--provider", "claude")
			if (err != nil) != (tc.want == 0) {
				t.Errorf("import error %v", err)
			}
			got := mustRunCLI(t, "sql", "select count(*) as total from conversations")
			if got != "total\n"+strconv.Itoa(tc.want)+"\n" {
				t.Errorf("conversation count %q", got)
			}
			if tc.want == 0 && mustRunCLI(t, "sql", "select count(*) as total from imports where completed_at is not null") != "total\n0\n" {
				t.Error("broken import marked complete")
			}
		})
	}
}
