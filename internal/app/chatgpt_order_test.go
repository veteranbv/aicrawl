package app

import (
	"path/filepath"
	"strings"
	"testing"
)

// chatGPTOrder has one conversation for each case. The ID of a conversation lists its messages in order.
const chatGPTOrder = `[
	{"id":"clock-ahead:root,z-question,a-answer,b-next","current_node":"b-next","mapping":{
		"root":{"id":"root","children":["z-question"]},
		"z-question":{"id":"z-question","parent":"root","children":["a-answer"],"message":{"author":{"role":"user"},"create_time":1760000009,"content":{"parts":["question"]}}},
		"a-answer":{"id":"a-answer","parent":"z-question","children":["b-next"],"message":{"author":{"role":"assistant"},"create_time":1760000005,"content":{"parts":["answer"]}}},
		"b-next":{"id":"b-next","parent":"a-answer","message":{"author":{"role":"user"},"create_time":1760000020,"content":{"parts":["next"]}}}}},
	{"id":"no-time:z-question,y-answer,a-next","mapping":{
		"z-question":{"id":"z-question","message":{"author":{"role":"user"},"create_time":1760000001,"content":{"parts":["question"]}}},
		"y-answer":{"id":"y-answer","parent":"z-question","message":{"author":{"role":"assistant"},"content":{"parts":["answer"]}}},
		"a-next":{"id":"a-next","parent":"y-answer","message":{"author":{"role":"user"},"create_time":1760000003,"content":{"parts":["next"]}}}}},
	{"id":"same-time:c,b,a","mapping":{
		"a":{"id":"a","parent":"b","message":{"author":{"role":"user"},"create_time":1760000001,"content":{"parts":["third"]}}},
		"b":{"id":"b","parent":"c","message":{"author":{"role":"assistant"},"create_time":1760000001,"content":{"parts":["second"]}}},
		"c":{"id":"c","message":{"author":{"role":"user"},"create_time":1760000001,"content":{"parts":["first"]}}}}},
	{"id":"same-time-branches:q,a,b,c,d,e","mapping":{
		"e":{"id":"e","parent":"q","message":{"author":{"role":"assistant"},"create_time":1760000002,"content":{"parts":["e"]}}},
		"d":{"id":"d","parent":"q","message":{"author":{"role":"assistant"},"create_time":1760000002,"content":{"parts":["d"]}}},
		"c":{"id":"c","parent":"q","message":{"author":{"role":"assistant"},"create_time":1760000002,"content":{"parts":["c"]}}},
		"b":{"id":"b","parent":"q","message":{"author":{"role":"assistant"},"create_time":1760000002,"content":{"parts":["b"]}}},
		"a":{"id":"a","parent":"q","message":{"author":{"role":"assistant"},"create_time":1760000002,"content":{"parts":["a"]}}},
		"q":{"id":"q","message":{"author":{"role":"user"},"create_time":1760000001,"content":{"parts":["question"]}}}}},
	{"id":"branches:question,old-answer,old-next,new-answer","current_node":"new-answer","mapping":{
		"question":{"id":"question","children":["new-answer","old-answer"],"message":{"author":{"role":"user"},"create_time":1760000001,"content":{"parts":["question"]}}},
		"new-answer":{"id":"new-answer","parent":"question","message":{"author":{"role":"assistant"},"create_time":1760000009,"content":{"parts":["new answer"]}}},
		"old-answer":{"id":"old-answer","parent":"question","children":["old-next"],"message":{"author":{"role":"assistant"},"create_time":1760000002,"content":{"parts":["old answer"]}}},
		"old-next":{"id":"old-next","message":{"author":{"role":"user"},"create_time":1760000003,"content":{"parts":["old next"]}}}}},
	{"id":"broken-links:orphan,last,loop-b,loop-a","mapping":{
		"last":{"id":"last","parent":"orphan","message":{"author":{"role":"user"},"create_time":1760000001,"content":{"parts":["last"]}}},
		"orphan":{"id":"orphan","parent":"not-there","message":{"author":{"role":"user"},"create_time":1760000002,"content":{"parts":["orphan"]}}},
		"loop-a":{"id":"loop-a","parent":"loop-b","message":{"author":{"role":"user"},"create_time":1760000005,"content":{"parts":["loop a"]}}},
		"loop-b":{"id":"loop-b","parent":"loop-a","message":{"author":{"role":"user"},"create_time":1760000004,"content":{"parts":["loop b"]}}}}}
]`

func TestChatGPTMessagesComeAfterTheirParent(t *testing.T) {
	useTemporaryHome(t)
	path := filepath.Join(t.TempDir(), "conversations.json")
	writeSource(t, path, chatGPTOrder)
	mustRunCLI(t, "import", path, "--provider", "chatgpt")
	rows, err := openTestArchive(t).DB().Query(`select substr(conversation_id, length('chatgpt:') + 1), group_concat(raw_id, ',')
		from (select conversation_id, raw_id from messages order by conversation_id, ordinal) group by conversation_id`)
	if err != nil {
		t.Fatalf("read messages: %v", err)
	}
	defer rows.Close()
	conversations := 0
	for ; rows.Next(); conversations++ {
		var id, got string
		if err := rows.Scan(&id, &got); err != nil {
			t.Fatalf("read row: %v", err)
		}
		if name, want, _ := strings.Cut(id, ":"); got != want {
			t.Errorf("%s: order = %s, want %s", name, got, want)
		}
	}
	if err := rows.Err(); err != nil || conversations != 6 {
		t.Errorf("read %d conversations, error %v, want 6", conversations, err)
	}
}
