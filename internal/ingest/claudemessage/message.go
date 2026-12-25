// Package claudemessage reads the messages of a Claude conversation. The import and the schema
// upgrade share it.
package claudemessage

import (
	"encoding/json"
	"strings"

	"github.com/openclaw/aicrawl/internal/ingest/localtext"
)

// Text returns the visible text of a message with its layout. The text field of an export repeats the
// text blocks and adds the thinking and notes such as "This block is not supported on your current
// device yet." So it counts only when the blocks say nothing about the message.
func Text(message map[string]json.RawMessage) string {
	parts, internal := visibleText(message["content"])
	if text := localtext.StringField(message, "text"); len(parts) == 0 && !internal {
		return text
	}
	return strings.Join(parts, "\n\n")
}

// AttachmentText returns the text of an attached file or of a pasted text.
func AttachmentText(attachment map[string]json.RawMessage) string {
	if text := localtext.StringField(attachment, "text"); text != "" {
		return text
	}
	return localtext.StringField(attachment, "extracted_content")
}

// visibleText leaves out tool calls, tool output and thinking, and reports whether there were any.
func visibleText(raw json.RawMessage) (parts []string, internal bool) {
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil {
		return localtext.ExtractText(raw), false
	}
	for _, block := range blocks {
		switch localtext.StringField(localtext.Object(block), "type") {
		case "tool_use", "tool_result", "thinking":
			internal = true
		default:
			parts = append(parts, localtext.ExtractText(block)...)
		}
	}
	return parts, internal
}

// Link names a message and the one it answers.
type Link struct{ ID, Parent string }

// Links returns the links of a conversation in the order of its messages.
func Links(conversation json.RawMessage) []Link {
	var messages []map[string]json.RawMessage
	if json.Unmarshal(localtext.Object(conversation)["chat_messages"], &messages) != nil {
		return nil
	}
	links := make([]Link, len(messages))
	for i, message := range messages {
		links[i] = Link{localtext.StringField(message, "uuid"), localtext.StringField(message, "parent_message_uuid")}
	}
	return links
}

// OnePath reports whether every message answers the one before it. If not, an edited prompt or a
// retried answer started another branch, or an old export has no links. An export does not say which
// branch is the current one.
func OnePath(links []Link) bool {
	for i := 1; i < len(links); i++ {
		if links[i].Parent != links[i-1].ID {
			return false
		}
	}
	return true
}
