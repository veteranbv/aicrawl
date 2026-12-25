package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

func TestSearchFindsAWordInsideJoinedText(t *testing.T) {
	useTemporaryHome(t)
	source := filepath.Join(t.TempDir(), "chats.json")
	long := strings.Repeat("あ", 60)
	var chats []string
	for i, text := range []string{
		"東京タワーへの行き方を教えてください",
		"请问北京大学在哪里",
		"서울은 어떤 도시예요?",
		"ฉันอยากไปกรุงเทพมหานคร",
		"ຂ້ອຍຢາກໄປວຽງຈັນ",
		"ប្រទេសកម្ពុជា",
		"ကျွန်တော်ရန်ကုန်သွားချင်တယ်",
		"大阪。京都",
		"cooking with the new API設計 guide",
		long + "名古屋" + long,
		"party time 🎉 for all",
	} {
		encoded, err := json.Marshal(text)
		if err != nil {
			t.Fatalf("encode text: %v", err)
		}
		chats = append(chats, fmt.Sprintf(`{"id":"c%d","title":"t","mapping":{"m":{"id":"m","message":{"id":"m","author":{"role":"user"},"content":{"parts":[%s]}}}}}`, i, encoded))
	}
	writeSource(t, source, "["+strings.Join(chats, ",")+"]")
	if _, err := runCLI(t, "import", source, "--provider", "chatgpt"); err != nil {
		t.Fatalf("import: %v", err)
	}

	near := strings.Repeat("あ", 40)
	for query, want := range map[string]string{
		"東京":  "[東京]タワーへの行き方を教えてください",
		"タワー": "東京[タワー]への行き方を教えてください",
		"への":  "東京タワー[への]行き方を教えてください",
		"東京タワーへの行き方を教えてください": "[東京タワーへの行き方を教えてください]",
		"北京":         "请问[北京]大学在哪里",
		"서울":         "[서울]은 어떤 도시예요?",
		"กรุงเทพ":    "ฉันอยากไป[กรุงเทพ]มหานคร",
		"ວຽງຈັນ":     "ຂ້ອຍຢາກໄປ[ວຽງຈັນ]",
		"កម្ពុជា":    "ប្រទេស[កម្ពុជា]",
		"ရန်ကုန်":    "ကျွန်တော်[ရန်ကုန်]သွားချင်တယ်",
		"大阪、京都":      "大阪。京都",
		"大阪 京都":      "[大阪]。京都",
		"api設計":      "cooking with the new [API設計] guide",
		"guide 設計":   "cooking with the new API設計 [guide]",
		"名古屋":        "..." + near + "[名古屋]" + near + "...",
		"🎉":          "party time [🎉] for all",
		"cook":       "",
		"東京 cooking": "",
		"東京_":        "",
		"東京 北京":      "",
		"🎉 東京":       "",
	} {
		out, err := runCLI(t, "search", query, "--json")
		var hits []archive.SearchHit
		if decodeErr := json.Unmarshal([]byte(out), &hits); err != nil || decodeErr != nil {
			t.Fatalf("search %q: %v, %v", query, err, decodeErr)
		}
		got := ""
		for _, hit := range hits {
			got += hit.Text
		}
		if got != want {
			t.Errorf("search %q finds %q, want %q", query, got, want)
		}
		out, err = runCLI(t, "search", query, "--json", "--group", "conversations", "--provider", "chatgpt", "--role", "user")
		var conversations []archive.ConversationSearchHit
		if decodeErr := json.Unmarshal([]byte(out), &conversations); err != nil || decodeErr != nil {
			t.Fatalf("search conversations %q: %v, %v", query, err, decodeErr)
		}
		got = ""
		for _, hit := range conversations {
			got += hit.Snippet
		}
		if got != want {
			t.Errorf("search conversations %q finds %q, want %q", query, got, want)
		}
	}
}
