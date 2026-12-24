package geminicli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/openclaw/aicrawl/internal/archive"
	"github.com/openclaw/aicrawl/internal/ingest/localtext"
)

// sessionLog replays a session-*.jsonl file. Gemini CLI appends a record for every change, so one
// message can be written many times. The rules are those of loadConversationRecord in gemini-cli,
// with one difference: a message that a later record takes out is kept.
type sessionLog struct {
	metadata map[string]json.RawMessage
	entries  []*logEntry
	byID     map[string]*logEntry
	broken   int
}

type logEntry struct {
	id     string
	record map[string]json.RawMessage
	// present is false once Gemini no longer has the message in the session.
	present bool
	// rewound is true when the user went back to a point before the message. Messages that Gemini
	// drops for another reason, mostly to compress a long chat, are still part of the conversation.
	rewound bool
}

func readSessionLog(r io.Reader) (*sessionLog, error) {
	log := &sessionLog{metadata: map[string]json.RawMessage{}, byID: map[string]*logEntry{}}
	reader := bufio.NewReader(r)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("read Gemini session JSONL: %w", err)
		}
		if strings.TrimSpace(string(line)) != "" {
			log.apply(line)
		}
		if err != nil {
			return log, nil
		}
	}
}

func (l *sessionLog) apply(line []byte) {
	var record map[string]json.RawMessage
	if err := json.Unmarshal(line, &record); err != nil {
		// Gemini ignores such a line too. It is what a crash in the middle of a write leaves.
		l.broken++
		return
	}
	var object map[string]json.RawMessage
	switch {
	case isString(record["$rewindTo"]):
		l.rewind(localtext.StringField(record, "$rewindTo"))
	case json.Unmarshal(record["$patch"], &object) == nil && object != nil:
		l.patch(object)
	case isString(record["id"]) && record["$patch"] == nil:
		l.set(record)
	case json.Unmarshal(record["$set"], &object) == nil && object != nil:
		if messages, ok := recordList(object["messages"]); ok {
			l.replace(messages)
		}
		l.setMetadata(object)
	case isString(record["sessionId"]):
		messages, _ := recordList(record["messages"])
		for _, message := range messages {
			l.set(message)
		}
		l.setMetadata(record)
	}
}

func (l *sessionLog) setMetadata(fields map[string]json.RawMessage) {
	for key, value := range fields {
		if key != "messages" {
			l.metadata[key] = value
		}
	}
}

// set stores a message. A message that is still present keeps its place, any other goes to the end.
func (l *sessionLog) set(record map[string]json.RawMessage) {
	if !isString(record["id"]) {
		return
	}
	id := localtext.StringField(record, "id")
	entry := l.byID[id]
	if entry == nil {
		entry = &logEntry{id: id}
		l.byID[id] = entry
		l.entries = append(l.entries, entry)
	} else if !entry.present {
		l.entries = append(slices.DeleteFunc(l.entries, func(e *logEntry) bool { return e == entry }), entry)
	}
	entry.record, entry.present, entry.rewound = record, true, false
}

// rewind takes out the message with this ID and everything after it, or everything if it is unknown.
// That includes messages which Gemini had already dropped from the session.
func (l *sessionLog) rewind(id string) {
	target := l.byID[id]
	found := target == nil || !target.present
	for _, entry := range l.entries {
		found = found || entry == target
		if found {
			entry.present, entry.rewound = false, true
		}
	}
}

func (l *sessionLog) patch(patch map[string]json.RawMessage) {
	updates, _ := recordList(patch["updates"])
	for _, update := range append([]map[string]json.RawMessage{patch}, updates...) {
		// Changes to tool results are left out. They shorten results to save context, and the
		// archive keeps the full ones.
		content, ok := update["content"]
		if entry := l.byID[localtext.StringField(update, "id")]; ok && entry != nil {
			entry.record["content"] = content
		}
	}
	for _, id := range stringList(patch["removeIds"]) {
		if entry := l.byID[id]; entry != nil {
			entry.present = false
		}
	}
	if patch["orderIds"] != nil {
		l.reorder(stringList(patch["orderIds"]))
	}
}

// replace makes messages the whole session.
func (l *sessionLog) replace(messages []map[string]json.RawMessage) {
	for _, entry := range l.entries {
		entry.present = false
	}
	var ids []string
	for _, message := range messages {
		if !isString(message["id"]) || message["$patch"] != nil {
			continue
		}
		id := localtext.StringField(message, "id")
		ids = append(ids, id)
		entry := l.byID[id]
		if entry == nil {
			entry = &logEntry{id: id}
			l.byID[id] = entry
			l.entries = append(l.entries, entry)
		}
		entry.record, entry.present, entry.rewound = message, true, false
	}
	l.reorder(ids)
}

// reorder puts the listed messages in this order, after the present ones that are not listed.
// Messages that are no longer present stay where they are.
func (l *sessionLog) reorder(ids []string) {
	listed := map[string]bool{}
	var last []*logEntry
	for _, id := range ids {
		if entry := l.byID[id]; entry != nil && entry.present && !listed[id] {
			listed[id] = true
			last = append(last, entry)
		}
	}
	var order []*logEntry
	for _, entry := range l.entries {
		if entry.present && !listed[entry.id] {
			order = append(order, entry)
		}
	}
	order = append(order, last...)
	for i, entry := range l.entries {
		if entry.present {
			l.entries[i], order = order[0], order[1:]
		}
	}
}

func (l *sessionLog) conversation() (archive.Conversation, []string, error) {
	if localtext.StringField(l.metadata, "sessionId") == "" {
		return archive.Conversation{}, nil, fmt.Errorf("Gemini session JSONL has no session header")
	}
	records := make([]map[string]json.RawMessage, 0, len(l.entries))
	rewound := map[int]bool{}
	for i, entry := range l.entries {
		records = append(records, entry.record)
		rewound[i] = entry.rewound
	}
	raw, err := json.Marshal(records)
	if err != nil {
		return archive.Conversation{}, nil, fmt.Errorf("encode Gemini messages: %w", err)
	}
	l.metadata["messages"] = raw
	conversation, skipped, err := parseSession(l.metadata, "")
	if err != nil {
		return archive.Conversation{}, nil, err
	}
	if conversation.RawPayload, err = json.Marshal(l.metadata); err != nil {
		return archive.Conversation{}, nil, fmt.Errorf("encode Gemini session: %w", err)
	}
	for i := range conversation.Messages {
		message := &conversation.Messages[i]
		message.IsCurrentPath = !rewound[message.Ordinal]
		message.IsPathKnown = true
		conversation.UpdatedAt = max(conversation.UpdatedAt, message.CreatedAt)
	}
	var warnings []string
	if len(skipped) > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d Gemini messages without visible text", len(skipped)))
	}
	if l.broken > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d damaged lines in a Gemini session", l.broken))
	}
	return conversation, warnings, nil
}

func isString(raw json.RawMessage) bool {
	return len(raw) > 0 && raw[0] == '"'
}

func recordList(raw json.RawMessage) ([]map[string]json.RawMessage, bool) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || items == nil {
		return nil, false
	}
	var records []map[string]json.RawMessage
	for _, item := range items {
		var record map[string]json.RawMessage
		if err := json.Unmarshal(item, &record); err == nil && record != nil {
			records = append(records, record)
		}
	}
	return records, true
}

func stringList(raw json.RawMessage) []string {
	var items []json.RawMessage
	_ = json.Unmarshal(raw, &items)
	var values []string
	for _, item := range items {
		if isString(item) {
			var value string
			_ = json.Unmarshal(item, &value)
			values = append(values, value)
		}
	}
	return values
}
