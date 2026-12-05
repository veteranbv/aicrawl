package localtext

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFirstStringSkipsEmptyAndNull(t *testing.T) {
	object := map[string]json.RawMessage{
		"id":              json.RawMessage(`null`),
		"conversation_id": json.RawMessage(`""`),
		"uuid":            json.RawMessage(`"web-1"`),
	}
	if got := FirstString(object, "id", "conversation_id", "uuid"); got != "web-1" {
		t.Fatalf("FirstString = %q, want web-1", got)
	}
}

func TestNoCopiedStringFieldHelpers(t *testing.T) {
	root := moduleRoot(t)
	forbidden := []struct {
		decl        string
		replacement string
	}{
		{decl: "func stringField(", replacement: "localtext.StringField"},
		{decl: "func firstStringField(", replacement: "localtext.FirstString"},
		{decl: "func stringFieldAny(", replacement: "localtext.FirstString"},
		{decl: "func redactID(", replacement: "localtext.RedactID"},
	}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(data)
		rel, _ := filepath.Rel(root, path)
		for _, item := range forbidden {
			if strings.Contains(text, item.decl) {
				t.Errorf("%s declares %s; use %s", rel, strings.TrimSuffix(item.decl, "("), item.replacement)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}
