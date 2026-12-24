package claudecodejsonl

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/openclaw/aicrawl/internal/archive"
	"github.com/openclaw/aicrawl/internal/ingest/localtext"
)

const (
	Provider   = "claude-code"
	SourceKind = "claude_code_jsonl"
)

func StreamFile(path string, emit archive.ConversationEmitter) (archive.ParsedSource, error) {
	if emit == nil {
		return archive.ParsedSource{}, fmt.Errorf("Claude Code stream callback is required")
	}
	file, err := os.Open(path)
	if err != nil {
		return archive.ParsedSource{}, fmt.Errorf("open Claude Code JSONL: %w", err)
	}
	defer file.Close()
	conversation, warnings, err := parseReader(file, filepath.Base(path))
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
	title := "Claude Code session " + rawID
	var createdAt string
	var rawConversation json.RawMessage
	var messages []archive.Message
	var damage localtext.Damage
	started := false
	for ordinal := 0; ; ordinal++ {
		line, err := reader.ReadBytes('\n')
		if err != nil && len(line) == 0 {
			if err == io.EOF {
				break
			}
			return archive.Conversation{}, nil, fmt.Errorf("read Claude Code JSONL: %w", err)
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
			damage.Add(fmt.Errorf("parse Claude Code JSONL line %d: %w", ordinal+1, err))
			continue
		}
		sessionID := localtext.StringField(object, "sessionId")
		if sessionID != "" && (rawID == "" || rawID == strings.TrimSuffix(fallbackID, filepath.Ext(fallbackID))) {
			rawID = sessionID
			title = "Claude Code session " + sessionID
		}
		if len(rawConversation) == 0 {
			rawConversation = append(rawConversation[:0], line...)
		}
		if !started && isTranscript(object) {
			started = true
			// A subagent has a file of its own, with the session ID of its
			// parent and its agent ID on every row.
			if agentID := localtext.StringField(object, "agentId"); agentID != "" {
				title = "Claude Code subagent " + agentID + " of session " + rawID
				rawID += ":agent-" + agentID
			}
		}
		message, ok := parseMessage(object, rawID, ordinal, line)
		if !ok {
			continue
		}
		if createdAt == "" {
			createdAt = message.CreatedAt
		}
		messages = append(messages, message)
	}
	if len(messages) == 0 && damage.Err() != nil {
		return archive.Conversation{}, nil, damage.Err()
	}
	if len(messages) == 0 {
		return archive.Conversation{}, nil, fmt.Errorf("Claude Code JSONL contains no importable messages: %w", archive.ErrNoImportable)
	}
	conversationID := Provider + ":" + rawID
	for i := range messages {
		messages[i].ConversationID = conversationID
	}
	if len(rawConversation) == 0 {
		rawConversation = []byte(`{}`)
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
	}, damage.Warnings("a Claude Code session"), nil
}

func isTranscript(object map[string]json.RawMessage) bool {
	eventType := localtext.StringField(object, "type")
	return eventType == "user" || eventType == "assistant"
}

func parseMessage(object map[string]json.RawMessage, sessionID string, ordinal int, raw json.RawMessage) (archive.Message, bool) {
	if !isTranscript(object) {
		return archive.Message{}, false
	}
	var messageObject map[string]json.RawMessage
	if rawMessage, ok := object["message"]; ok {
		_ = json.Unmarshal(rawMessage, &messageObject)
	}
	role := localtext.StringField(messageObject, "role")
	if role == "" {
		role = localtext.StringField(object, "type")
	}
	text := strings.TrimSpace(MessageText(object))
	if text == "" {
		return archive.Message{}, false
	}
	rawID := localtext.StringField(object, "uuid")
	if rawID == "" {
		rawID = fmt.Sprintf("line-%d", ordinal+1)
	}
	parentID := ""
	if parentRawID := localtext.StringField(object, "parentUuid"); parentRawID != "" {
		parentID = Provider + ":" + sessionID + ":" + parentRawID
	}
	return archive.Message{
		ID:            Provider + ":" + sessionID + ":" + rawID,
		Provider:      Provider,
		RawID:         rawID,
		ParentID:      parentID,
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
	content := localtext.Object(object["message"])["content"]
	return strings.Join(visibleTextParts(content), "\n\n")
}

func visibleTextParts(raw json.RawMessage) []string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if strings.TrimSpace(s) != "" {
			return []string{s}
		}
		return nil
	}
	var array []json.RawMessage
	if err := json.Unmarshal(raw, &array); err == nil {
		var out []string
		for _, item := range array {
			out = append(out, visibleTextParts(item)...)
		}
		return out
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil
	}
	switch localtext.StringField(object, "type") {
	case "text", "":
		return localtext.ExtractText(raw)
	case "tool_result", "tool_use", "thinking":
		return nil
	default:
		return nil
	}
}

func normalizeRole(role string) string {
	switch role {
	case "user", "assistant", "system", "developer", "tool":
		return role
	default:
		return "unknown"
	}
}
