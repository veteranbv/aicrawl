package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

// transcriptLines gives the lines of a session with the messages one, two and three. The first line
// is the header, for a provider that has one.
var transcriptLines = map[string][]string{
	"claude-code": {
		`{"type":"user","sessionId":"s","uuid":"1","timestamp":"2026-01-01T00:00:01Z","message":{"role":"user","content":"one"}}`,
		`{"type":"assistant","sessionId":"s","uuid":"2","timestamp":"2026-01-01T00:00:02Z","message":{"role":"assistant","content":"two"}}`,
		`{"type":"user","sessionId":"s","uuid":"3","timestamp":"2026-01-01T00:00:03Z","message":{"role":"user","content":"three"}}`,
	},
	"codex": {
		`{"type":"session_meta","timestamp":"2026-01-01T00:00:00Z","payload":{"id":"s"}}`,
		`{"type":"response_item","timestamp":"2026-01-01T00:00:01Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"one"}]}}`,
		`{"type":"response_item","timestamp":"2026-01-01T00:00:02Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"two"}]}}`,
		`{"type":"response_item","timestamp":"2026-01-01T00:00:03Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"three"}]}}`,
	},
	"openclaw": {
		`{"type":"session","id":"s","timestamp":"2026-01-01T00:00:00Z"}`,
		`{"type":"message","id":"1","timestamp":"2026-01-01T00:00:01Z","message":{"role":"user","content":"one"}}`,
		`{"type":"message","id":"2","timestamp":"2026-01-01T00:00:02Z","message":{"role":"assistant","content":"two"}}`,
		`{"type":"message","id":"3","timestamp":"2026-01-01T00:00:03Z","message":{"role":"user","content":"three"}}`,
	},
	"hermes": {
		`{"role":"session_meta","session_id":"s","timestamp":"2026-01-01T00:00:00Z"}`,
		`{"role":"user","content":"one","timestamp":"2026-01-01T00:00:01Z"}`,
		`{"role":"assistant","content":"two","timestamp":"2026-01-01T00:00:02Z"}`,
		`{"role":"user","content":"three","timestamp":"2026-01-01T00:00:03Z"}`,
	},
}

func runImport(t *testing.T, args ...string) string {
	t.Helper()
	var stdout bytes.Buffer
	cli := New()
	cli.stdout = &stdout
	if err := cli.Run(context.Background(), args); err != nil {
		t.Fatalf("%q: %v", args, err)
	}
	return stdout.String()
}

func TestADamagedLineCostsOnlyThatLine(t *testing.T) {
	for provider, lines := range transcriptLines {
		last := len(lines) - 1
		for name, tc := range map[string]struct {
			lines []string
			want  []string
		}{
			"the last line is still being written": {
				slices.Concat(lines[:last], []string{lines[last][:40]}),
				[]string{"one", "two"},
			},
			"the session went on after a crash": {
				slices.Concat(lines[:last-1], []string{lines[last-1][:40], lines[last-1][:20] + lines[last], lines[last]}),
				[]string{"one", "three"},
			},
		} {
			t.Run(provider+"/"+name, func(t *testing.T) {
				useTemporaryHome(t)
				path := filepath.Join(t.TempDir(), "session.jsonl")
				check := func(damaged int, want []string) {
					t.Helper()
					warning := ""
					if damaged > 0 {
						warning = " with 1 warnings, see --json"
					}
					for _, dryRun := range [][]string{{"--dry-run"}, nil} {
						text := runImport(t, append([]string{"import", path, "--provider", provider}, dryRun...)...)
						if summary, _, _ := strings.Cut(text, "\n"); !strings.HasSuffix(summary, " source"+warning) {
							t.Errorf("summary = %q, want it to end with %q", summary, warning)
						}
						var report struct{ Warnings []string }
						if err := json.Unmarshal([]byte(runImport(t, append([]string{"import", path, "--provider", provider, "--json"}, dryRun...)...)), &report); err != nil {
							t.Fatalf("decode report: %v", err)
						}
						if damaged > 0 != (len(report.Warnings) == 1 && strings.HasPrefix(report.Warnings[0], fmt.Sprintf("skipped %d damaged lines in a", damaged))) {
							t.Errorf("warnings = %q, want %d damaged lines", report.Warnings, damaged)
						}
					}
					var messages []archive.MessageRow
					if err := json.Unmarshal([]byte(runImport(t, "messages", "--conversation", provider+":s", "--json")), &messages); err != nil {
						t.Fatalf("decode messages: %v", err)
					}
					var got []string
					for _, message := range messages {
						got = append(got, message.Text)
					}
					if !slices.Equal(got, want) {
						t.Errorf("messages = %q, want %q", got, want)
					}
				}
				writeSource(t, path, strings.Join(tc.lines, "\n"))
				check(len(tc.lines)-len(tc.want)-(len(lines)-3), tc.want)
				if len(tc.lines) == len(lines) {
					// The line is complete now. It has the ID of its place, so nothing is doubled.
					writeSource(t, path, strings.Join(lines, "\n"))
					check(0, []string{"one", "two", "three"})
				}
			})
		}
	}
}

func TestATranscriptWithoutMessagesOrHeaderFails(t *testing.T) {
	for provider, lines := range transcriptLines {
		type source struct {
			lines   []string
			damaged int // the first damaged line
		}
		cases := map[string]source{
			"nothing but damage": {[]string{lines[0][:20], lines[1][:20]}, 1},
		}
		if provider != "claude-code" { // it has no header, the session ID is on every line
			cases["nothing but the header"] = source{[]string{lines[0], lines[1][:20], lines[2][:20]}, 2}
			cases["damaged header"] = source{slices.Concat([]string{lines[0][:20]}, lines[1:]), 1}
			// The good header is the one of the session that a fork was made from.
			cases["damaged header of a fork"] = source{slices.Concat([]string{lines[0][:20]}, lines), 1}
		}
		for name, tc := range cases {
			t.Run(provider+"/"+name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "session.jsonl")
				writeSource(t, path, strings.Join(tc.lines, "\n"))
				_, err := streamImportSource(path, provider, func(conversation archive.Conversation, _ []string) error {
					t.Errorf("got the conversation %s", conversation.ID)
					return nil
				})
				if want := fmt.Sprintf("JSONL line %d: ", tc.damaged); err == nil || shouldSkipImportSourceError(err) || !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want %q", err, want)
				}
			})
		}
	}
}
