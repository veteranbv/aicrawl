package archive

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheTextOfAConversationIsFoundWithoutReadingTheOthers(t *testing.T) {
	ar, err := Open(context.Background(), filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer ar.Close()
	plan, err := ar.Query(context.Background(), "explain query plan "+searchRows, "a", "a")
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	searches := 0
	for _, row := range plan.Values {
		detail, _ := row["detail"].(string)
		if strings.HasPrefix(detail, "SCAN") {
			t.Errorf("%s", detail)
		}
		if strings.HasPrefix(detail, "SEARCH") {
			searches++
		}
	}
	if searches != 3 {
		t.Errorf("the plan has %d lookups, want one for each table: %v", searches, plan.Rows)
	}
}
