package plain_test

import (
	"testing"
	"time"

	"github.com/umpty/redirproof/internal/plain"
)

func TestWritesOutWhatCannotBeSeen(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		"https://example.com/a b": "https://example.com/a b",
		"ol\u00e9":                "ol\u00e9",
		"\x1b[2J":                 `\x1b[2J`,
		"a\u202eb":                `a\u202eb`,
		"a\u200bb\u2800":          `a\u200bb\u2800`,
		"a\nb":                    `a\nb`,
		"a\xffb":                  `a\ufffdb`,
	} {
		if got := plain.Text(text); got != want {
			t.Errorf("Text(%q) = %q, want %q", text, got, want)
		}
	}

	if got := plain.Lines("a\n\x07b\n"); got != "a\n\\ab\n" {
		t.Errorf("Lines = %q", got)
	}
}

func TestWritesNumbers(t *testing.T) {
	t.Parallel()

	for number, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -1000: "-1,000"} {
		if got := plain.Number(number); got != want {
			t.Errorf("Number(%d) = %q, want %q", number, got, want)
		}
	}

	if plain.Count(1, "line", "lines") != "1 line" || plain.Count(2000, "line", "lines") != "2,000 lines" {
		t.Error("Count takes the wrong word")
	}

	for _, test := range []struct {
		length time.Duration
		want   string
	}{{0, "0 s"}, {59 * time.Second, "59 s"}, {61 * time.Second, "1 min 1 s"}, {25*time.Hour + 2*time.Minute, "25 h 2 min"}} {
		if got := plain.Duration(test.length); got != test.want {
			t.Errorf("Duration(%v) = %q, want %q", test.length, got, test.want)
		}
	}
}
