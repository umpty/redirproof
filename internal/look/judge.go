package look

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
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
	// Unanswered could not be looked at.
	Unanswered Kind = "unanswered"
)

// Kinds are all kinds, the most serious first.
func Kinds() []Kind {
	return []Kind{LoopKind, Dead, Wrong, Unmoved, Slash, Chain, Temporary, Unanswered}
}

// Certain tells whether a finding of this kind is a fault. The other kinds only say that nobody can be sure.
func (k Kind) Certain() bool { return k != Unanswered }

// Finding is one thing that is not right.
type Finding struct {
	Kind Kind
	Text string
}

// Rules say how strict to be.
type Rules struct {
	// Values may be shown in the text of a finding.
	Values address.Values
	// Redirects is how many of them may lie between an old address and its new one.
	Redirects int
}

// Judge compares the way of an old address with what the map wants. Without findings it is right.
// The most serious finding comes first.
func (r *Rules) Judge(way *Way, want *sheet.Want) []Finding {
	judge := &judge{way: way, want: want, redirects: r.Redirects, values: r.Values}

	if want.Gone != 0 {
		judge.redirects--
	}

	judge.end()
	judge.hops()

	order := Kinds()
	slices.SortStableFunc(judge.findings, func(one, other Finding) int {
		return slices.Index(order, one.Kind) - slices.Index(order, other.Kind)
	})

	return judge.findings
}

type judge struct {
	way       *Way
	want      *sheet.Want
	findings  []Finding
	values    address.Values
	redirects int
}

func (j *judge) wanted() string {
	if j.want.Gone != 0 {
		return strconv.Itoa(j.want.Gone)
	}

	return j.values.Show(&j.want.New)
}

func (j *judge) place() string { return j.values.Show(&j.way.Place) }

func (j *judge) add(kind Kind, text string) { j.findings = append(j.findings, Finding{kind, text}) }

func (j *judge) end() {
	switch j.way.End {
	case Loop:
		j.add(LoopKind, "goes round in circles: "+j.places())
	case TooFar:
		j.add(LoopKind, "is not at its end after "+strconv.Itoa(farthest)+" redirects: "+j.places())
	case Outside:
		j.add(Wrong, "goes to "+j.place()+", which is no host of the map and was not followed, expected "+j.wanted())
	case Broken:
		j.add(Dead, j.at()+j.way.Last.Broken)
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

// at names the place when it is not the old address itself.
func (j *judge) at() string {
	if len(j.way.Hops) == 0 {
		return ""
	}

	return j.place() + " "
}

func (j *judge) failed() {
	failure := j.way.Last.Failure

	switch failure.Kind {
	case ask.Certificate, ask.NoHost:
		j.add(Dead, j.at()+"cannot be opened: "+failure.Text)
	case ask.Private:
		j.add(Unanswered, j.way.Place.Host()+" "+failure.Text+": name it with --connect to look there")
	case ask.NoRule, ask.Silent, ask.Limited, ask.GaveUp:
		j.add(Unanswered, j.at()+"gives no answer: "+failure.Text)
	}

	if !j.arrives() && len(j.way.Hops) > 0 {
		j.add(Wrong, "goes to "+j.place()+", expected "+j.wanted())
	}
}

func (j *judge) arrives() bool {
	return j.want.Gone == 0 && j.way.Place.Key() == j.want.New.Key()
}

func (j *judge) arrived() {
	status := j.way.Last.Status

	switch {
	case hides(status):
		j.add(Unanswered, j.at()+"answers "+strconv.Itoa(status)+", so the page was not seen")
	case j.want.Gone != 0:
		j.gone(status)

		return
	case status != http.StatusOK:
		j.add(Dead, j.at()+"answers "+strconv.Itoa(status))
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
	case len(j.way.Hops) == 0 && !j.arrives():
		if status == http.StatusOK {
			j.add(Unmoved, "answers itself, expected a redirect to "+j.wanted())
		}
	case !j.arrives() && j.differsBySlash():
		j.add(Slash, "goes to "+j.place()+", expected "+j.wanted())
	case !j.arrives():
		j.add(Wrong, "goes to "+j.place()+", expected "+j.wanted())
	case j.want.New.Fragment() != "" && j.way.Place.Fragment() != j.want.New.Fragment():
		j.add(Wrong, "loses the place in the page: expected #"+j.want.New.Fragment()+" at the end")
	}
}

func (j *judge) gone(status int) {
	switch {
	case status == j.want.Gone:
	case status == http.StatusOK && len(j.way.Hops) == 0:
		j.add(Unmoved, "answers itself, expected "+j.wanted())
	case status == http.StatusOK:
		j.add(Wrong, "goes to "+j.place()+", expected "+j.wanted())
	default:
		j.add(Dead, j.at()+"answers "+strconv.Itoa(status)+", expected "+j.wanted())
	}
}

func (j *judge) differsBySlash() bool {
	other, possible := j.way.Place.Slash()

	return possible && j.want.Gone == 0 && same(&other, &j.want.New)
}

func same(one, other *address.Address) bool { return one.Key() == other.Key() }

func (j *judge) hops() {
	if count := len(j.way.Hops); count > j.redirects && j.way.End != Loop && j.way.End != TooFar {
		j.add(Chain, "takes "+plain.Count(count, "redirect", "redirects")+", "+allowed(j.redirects)+": "+j.places())
	}

	for index := range j.way.Hops {
		hop := &j.way.Hops[index]
		if IsPermanent(hop.Status) {
			continue
		}

		from := ""
		if index > 0 {
			from = j.values.Show(&hop.From) + " "
		}

		j.add(Temporary, from+"answers "+strconv.Itoa(hop.Status)+", expected 301 or 308")
	}
}

func allowed(count int) string {
	if count == 0 {
		return "none is allowed"
	}

	return "at most " + strconv.Itoa(count) + " is allowed"
}
