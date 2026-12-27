package look

import (
	"context"
	"crypto/rand"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/page"
	"github.com/umpty/redirproof/internal/plain"
	"github.com/umpty/redirproof/internal/sheet"
)

// mostParts is in how many parts of one host an address that does not exist is tried.
const mostParts = 50

// nowhere is the start of the name of a page that does not exist. It has no common word, because the words of an address are
// left out when pages are compared.
const nowhere = "redirproof-"

// Survey finds out how the new hosts answer for a page that does not exist. Only then a page can be trusted to be one.
type Survey struct {
	missing map[string][]stand
	starts  map[string]*Way
	barred  map[string]int
	failed  map[string]string
	robots  map[string]*page.Robots
	silent  map[string]string
	first   map[string]address.Address
	left    map[string]int
	follow  *Follower
	probes  []address.Address
	hosts   []string
	lock    sync.Mutex
}

// stand is a page that a server shows in place of one that does not exist.
type stand struct {
	page *page.Page
	// path is the path that it stands for when only the query was wrong. Such a page says nothing about other paths.
	path string
	// base is the page of that path without a query, or nothing.
	base *page.Page
}

// NewSurvey plans one address that does not exist beside the new addresses in each part of each host.
func NewSurvey(follower *Follower, rows []sheet.Row) *Survey {
	survey := &Survey{
		follow: follower, missing: map[string][]stand{}, starts: map[string]*Way{}, barred: map[string]int{}, failed: map[string]string{},
		robots: map[string]*page.Robots{}, silent: map[string]string{}, first: map[string]address.Address{}, left: map[string]int{},
	}
	seen := map[string]bool{}
	count := map[string]int{}

	for index := range rows {
		want := &rows[index].Want
		if want.Gone != 0 {
			continue
		}

		origin := want.New.Origin()
		if part := partOf(&want.New); !seen[part] {
			seen[part] = true
			count[origin]++

			if count[origin] > mostParts {
				survey.left[origin]++

				continue
			}

			survey.probes = append(survey.probes, beside(&want.New))
		}

		if _, known := survey.first[origin]; !known {
			survey.first[origin] = want.New
			survey.hosts = append(survey.hosts, origin)
		}
	}

	return survey
}

// partOf names the part of a site that an address belongs to: its first directory, or its script when it has a query.
func partOf(at *address.Address) string {
	if _, asks := at.Query(); asks {
		return at.Origin() + at.Path() + "?"
	}

	directory, _, found := strings.Cut(strings.Trim(at.Path(), "/"), "/")
	if !found {
		return at.Origin() + "/"
	}

	return at.Origin() + "/" + directory + "/"
}

// beside makes an address like the given one that certainly does not exist.
func beside(at *address.Address) address.Address {
	name := nowhere + strings.ToLower(rand.Text()[:12])

	if query, asks := at.Query(); asks {
		last := strings.LastIndexAny(query, "=&") + 1

		return at.ReplaceQuery(query[:last] + name)
	}

	trimmed := strings.TrimSuffix(at.Path(), "/")
	place := trimmed[:max(0, strings.LastIndexByte(trimmed, '/'))]

	if extension := path.Ext(trimmed); strings.HasPrefix(extension, ".htm") || slices.Contains([]string{".php", ".asp", ".aspx", ".jsp"}, extension) {
		name += extension
	}

	return at.With(place + "/" + name + at.Path()[len(trimmed):])
}

// Ask tries the addresses that do not exist.
func (s *Survey) Ask(ctx context.Context, parallel int) {
	starts := make([]address.Address, 0, len(s.hosts))
	for _, origin := range s.hosts {
		first := s.first[origin]
		start := first.With("/")
		starts = append(starts, start.ReplaceQuery(""))
	}

	spread(ctx, starts, parallel, s.start)
	spread(ctx, s.probes, parallel, s.try)
}

// start looks at the start page, because some servers show that in place of a page that is gone.
func (s *Survey) start(ctx context.Context, at *address.Address) {
	way, err := s.follow.Follow(ctx, at, &ask.Visitor{})

	s.lock.Lock()
	defer s.lock.Unlock()

	if err == nil && way.End == Arrived && way.Last.Page != nil {
		s.starts[at.Origin()] = way
	}
}

// AskAgain tries one more on each host, because a server can start to block while the run goes on.
func (s *Survey) AskAgain(ctx context.Context, parallel int) {
	again := make([]address.Address, 0, len(s.hosts))
	for _, origin := range s.hosts {
		first := s.first[origin]
		again = append(again, beside(&first))
	}

	spread(ctx, again, parallel, s.try)
}

func spread(ctx context.Context, probes []address.Address, parallel int, each func(context.Context, *address.Address)) {
	turns := make(chan address.Address)

	var workers sync.WaitGroup

	for range parallel {
		workers.Go(func() {
			for probe := range turns {
				each(ctx, &probe)
			}
		})
	}

	for index := range probes {
		select {
		case turns <- probes[index]:
		case <-ctx.Done():
		}
	}

	close(turns)
	workers.Wait()
}

func (s *Survey) try(ctx context.Context, probe *address.Address) {
	fact, err := s.follow.Look(ctx, probe, &ask.Visitor{})

	one := stand{}
	if err == nil && fact.Page != nil {
		one = s.compared(ctx, probe, fact.Page)
	}

	s.lock.Lock()
	defer s.lock.Unlock()

	switch {
	case err != nil:
		s.failed[probe.Origin()] = "the run was stopped"
	case fact.Failure != nil:
		s.failed[scope(probe)] = fact.Failure.Text
	case fact.Status == http.StatusForbidden, fact.Status == http.StatusInternalServerError:
		s.barred[probe.Origin()] = fact.Status
	case hides(fact.Status), fact.Status == http.StatusBadGateway, fact.Status == http.StatusGatewayTimeout:
		s.failed[scope(probe)] = "it answers " + strconv.Itoa(fact.Status)
	case fact.Page != nil:
		s.missing[probe.Origin()] = append(s.missing[probe.Origin()], one)
	}
}

// scope is what an answer for an address that does not exist says something about: the site, or one script on it.
func scope(probe *address.Address) string {
	if _, asks := probe.Query(); asks {
		return partOf(probe)
	}

	return probe.Origin()
}

// compared looks at the same path without its query too, to know whether that changes anything.
func (s *Survey) compared(ctx context.Context, probe *address.Address, found *page.Page) stand {
	one := stand{page: found}
	if _, asks := probe.Query(); !asks {
		return one
	}

	one.path = probe.Path()
	bare := probe.ReplaceQuery("")

	if fact, err := s.follow.Look(ctx, &bare, &ask.Visitor{}); err == nil {
		one.base = fact.Page
	}

	return one
}

// Notes says where nobody looked.
func (s *Survey) Notes() []string {
	var said []string

	for _, origin := range s.hosts {
		if status := s.barred[origin]; status != 0 {
			said = append(said, origin+" answers "+strconv.Itoa(status)+" for an address that does not exist, so error pages with status 200 were known by their title only")
		}

		if left := s.left[origin]; left > 0 {
			said = append(said, "tried how "+origin+" answers for a page that does not exist in "+plain.Number(mostParts)+" of its "+
				plain.Number(mostParts+left)+" parts")
		}
	}

	return said
}

// Compare looks for pages that are the same as an error page, or as each other, and for addresses that robots.txt closes.
func (s *Survey) Compare(results []Result, values address.Values) {
	seen := []*Result{}
	same := map[page.Sum]map[string]*address.Address{}

	for index := range results {
		result := &results[index]
		s.closed(result, values)

		if result.Way == nil || result.Way.End != Arrived || result.Way.Last.Page == nil || !result.Arrives() {
			continue
		}

		seen = append(seen, result)

		if one := result.Way.Last.Page; one.HTML && !one.Empty {
			if same[one.Text] == nil {
				same[one.Text] = map[string]*address.Address{}
			}

			same[one.Text][result.Row.Want.New.Key()] = &result.Row.Want.New
		}
	}

	for _, result := range seen {
		s.doubt(result, same[result.Way.Last.Page.Text], values)
	}
}

func (s *Survey) doubt(result *Result, same map[string]*address.Address, values address.Values) {
	shown := values.Show(&result.Way.Place)
	// With --also query the place can have a query that is only a trial.
	at := &result.Row.Want.New

	for _, part := range slices.Compact([]string{at.Origin(), scope(at)}) {
		if reason, failed := s.failed[part]; failed {
			result.add(Unanswered, shown, "cannot be told from an error page: it could not be seen how the site answers for an address that does not exist: "+reason)
		}
	}

	if s.isMissing(at, result.Way.Last.Page) {
		result.add(SoftError, shown, "shows the same page as an address that does not exist")
	}

	if s.isStart(at, result.Way.Last.Page) {
		result.add(SoftError, shown, "shows the start page")
	}

	if len(same) > 1 {
		result.add(SamePage, shown, "shows the same text as "+plain.Count(len(same)-1, "other new address", "other new addresses")+
			", such as "+values.Show(another(same, result.Row.Want.New.Key())))
	}
}

// another is the first of the others in the alphabet, so that the report is the same each time.
func another(all map[string]*address.Address, own string) *address.Address {
	keys := make([]string, 0, len(all))

	for key := range all {
		if key != own {
			keys = append(keys, key)
		}
	}

	return all[slices.Min(keys)]
}

func (s *Survey) isMissing(at *address.Address, one *page.Page) bool {
	// The start page exists, and many servers show it for everything that does not.
	_, asks := at.Query()
	if at.Path() == "/" && !asks {
		return false
	}

	return slices.ContainsFunc(s.missing[at.Origin()], func(missing stand) bool {
		if missing.path != "" {
			return asks && missing.path == at.Path() && missing.isLike(one)
		}

		return one.HTML == missing.page.HTML && (missing.page.Shape == one.Shape || sameHead(missing.page, one))
	})
}

// isLike compares with the page for a query that means nothing. When that is the page without any query, the script passes
// over what it does not know, as a list does with a page number, and then its title says nothing.
func (s *stand) isLike(one *page.Page) bool {
	return s.page.Shape == one.Shape ||
		s.page.HTML && one.HTML && sameHead(s.page, one) && (s.base == nil || s.base.Shape != s.page.Shape)
}

// sameHead knows an error page by its title and its headline, also when the rest is new each time.
func sameHead(missing, one *page.Page) bool {
	return one.Title+one.Headline != "" && missing.Title == one.Title && missing.Headline == one.Headline
}

// isStart tells whether a page is the start page under another name. A start page for a language is one of its own.
func (s *Survey) isStart(at *address.Address, one *page.Page) bool {
	start, known := s.starts[at.Origin()]
	if !known || !one.HTML || one.Empty || start.Place.Key() == at.Key() {
		return false
	}

	name := strings.ToLower(strings.Trim(at.Path(), "/"))
	if _, asks := at.Query(); !asks && (name == "" || name == "home" || strings.HasPrefix(name, "index.") || isLanguage(name)) {
		return false
	}

	return one.Text == start.Last.Page.Text
}

func isLanguage(name string) bool {
	const short, long = 2, 5

	return len(name) == short || len(name) == long && (name[short] == '-' || name[short] == '_')
}
