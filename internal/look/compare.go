package look

import (
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/page"
	"github.com/umpty/redirproof/internal/plain"
)

const (
	// alike is which part of their words two pages with the same title share when they are one page with changing parts.
	alike = 0.5
	// several is how many new addresses with one title and one headline are too many to be a coincidence.
	several = 3
	// compared is with how many pages of the same title and no headline each one is compared.
	compared = 200
)

// group are the new addresses that show one page, by their key.
type group struct {
	places map[string]*address.Address
	// sorts are the addresses, with the pages of one list as one, because those have one title.
	sorts map[string]bool
	some  []member
}

type member struct {
	at   *address.Address
	page *page.Page
}

// like are the addresses in the group whose pages look like this one. A headline is enough, and else it is the text.
func (g *group) like(at *address.Address, one *page.Page) map[string]*address.Address {
	if one.Headline != "" {
		return g.places
	}

	found := map[string]*address.Address{at.Key(): at}

	for index := range g.some {
		if other := &g.some[index]; one.Sketch.Shares(&other.page.Sketch) >= alike {
			found[other.at.Key()] = other.at
		}
	}

	return found
}

// groups are the pages of all results, by what makes them the same.
type groups map[string]*group

func (g groups) add(one *page.Page, at *address.Address) {
	for _, key := range []string{textKey(one), shapeKey(one), headOf(one)} {
		if g[key] == nil {
			g[key] = &group{places: map[string]*address.Address{}, sorts: map[string]bool{}}
		}

		if len(g[key].some) < compared && g[key].places[at.Key()] == nil {
			g[key].some = append(g[key].some, member{at: at, page: one})
		}

		g[key].places[at.Key()] = at
		g[key].sorts[sortOf(at)] = true
	}
}

func withoutDigits(at *address.Address) string {
	query, _ := at.Query()

	return at.Origin() + strings.Map(func(letter rune) rune {
		if letter >= '0' && letter <= '9' {
			return -1
		}

		return letter
	}, at.Path()+"?"+query)
}

// sortOf is the same for the pages of one list, such as /news/page/2 and /shoes?page=3, and else the address itself.
func sortOf(at *address.Address) string {
	query, _ := at.Query()
	words := strings.FieldsFunc(strings.ToLower(at.Path()+"&"+query), func(letter rune) bool { return strings.ContainsRune("/&=-_.", letter) })

	if !slices.ContainsFunc(words, func(word string) bool {
		return slices.Contains([]string{
			"page", "pages", "paged", "pg", "seite", "pagina", "strona", "strana", "sida", "side", "sivu", "offset", "start", "from",
		}, strings.TrimRight(word, "0123456789"))
	}) {
		return at.Key()
	}

	return withoutDigits(at)
}

func textKey(one *page.Page) string  { return "text " + string(one.Text[:]) }
func shapeKey(one *page.Page) string { return "shape " + string(one.Shape[:]) }

func headOf(one *page.Page) string { return "head " + one.Title + "\n" + one.Headline }

// Compare looks for pages that are the same as an error page, or as each other, and for addresses that robots.txt closes.
// It can be called again when results are new.
func (s *Survey) Compare(results []Result, values address.Values) {
	seen := []*Result{}
	all := groups{}
	s.limits = nil

	for index := range results {
		result := &results[index]
		s.closed(result, values)

		if result.Way == nil || result.Way.End != Arrived || result.Way.Last.Page == nil || !result.Lands() {
			continue
		}

		seen = append(seen, result)

		if one := result.Way.Last.Page; one.HTML && !one.Empty {
			all.add(one, thing(&result.Row.Want.New))
		}
	}

	count := newCounts()
	for _, result := range seen {
		s.doubt(result, all, values, count)
	}

	s.limits = count.text()
}

// counts are pages that pass although something about them is not sure.
type counts struct {
	numbers map[string]bool
	heads   map[string]bool
	queries map[string]bool
	frames  map[string]bool
}

func newCounts() *counts {
	return &counts{numbers: map[string]bool{}, heads: map[string]bool{}, queries: map[string]bool{}, frames: map[string]bool{}}
}

func (c *counts) text() []string {
	var said []string

	if count := len(c.numbers); count > 0 {
		said = append(said, plain.Count(count, "new address shows", "new addresses show")+
			" the same text as another one but for numbers and the words of the address, and passed because the headline names the address")
	}

	if count := len(c.heads); count > 0 {
		said = append(said, plain.Count(count, "new address has", "new addresses have")+
			" the title and headline of another one with another text, and passed because it is one of two, or of the pages of a list")
	}

	if count := len(c.queries); count > 0 {
		said = append(said, plain.Count(count, "new address shows", "new addresses show")+" the same page as without the query, and passed")
	}

	if count := len(c.frames); count > 0 {
		said = append(said, plain.Count(count, "new address has", "new addresses have")+
			" the title and headline that are on every page of the site, so an error page with new text each time would not be known")
	}

	return said
}

func (s *Survey) doubt(result *Result, all groups, values address.Values, count *counts) {
	shown := values.Show(&result.Way.Place)
	one := result.Way.Last.Page
	// With --also query the place can have a query that is only a trial.
	at := &result.Row.Want.New

	for _, part := range slices.Compact([]string{at.Origin(), scope(at)}) {
		if reason, failed := s.failed[part]; failed {
			result.add(Unanswered, shown, "cannot be told from an error page: it could not be seen how the site answers for an address that does not exist: "+reason)
		}
	}

	if s.isMissing(at, one, count) {
		result.add(SoftError, shown, "shows the same page as an address that does not exist")
	}

	if s.isStart(at, one) {
		result.add(SoftError, shown, "shows the start page")
	}

	if s.frames[at.Origin()][headOf(one)] && !isRoot(at) {
		count.frames[at.Key()] = true
	}

	if others, text := s.twins(at, one, all, count); others != nil {
		result.add(SamePage, shown, "shows "+text+" as "+plain.Count(len(others)-1, "other new address", "other new addresses")+
			", such as "+values.Show(another(others, thing(at).Key())))
	}
}

// twins are the other new addresses with the same page, and what is the same.
func (s *Survey) twins(at *address.Address, one *page.Page, all groups, count *counts) (others map[string]*address.Address, text string) {
	if !one.HTML || one.Empty {
		return nil, ""
	}

	if same := all[textKey(one)]; len(same.places) > 1 {
		return same.places, "the same text"
	}

	if same := all[shapeKey(one)]; len(same.places) > 1 {
		if !one.Named {
			return same.places, "the same text but for numbers, dates and the words of the address"
		}

		count.numbers[at.Key()] = true
	}

	return s.namesakes(at, one, all, count)
}

// namesakes are the other new addresses with the same title and headline, when those are too many to be a coincidence and no list.
func (s *Survey) namesakes(at *address.Address, one *page.Page, all groups, count *counts) (others map[string]*address.Address, text string) {
	if one.Named || s.frames[at.Origin()][headOf(one)] || one.Title+one.Headline == "" {
		return nil, ""
	}

	same := all[headOf(one)]

	others = same.like(thing(at), one)
	if len(others) == 1 {
		return nil, ""
	}

	if len(others) < several || len(same.sorts) < several {
		count.heads[at.Key()] = true

		return nil, ""
	}

	return others, "the same title and headline"
}

// isLikely tells whether two pages are one with other parts each time, such as a list of products or a counter.
func (s *Survey) isLikely(origin string, known, one *page.Page) bool {
	return sameHead(known, one) && !s.frames[origin][headOf(one)] && (one.Headline != "" || known.Sketch.Shares(&one.Sketch) >= alike)
}

func isRoot(at *address.Address) bool {
	_, asks := at.Query()

	return at.Path() == "/" && !asks
}

func (s *Survey) isMissing(at *address.Address, one *page.Page, count *counts) bool {
	// The start page exists, and many servers show it for everything that does not.
	if isRoot(at) {
		return false
	}

	return slices.ContainsFunc(s.missing[at.Origin()], func(missing stand) bool {
		if missing.path != "" {
			return missing.isFor(at) && missing.isLike(one) && !missing.isBase(at, one, count)
		}

		return one.HTML == missing.page.HTML && (missing.page.Shape == one.Shape || s.isLikely(at.Origin(), missing.page, one))
	})
}

func (s *stand) isFor(at *address.Address) bool {
	_, asks := at.Query()

	return asks && s.path == at.Path()
}

// isBase tells whether a page is there without the query too, and the script passes over a query such as ?ref=menu.
func (s *stand) isBase(at *address.Address, one *page.Page, count *counts) bool {
	if s.base == nil || s.base.Shape != one.Shape || namesThing(at) {
		return false
	}

	count.queries[at.Key()] = true

	return true
}

// namesThing tells whether a query says which thing a script has to show, such as id=7, and not how or for whom.
func namesThing(at *address.Address) bool {
	query, _ := at.Query()

	for part := range strings.SplitSeq(query, "&") {
		name, value, _ := strings.Cut(part, "=")
		name = strings.ToLower(name)

		if readable, err := url.QueryUnescape(name); err == nil {
			name = readable
		}

		if strings.ContainsAny(value, "0123456789") || strings.HasSuffix(name, "id") || value == "" || slices.Contains([]string{
			"p", "page", "post", "product", "item", "article", "sku", "cat", "category", "nr", "no", "name", "slug", "path", "title", "file", "doc", "route", "r", "q", "s",
		}, strings.Trim(name, "[]")) {
			return true
		}
	}

	return false
}

// thing is the address without a query that names nothing: /about?ref=menu is /about.
func thing(at *address.Address) *address.Address {
	if _, asks := at.Query(); !asks || namesThing(at) {
		return at
	}

	bare := at.ReplaceQuery("")

	return &bare
}

// isLike compares with the page for a query that means nothing. When that is the page without any query, the script passes
// over what it does not know, as a list does with a page number, and then its title says nothing.
func (s *stand) isLike(one *page.Page) bool {
	return s.page.Shape == one.Shape ||
		s.page.HTML && one.HTML && sameHead(s.page, one) && (s.base == nil || s.base.Shape != s.page.Shape)
}

// sameHead knows a page by its title and its headline, also when the rest is new each time.
func sameHead(known, one *page.Page) bool {
	return known.HTML && one.HTML && one.Title+one.Headline != "" && known.Title == one.Title && known.Headline == one.Headline
}

// isStart tells whether a page is the start page under another name. A start page for a language is one of its own.
func (s *Survey) isStart(at *address.Address, one *page.Page) bool {
	start, known := s.starts[at.Origin()]
	if !known || !one.HTML || one.Empty || start.Place.Key() == at.Key() || isStartName(at) {
		return false
	}

	first := start.Last.Page

	return one.Text == first.Text || one.Shape == first.Shape && !one.Named || s.isLikely(at.Origin(), first, one)
}

func isStartName(at *address.Address) bool {
	if _, asks := at.Query(); asks {
		return false
	}

	name := strings.ToLower(path.Clean(at.Path()))
	name = strings.TrimPrefix(name, "/")

	return name == "" || name == "home" || strings.HasPrefix(name, "index.") || isLanguage(name)
}

func isLanguage(name string) bool {
	const short, long = 2, 5

	return len(name) == short || len(name) == long && (name[short] == '-' || name[short] == '_')
}
