package codexjsonl

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/openclaw/aicrawl/internal/archive"
	"github.com/openclaw/aicrawl/internal/ingest/localtext"
)

const (
	Provider   = "codex"
	SourceKind = "codex_jsonl"
	// Codex can compress a session that has not changed for a week. It replaces the .jsonl file then,
	// and unpacks it again to go on with the session.
	compressedExt = ".zst"
)

// IsSessionFile reports whether a file is a Codex session, compressed or not. Of a session that has
// both files, only the .jsonl one counts, as for Codex.
func IsSessionFile(path string) bool {
	path, compressed := strings.CutSuffix(path, compressedExt)
	if compressed {
		if _, err := os.Stat(path); err == nil {
			return false
		}
	}
	return strings.EqualFold(filepath.Ext(path), ".jsonl")
}

func StreamFile(path string, emit archive.ConversationEmitter) (archive.ParsedSource, error) {
	if emit == nil {
		return archive.ParsedSource{}, fmt.Errorf("codex stream callback is required")
	}
	file, err := os.Open(path)
	if err != nil {
		return archive.ParsedSource{}, fmt.Errorf("open Codex JSONL: %w", err)
	}
	defer file.Close()
	var reader io.Reader = file
	path, compressed := strings.CutSuffix(path, compressedExt)
	if compressed {
		decoder, err := zstd.NewReader(file, zstd.WithDecoderConcurrency(1))
		if err != nil {
			return archive.ParsedSource{}, fmt.Errorf("open compressed Codex JSONL: %w", err)
		}
		defer decoder.Close()
		reader = decoder
	}
	conversation, warnings, err := parseReader(reader, filepath.Base(path))
	if err != nil {
		return archive.ParsedSource{}, err
	}
	if err := emit(conversation, warnings); err != nil {
		return archive.ParsedSource{}, err
	}
	return archive.ParsedSource{Provider: Provider, SourceKind: SourceKind}, nil
}

func parseReader(r io.Reader, fallbackID string) (archive.Conversation, []string, error) {
	reader := bufio.NewReader(r)
	rawID := strings.TrimSuffix(fallbackID, filepath.Ext(fallbackID))
	title := "Codex session " + rawID
	var createdAt string
	var rawConversation json.RawMessage
	identified := false
	lastID := ""
	var messages []archive.Message
	var damage localtext.Damage
	for ordinal := 0; ; ordinal++ {
		line, err := reader.ReadBytes('\n')
		if err != nil && len(line) == 0 {
			if err == io.EOF {
				break
			}
			return archive.Conversation{}, nil, fmt.Errorf("read Codex JSONL: %w", err)
		}
		line = []byte(strings.TrimSpace(string(line)))
		if len(line) == 0 {
			if err == io.EOF {
				break
			}
			continue
		}
		var object map[string]json.RawMessage
		if err := json.Unmarshal(line, &object); err != nil {
			damage.Add(fmt.Errorf("parse Codex JSONL line %d: %w", ordinal+1, err))
			if !identified {
				// The next session_meta can be the one of the session that this one was forked from.
				return archive.Conversation{}, nil, damage.Err()
			}
			continue
		}
		eventType := localtext.StringField(object, "type")
		if eventType == "session_meta" {
			var payload map[string]json.RawMessage
			_ = json.Unmarshal(object["payload"], &payload)
			id := localtext.StringField(payload, "id")
			if id != "" {
				lastID = id
			}
			// The first one is of this session. A fork can have a copy of the one of the session it
			// was forked from after it.
			if identified {
				continue
			}
			if id != "" {
				rawID = id
				title = "Codex session " + id
				identified = true
			}
			createdAt = localtext.TimeField(object, "timestamp")
			rawConversation = append(rawConversation[:0], line...)
			continue
		}
		if eventType != "response_item" {
			continue
		}
		message, ok := parseResponseItem(object, rawID, ordinal, line)
		if !ok {
			continue
		}
		messages = append(messages, message)
	}
	if len(messages) == 0 && damage.Err() != nil {
		return archive.Conversation{}, nil, damage.Err()
	}
	if len(messages) == 0 {
		return archive.Conversation{}, nil, fmt.Errorf("Codex JSONL contains no importable response messages: %w", archive.ErrNoImportable)
	}
	conversationID := Provider + ":" + rawID
	for i := range messages {
		messages[i].ConversationID = conversationID
	}
	if len(rawConversation) == 0 {
		rawConversation = []byte(`{}`)
	}
	var misfiled *archive.Misfiled
	if lastID != "" && lastID != rawID {
		// Versions before schema 5 took the last session_meta for the one of this session.
		misfiled = &archive.Misfiled{ConversationID: Provider + ":" + lastID, Parse: func(raw []byte, ordinal int) (archive.Message, bool) {
			return parseResponseItem(localtext.Object(raw), lastID, ordinal, raw)
		}}
	}
	return archive.Conversation{
		ID:         conversationID,
		Provider:   Provider,
		RawID:      rawID,
		Title:      title,
		CreatedAt:  createdAt,
		UpdatedAt:  messages[len(messages)-1].CreatedAt,
		RawPayload: rawConversation,
		Messages:   messages,
		Misfiled:   misfiled,
	}, damage.Warnings("a Codex session"), nil
}

func parseResponseItem(object map[string]json.RawMessage, sessionID string, ordinal int, raw json.RawMessage) (archive.Message, bool) {
	var payload map[string]json.RawMessage
	if rawPayload, ok := object["payload"]; ok {
		_ = json.Unmarshal(rawPayload, &payload)
	}
	if localtext.StringField(payload, "type") != "message" {
		return archive.Message{}, false
	}
	role := localtext.StringField(payload, "role")
	text := strings.TrimSpace(MessageText(object))
	if text == "" {
		return archive.Message{}, false
	}
	rawID := fmt.Sprintf("response-%d", ordinal+1)
	return archive.Message{
		ID:            fmt.Sprintf("%s:%s:%s", Provider, sessionID, rawID),
		Provider:      Provider,
		RawID:         rawID,
		Role:          normalizeRole(role),
		Sender:        role,
		CreatedAt:     localtext.TimeField(object, "timestamp"),
		Ordinal:       ordinal,
		IsCurrentPath: true,
		IsPathKnown:   false,
		Text:          text,
		RawPayload:    raw,
	}, true
}

// MessageText returns the text of an archived message from its raw payload, with its layout.
func MessageText(object map[string]json.RawMessage) string {
	return localtext.Text(localtext.Object(object["payload"])["content"])
}

func normalizeRole(role string) string {
	switch role {
	case "user", "assistant", "system", "developer", "tool":
		return role
	default:
		return "unknown"
	}
}
