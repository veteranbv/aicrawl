// Package messagetext reads the text of an archived message or attachment from its raw payload.
package messagetext

import (
	"encoding/json"

	"github.com/openclaw/aicrawl/internal/ingest/chatgptexport"
	"github.com/openclaw/aicrawl/internal/ingest/claudecodejsonl"
	"github.com/openclaw/aicrawl/internal/ingest/claudemessage"
	"github.com/openclaw/aicrawl/internal/ingest/codexjsonl"
	"github.com/openclaw/aicrawl/internal/ingest/cursorstore"
	"github.com/openclaw/aicrawl/internal/ingest/geminicli"
	"github.com/openclaw/aicrawl/internal/ingest/hermessession"
	"github.com/openclaw/aicrawl/internal/ingest/localtext"
	"github.com/openclaw/aicrawl/internal/ingest/openclawjsonl"
)

var readers = map[string]func(map[string]json.RawMessage) string{
	"chatgpt":                chatgptexport.MessageText,
	"claude":                 claudeText,
	claudecodejsonl.Provider: claudecodejsonl.MessageText,
	codexjsonl.Provider:      codexjsonl.MessageText,
	cursorstore.Provider:     cursorstore.MessageText,
	geminicli.Provider:       geminicli.MessageText,
	hermessession.Provider:   hermessession.MessageText,
	openclawjsonl.Provider:   openclawjsonl.MessageText,
}

// claudeText reads messages and attachments. The other providers have no attachments.
func claudeText(payload map[string]json.RawMessage) string {
	if text := claudemessage.Text(payload); text != "" {
		return text
	}
	return claudemessage.AttachmentText(payload)
}

// Original returns the text of a message or an attachment as the provider wrote it, or nothing for an
// unknown provider.
func Original(provider string, rawPayload []byte) string {
	read := readers[provider]
	if read == nil {
		return ""
	}
	return read(localtext.Object(rawPayload))
}
