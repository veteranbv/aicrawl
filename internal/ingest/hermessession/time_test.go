package hermessession

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHermesTimes(t *testing.T) {
	local := time.Local
	time.Local = time.FixedZone("two hours ahead", 2*60*60)
	t.Cleanup(func() { time.Local = local })

	for value, want := range map[string]struct {
		date     string
		warnings int
	}{
		`"2025-03-10T09:30:00Z"`:       {"2025-03-10T09:30:00.000000000Z", 0},
		`"2025-03-10T09:30:00-05:00"`:  {"2025-03-10T14:30:00.000000000Z", 0},
		`"2025-03-10T09:30:00"`:        {"2025-03-10T07:30:00.000000000Z", 0},
		`"2025-03-10T09:30:00.250000"`: {"2025-03-10T07:30:00.250000000Z", 0},
		`1741599000.5`:                 {"2025-03-10T09:30:00.500000000Z", 0},
		`null`:                         {"", 0},
		`""`:                           {"", 0},
		`1741599000000`:                {"", 1}, // milliseconds
		`"March 10"`:                   {"", 1},
	} {
		for name, body := range map[string]string{
			"session.json":  `{"session_id":"s","session_start":` + value + `,"last_updated":` + value + `,"messages":[{"role":"user","content":"synthetic question"}]}`,
			"message.json":  `{"session_id":"s","messages":[{"role":"user","content":"synthetic question","timestamp":` + value + `}]}`,
			"message.jsonl": `{"role":"user","content":"synthetic question","timestamp":` + value + "}\n",
		} {
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatalf("write source: %v", err)
			}
			conversations, warnings := streamFixture(t, path)
			got := conversations[0].Messages[0].CreatedAt
			if name == "session.json" {
				got = conversations[0].CreatedAt
				if updated := conversations[0].UpdatedAt; updated != got {
					t.Errorf("last_updated %s is read as %q, session_start as %q", value, updated, got)
				}
			}
			if got != want.date || len(warnings) != want.warnings {
				t.Errorf("%s with %s: time %q, warnings %q; want %q and %d", name, value, got, warnings, want.date, want.warnings)
			}
		}
	}
}
