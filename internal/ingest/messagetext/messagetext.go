// Package messagetext reads the text of an archived message from its raw payload.
package messagetext

import (
	"encoding/json"

	"github.com/openclaw/aicrawl/internal/ingest/chatgptexport"
	"github.com/openclaw/aicrawl/internal/ingest/claudecodejsonl"
	"github.com/openclaw/aicrawl/internal/ingest/claudeexport"
	"github.com/openclaw/aicrawl/internal/ingest/codexjsonl"
	"github.com/openclaw/aicrawl/internal/ingest/cursorstore"
	"github.com/openclaw/aicrawl/internal/ingest/geminicli"
	"github.com/openclaw/aicrawl/internal/ingest/hermessession"
	"github.com/openclaw/aicrawl/internal/ingest/localtext"
	"github.com/openclaw/aicrawl/internal/ingest/openclawjsonl"
)

var readers = map[string]func(map[string]json.RawMessage) string{
	"chatgpt":                chatgptexport.MessageText,
	"claude":                 claudeexport.MessageText,
	claudecodejsonl.Provider: claudecodejsonl.MessageText,
	codexjsonl.Provider:      codexjsonl.MessageText,
	cursorstore.Provider:     cursorstore.MessageText,
	geminicli.Provider:       geminicli.MessageText,
	hermessession.Provider:   hermessession.MessageText,
	openclawjsonl.Provider:   openclawjsonl.MessageText,
}

// Original returns the text as the provider wrote it, or nothing for an unknown provider.
func Original(provider string, rawPayload []byte) string {
	read := readers[provider]
	if read == nil {
		return ""
	}
	return read(localtext.Object(rawPayload))
}
