package look_test

import (
	"strings"
	"testing"

	"github.com/umpty/redirproof/internal/look"
	"github.com/umpty/redirproof/internal/sheet"
)

func robots(t *testing.T, site server) string {
	t.Helper()

	site["*"] = "404"
	site[oldSite+"/a"] = "301 " + goal
	site[goal] = "page <h1>B</h1>"

	rows := []sheet.Row{{Old: parse(t, oldSite+"/a"), Want: sheet.Want{New: parse(t, goal)}}}
	follower := look.NewFollower(known(rows), nil)
	follower.Use(site)

	survey := look.NewSurvey(follower, rows)
	results := look.Walk(t.Context(), follower, as(rows), &look.Rules{Redirects: 1}, 1, func() {})
	survey.AskRobots(t.Context(), results, 1)
	survey.Compare(results, nil)

	found := make([]string, 0, len(results[0].Findings))
	for index := range results[0].Findings {
		found = append(found, string(results[0].Findings[index].Kind)+" "+results[0].Findings[index].Sentence())
	}

	return strings.Join(found, "; ")
}

func TestSeesWhatRobotsTxtCloses(t *testing.T) {
	t.Parallel()

	const everything = "page User-agent: *\nDisallow: /"

	for _, test := range []struct {
		name string
		site server
		want string
	}{
		{"none", server{}, ""},
		{"the old site", server{oldSite + "/robots.txt": everything}, "robots is closed for search engines by /robots.txt"},
		{
			"the new site",
			server{newSite + "/robots.txt": everything},
			"robots leads to https://new.example/b, which is closed for search engines by /robots.txt",
		},
		{
			"a file that moved too",
			server{oldSite + "/robots.txt": "301 " + newSite + "/robots.txt", newSite + "/robots.txt": everything},
			"robots is closed for search engines by /robots.txt; robots leads to https://new.example/b, which is closed",
		},
		{
			"a file under another name",
			server{newSite + "/robots.txt": "301 /robots-live.txt", newSite + "/robots-live.txt": everything},
			"robots leads to https://new.example/b, which is closed",
		},
		{"no answer", server{oldSite + "/robots.txt": "fail silent"}, "unanswered may be closed for search engines: /robots.txt gave no answer: because"},
		{"an error", server{oldSite + "/robots.txt": "500"}, "unanswered may be closed for search engines"},
		{"elsewhere", server{oldSite + "/robots.txt": "301 https://evil.example/"}, "leads to a host that is not in the map"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if got := robots(t, test.site); !strings.Contains(got, test.want) || test.want == "" && got != "" {
				t.Errorf("found %q, want %q", got, test.want)
			}
		})
	}
}
