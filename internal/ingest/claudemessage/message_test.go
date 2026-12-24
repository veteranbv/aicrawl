package claudemessage

import (
	"encoding/json"
	"testing"
)

func TestTextLeavesOutThinkingAndTools(t *testing.T) {
	for name, tc := range map[string]struct{ message, want string }{
		"text field repeats the blocks":     {`{"text":"a\n\nb","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}`, "a\n\nb"},
		"text field has a note and thought": {`{"text":"hm\na\nThis block is not supported on your current device yet.","content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"a"}]}`, "a"},
		"tools between two texts":           {`{"content":[{"type":"text","text":"a"},{"type":"tool_use","name":"n","input":{"text":"in"}},{"type":"tool_result","content":[{"type":"text","text":"out"}]},{"type":"text","text":"  b\n"}]}`, "a\n\n  b\n"},
		"only a tool":                       {`{"text":"This block is not supported on your current device yet.","content":[{"type":"tool_use","name":"n"}]}`, ""},
		"only thinking":                     {`{"text":"hm","content":[{"type":"thinking","thinking":"hm"}]}`, ""},
		"only a tool result":                {`{"text":"note","content":[{"type":"tool_result","content":"out"}]}`, ""},
		"another block with text":           {`{"text":"","content":[{"type":"voice_note","title":"t","text":"spoken"}]}`, "spoken"},
		"a block without text":              {`{"text":"typed","content":[{"type":"flag","flag":"f"}]}`, "typed"},
		"old export without blocks":         {`{"text":"typed"}`, "typed"},
		"empty blocks":                      {`{"text":"typed","content":[]}`, "typed"},
		"content is text":                   {`{"text":"typed","content":"written"}`, "written"},
		"content is null":                   {`{"text":"typed","content":null}`, "typed"},
		"nothing":                           {`{}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var message map[string]json.RawMessage
			if err := json.Unmarshal([]byte(tc.message), &message); err != nil {
				t.Fatalf("decode message: %v", err)
			}
			if got := Text(message); got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOnePathNeedsALinkToEveryPreviousMessage(t *testing.T) {
	for name, tc := range map[string]struct {
		messages string
		links    int
		want     bool
	}{
		"every message answers the one before": {`[{"uuid":"a","parent_message_uuid":"root"},{"uuid":"b","parent_message_uuid":"a"},{"uuid":"c","parent_message_uuid":"b"}]`, 3, true},
		"first message without a link":         {`[{"uuid":"a"},{"uuid":"b","parent_message_uuid":"a"}]`, 2, true},
		"edited prompt":                        {`[{"uuid":"a","parent_message_uuid":"root"},{"uuid":"b","parent_message_uuid":"root"}]`, 2, false},
		"retried answer at the end":            {`[{"uuid":"a","parent_message_uuid":"root"},{"uuid":"b","parent_message_uuid":"a"},{"uuid":"c","parent_message_uuid":"a"}]`, 3, false},
		"no links":                             {`[{"uuid":"a"},{"uuid":"b"}]`, 2, false},
		"link of another type":                 {`[{"uuid":"a"},{"uuid":"b","parent_message_uuid":7}]`, 2, false},
		"one message":                          {`[{"uuid":"a"}]`, 1, true},
		"no messages":                          {`[]`, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			links := Links(json.RawMessage(`{"chat_messages":` + tc.messages + `}`))
			if len(links) != tc.links {
				t.Fatalf("links = %d, want one for each of the %d messages", len(links), tc.links)
			}
			if got := OnePath(links); got != tc.want {
				t.Errorf("one path = %t, want %t", got, tc.want)
			}
		})
	}
}
