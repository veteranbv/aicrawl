package geminicli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

const header = `{"sessionId":"s","projectHash":"p","startTime":"2026-04-20T09:00:00Z","lastUpdated":"2026-04-20T09:00:00Z"}`

func parseLog(t *testing.T, lines ...string) (archive.Conversation, []string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session-2026-04-20T09-00-12345678.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatalf("write session: %v", err)
	}
	return parseFile(path)
}

// message returns a record with the ID as its text, unless a text is given.
func message(id string, text ...string) string {
	content := strings.Join(append([]string{id}, text...), " ")
	return fmt.Sprintf(`{"id":%q,"type":"user","timestamp":"2026-04-20T09:00:01Z","content":[{"text":%q}]}`, id, content)
}

func TestStreamFileParsesGeminiSessionLog(t *testing.T) {
	path := filepath.Join("..", "..", "..", "testdata", "redacted", "gemini-session.fixture.jsonl")
	var conversation archive.Conversation
	var warnings []string
	if _, err := StreamFile(path, func(c archive.Conversation, w []string) error {
		conversation, warnings = c, w
		return nil
	}); err != nil {
		t.Fatalf("StreamFile: %v", err)
	}
	var got []string
	for i, m := range conversation.Messages {
		if i > 0 && m.Ordinal <= conversation.Messages[i-1].Ordinal {
			t.Fatalf("ordinals are not increasing at %s", m.RawID)
		}
		if m.ID != "gemini:gemini-session-2:"+m.RawID || !m.IsPathKnown {
			t.Fatalf("message = %+v, want the session in its ID and a known path", m)
		}
		got = append(got, fmt.Sprintf("%s %s %t %s", m.RawID, m.Role, m.IsCurrentPath, strings.TrimPrefix(m.Text, "gemini jsonl fixture ")))
	}
	want := []string{
		"context-1 system true <session_context>\nredacted environment\n</session_context>",
		"user-1 user true first question",
		"gemini-1 assistant true first answer",
		"user-2 user false undone question",
		"gemini-2 assistant false undone answer",
		"summary-1 user true summary of the chat so far",
		"user-3 user true second question",
		"gemini-3 assistant true second answer",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("messages =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if conversation.ID != "gemini:gemini-session-2" || !strings.HasPrefix(conversation.CreatedAt, "2026-04-20T09:00:00") || !strings.HasPrefix(conversation.UpdatedAt, "2026-04-20T09:04:00") {
		t.Fatalf("conversation = %s, %s to %s", conversation.ID, conversation.CreatedAt, conversation.UpdatedAt)
	}
	if !slices.Equal(warnings, []string{"skipped 1 Gemini messages without visible text"}) {
		t.Fatalf("warnings = %q", warnings)
	}
	var raw struct {
		Summary  string            `json:"summary"`
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(conversation.RawPayload, &raw); err != nil || raw.Summary != "redacted summary" || len(raw.Messages) != 9 {
		t.Fatalf("raw payload has summary %q and %d messages, %v, want the whole session", raw.Summary, len(raw.Messages), err)
	}
	if !strings.Contains(string(raw.Messages[2]), "tool output") {
		t.Fatalf("raw payload lost the tool result: %s", raw.Messages[2])
	}
}

func TestSessionLogRecords(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		want  string // a trailing "-" marks a message the user went back past
	}{
		{"a repeated message is updated in place", []string{message("a"), message("b"), message("a", "new")}, "a new, b"},
		{"rewind takes out the target and what follows", []string{message("a"), message("b"), message("c"), `{"$rewindTo":"b"}`, message("d")}, "a, b-, c-, d"},
		{"rewind to an unknown message takes out everything", []string{message("a"), message("b"), `{"$rewindTo":"x"}`, message("c")}, "a-, b-, c"},
		{"rewind to a message that is gone takes out everything", []string{message("a"), message("b"), `{"$rewindTo":"b"}`, `{"$rewindTo":"b"}`, message("c")}, "a-, b-, c"},
		{"a message sent again after a rewind goes to the end", []string{message("a"), message("b"), `{"$rewindTo":"a"}`, message("c"), message("a", "again")}, "b-, c, a again"},
		{"a compressed message is kept", []string{message("a"), message("b"), message("c"), message("sum"), `{"$patch":{"removeIds":["a","b"],"orderIds":["sum","c"]}}`, message("d")}, "a, b, sum, c, d"},
		{"a message sent again after it was compressed goes to the end", []string{message("a"), message("b"), `{"$patch":{"removeIds":["a"]}}`, message("a", "again")}, "b, a again"},
		{"rewind leaves compressed messages before the target", []string{message("a"), message("b"), `{"$patch":{"removeIds":["a"]}}`, `{"$rewindTo":"b"}`}, "a, b-"},
		{"rewind takes out compressed messages after the target", []string{message("a"), message("b"), message("c"), `{"$patch":{"removeIds":["c"]}}`, `{"$rewindTo":"b"}`, message("d")}, "a, b-, c-, d"},
		{"patch changes content", []string{message("a"), message("b"), message("c"), `{"$patch":{"id":"a","content":"one","updates":[{"id":"b","content":[{"text":"two"}]},{"id":"c","toolCalls":[]},{"id":"x","content":"none"}]}}`}, "one, two, c"},
		{"unlisted messages come before the ordered ones", []string{message("a"), message("b"), message("c"), message("d"), `{"$patch":{"orderIds":["d","d","b","x"]}}`}, "a, c, d, b"},
		{"a checkpoint replaces the session", []string{message("a"), message("b"), message("c"), `{"$set":{"messages":[` + message("c") + `,` + message("d") + `,` + message("a", "new") + `]}}`, message("e")}, "c, b, d, a new, e"},
		{"a header can hold messages", []string{`{"sessionId":"s","messages":[` + message("a") + `,` + message("b") + `]}`, message("c")}, "a, b, c"},
		{"unknown records are ignored", []string{message("a"), `{"$new":{"x":1}}`, `null`, `[]`, `3`, ``, `   `, `{"$rewindTo":5}`, `{"$set":null}`, `{"$patch":null,"id":"b"}`}, "a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conversation, _, err := parseLog(t, append([]string{header}, tc.lines...)...)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			var got []string
			for _, m := range conversation.Messages {
				text := m.Text
				if !m.IsCurrentPath {
					text += "-"
				}
				got = append(got, text)
			}
			if strings.Join(got, ", ") != tc.want {
				t.Fatalf("messages = %s, want %s", strings.Join(got, ", "), tc.want)
			}
		})
	}
}

func TestSessionLogKeepsWhatADamagedFileStillHas(t *testing.T) {
	last := message("c")
	conversation, warnings, err := parseLog(t, header, message("a"), `{"id":"b","type"`, message("b"), last[:len(last)-9])
	if err != nil || len(conversation.Messages) != 2 {
		t.Fatalf("messages = %d, %v, want 2", len(conversation.Messages), err)
	}
	if !slices.Equal(warnings, []string{"skipped 2 damaged lines in a Gemini session"}) {
		t.Fatalf("warnings = %q", warnings)
	}
	if !strings.HasPrefix(conversation.UpdatedAt, "2026-04-20T09:00:01") {
		t.Fatalf("updated at %s, want the time of the last message", conversation.UpdatedAt)
	}
	if _, _, err := parseLog(t, header[:20], message("a")); err == nil || errors.Is(err, archive.ErrNoImportable) {
		t.Fatalf("session without a header: %v, want an error that is reported", err)
	}
	if _, _, err := parseLog(t, header); !errors.Is(err, archive.ErrNoImportable) {
		t.Fatalf("session without messages: %v, want %v", err, archive.ErrNoImportable)
	}
}

func TestGeminiTextLeavesOutThoughtsAndMarksGeneratedContext(t *testing.T) {
	cases := []struct{ content, role, text string }{
		{`"plain"`, "user", "plain"},
		{`[{"text":"one"},{"text":"secret","thought":true},"two"]`, "user", "one\n\ntwo"},
		{`{"text":"object"}`, "user", "object"},
		{`{"text":"secret","thought":true}`, "", ""},
		{`[{"functionResponse":{"response":{"output":"tool","content":"tool"}}}]`, "", ""},
		{`"<session_context>\nenvironment"`, "system", "<session_context>\nenvironment"},
		{`"<hook_context>note"`, "system", "<hook_context>note"},
		{`"about <session_context>"`, "user", "about <session_context>"},
	}
	for _, tc := range cases {
		m, ok := parseMessage(json.RawMessage(`{"id":"a","type":"user","content":`+tc.content+`}`), "s", 0)
		if ok != (tc.text != "") || m.Text != tc.text || m.Role != tc.role {
			t.Errorf("content %s = %q, %q, want %q, %q", tc.content, m.Role, m.Text, tc.role, tc.text)
		}
	}
}

func TestIsSessionFile(t *testing.T) {
	big := `{"sessionId":"s","projectHash":"p","messages":["` + strings.Repeat("x", 17<<20) + `"]}`
	cases := []struct {
		name, body string
		want       bool
	}{
		{"session-1.json", `{"sessionId":"s","messages":[]}`, true},
		{"other.json", `{"messages":[{"a":[1]}],"sessionId":"s"}`, true},
		{"session-big.json", big, true},
		{"big.json", big, true},
		{"agent.jsonl", header + "\n" + message("a"), true},
		{"SESSION-1.JSONL", header, true},
		{"session-cut.json", `{"sessionId":"s","mess`, true},
		{"session-damaged.jsonl", header[:20] + "\n" + message("a"), true},
		{"cut.json", `{"sessionId":"s","mess`, false},
		{"session-empty.jsonl", "", false},
		{"session-other.json", `{"settings":{"sessionId":"s","messages":[]}}`, false},
		{"session-other.jsonl", `{"sessionId":"s"}`, true},
		{"other.jsonl", `{"sessionId":"s","messages":[]}`, false},
		{"list.json", `[{"sessionId":"s","messages":[]}]`, false},
		{"numbers.json", `{"sessionId":5,"messages":[]}`, false},
		{"object.json", `{"sessionId":"s","messages":{}}`, false},
		{"log.jsonl", `{"event":"x"}`, false},
		{"session-1.json.unreadable-5", `{"sessionId":"s","messages":[]}`, false},
		{"session-1.txt", `{"sessionId":"s","messages":[]}`, false},
	}
	for _, tc := range cases {
		path := filepath.Join(t.TempDir(), tc.name)
		if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		if got := IsSessionFile(path); got != tc.want {
			t.Errorf("IsSessionFile(%s) = %t, want %t", tc.name, got, tc.want)
		}
	}
	missing := t.TempDir()
	if !IsSessionFile(filepath.Join(missing, "session-1.json")) || IsSessionFile(filepath.Join(missing, "settings.json")) {
		t.Error("an unreadable file must count as a session only if it has the name of one")
	}
}

func TestCheckNewerCopy(t *testing.T) {
	const old = `{"sessionId":"s","messages":[{"id":"a","type":"user","content":"a"},{"id":"b","type":"user","content":"b"}]}`
	all := []string{header, message("a", "new"), message("b"), message("c")}
	cases := []struct {
		name, old string
		log       []string
		want      bool
	}{
		{"complete copy", old, all, true},
		{"copy with undone messages", old, append(slices.Clone(all), `{"$rewindTo":"a"}`), true},
		{"copy without the last message", old, []string{header, message("a")}, false},
		{"copy without a header", old, all[1:], false},
		{"another session", strings.Replace(old, `"s"`, `"other"`, 1), all, false},
		{"damaged old file", old[:40], all, false},
		{"no copy", old, nil, false},
	}
	for _, tc := range cases {
		path := filepath.Join(t.TempDir(), "session-1.json")
		if err := os.WriteFile(path, []byte(tc.old), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		if tc.log != nil {
			if err := os.WriteFile(path+"l", []byte(strings.Join(tc.log, "\n")), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
		}
		if err := CheckNewerCopy(path); errors.Is(err, archive.ErrNoImportable) != tc.want || (err != nil) != tc.want {
			t.Errorf("%s: %v, want newer copy %t", tc.name, err, tc.want)
		}
		if err := CheckNewerCopy(path + "l"); err != nil {
			t.Errorf("%s: the copy itself: %v", tc.name, err)
		}
	}
}
