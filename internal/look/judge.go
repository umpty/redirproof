package look

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/page"
	"github.com/umpty/redirproof/internal/plain"
	"github.com/umpty/redirproof/internal/sheet"
)

// Kind is the sort of a finding.
type Kind string

const (
	// Wrong leads to another address than the map says.
	Wrong Kind = "wrong"
	// Dead ends at an error.
	Dead Kind = "dead"
	// LoopKind never ends.
	LoopKind Kind = "loop"
	// Unmoved answers itself instead of leading on.
	Unmoved Kind = "unmoved"
	// Slash leads to the right address but for the slash at its end.
	Slash Kind = "slash"
	// Chain takes more redirects than allowed.
	Chain Kind = "chain"
	// Temporary has a redirect that does not count as a move.
	Temporary Kind = "temporary"
	// Refresh is a page that sends its visitors on.
	Refresh Kind = "refresh"
	// Canonical is a page that calls another address the original.
	Canonical Kind = "canonical"
	// NoIndex is a page that search engines are told to leave out.
	NoIndex Kind = "noindex"
	// SoftError looks like an error page, although it says 200.
	SoftError Kind = "soft-404"
	// SamePage shows the text of another new address.
	SamePage Kind = "same-page"
	// Empty has nothing to see.
	Empty Kind = "empty"
	// Depends is a redirect that says that others may be sent elsewhere.
	Depends Kind = "depends"
	// RobotsKind is an address on the way that robots.txt closes for search engines.
	RobotsKind Kind = "robots"
	// Blocked is a page for robots, or a site that is closed.
	Blocked Kind = "blocked"
	// Lost is a known address that the map does not have.
	Lost Kind = "lost"
	// Spelling is a known address that the map has in another spelling, and that nobody looked at.
	Spelling Kind = "spelling"
	// Unread is a line in a file with known addresses that cannot be read.
	Unread Kind = "unread"
	// Unanswered could not be looked at.
	Unanswered Kind = "unanswered"
)

// Kinds are all kinds, the most serious first.
func Kinds() []Kind {
	return []Kind{LoopKind, Dead, Wrong, Unmoved, Slash, Chain, Temporary, Refresh, Canonical, NoIndex, RobotsKind, Lost, Unanswered, Blocked, SoftError, SamePage, Empty, Depends, Spelling, Unread}
}

// Certain tells whether a finding of this kind is a fault. The other kinds only say that nobody can be sure.
func (k Kind) Certain() bool {
	return !slices.Contains([]Kind{Unanswered, Blocked, SoftError, SamePage, Empty, Depends, Spelling, Unread}, k)
}

// Allowable are the kinds that the user can decide to let through.
func Allowable() []Kind {
	return []Kind{Slash, Temporary, Refresh, Canonical, NoIndex, RobotsKind, Blocked, SoftError, SamePage, Empty, Depends, Spelling, Unread}
}

// Finding is one thing that is not right.
type Finding struct {
	Kind Kind
	// Place is the address on the way that it is about, or nothing when it is about the old one.
	Place string
	// Text says what is not right.
	Text string
}

// Sentence is the text with the place that it is about.
func (f *Finding) Sentence() string {
	if f.Place == "" {
		return f.Text
	}

	return "leads to " + f.Place + ", which " + f.Text
}

// Rules say how strict to be.
type Rules struct {
	// Values may be shown in the text of a finding.
	Values address.Values
	// Extras are the ways in which every address is looked at.
	Extras []Extra
	// Redirects is how many of them may lie between an old address and its new one.
	Redirects int
}

// Judge compares the way of an old address with what the map wants. Without findings it is right.
// The most serious finding comes first.
func (r *Rules) Judge(way *Way, want *sheet.Want) []Finding {
	judge := &judge{way: way, want: want, redirects: r.Redirects, values: r.Values, extras: r.Extras}

	if want.Gone != 0 {
		judge.redirects--
	}

	judge.end()
	judge.hops()

	arrange(judge.findings)

	return judge.findings
}

func arrange(findings []Finding) {
	order := Kinds()
	slices.SortStableFunc(findings, func(one, other Finding) int {
		return slices.Index(order, one.Kind) - slices.Index(order, other.Kind)
	})
}

type judge struct {
	way       *Way
	want      *sheet.Want
	findings  []Finding
	values    address.Values
	extras    []Extra
	redirects int
}

func (j *judge) wanted() string {
	if j.want.Gone != 0 {
		return strconv.Itoa(j.want.Gone)
	}

	return j.values.Show(&j.want.New)
}

func (j *judge) place() string { return j.values.Show(&j.way.Place) }

func (j *judge) add(kind Kind, text string) {
	j.findings = append(j.findings, Finding{Kind: kind, Text: text})
}

// here adds what is wrong with the place where the way ended.
func (j *judge) here(kind Kind, text string) {
	j.add(kind, text)

	if len(j.way.Hops) > 0 {
		j.findings[len(j.findings)-1].Place = j.place()
	}
}

func (j *judge) end() {
	switch j.way.End {
	case Loop:
		j.add(LoopKind, "goes round in circles: "+j.places())
	case TooFar:
		j.add(LoopKind, "is not at its end after "+strconv.Itoa(farthest)+" redirects: "+j.places())
	case Outside:
		j.add(Wrong, "goes to "+j.place()+", which is no host of the map and was not followed, expected "+j.wanted())
	case Broken:
		j.here(Dead, j.way.Last.Broken)
	case Failed:
		j.failed()
	case Arrived:
		j.arrived()
	}
}

// places are all addresses on the way after the old one.
func (j *judge) places() string {
	places := make([]string, 0, len(j.way.Hops))
	for index := range j.way.Hops {
		places = append(places, j.values.Show(&j.way.Hops[index].To))
	}

	return strings.Join(places, ", ")
}

func (j *judge) failed() {
	failure := j.way.Last.Failure

	switch failure.Kind {
	case ask.Certificate, ask.NoHost:
		j.here(Dead, "cannot be opened: "+failure.Text)
	case ask.Private:
		j.here(Unanswered, failure.Text+": name it with --connect to look there")
	case ask.Unnamed:
		j.here(Unanswered, "was not asked: "+failure.Text)
	case ask.NoRule, ask.Silent, ask.Limited, ask.GaveUp, ask.Packed:
		j.here(Unanswered, "gives no answer: "+failure.Text)
	}

	if !j.arrives() && len(j.way.Hops) > 0 {
		j.misses()
	}
}

// misses says that the way ends at another address.
func (j *judge) misses() {
	kind := Wrong
	if isSlashAway(&j.way.Place, j.want) {
		kind = Slash
	}

	j.add(kind, "goes to "+j.place()+", expected "+j.wanted())
}

func (j *judge) arrives() bool {
	return reaches(&j.way.Place, j.want)
}

func reaches(place *address.Address, want *sheet.Want) bool {
	return want.Gone == 0 && (place.Key() == want.New.Key() || shares(want.Or, place))
}

// lands tells whether the page at a place is the one that the map means. A slash more or less at the end is a finding of its
// own, and no reason to leave the page unread.
func lands(place *address.Address, want *sheet.Want) bool {
	return reaches(place, want) || isSlashAway(place, want)
}

func isSlashAway(place *address.Address, want *sheet.Want) bool {
	other, possible := place.Slash()

	return possible && want.Gone == 0 && (same(&other, &want.New) || shares(want.Or, &other))
}

func (j *judge) arrived() {
	status := j.way.Last.Status

	switch {
	case hides(status):
		j.here(Unanswered, "answers "+strconv.Itoa(status)+", so the page was not seen")
	case j.want.Gone != 0:
		j.gone(status)

		return
	case status != http.StatusOK:
		j.here(Dead, "answers "+strconv.Itoa(status))
	}

	j.compare(status)
}

// hides tells whether an answer says nothing about the page: a login, a block, or a server that is busy.
func hides(status int) bool {
	return slices.Contains([]int{
		http.StatusUnauthorized, http.StatusForbidden, http.StatusProxyAuthRequired, http.StatusServiceUnavailable,
	}, status)
}

func (j *judge) compare(status int) {
	switch {
	case j.arrives():
	case len(j.way.Hops) > 0:
		j.misses()
	case status == http.StatusOK:
		j.unmoved()

		return
	}

	if !lands(&j.way.Place, j.want) {
		return
	}

	if wanted := j.want.New.Fragment(); wanted != "" && j.way.Place.Fragment() != wanted {
		j.add(Wrong, "loses the place in the page: expected #"+wanted+" at the end")
	}

	if status == http.StatusOK {
		j.reads()
	}
}

func (j *judge) unmoved() {
	switch end := j.way.Last.Page; {
	case end.Block != "":
		// This is no Blocked: that kind can be allowed, and nobody saw a redirect.
		j.add(Unanswered, "shows a page for robots or a closed site, "+j.quote(end.Block))
	case end.Refresh != nil:
		j.add(Unmoved, "answers with a page that sends visitors on to "+j.values.Show(end.Refresh)+", which is no redirect")
	default:
		j.add(Unmoved, "answers itself, expected a redirect to "+j.wanted())
	}
}

func (j *judge) reads() {
	end := j.way.Last.Page

	if end.Refresh != nil {
		who := "its visitors"
		if end.NoScript {
			who = "visitors without JavaScript"
		}

		j.here(Refresh, "sends "+who+" on to "+j.values.Show(end.Refresh))
	}

	for index := range end.Canonical {
		if same(&end.Canonical[index], &j.want.New) {
			continue
		}

		j.here(Canonical, "calls "+j.values.Show(&end.Canonical[index])+" the original")
	}

	if end.NoIndex != "" {
		j.here(NoIndex, "is kept out of search engines by "+end.NoIndex)
	}

	if end.Unclear != "" {
		j.here(Unanswered, "has "+end.Unclear)
	}

	j.looksLike(end)
}

// looksLike finds what is no page, although the server says so. Everything is said, because the user can allow one kind, and
// that is no reason to be silent about the next.
func (j *judge) looksLike(end *page.Page) {
	if end.Block != "" {
		j.here(Blocked, "shows a page for robots or a closed site, "+j.quote(end.Block))
	}

	switch {
	case end.Error != "":
		j.here(SoftError, "answers 200 and calls itself "+j.quote(end.Error))
	case end.Unlike:
		j.here(SoftError, "is a web page and not the file that its name promises")
	}

	switch {
	case end.Empty && !end.HTML:
		j.here(Empty, "is an empty file")
	case end.Empty:
		j.here(Empty, "shows nothing without JavaScript")
	}

	if end.Cut && end.HTML {
		j.here(Unanswered, "is too long or too deep to be read whole")
	}
}

// quote writes a title. An error page can repeat an address in it, with values that nobody is to see.
func (j *judge) quote(title string) string {
	words := strings.Fields(title)

	for index, word := range words {
		if j.values == nil {
			break
		}

		parts := strings.Split(word, "&")
		for place, part := range parts {
			if name, value, found := strings.Cut(part, "="); found && value != "" && !j.values[value] {
				parts[place] = name + "=***"
			}
		}

		words[index] = strings.Join(parts, "&")
	}

	return `"` + strings.Join(words, " ") + `"`
}

func (j *judge) gone(status int) {
	switch {
	case status == j.want.Gone:
	case status == http.StatusOK && len(j.way.Hops) == 0:
		j.add(Unmoved, "answers itself, expected "+j.wanted())
	case status == http.StatusOK:
		j.add(Wrong, "goes to "+j.place()+", expected "+j.wanted())
	default:
		j.here(Dead, "answers "+strconv.Itoa(status)+", expected "+j.wanted())
	}
}

func same(one, other *address.Address) bool { return one.Key() == other.Key() }

func (j *judge) hops() {
	if count := len(j.way.Hops); count > j.redirects && j.way.End != Loop && j.way.End != TooFar {
		j.add(Chain, "takes "+plain.Count(count, "redirect", "redirects")+", "+allowed(j.redirects)+": "+j.places())
	}

	for index := range j.way.Hops {
		hop := &j.way.Hops[index]

		for _, name := range unsettled(hop.Varies, j.extras) {
			j.add(Depends, "gives another answer for another "+name+", as it says: "+remedy(name)+" looks at that")
		}

		if IsPermanent(hop.Status) {
			continue
		}

		j.add(Temporary, "answers "+strconv.Itoa(hop.Status)+", expected 301 or 308")

		if index > 0 {
			j.findings[len(j.findings)-1].Place = j.values.Show(&hop.From)
		}
	}
}

func allowed(count int) string {
	if count == 0 {
		return "none is allowed"
	}

	return "at most " + strconv.Itoa(count) + " is allowed"
}
