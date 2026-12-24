package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

const claudeCodeSession = "claude-code:cc-session-fixture"

// openTestArchive opens the archive of the temporary home. That upgrades it.
func openTestArchive(t *testing.T) *archive.Archive {
	t.Helper()
	rt, err := resolveRuntime("", false)
	if err != nil {
		t.Fatalf("resolve runtime: %v", err)
	}
	ar, err := archive.Open(context.Background(), rt.DBPath)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	t.Cleanup(func() { _ = ar.Close() })
	return ar
}

// importOldWay stores a source with the mistake that change makes, and gives the archive schema version 4.
func importOldWay(t *testing.T, path, provider string, change func(*archive.Conversation)) {
	t.Helper()
	ar := openTestArchive(t)
	defer ar.Close()
	identity, err := importSourceIdentity(provider)
	if err != nil {
		t.Fatalf("identify source: %v", err)
	}
	if _, err := ar.ImportStream(context.Background(), path, identity.Provider, identity.SourceKind, func(emit archive.ConversationEmitter) error {
		_, err := streamImportSource(path, provider, func(conversation archive.Conversation, warnings []string) error {
			change(&conversation)
			return emit(conversation, warnings)
		})
		return err
	}); err != nil {
		t.Fatalf("import the old way: %v", err)
	}
	if _, err := ar.DB().Exec(`pragma user_version = 4`); err != nil {
		t.Fatalf("go back to schema version 4: %v", err)
	}
}

// archivedRows returns everything that comes from the sources. It leaves out import ids and local times.
func archivedRows(t *testing.T) []string {
	t.Helper()
	ar := openTestArchive(t)
	defer ar.Close()
	var out []string
	for _, query := range []string{
		`select 'conversation', id, raw_id, title, created_at, updated_at, message_count from conversations`,
		`select 'payload', id, raw_payload from conversations`,
		`select 'message', id, conversation_id, raw_id, parent_id, role, sender, created_at, updated_at, ordinal, is_current_path, is_path_known, text, raw_payload from messages`,
		`select 'edge', conversation_id, parent_message_id, child_message_id, raw_parent_id, raw_child_id, edge_kind from message_edges`,
		`select 'version', message_id, content_hash, text, raw_payload from message_versions`,
		`select 'attachment', id, message_id, text from attachments`,
		`select 'search', message_id, conversation_id, provider, role, body from messages_fts`,
		`select 'broken link', "table", parent from pragma_foreign_key_check`,
	} {
		rows, err := ar.DB().Query(query)
		if err != nil {
			t.Fatalf("read archive: %v", err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatalf("read columns: %v", err)
		}
		for rows.Next() {
			values, fields := make([]any, len(columns)), make([]any, len(columns))
			for i := range values {
				fields[i] = &values[i]
			}
			if err := rows.Scan(fields...); err != nil {
				t.Fatalf("read row: %v", err)
			}
			out = append(out, fmt.Sprintf("%q", values))
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("read rows: %v", err)
		}
	}
	slices.Sort(out)
	return out
}

func assertSameRows(t *testing.T, got, want []string) {
	t.Helper()
	for _, row := range got {
		if !slices.Contains(want, row) {
			t.Errorf("only in the upgraded archive: %s", row)
		}
	}
	for _, row := range want {
		if !slices.Contains(got, row) {
			t.Errorf("missing in the upgraded archive: %s", row)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the upgraded archive has %d rows, want %d", len(got), len(want))
	}
}

func TestUpgradeToV5RepairsTheArchive(t *testing.T) {
	fixture := func(name string) string { return filepath.Join("..", "..", "testdata", "redacted", name) }
	none := func(*archive.Conversation) {}
	oldClaude := func(conversation *archive.Conversation) {
		conversation.Edges = nil
		for i := range conversation.Messages {
			message := &conversation.Messages[i]
			message.Text += " " + message.Text + " tool output"
			message.ParentID, message.IsCurrentPath, message.IsPathKnown = "", true, true
		}
	}
	oldSubagent := func(conversation *archive.Conversation) {
		subagent := conversation.ID
		conversation.ID, conversation.RawID = claudeCodeSession, strings.TrimPrefix(claudeCodeSession, "claude-code:")
		conversation.Title = "Claude Code session " + conversation.RawID
		for i := range conversation.Messages {
			message := &conversation.Messages[i]
			message.ConversationID = claudeCodeSession
			message.ID = strings.Replace(message.ID, subagent, claudeCodeSession, 1)
			message.ParentID = strings.Replace(message.ParentID, subagent, claudeCodeSession, 1)
		}
	}
	toolOutput := filepath.Join(t.TempDir(), "openclaw.jsonl")
	writeSource(t, toolOutput, `{"type":"session","id":"tools","timestamp":"2025-10-09T08:53:20Z"}
{"type":"message","id":"m1","message":{"role":"user","content":"question phrase"}}
{"type":"message","id":"m2","message":{"role":"toolResult","content":[{"type":"text","text":"file contents phrase"}]}}
{"type":"message","id":"m3","message":{"role":"custom","content":"other phrase"}}
`)
	cursorStore := filepath.Join(t.TempDir(), "agent", "store.db")
	writeCursorStoreFixture(t, cursorStore)
	withoutDates := func(conversation *archive.Conversation) {
		conversation.CreatedAt, conversation.UpdatedAt = "", ""
		for i := range conversation.Messages {
			conversation.Messages[i].CreatedAt = ""
		}
	}

	type source struct {
		path   string
		change func(*archive.Conversation)
	}
	for name, tc := range map[string]struct {
		provider string
		sources  []source
		// later names the rows that are right only after the files are read again.
		later []string
	}{
		"claude export":                          {"claude", []source{{fixture("claude-export-blocks.fixture.json"), oldClaude}}, nil},
		"claude export without blocks and links": {"claude", []source{{fixture("claude-export.fixture.json"), oldClaude}}, nil},
		"openclaw tool output": {"openclaw", []source{{toolOutput, func(conversation *archive.Conversation) {
			conversation.Messages[1].Role = "unknown"
		}}}, nil},
		"claude code session, then its subagent": {"claude-code", []source{{fixture("claude-code-session.fixture.jsonl"), none}, {fixture("claude-code-subagent.fixture.jsonl"), oldSubagent}}, []string{"payload"}},
		"claude code subagent, then its session": {"claude-code", []source{{fixture("claude-code-subagent.fixture.jsonl"), oldSubagent}, {fixture("claude-code-session.fixture.jsonl"), none}}, []string{"payload"}},
		"claude code subagent alone":             {"claude-code", []source{{fixture("claude-code-subagent.fixture.jsonl"), oldSubagent}}, []string{"payload"}},
		"cursor dates":                           {"cursor", []source{{cursorStore, withoutDates}}, []string{"conversation", "message"}},
		"hermes dates":                           {"hermes", []source{{fixture("hermes-session.fixture.json"), withoutDates}}, []string{"conversation", "message"}},
	} {
		t.Run(name, func(t *testing.T) {
			useTemporaryHome(t)
			for _, source := range tc.sources {
				mustRunCLI(t, "import", source.path, "--provider", tc.provider)
			}
			want := archivedRows(t)

			useTemporaryHome(t)
			for _, source := range tc.sources {
				importOldWay(t, source.path, tc.provider, source.change)
			}
			assertSameRows(t, without(archivedRows(t), tc.later), without(want, tc.later))
			if at, err := openTestArchive(t).LastImportAt(context.Background()); err != nil || at == "" {
				t.Errorf("last import = %q, %v, want its time", at, err)
			}
			if tc.later == nil {
				return
			}
			for _, source := range tc.sources {
				mustRunCLI(t, "import", source.path, "--provider", tc.provider)
			}
			assertSameRows(t, archivedRows(t), want)
			for _, source := range tc.sources {
				if out := mustRunCLI(t, "import", source.path, "--provider", tc.provider, "--json"); !strings.Contains(out, `"already_imported": true`) {
					t.Errorf("import = %s, want nothing read a third time", out)
				}
			}
		})
	}
}

func without(rows, kinds []string) []string {
	return slices.DeleteFunc(slices.Clone(rows), func(row string) bool {
		return slices.ContainsFunc(kinds, func(kind string) bool { return strings.HasPrefix(row, fmt.Sprintf("[%q ", kind)) })
	})
}

// The fork wrote its lines over those of the session, and its update time is the later one.
func TestUpgradeToV5RestoresASessionThatItsForkReplaced(t *testing.T) {
	useTemporaryHome(t)
	root := t.TempDir()
	session := copyCodexFixture(t, codexSession, filepath.Join(root, "1.jsonl"))
	fork := copyCodexFixture(t, codexFork, filepath.Join(root, "2.jsonl"))
	other := filepath.Join(t.TempDir(), "other.jsonl")
	writeSource(t, other, `{"timestamp":"2025-10-10T08:00:00Z","type":"session_meta","payload":{"id":"other","timestamp":"2025-10-10T08:00:00Z"}}
{"timestamp":"2025-10-10T08:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"other phrase"}]}}
`)
	mustRunCLI(t, "import", session, "--provider", "codex")
	mustRunCLI(t, "import", other, "--provider", "codex")
	importOldWay(t, fork, "codex", func(conversation *archive.Conversation) {
		id := conversation.ID
		conversation.ID, conversation.RawID = "codex:codex-session-1", "codex-session-1"
		for i := range conversation.Messages {
			message := &conversation.Messages[i]
			message.ConversationID, message.ID = conversation.ID, strings.Replace(message.ID, id, conversation.ID, 1)
		}
	})
	updated := func(id string) (at string) {
		t.Helper()
		if err := openTestArchive(t).DB().QueryRow(`select coalesce(updated_at, '') from conversations where id = ?`, id).Scan(&at); err != nil {
			t.Fatalf("read update time: %v", err)
		}
		return at
	}
	if got := updated("codex:codex-session-1"); got != "" {
		t.Errorf("update time of the damaged session = %q, want none, because it can be the one of the fork", got)
	}
	if got := updated("codex:other"); got != "2025-10-10T08:00:01.000000000Z" {
		t.Errorf("update time of another session = %q, want it unchanged", got)
	}

	mustRunCLI(t, "import", root, "--provider", "codex")
	if got := archivedConversations(t); got != 3 {
		t.Errorf("archived conversations = %d, want the session, its fork and the other session", got)
	}
	messages := codexMessages(t, "codex-session-1")
	for _, want := range []string{"codex jsonl fixture user phrase", "codex jsonl fixture assistant phrase"} {
		if !strings.Contains(messages, want) {
			t.Errorf("session = %q, want %q", messages, want)
		}
	}
	if messages := codexMessages(t, "codex-session-2"); strings.Count(messages, "\n") != 3 {
		t.Errorf("fork = %q, want its three messages", messages)
	}
	if got := updated("codex:codex-session-1"); got != "2025-10-09T08:53:23.000000000Z" {
		t.Errorf("update time of the session = %q, want its own", got)
	}
	if out := mustRunCLI(t, "import", root, "--provider", "codex", "--json"); !strings.Contains(out, `"already_imported_sources": 2`) {
		t.Errorf("import = %s, want nothing read a third time", out)
	}
}

func TestUpgradeToV5KeepsOtherRowsAndTheLastImportTime(t *testing.T) {
	useTemporaryHome(t)
	export := filepath.FromSlash(claudeBlocks)
	chatGPT := filepath.Join("..", "..", "testdata", "redacted", "chatgpt-export.fixture.json")
	mustRunCLI(t, "import", chatGPT, "--provider", "chatgpt")
	for name, provider := range map[string]string{codexSession: "codex", "openclaw-session.fixture.jsonl": "openclaw", "claude-code-session.fixture.jsonl": "claude-code"} {
		importOldWay(t, filepath.Join("..", "..", "testdata", "redacted", name), provider, func(*archive.Conversation) {})
	}
	importOldWay(t, export, "claude", func(*archive.Conversation) {})
	ar := openTestArchive(t)
	last, err := ar.LastImportAt(context.Background())
	if err != nil {
		t.Fatalf("read last import time: %v", err)
	}
	// Payloads that aicrawl did not write, or that have no text, keep the text they were stored with.
	for id, payload := range map[string]string{"{}": `{}`, "text": `not JSON`, "list": `[1]`, "null": `null`} {
		if _, err := ar.DB().Exec(`insert into messages(id, provider, conversation_id, raw_id, role, is_current_path, is_path_known, text, raw_payload, first_import_id, last_import_id)
			select 'kept:'||?1||provider, provider, conversation_id, 'kept'||?1, 'unknown', 1, 1, 'kept text', ?2, first_import_id, last_import_id
			from messages where id in ('claude:blocks:q1', 'codex:codex-session-1:response-2',
				'openclaw:openclaw-session-1:openclaw-user-1', 'claude-code:cc-session-fixture:user-1')`, id, payload); err != nil {
			t.Fatalf("add message: %v", err)
		}
	}
	before := archivedRows(t)
	if _, err := ar.DB().Exec(`insert into messages select 'edited:gone', provider, conversation_id, 'gone', parent_id, role, sender, created_at, updated_at,
		ordinal, 1, 1, text, raw_payload, first_import_id, last_import_id, first_seen_at, last_seen_at from messages where id = 'claude:edited:q1'`); err != nil {
		t.Fatalf("add message: %v", err)
	}
	if _, err := ar.DB().Exec(`delete from messages_fts; insert into messages_fts select id, conversation_id, provider, role, text from messages where provider = 'chatgpt'; pragma user_version = 4`); err != nil {
		t.Fatalf("go back to schema version 4: %v", err)
	}
	if err := ar.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	isGone := func(row string) bool { return strings.Contains(row, "edited:gone") }
	assertSameRows(t, without(slices.DeleteFunc(archivedRows(t), isGone), []string{"search"}), without(before, []string{"search"}))
	// The latest copy has branches. A message that it does not have must not hide the others.
	if got := strings.Count(mustRunCLI(t, "messages", "--conversation", "claude:edited", "--path", "current", "--json"), `"raw_id"`); got != 5 {
		t.Errorf("messages of the conversation with branches = %d, want all 5", got)
	}
	if got, err := openTestArchive(t).LastImportAt(context.Background()); err != nil || got == "" || got > last {
		t.Errorf("last import = %q, %v, want a time up to %q", got, err, last)
	}
	for provider, want := range map[string]int{"claude": 4, "openclaw": 4, "claude-code": 4, "chatgpt": 0} {
		if got := strings.Count(mustRunCLI(t, "search", "kept", "--provider", provider, "--json"), `"message_id"`); got != want {
			t.Errorf("search finds %d messages of %s, want %d", got, provider, want)
		}
	}
	if got := mustRunCLI(t, "search", "phrase", "--provider", "chatgpt", "--json"); !strings.Contains(got, "message_id") {
		t.Errorf("search = %s, want the ChatGPT messages", got)
	}
}
