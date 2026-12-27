package look

import (
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/page"
	"github.com/umpty/redirproof/internal/plain"
)

const (
	// alike is which part of their words two pages with the same title share when they are one page with changing parts.
	alike = 0.5
	// several is how many new addresses with one title, one headline and much of one text are too many to be a coincidence.
	several = 3
	// compared is with how many pages of the same title and headline each one is compared.
	compared = 200
	// spoken is how many words outside links and lists say something about a page.
	spoken = 4
)

// group are the new addresses that show one page, by their key.
type group struct {
	places map[string]*address.Address
	// sorts are the addresses, with those as one that may share a title: the pages of a list, and the versions and languages of a page.
	sorts map[string]bool
	some  []member
	// asked are the pages in a group with one title and headline that were asked for twice, and moving those that change each time.
	asked  []verdict
	moving map[string]*address.Address
	byHead bool
}

// member is a page in a group. The place is where it was seen, and at is the thing that it is about.
type member struct {
	at    *address.Address
	place *address.Address
	page  *page.Page
}

// isSuspect tells whether the group has more than one page in several versions or languages, which can be the same in all.
func (g *group) isSuspect(at *address.Address) bool {
	return len(g.places) > 1 && (len(g.sorts) > 1 || isList(at))
}

// like are the addresses in the group whose pages say much of the same as this one.
func (g *group) like(at *address.Address, one *page.Page) map[string]*address.Address {
	found := map[string]*address.Address{at.Key(): at}
	sorts := map[string]bool{sortOf(at): true}

	for index := range g.some {
		if other := &g.some[index]; saysTheSame(one, other.page) {
			found[other.at.Key()] = other.at
			sorts[sortOf(other.at)] = true
		}
	}

	switch {
	case len(sorts) < several:
		return nil
	case len(found) >= len(g.some):
		return g.places
	default:
		return found
	}
}

func saysTheSame(one, other *page.Page) bool {
	return one.Words >= spoken && other.Words >= spoken && one.Prose.Shares(&other.Prose) >= alike
}

// groups are the pages of all results, by what makes them the same.
type groups map[string]*group

// gather puts the pages where the results ended into groups.
func gather(results []Result) groups {
	all := groups{}

	for index := range results {
		result := &results[index]
		if !result.hasPage() {
			continue
		}

		if one := result.Way.Last.Page; one.HTML && !one.Empty {
			all.add(&member{at: thing(&result.Row.Want.New), place: &result.Row.Want.New, page: one})
		}
	}

	// Of a large group some pages are enough, taken from all over the map.
	for _, one := range all {
		if step := (len(one.some) + compared - 1) / compared; step > 1 {
			some := make([]member, 0, compared)
			for index := 0; index < len(one.some); index += step {
				some = append(some, one.some[index])
			}

			one.some = some
		}
	}

	return all
}

func (r *Result) hasPage() bool {
	return r.Way != nil && r.Way.End == Arrived && r.Way.Last.Page != nil && r.Lands()
}

func (g groups) add(one *member) {
	for _, key := range []string{textKey(one.page), shapeKey(one.page), headOf(one.page)} {
		if g[key] == nil {
			g[key] = &group{places: map[string]*address.Address{}, sorts: map[string]bool{}, byHead: key == headOf(one.page) && one.page.Title+one.page.Headline != ""}
		}

		if g[key].byHead && g[key].places[one.at.Key()] == nil {
			g[key].some = append(g[key].some, *one)
		}

		g[key].places[one.at.Key()] = one.at
		g[key].sorts[sortOf(one.at)] = true
	}
}

// sortOf is the same for addresses that may share a title: the pages of one list, such as /news/page/2 and /shoes?page=3, and
// one page in several languages or versions, such as /en/start and /nl/start. Else it is the address itself.
func sortOf(at *address.Address) string {
	if isList(at) {
		return withoutDigits(at)
	}

	parts := strings.Split(at.Path(), "/")
	for index, part := range parts[:len(parts)-1] {
		if part = strings.ToLower(part); isLanguage(part) || versions().MatchString(part) {
			parts[index] = "*"
		}
	}

	query, _ := at.Query()

	return at.Origin() + strings.Join(parts, "/") + "?" + query
}

// isList tells whether an address is that of a page of a list.
func isList(at *address.Address) bool {
	query, _ := at.Query()
	words := strings.FieldsFunc(strings.ToLower(at.Path()+"&"+query), func(letter rune) bool { return strings.ContainsRune("/&=-_.", letter) })

	return slices.ContainsFunc(words, func(word string) bool {
		return slices.Contains([]string{
			"page", "pages", "paged", "pg", "seite", "pagina", "strona", "strana", "sida", "side", "sivu", "offset", "start", "from",
		}, strings.TrimRight(word, "0123456789"))
	})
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

func textKey(one *page.Page) string  { return "text " + string(one.Text[:]) }
func shapeKey(one *page.Page) string { return "shape " + string(one.Shape[:]) }

func headOf(one *page.Page) string { return "head " + one.Title + "\n" + one.Headline }

// Compare looks for pages that are the same as an error page, or as each other, and for addresses that robots.txt closes.
// It can be called again when results are new.
func (s *Survey) Compare(results []Result, values address.Values) {
	all := gather(results)
	s.settle(all)

	count := newCounts()

	for index := range results {
		result := &results[index]
		s.closed(result, values)

		if result.hasPage() {
			s.doubt(result, all, values, count)
		}
	}

	s.limits = count.text()
}

// counts are pages that pass although something about them is not sure.
type counts struct {
	numbers map[string]bool
	heads   map[string]bool
	queries map[string]bool
}

func newCounts() *counts {
	return &counts{numbers: map[string]bool{}, heads: map[string]bool{}, queries: map[string]bool{}}
}

func (c *counts) text() []string {
	var said []string

	if count := len(c.numbers); count > 0 {
		said = append(said, plain.Count(count, "new address differs", "new addresses differ")+" from another one only in numbers or in the words of the address, "+
			"or in the number in the headline, and passed: a page that says in its own words that such a thing is gone would not be known")
	}

	if count := len(c.heads); count > 0 {
		said = append(said, plain.Count(count, "new address has", "new addresses have")+" the title and headline of another one, and passed because the "+
			"text is another one, or because it is one of two, a page of a list, or the same page in another language or version")
	}

	if count := len(c.queries); count > 0 {
		said = append(said, plain.Count(count, "new address shows", "new addresses show")+" the same page as without the query, and passed")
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

	if s.isMissing(at, one, all, count) {
		result.add(SoftError, shown, "shows the same page as an address that does not exist")
	}

	if s.isStart(at, one, all) {
		result.add(SoftError, shown, "shows the start page")
	}

	if s.hasTextOfStart(at, one) {
		result.add(SamePage, shown, "shows the title, the headline and the text of the start page, with other links or lists")
		result.Group = Group{Name: headOf(one), Head: headOf(one), Text: "the title, the headline and the text of the start page"}
	}

	if found := s.twins(at, one, all, count); found != nil {
		own := thing(at)
		result.add(SamePage, shown, "shows "+found.text+" as "+plain.Count(len(found.others)-1, "other new address", "other new addresses")+
			", such as "+values.Show(another(found.others, own.Key())))
		result.join(found, own, headOf(one))
	}
}

// twins are the other new addresses with the same page, and what is the same.
type twins struct {
	others map[string]*address.Address
	text   string
}

// join says to which group the doubt about a page belongs, because one line is enough for all of them. Addresses that
// differ only by a number, such as /product/7, are one group, also when they have several titles.
func (r *Result) join(found *twins, own *address.Address, head string) {
	name := withoutDigits(own)

	for _, other := range found.others {
		if withoutDigits(other) != name {
			name = head

			break
		}
	}

	r.Group = Group{Name: name, Head: head, Text: found.text + " as others"}
}

func (s *Survey) twins(at *address.Address, one *page.Page, all groups, count *counts) *twins {
	if !one.HTML || one.Empty {
		return nil
	}

	if same := all[textKey(one)]; same.isSuspect(at) {
		return &twins{same.places, "the same text"}
	}

	name := s.name(at, one)

	if same := all[shapeKey(one)]; len(same.places) > 1 {
		if name != page.FullName && same.isSuspect(at) {
			return &twins{same.places, "the same text but for numbers, dates and the words of the address"}
		}

		count.numbers[at.Key()] = true
	}

	if name == page.FullName {
		numbered(at, one, count)

		return nil
	}

	return namesakes(at, one, all, name, count)
}

// numbered counts the pages whose headline has only the number of the address, because an error page can have that too.
func numbered(at *address.Address, one *page.Page, count *counts) {
	bare := at.With("/" + withoutLetters(path.Base(at.Path())))
	if query, asks := at.Query(); asks {
		bare = bare.ReplaceQuery(withoutLetters(query))
	}

	if one.Name(&bare, nil) == page.FullName {
		count.numbers[at.Key()] = true
	}
}

// namesakes are the other new addresses with the same title and headline, when they are likely to be one page.
func namesakes(at *address.Address, one *page.Page, all groups, name page.Name, count *counts) *twins {
	same := all[headOf(one)]
	if one.Title+one.Headline == "" || len(same.places) == 1 {
		return nil
	}

	if !same.isSuspect(at) {
		count.heads[at.Key()] = true

		return nil
	}

	if all.changes(at, one) && len(same.moving) > 1 {
		return &twins{same.moving, "the same title and headline and another text each time"}
	}

	if others := same.like(thing(at), one); name == page.NoName && others != nil {
		return &twins{others, "the same title and headline and most of the text"}
	}

	count.heads[at.Key()] = true

	return nil
}

// name says what of an address its page has in the headline.
func (s *Survey) name(at *address.Address, one *page.Page) page.Name {
	if start := s.starts[at.Origin()]; start != nil {
		return one.Name(at, start.Last.Page)
	}

	return one.Name(at, nil)
}

// versions are the names of directories with the versions of a manual.
//
//nolint:gochecknoglobals // it never changes
var versions = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^(v\d+([._]\w+)*|\d+\.\w+(\.\w+)*|latest|stable|current|main|master|dev|devel|next|nightly)$`)
})

func isRoot(at *address.Address) bool {
	_, asks := at.Query()

	return at.Path() == "/" && !asks
}

func (s *Survey) isMissing(at *address.Address, one *page.Page, all groups, count *counts) bool {
	// The start page exists, and many servers show it for everything that does not.
	if isRoot(at) {
		return false
	}

	return slices.ContainsFunc(s.missing[at.Origin()], func(missing stand) bool {
		if missing.path != "" {
			return missing.isFor(at) && missing.isLike(one, all.changes(at, one)) && !missing.isBase(at, one, count)
		}

		return one.HTML == missing.page.HTML && (missing.page.Shape == one.Shape ||
			sameHead(missing.page, one) && (!s.isEverywhere(at, one, all) || resembles(missing.page, one) || all.changes(at, one)))
	})
}

// isEverywhere tells whether many pages of the site have this title and headline, and then an error page that has them too is
// not known by them.
func (s *Survey) isEverywhere(at *address.Address, one *page.Page, all groups) bool {
	start := s.starts[at.Origin()]

	return start != nil && sameHead(start.Last.Page, one) || len(all[headOf(one)].sorts) >= several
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
func (s *stand) isLike(one *page.Page, changes bool) bool {
	return s.page.Shape == one.Shape ||
		sameHead(s.page, one) && (resembles(s.page, one) || changes) && (s.base == nil || s.base.Shape != s.page.Shape)
}

// resembles compares what two pages with one title say, or all of it when that is not much.
func resembles(one, other *page.Page) bool {
	if one.Words >= spoken && other.Words >= spoken {
		return saysTheSame(one, other)
	}

	return one.Sketch.Shares(&other.Sketch) >= alike
}

// sameHead knows a page by its title and its headline, also when the rest is new each time.
func sameHead(known, one *page.Page) bool {
	return known.HTML && one.HTML && one.Title+one.Headline != "" && known.Title == one.Title && known.Headline == one.Headline
}

// isStart tells whether a page is the start page under another name. A start page for a language is one of its own. The
// title and the headline say little, because on some sites each page has those of the start page: only when both are new
// each time they are one page.
func (s *Survey) isStart(at *address.Address, one *page.Page, all groups) bool {
	start, known := s.starts[at.Origin()]
	if !known || !one.HTML || one.Empty || isStartName(at, &start.Place) {
		return false
	}

	first := start.Last.Page
	if one.Text == first.Text || one.Shape == first.Shape && s.name(at, one) != page.FullName {
		return true
	}

	return sameHead(first, one) && all.changes(at, one) && isStartAgain(first, s.again[start.Place.Key()], one)
}

// hasTextOfStart tells whether a page says what the start page says, and differs only in links or lists.
func (s *Survey) hasTextOfStart(at *address.Address, one *page.Page) bool {
	const enough, all = 10, 0.9

	start, known := s.starts[at.Origin()]
	if !known || isStartName(at, &start.Place) || isList(at) || s.name(at, one) == page.FullName {
		return false
	}

	first := start.Last.Page

	return sameHead(first, one) && one.Words >= enough && one.Prose.Shares(&first.Prose) >= all
}

func isStartName(at, start *address.Address) bool {
	if at.Key() == start.Key() {
		return true
	}

	if _, asks := at.Query(); asks {
		return false
	}

	name := strings.ToLower(path.Clean(at.Path()))
	name = strings.TrimPrefix(name, "/")

	return name == "" || name == "home" || strings.HasPrefix(name, "index.") || isLanguage(name)
}

func withoutLetters(at string) string {
	return strings.Map(func(letter rune) rune {
		if letter >= '0' && letter <= '9' {
			return letter
		}

		return '-'
	}, at)
}

func isLanguage(name string) bool {
	const short, long = 2, 5

	return len(name) == short || len(name) == long && (name[short] == '-' || name[short] == '_')
}
