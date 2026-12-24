package archive

import (
	"testing"

	"github.com/openclaw/aicrawl/internal/textnorm"
)

func TestDisplayText(t *testing.T) {
	cases := []struct{ name, original, want string }{
		{"layout is kept", "a:\n  b: 1\n\n\n\tc", "a:\n  b: 1\n\n\n\tc"},
		{"blank lines around the text go, the first indent stays", "\n \n    code\nend  \n\n", "    code\nend"},
		{"Windows line ends", "a\r\n  b\r\n", "a\n  b"},
		{"characters that search leaves out", "\U0001F468\u200d\U0001F469 \u0645\u06cc\u200c\u062e\u0648", "\U0001F468\u200d\U0001F469 \u0645\u06cc\u200c\u062e\u0648"},
		{"no text", " \n\t", ""},
	}
	for _, tc := range cases {
		if got := displayText(textnorm.Normalize(tc.original), tc.original); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	for _, original := range []string{"", "other text", "stored text and more"} {
		if got := displayText("stored text", original); got != "stored text" {
			t.Errorf("original %q gave %q, want the stored text", original, got)
		}
	}
}
