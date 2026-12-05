package app

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

func TestSkipUsesSentinelNotWording(t *testing.T) {
	// 2dacb65 skipped a directory file only when the error text contained
	// "contains no importable messages". bbbaedb widened the substring because
	// the Cursor and Codex errors below do not contain that phrase.
	historical := []string{
		"Cursor store contains no importable visible messages",
		"Codex JSONL contains no importable response messages",
		"OpenClaw JSONL contains no importable messages",
	}
	for _, message := range historical {
		if message != historical[2] && strings.Contains(message, "contains no importable messages") {
			t.Fatalf("historical fixture %q still matches the 2dacb65 phrase", message)
		}
		plain := errors.New(message)
		if shouldSkipImportSourceError(plain) {
			t.Fatalf("wording %q skipped a source without %v", message, archive.ErrNoImportable)
		}
		wrapped := fmt.Errorf("%s: %w", message, archive.ErrNoImportable)
		if !shouldSkipImportSourceError(wrapped) {
			t.Fatalf("sentinel error %v was not skipped", wrapped)
		}
	}
}

func TestEmptyLocalSourcesReturnNoImportable(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		provider string
		name     string
		body     string
		setup    func(t *testing.T, path string)
	}{
		{provider: "openclaw", name: "empty.jsonl", body: "{\"type\":\"session\",\"id\":\"empty\"}\n"},
		{provider: "codex", name: "empty.jsonl", body: "{\"type\":\"session_meta\",\"payload\":{\"id\":\"empty\"}}\n"},
		{provider: "claude-code", name: "empty.jsonl", body: "{}\n"},
		{provider: "gemini", name: "empty.json", body: "{\"sessionId\":\"empty\",\"messages\":[]}"},
		{provider: "hermes", name: "session_empty.json", body: "{\"session_id\":\"empty\",\"messages\":[]}"},
		{provider: "hermes", name: "empty.jsonl", body: "{}\n"},
		{provider: "hermes", name: "state.db", setup: writeEmptyHermesStore},
		{provider: "cursor", name: "store.db", setup: writeEmptyCursorStore},
	}
	emit := func(archive.Conversation, []string) error { return nil }
	for _, tc := range cases {
		t.Run(tc.provider+"/"+tc.name, func(t *testing.T) {
			path := filepath.Join(root, tc.provider, tc.name)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if tc.setup != nil {
				tc.setup(t, path)
			} else if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatalf("write source: %v", err)
			}
			_, err := streamImportSource(path, tc.provider, emit)
			if !errors.Is(err, archive.ErrNoImportable) {
				t.Fatalf("error = %v, want %v", err, archive.ErrNoImportable)
			}
		})
	}
}

func writeEmptyHermesStore(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open hermes store: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`create table sessions (
		id text,
		source text,
		model text,
		model_config text,
		system_prompt text,
		parent_session_id text,
		started_at real,
		ended_at real,
		end_reason text,
		message_count integer,
		tool_call_count integer,
		input_tokens integer,
		output_tokens integer,
		title text
	);
	create table messages (
		id integer primary key,
		session_id text,
		role text,
		content text,
		timestamp real
	)`); err != nil {
		t.Fatalf("create hermes sessions: %v", err)
	}
}

func writeEmptyCursorStore(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open cursor store: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`create table blobs (id text, data blob); create table meta (key text, value text)`); err != nil {
		t.Fatalf("create cursor tables: %v", err)
	}
}
