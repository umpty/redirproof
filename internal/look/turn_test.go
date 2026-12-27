package look_test

import (
	"net/http"
	"testing"

	"github.com/umpty/redirproof/internal/look"
	"github.com/umpty/redirproof/internal/sheet"
)

func TestSpellsAddressesInOtherWays(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		from  string
		extra look.Extra
		want  string
	}{
		{oldSite + "/a?b", look.Scheme, "https://old.example/a?b"},
		{"https://old.example/a", look.Scheme, oldSite + "/a"},
		{oldSite + ":8080/a", look.Scheme, ""},
		{oldSite + "/a", look.WWW, wwwA},
		{wwwA, look.WWW, oldSite + "/a"},
		{"http://192.0.2.1/a", look.WWW, ""},
		{"http://[2001:db8::1]/a", look.WWW, ""},
		{"http://localhost/a", look.WWW, ""},
		{oldSite + "/a", look.OtherSlash, oldSite + "/a/"},
		{oldSite + "/a/?b", look.OtherSlash, oldSite + "/a?b"},
		{oldSite + "/", look.OtherSlash, ""},
		{oldSite + "/a.html", look.OtherSlash, ""},
		{oldSite + "/v1.2/a", look.OtherSlash, oldSite + "/v1.2/a/"},
		{oldSite + "/a", look.Query, oldSite + "/a?utm_source=redirproof"},
		{oldSite + "/a?b=1", look.Query, oldSite + "/a?b=1&utm_source=redirproof"},
		{oldSite + "/a%c3%a9b", look.Case, oldSite + "/A%c3%a9B"},
		{oldSite + "/A/1", look.Case, ""},
		{oldSite + "/a", look.Crawler, oldSite + "/a"},
		{oldSite + "/a", look.Language + "nl", oldSite + "/a"},
	} {
		rows := []sheet.Row{{Old: parse(t, test.from), Want: sheet.Want{Gone: http.StatusGone}}}

		turns, skipped := look.Plan(rows, []look.Extra{test.extra})
		got := ""

		if len(turns) == 2 && turns[1].As == test.extra {
			got = turns[1].Row.Old.Written()
		}

		if got != test.want || (skipped[test.extra] == 1) != (test.want == "") || turns[0].Row.Old.Written() != test.from {
			t.Errorf("%s of %s = %q, want %q", test.extra, test.from, got, test.want)
		}
	}
}

func TestTakesASpellingOfTheMapOnlyOnce(t *testing.T) {
	t.Parallel()

	rows := []sheet.Row{{Old: parse(t, oldSite+"/a")}, {Old: parse(t, oldSite+"/a/")}}

	turns, skipped := look.Plan(rows, []look.Extra{look.OtherSlash, look.Crawler})
	if len(turns) != 4 || len(skipped) != 0 {
		t.Errorf("%d turns, %v skipped, want both rows as they are and by the crawler", len(turns), skipped)
	}
}
