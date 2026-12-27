package look_test

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/look"
	"github.com/umpty/redirproof/internal/sheet"
)

const (
	oldSite = "http://old.example"
	newSite = "https://new.example"
	goal    = newSite + "/b"
	wwwA    = "http://www.old.example/a"
)

const (
	loop       = string(look.LoopKind)
	dead       = string(look.Dead)
	wrong      = string(look.Wrong)
	slash      = string(look.Slash)
	chain      = string(look.Chain)
	unmoved    = string(look.Unmoved)
	temporary  = string(look.Temporary)
	blocked    = string(look.Blocked)
	softError  = string(look.SoftError)
	unanswered = string(look.Unanswered)
)

func kind(name string) http.Header { return http.Header{"Content-Type": {name}} }

// server answers with the status and the Location that stand in the map. What is not there is a page.
type server map[string]string

func (s server) Get(_ context.Context, to *address.Address, _ *ask.Visitor) (*ask.Answer, error) {
	said, known := s[to.Written()]
	if !known {
		said, known = s.other(to)
	}

	if !known {
		return &ask.Answer{
			Status: http.StatusOK, Header: kind("text/html"), Page: true, Body: []byte("<h1>Page</h1>" + to.Written()),
		}, nil
	}

	status, target, _ := strings.Cut(said, " ")
	if status == "fail" {
		return &ask.Answer{Failure: &ask.Failure{Kind: ask.Kind(target), Text: "because"}}, nil
	}

	answer := &ask.Answer{Header: http.Header{}}
	if status == "file" {
		return &ask.Answer{Status: http.StatusOK, Header: kind("application/json"), Body: []byte(target)}, nil
	}

	if status == "page" {
		return &ask.Answer{Status: http.StatusOK, Header: kind("text/html"), Page: true, Body: []byte(target)}, nil
	}

	for _, digit := range status {
		answer.Status = 10*answer.Status + int(digit-'0')
	}

	if target != "" {
		answer.Header["Location"] = strings.Split(target, " | ")
	}

	return answer, nil
}

// other is the answer for what the map of the server does not have.
func (s server) other(to *address.Address) (said string, known bool) {
	said, known = s["*"]
	if _, asks := to.Query(); asks && s["query"] != "" {
		said = s["query"]
	}

	plain, err := url.PathUnescape(to.Path())
	if err != nil {
		plain = err.Error()
	}

	return strings.NewReplacer("{path}", to.Path(), "{random}", letters(rand.Text()), "{plain}", plain).Replace(said), known
}

// letters is a word without digits, because those are left out when pages are compared.
func letters(word string) string {
	return strings.Map(func(letter rune) rune {
		if letter >= '0' && letter <= '9' {
			return letter - '0' + 'a'
		}

		return letter
	}, word)
}

func parse(t *testing.T, text string) address.Address {
	t.Helper()

	parsed, err := address.Parse(text)
	if err != nil {
		t.Fatal(err)
	}

	return parsed
}

// as takes every row once, as it is written.
func as(rows []sheet.Row) []look.Turn {
	turns, _ := look.Plan(rows, nil)

	return turns
}

// known are all addresses of the rows.
func known(rows []sheet.Row) []address.Address {
	all := make([]address.Address, 0, 2*len(rows))
	for index := range rows {
		all = append(all, rows[index].Old, rows[index].Want.New)
	}

	return all
}

func judge(t *testing.T, asker look.Asker, from, target string, redirects int) (kinds, texts string) {
	t.Helper()

	row := sheet.Row{Old: parse(t, from)}
	known := []address.Address{row.Old, parse(t, newSite)}

	switch target {
	case "410":
		row.Want.Gone = http.StatusGone
	case "404":
		row.Want.Gone = http.StatusNotFound
	default:
		row.Want.New = parse(t, target)
	}

	follower := look.NewFollower(known, []string{"extra.example"})
	follower.Use(asker)

	way, err := follower.Follow(t.Context(), &row.Old, &ask.Visitor{})
	if err != nil {
		t.Fatal(err)
	}

	values := address.Values{}
	values.Add(&row.Old)
	values.Add(&row.Want.New)

	rules := &look.Rules{Redirects: redirects, Values: values}

	findings := rules.Judge(way, &row.Want)
	kind, text := make([]string, 0, len(findings)), make([]string, 0, len(findings))

	for _, finding := range findings {
		kind = append(kind, string(finding.Kind))
		text = append(text, finding.Sentence())
	}

	return strings.Join(kind, " "), strings.Join(text, "; ")
}

type trial struct {
	name  string
	site  server
	old   string
	goal  string
	kinds string
	text  string
}

func (test *trial) run(t *testing.T) {
	t.Helper()

	if test.old == "" {
		test.old = oldSite + "/a"
	}

	if test.goal == "" {
		test.goal = goal
	}

	kinds, texts := judge(t, test.site, test.old, test.goal, 1)
	if kinds != test.kinds || !strings.Contains(texts, test.text) || strings.Contains(texts, "s3cret") {
		t.Errorf("found %q: %q, want %q: %q", kinds, texts, test.kinds, test.text)
	}
}

func TestReadsThePageAtTheEnd(t *testing.T) {
	t.Parallel()

	for _, test := range []trial{
		{name: "refresh in place of a redirect", site: server{oldSite + "/a": "page <meta http-equiv=refresh content='0;url=" + goal + "'>"}, kinds: unmoved, text: "which is no redirect"},
		{name: "old is a robot check", site: server{oldSite + "/a": "page <title>Just a moment...</title>"}, kinds: unanswered, text: "Just a moment"},
		{name: "refresh to elsewhere", site: server{oldSite + "/a": "301 " + goal, goal: "page <meta http-equiv=refresh content='0;url=/c?t=s3cret'>x"}, kinds: "refresh", text: "/c?t=***"},
		{name: "canonical", site: server{oldSite + "/a": "301 " + goal, goal: "page <link rel=canonical href=/c>x"}, kinds: "canonical", text: "calls https://new.example/c the original"},
		{name: "noindex", site: server{oldSite + "/a": "301 " + goal, goal: "page <meta name=robots content=noindex>x"}, kinds: "noindex"},
		{name: "error page", site: server{oldSite + "/a": "301 " + goal, goal: "page <title>Page not found</title>x"}, kinds: softError, text: `calls itself "Page not found"`},
		{name: "robot check", site: server{oldSite + "/a": "301 " + goal, goal: "page <title>Attention Required!</title>x"}, kinds: blocked},
		{name: "nothing to see", site: server{oldSite + "/a": "301 " + goal, goal: "page <div id=root></div>"}, kinds: "empty"},
		{name: "page in place of a file", site: server{oldSite + "/a": "301 " + goal + ".pdf"}, goal: goal + ".pdf", kinds: softError, text: "not the file"},
		{name: "page with the name of a file", site: server{oldSite + "/a": "301 " + goal + ".js"}, goal: goal + ".js"},
		{name: "secret in a title", site: server{oldSite + "/a": "301 " + goal, goal: "page <title>Not found: /b?x=&t=s3cret&u=s3cret</title>x"}, kinds: softError, text: `calls itself "Not found: /b?x=&t=***&u=***"`},
		{name: "unclear canonical", site: server{oldSite + "/a": "301 " + goal, goal: "page <link rel=canonical href=https:///c>x"}, kinds: unanswered, text: "an original address that cannot be read"},
		{name: "unclear refresh", site: server{oldSite + "/a": "301 " + goal, goal: "page <meta http-equiv=refresh content='0;url=https:///c'>x"}, kinds: unanswered, text: "a refresh to an address"},
		{name: "too deep", site: server{oldSite + "/a": "301 " + goal, goal: "page " + strings.Repeat("<div>", 600) + "x"}, kinds: "unanswered empty", text: "too deep"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			test.run(t)
		})
	}
}

func TestJudgesTheWay(t *testing.T) {
	t.Parallel()

	for _, test := range []trial{
		{name: "301", site: server{oldSite + "/a": "301 " + goal}},
		{name: "308", site: server{oldSite + "/a": "308 " + goal}},
		{name: "other spelling", site: server{oldSite + "/a": "301 HTTPS://NEW.example:443/%62"}},
		{name: "own fragment", site: server{oldSite + "/a": "301 " + goal + "#x"}},
		{name: "wanted fragment", site: server{oldSite + "/a": "301 " + goal + "#x"}, goal: goal + "#x"},
		{name: "stays", old: goal},
		{name: "gone", site: server{oldSite + "/a": "410"}, goal: "410"},
		{name: "gone with 404", site: server{oldSite + "/a": "404"}, goal: "404"},

		{name: "302", site: server{oldSite + "/a": "302 " + goal}, kinds: temporary, text: "answers 302"},
		{name: "303", site: server{oldSite + "/a": "303 " + goal}, kinds: temporary, text: "answers 303"},
		{name: "307", site: server{oldSite + "/a": "307 " + goal}, kinds: temporary, text: "answers 307"},
		{
			name: "300", site: server{oldSite + "/a": "300 " + goal}, kinds: dead, text: "answers 300",
		},
		{
			name:  "chain over www and https",
			site:  server{oldSite + "/a": "301 http://www.old.example/a", wwwA: "301 " + goal},
			kinds: chain, text: "takes 2 redirects, at most 1 is allowed: http://www.old.example/a, " + goal,
		},
		{
			name:  "chain with a temporary step",
			site:  server{oldSite + "/a": "301 /c", oldSite + "/c": "302 " + goal},
			kinds: "chain temporary", text: "leads to http://old.example/c, which answers 302",
		},
		{name: "home page", site: server{oldSite + "/a": "301 " + newSite}, kinds: wrong, text: "goes to https://new.example/, expected " + goal},
		{name: "http in place of https", site: server{oldSite + "/a": "301 http://new.example/b"}, kinds: wrong, text: "goes to http://new.example/b"},
		{name: "upper case", site: server{oldSite + "/a": "301 " + newSite + "/B"}, kinds: wrong, text: "/B"},
		{name: "extra query", site: server{oldSite + "/a": "301 " + goal + "?from=s3cret"}, kinds: wrong, text: "/b?from=***, expected"},
		{name: "slash", site: server{oldSite + "/a": "301 " + goal + "/"}, kinds: slash, text: "goes to " + goal + "/, expected"},
		{name: "no slash", site: server{oldSite + "/a": "301 " + goal}, goal: goal + "/", kinds: slash, text: "goes to " + goal + ", expected"},
		{name: "lost fragment", site: server{oldSite + "/a": "301 " + goal}, goal: goal + "#x", kinds: wrong, text: "expected #x"},
		{name: "no redirect", kinds: unmoved, text: "answers itself, expected a redirect to " + goal},
		{name: "old is dead", site: server{oldSite + "/a": "404"}, kinds: dead, text: "answers 404"},
		{name: "new is dead", site: server{oldSite + "/a": "301 " + goal, goal: "404"}, kinds: dead, text: "leads to " + goal + ", which answers 404"},
		{name: "new is empty", site: server{oldSite + "/a": "301 " + goal, goal: "204"}, kinds: dead, text: "answers 204"},
		{name: "wrong and dead", site: server{oldSite + "/a": "301 " + newSite, newSite + "/": "500"}, kinds: "dead wrong", text: "answers 500"},
		{name: "itself", site: server{oldSite + "/a": "301 /a"}, kinds: loop, text: "circles"},
		{name: "circle", site: server{oldSite + "/a": "301 /b", oldSite + "/b": "301 /a"}, kinds: loop, text: "circles"},
		{name: "outside", site: server{oldSite + "/a": "301 https://evil.example/b?t=s3cret"}, kinds: wrong, text: "no host of the map"},
		{name: "inside a network", site: server{oldSite + "/a": "301 http://169.254.169.254/latest"}, kinds: wrong, text: "was not followed"},
		{name: "extra host", site: server{oldSite + "/a": "301 http://extra.example/", "http://extra.example/": "301 " + goal}, kinds: chain},
		{name: "no Location", site: server{oldSite + "/a": "301"}, kinds: dead, text: "without saying where to"},
		{name: "two Locations", site: server{oldSite + "/a": "301 " + goal + " | /c"}, kinds: dead, text: "more than one address"},
		{name: "mail", site: server{oldSite + "/a": "301 mailto:x@new.example"}, kinds: dead, text: "neither http nor https"},
		{name: "password", site: server{oldSite + "/a": "301 " + strings.Replace(goal, "//", "//a:s3cret@", 1)}, kinds: dead, text: "holds a user name"},

		{name: "gone but a page", goal: "410", kinds: unmoved, text: "expected 410"},
		{name: "gone with another status", site: server{oldSite + "/a": "404"}, goal: "410", kinds: dead, text: "answers 404, expected 410"},
		{name: "gone but moved", site: server{oldSite + "/a": "301 " + newSite}, goal: "410", kinds: "wrong chain", text: "expected 410"},
		{name: "gone after a step", site: server{oldSite + "/a": "301 /b", oldSite + "/b": "410"}, goal: "410", kinds: chain, text: "none is allowed"},

		{name: "login", site: server{oldSite + "/a": "301 " + goal, goal: "401"}, kinds: unanswered, text: "the page was not seen"},
		{name: "block", site: server{oldSite + "/a": "403"}, kinds: unanswered, text: "answers 403"},
		{name: "busy", site: server{oldSite + "/a": "301 " + goal, goal: "503"}, kinds: unanswered, text: "answers 503"},
		{name: "silent", site: server{oldSite + "/a": "fail silent"}, kinds: unanswered, text: "gives no answer: because"},
		{name: "silent target", site: server{oldSite + "/a": "301 " + goal, goal: "fail limited"}, kinds: unanswered, text: "leads to " + goal + ", which gives no answer"},
		{name: "silent wrong target", site: server{oldSite + "/a": "301 /c", oldSite + "/c": "fail gave up"}, kinds: "wrong unanswered"},
		{name: "certificate", site: server{oldSite + "/a": "301 " + goal, goal: "fail certificate"}, kinds: dead, text: "cannot be opened"},
		{name: "no host", site: server{oldSite + "/a": "fail no host"}, kinds: dead, text: "cannot be opened"},
		{name: "private", site: server{oldSite + "/a": "fail private"}, kinds: unanswered, text: "name it with --connect"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			test.run(t)
		})
	}
}

func TestAllowsAsManyRedirectsAsAsked(t *testing.T) {
	t.Parallel()

	site := server{
		oldSite + "/a": "301 https://old.example/a", "https://old.example/a": "301 " + newSite + "/b",
		oldSite + "/c": "301 https://old.example/c", "https://old.example/c": "410",
	}

	for goal, from := range map[string]string{newSite + "/b": oldSite + "/a", "410": oldSite + "/c"} {
		if kinds, text := judge(t, site, from, goal, 1); kinds != chain {
			t.Errorf("with 1 redirect: %q: %s", kinds, text)
		}

		if kinds, text := judge(t, site, from, goal, 2); kinds != "" {
			t.Errorf("with 2 redirects: %q: %s", kinds, text)
		}
	}
}

func TestTakesAnyDifferenceForAll(t *testing.T) {
	t.Parallel()

	answer := &ask.Answer{Status: http.StatusMovedPermanently, Header: http.Header{"Location": {goal}, "Vary": {"Accept-Encoding, *"}}}
	follower := look.NewFollower([]address.Address{parse(t, oldSite), parse(t, newSite)}, nil)
	follower.Use(fixed{answer})

	from := parse(t, oldSite+"/a")

	fact, err := follower.Look(t.Context(), &from, &ask.Visitor{})
	if err != nil || strings.Join(fact.Varies, " ") != "user-agent accept-language cookie" {
		t.Errorf("varies = %q, %v", fact.Varies, err)
	}
}

type fixed struct{ answer *ask.Answer }

func (f fixed) Get(context.Context, *address.Address, *ask.Visitor) (*ask.Answer, error) {
	return f.answer, nil
}

func TestStopsAfterTenRedirects(t *testing.T) {
	t.Parallel()

	site := server{}
	for letter := 'a'; letter < 'z'; letter++ {
		site[oldSite+"/"+string(letter)] = "301 /" + string(letter+1)
	}

	if kinds, text := judge(t, site, oldSite+"/a", oldSite+"/z", 10); kinds != loop || !strings.Contains(text, "after 10 redirects") {
		t.Errorf("found %q: %s", kinds, text)
	}
}

type counter struct {
	server server
	asked  atomic.Int32
}

func (c *counter) Get(ctx context.Context, to *address.Address, as *ask.Visitor) (*ask.Answer, error) {
	c.asked.Add(1)

	return c.server.Get(ctx, to, as)
}

func TestAsksForAnAddressOnlyOnceAndKeepsTheOrder(t *testing.T) {
	t.Parallel()

	const many = 200

	site := &counter{server: server{}}
	rows := make([]sheet.Row, many)

	for index := range rows {
		rows[index] = sheet.Row{Line: index, Old: parse(t, oldSite+"/"+strings.Repeat("x", index)), Want: sheet.Want{New: parse(t, newSite)}}
		site.server[rows[index].Old.Written()] = "301 " + newSite
	}

	follower := look.NewFollower([]address.Address{rows[0].Old, rows[0].Want.New}, nil)
	follower.Use(site)

	var passed atomic.Int32

	results := look.Walk(t.Context(), follower, as(rows), &look.Rules{Redirects: 1}, 8, func() { passed.Add(1) })

	for index := range results {
		if results[index].Row.Line != index || results[index].Way == nil || len(results[index].Findings) != 0 {
			t.Errorf("result %d = %+v", index, results[index])
		}
	}

	if asked := site.asked.Load(); asked != many+1 || passed.Load() != many {
		t.Errorf("asked %d times, want %d, and passed %d", asked, many+1, passed.Load())
	}
}

var errStopped = errors.New("stopped")

type stopping struct{ cancel context.CancelFunc }

func (s stopping) Get(context.Context, *address.Address, *ask.Visitor) (*ask.Answer, error) {
	s.cancel()

	return nil, errStopped
}

func TestLeavesTheRestWhenItIsStopped(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())

	rows := make([]sheet.Row, 50)
	for index := range rows {
		rows[index].Old = parse(t, oldSite+"/a")
		rows[index].Line = index
	}

	follower := look.NewFollower([]address.Address{rows[0].Old}, nil)
	follower.Use(stopping{cancel})

	for index, result := range look.Walk(ctx, follower, as(rows), &look.Rules{}, 2, func() {}) {
		if result.Way != nil || result.Row.Line != index {
			t.Errorf("result %d = %+v, want none", index, result)
		}
	}
}
