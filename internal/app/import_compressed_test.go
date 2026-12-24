package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func compress(t *testing.T, text string) string {
	t.Helper()
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatalf("make encoder: %v", err)
	}
	return string(encoder.EncodeAll([]byte(text), nil))
}

func TestCompressedCodexSessionsAreImported(t *testing.T) {
	session := strings.Join(transcriptLines["codex"], "\n") + "\n"
	// This one takes its ID from the file name.
	unnamed := strings.Join(transcriptLines["codex"][1:], "\n") + "\n"
	useTemporaryHome(t)
	root := t.TempDir()
	plain, packed := filepath.Join(root, "2026", "rollout-1.jsonl"), filepath.Join(root, "2026", "rollout-1.jsonl.zst")
	run := func(want importDirectoryStats) {
		t.Helper()
		var stats importDirectoryStats
		if err := json.Unmarshal([]byte(runImport(t, "import", root, "--provider", "codex", "--json")), &stats); err != nil {
			t.Fatalf("decode report: %v", err)
		}
		if stats.Sources != want.Sources || stats.ImportedSources != want.ImportedSources || stats.Messages != want.Messages || len(stats.Warnings) > 0 {
			t.Errorf("report = %+v, want %+v", stats, want)
		}
		var counts struct {
			Counts struct{ Conversations, Messages int }
		}
		if err := json.Unmarshal([]byte(runImport(t, "doctor", "--json")), &counts); err != nil {
			t.Fatalf("decode counts: %v", err)
		}
		if counts.Counts.Conversations != 2 || counts.Counts.Messages != 6 {
			t.Errorf("archive has %+v, want 2 conversations with 3 messages each", counts.Counts)
		}
	}

	writeSource(t, plain, session)
	writeSource(t, filepath.Join(root, "2025", "rollout-0.jsonl.zst"), compress(t, unnamed))
	writeSource(t, filepath.Join(root, "2025", "notes.txt.zst"), compress(t, "not a session"))
	run(importDirectoryStats{Sources: 2, ImportedSources: 2, Messages: 6})
	if out := runImport(t, "conversations", "--json"); !strings.Contains(out, `"codex:rollout-0"`) {
		t.Errorf("conversations = %s, want codex:rollout-0", out)
	}

	// Codex writes the compressed file before it deletes the other one.
	writeSource(t, packed, compress(t, session))
	run(importDirectoryStats{Sources: 2, Messages: 6})
	if err := os.Remove(plain); err != nil {
		t.Fatalf("remove: %v", err)
	}
	run(importDirectoryStats{Sources: 2, ImportedSources: 1, Messages: 6})
}

func TestDamagedCompressedCodexSessionFails(t *testing.T) {
	session := strings.Join(transcriptLines["codex"], "\n") + "\n"
	packed := compress(t, session+strings.Repeat(session, 100))
	for name, body := range map[string]string{
		"cut off":        packed[:len(packed)-20],
		"not compressed": session,
		"empty":          "",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "rollout-1.jsonl.zst")
			writeSource(t, path, body)
			report, err := inspectImportFile(path, "codex")
			if err == nil {
				t.Fatalf("report = %+v, want an error", report)
			}
			if shouldSkipImportSourceError(err) != (name == "empty") {
				t.Errorf("error = %v, want only an empty file to be skipped", err)
			}
		})
	}
}
