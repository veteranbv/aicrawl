package localtext

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/openclaw/aicrawl/internal/timefmt"
)

// Damage counts the lines of a transcript that cannot be decoded. A crash or a full disk in the middle
// of a write leaves such a line, and the session goes on after it.
type Damage struct {
	lines int
	first error
}

func (d *Damage) Add(err error) {
	if d.lines == 0 {
		d.first = err
	}
	d.lines++
}

// Err returns the first error, for a transcript that has nothing else.
func (d *Damage) Err() error { return d.first }

func (d *Damage) Warnings(transcript string) []string {
	if d.lines == 0 {
		return nil
	}
	return []string{fmt.Sprintf("skipped %d damaged lines in %s", d.lines, transcript)}
}

func StringField(object map[string]json.RawMessage, key string) string {
	raw, ok := object[key]
	if !ok || string(raw) == "null" {
		return ""
	}
	var value string
	if err := json.Unmarshal(raw, &value); err == nil {
		return value
	}
	return ""
}

func TimeField(object map[string]json.RawMessage, key string) string {
	value := StringField(object, key)
	if strings.TrimSpace(value) == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000000Z"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return timefmt.FormatUTC(parsed)
		}
	}
	return ""
}

// Text returns the text of a content field with its layout, including indentation at the start.
func Text(raw json.RawMessage) string {
	return strings.Join(ExtractText(raw), "\n\n")
}

// Object decodes a JSON object. Anything else gives nil.
func Object(raw json.RawMessage) map[string]json.RawMessage {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil
	}
	return object
}

func ExtractText(raw json.RawMessage) []string {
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
			out = append(out, ExtractText(item)...)
		}
		return out
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil
	}
	for _, key := range []string{"text", "content", "message"} {
		if value, ok := object[key]; ok {
			return ExtractText(value)
		}
	}
	return nil
}

func RedactID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:8] + "..."
}
