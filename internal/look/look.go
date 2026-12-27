// Package look follows an old address hop by hop and says what is wrong with the way.
package look

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/page"
)

// farthest is how many redirects are followed. Search engines stop there too.
const farthest = 10

// These are the headers by which a server tells visitors apart.
const (
	byAgent    = "user-agent"
	byLanguage = "accept-language"
	byCookie   = "cookie"
)

// Asker sends one request.
type Asker interface {
	Get(ctx context.Context, to *address.Address, as *ask.Visitor) (*ask.Answer, error)
}

// Fact is what is kept of an answer.
type Fact struct {
	Failure *ask.Failure `json:"-"`
	// Next is where a redirect leads.
	Next *address.Address `json:"next,omitempty"`
	// Broken says why the target of a redirect cannot be used.
	Broken string `json:"broken,omitempty"`
	// Page is what an answer with status 200 holds.
	Page *page.Page `json:"page,omitempty"`
	// Robots are the rules in a robots.txt.
	Robots *page.Robots `json:"-"`
	// Varies are the headers of a visitor that a redirect depends on, as it says itself.
	Varies []string `json:"varies,omitempty"`
	Status int      `json:"status"`
}

// Redirects tells whether a browser goes on from here.
func (f *Fact) Redirects() bool { return f.Next != nil || f.Broken != "" }

// Hop is one step on the way.
type Hop struct {
	Varies []string
	From   address.Address
	To     address.Address
	Status int
}

// End says why the way stops.
type End int

const (
	// Arrived is an answer that is no redirect.
	Arrived End = iota
	// Outside is a redirect to a host that the map does not have.
	Outside
	// Loop is a redirect to where it has been.
	Loop
	// TooFar is more redirects than anybody follows.
	TooFar
	// Broken is a redirect that leads to nothing.
	Broken
	// Failed is a request without an answer.
	Failed
)

// Way is what happened to one address.
type Way struct {
	// Last is the answer of Place, except when the way stops at a redirect.
	Last  *Fact
	Hops  []Hop
	Place address.Address
	End   End
}

type entry struct {
	done chan struct{}
	fact *Fact
	err  error
}

// Follower follows redirects, and asks for each address only once.
type Follower struct {
	keep   func(key string, fact *Fact)
	asker  Asker
	inside map[string]bool
	seen   map[string]*entry
	lock   sync.Mutex
}

// NewFollower makes a follower that stays on the hosts of the given addresses, with and without www, and on the extra ones.
func NewFollower(known []address.Address, extra []string) *Follower {
	follower := &Follower{inside: map[string]bool{}, seen: map[string]*entry{}}

	for index := range known {
		host := known[index].Host()
		follower.inside[host] = true
		follower.inside[address.Sibling(host)] = true
	}

	for _, host := range extra {
		follower.inside[host] = true
	}

	return follower
}

// Use says who sends the requests.
func (f *Follower) Use(asker Asker) { f.asker = asker }

// Keep gives every answer that says something about a page to the function, with the key that Recall takes.
func (f *Follower) Keep(keep func(key string, fact *Fact)) { f.keep = keep }

// Recall takes an answer of an earlier run for the answer of now.
func (f *Follower) Recall(key string, fact *Fact) {
	done := make(chan struct{})
	close(done)

	f.seen[key] = &entry{done: done, fact: fact}
}

// Inside tells whether a host may be asked.
func (f *Follower) Inside(host string) bool { return f.inside[host] }

// Follow goes from the address to where the redirects end. The error only says that the run was stopped.
func (f *Follower) Follow(ctx context.Context, from *address.Address, as *ask.Visitor) (*Way, error) {
	way := &Way{Place: *from}
	been := map[string]bool{from.Key(): true}

	for {
		fact, err := f.Look(ctx, &way.Place, as)
		if err != nil {
			return nil, err
		}

		way.Last = fact

		switch {
		case fact.Failure != nil:
			way.End = Failed

			return way, nil
		case fact.Broken != "":
			way.End = Broken

			return way, nil
		case fact.Next == nil:
			return way, nil
		}

		next := *fact.Next
		way.Hops = append(way.Hops, Hop{From: way.Place, To: next, Status: fact.Status, Varies: fact.Varies})
		way.Place = next

		if end, stops := f.stop(way, been); stops {
			way.End = end

			return way, nil
		}

		been[next.Key()] = true
	}
}

func (f *Follower) stop(way *Way, been map[string]bool) (End, bool) {
	switch {
	case been[way.Place.Key()]:
		return Loop, true
	case !f.Inside(way.Place.Host()):
		return Outside, true
	case len(way.Hops) >= farthest:
		return TooFar, true
	default:
		return Arrived, false
	}
}

// Look asks for one address, unless the same visitor did already. A visitor with cookies always asks.
func (f *Follower) Look(ctx context.Context, at *address.Address, as *ask.Visitor) (*Fact, error) {
	if as.Jar != nil {
		answer, err := f.asker.Get(ctx, at, as)
		if err != nil {
			return nil, err //nolint:wrapcheck // it only says that the run was stopped
		}

		return learn(at, as, answer), nil
	}

	key := as.Name + " " + at.Written()

	f.lock.Lock()
	found, known := f.seen[key]

	if !known {
		found = &entry{done: make(chan struct{})}
		f.seen[key] = found
	}
	f.lock.Unlock()

	if known {
		<-found.done

		return found.fact, found.err
	}

	defer close(found.done)

	var answer *ask.Answer

	if answer, found.err = f.asker.Get(ctx, at, as); found.err == nil {
		found.fact = learn(at, as, answer)

		if f.keep != nil && lasts(key, found.fact) {
			f.keep(key, found.fact)
		}
	}

	return found.fact, found.err
}

// lasts tells whether an answer is worth keeping for a later run.
func lasts(key string, fact *Fact) bool {
	return fact.Failure == nil && !hides(fact.Status) && fact.Status < http.StatusInternalServerError && !strings.Contains(key, nowhere) && !strings.HasPrefix(key, ask.Robot().Name+" ") &&
		(fact.Page == nil || fact.Page.Block == "" && fact.Page.Unclear == "" && !fact.Page.Cut)
}

func learn(at *address.Address, as *ask.Visitor, answer *ask.Answer) *Fact {
	fact := &Fact{Failure: answer.Failure, Status: answer.Status}
	if fact.Failure != nil {
		return fact
	}

	if isRedirect(answer.Status) {
		fact.follow(at, answer.Header)
		fact.Varies = varies(answer.Header)
	}

	if answer.Status == http.StatusOK && as.Whole {
		fact.Robots = readRobots(answer.Body)
	}

	if answer.Status == http.StatusOK {
		fact.Page = page.Read(&page.Source{
			At: at, Header: answer.Header, Body: answer.Body, HTML: answer.Page, Cut: answer.Cut, Empty: answer.Empty,
		})
	}

	return fact
}

func varies(header http.Header) []string {
	var names []string

	for _, value := range header.Values("Vary") {
		for part := range strings.SplitSeq(strings.ToLower(value), ",") {
			name := strings.TrimSpace(part)
			if name == "*" {
				return []string{byAgent, byLanguage, byCookie}
			}

			if slices.Contains([]string{byAgent, byLanguage, byCookie}, name) && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}

	return names
}

func isRedirect(status int) bool {
	return slices.Contains([]int{
		http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect,
	}, status)
}

// IsPermanent tells whether a redirect is one that search engines take for a move.
func IsPermanent(status int) bool {
	return status == http.StatusMovedPermanently || status == http.StatusPermanentRedirect
}

func (f *Fact) follow(at *address.Address, header http.Header) {
	targets := slices.Compact(slices.Clone(header.Values("Location")))

	switch {
	case len(targets) == 0 || strings.TrimSpace(targets[0]) == "":
		f.Broken = "redirects without saying where to"

		return
	case len(targets) > 1:
		f.Broken = "redirects to more than one address at once"

		return
	}

	next, err := at.Resolve(targets[0])
	if err != nil {
		f.Broken = "redirects to an address that " + err.Error()

		return
	}

	f.Next = &next
}
