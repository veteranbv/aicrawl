package jsonstream

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestForEachTopLevelArrayValueStopsOnCallbackError(t *testing.T) {
	stop := errors.New("stop")
	var seen []int
	ok, err := ForEachTopLevelArrayValue(strings.NewReader(`[{"a":1},{"b":2}]`), func(raw json.RawMessage, index int) error {
		seen = append(seen, index)
		if len(raw) == 0 {
			t.Fatal("empty array item")
		}
		return stop
	})
	if !ok || !errors.Is(err, stop) {
		t.Fatalf("ok = %v, err = %v, want the callback error", ok, err)
	}
	if len(seen) != 1 || seen[0] != 0 {
		t.Fatalf("seen indexes = %v, want only 0", seen)
	}
}
