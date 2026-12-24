package geminicli

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/openclaw/aicrawl/internal/ingest/localtext"
)

func FuzzSessionLog(f *testing.F) {
	for _, lines := range [][]string{
		{header, message("a"), message("b"), message("a", "new")},
		{header, message("a"), message("b"), `{"$rewindTo":"a"}`, message("a")},
		{header, message("a"), message("b"), message("c"), `{"$patch":{"removeIds":["a"],"orderIds":["c","b","c","a"],"updates":[{"id":"b","content":"x"}]}}`},
		{header, message("a"), `{"$set":{"messages":[` + message("b") + `,` + message("a") + `,` + message("b") + `]}}`, `{"$rewindTo":"x"}`},
		{`{"sessionId":"s","projectHash":"p","messages":[null,5,{"id":"a"}]}`, `{"$patch":{"orderIds":[null,"a"]}}`, `{"id":`},
	} {
		var data []byte
		for _, line := range lines {
			data = append(append(data, line...), '\n')
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		log, err := readSessionLog(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		seen := map[*logEntry]bool{}
		for _, entry := range log.entries {
			if seen[entry] || log.byID[entry.id] != entry || entry.record == nil || entry.present && entry.rewound {
				t.Fatalf("inconsistent entry %+v", entry)
			}
			seen[entry] = true
		}
		if len(log.entries) != len(log.byID) {
			t.Fatalf("%d entries for %d messages", len(log.entries), len(log.byID))
		}
		for _, line := range bytes.Split(data, []byte("\n")) {
			var record map[string]json.RawMessage
			if json.Unmarshal(line, &record) != nil || !isString(record["id"]) || record["$patch"] != nil || isString(record["$rewindTo"]) {
				continue
			}
			if id := localtext.StringField(record, "id"); log.byID[id] == nil {
				t.Fatalf("message %q is lost", id)
			}
		}
		conversation, _, err := log.conversation()
		if err != nil {
			return
		}
		for i, m := range conversation.Messages {
			if m.Text == "" || i > 0 && m.Ordinal <= conversation.Messages[i-1].Ordinal || m.CreatedAt > conversation.UpdatedAt {
				t.Fatalf("message %d of %d = %+v in a conversation updated at %q", i, len(conversation.Messages), m, conversation.UpdatedAt)
			}
		}
	})
}
