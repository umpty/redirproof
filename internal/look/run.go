package look

import (
	"context"
	"fmt"
	"net/http/cookiejar"
	"slices"
	"sync"
)

// Result is what became of one old address.
type Result struct {
	Turn

	// Way is empty when the run was stopped before this address had its turn.
	Way *Way
	// Findings are what is not right, the most serious first.
	Findings []Finding
	// Group is what the doubt that a page is the same as others is about, because one line is enough for all of them.
	Group Group
	// Allowed are findings that the user decided to let through.
	Allowed []Finding
}

// Group names the results that share a doubt, and says what is the same.
type Group struct{ Name, Head, Text string }

func (r *Result) add(kind Kind, place, text string) {
	if slices.ContainsFunc(r.Findings, func(one Finding) bool { return one.Kind == kind }) {
		return
	}

	finding := Finding{Kind: kind, Text: text}
	if len(r.Way.Hops) > 0 {
		finding.Place = place
	}

	r.Findings = append(r.Findings, finding)
	arrange(r.Findings)
}

// Lands tells whether the way ends at the page in the map, but for a slash at its end.
func (r *Result) Lands() bool { return lands(&r.Way.Place, &r.Row.Want) }

// Allow lets the findings of some kinds through.
func (r *Result) Allow(kinds []Kind) {
	var left []Finding

	for _, finding := range r.Findings {
		if slices.Contains(kinds, finding.Kind) {
			r.Allowed = append(r.Allowed, finding)
		} else {
			left = append(left, finding)
		}
	}

	r.Findings = left
}

// Walk takes every turn, a few at the same time, and returns the results in the order of the turns.
// It calls passed after each one.
func Walk(ctx context.Context, follower *Follower, turns []Turn, rules *Rules, parallel int, passed func()) []Result {
	results := make([]Result, len(turns))
	next := make(chan *Result)

	var workers sync.WaitGroup

	for range parallel {
		workers.Go(func() {
			for result := range next {
				way, err := visit(ctx, follower, &result.Turn)
				if err != nil {
					continue
				}

				result.Way, result.Findings = way, rules.Judge(way, &result.Row.Want)

				passed()
			}
		})
	}

	for index := range turns {
		results[index].Turn = turns[index]

		select {
		case next <- &results[index]:
		case <-ctx.Done():
		}
	}

	close(next)
	workers.Wait()

	return results
}

// Again takes the turns once more that found something with answers of an earlier run, because it can be repaired by now.
// It says how many there were.
func Again(ctx context.Context, follower *Follower, results []Result, rules *Rules, parallel int, passed func()) int {
	var (
		turns  []Turn
		places []int
	)

	for index := range results {
		result := &results[index]
		if result.Way == nil || len(result.Findings) == 0 {
			continue
		}

		visitor := result.As.visitor()
		if follower.Forget(result.Way, &visitor) {
			turns = append(turns, result.Turn)
			places = append(places, index)
		}
	}

	if len(turns) == 0 {
		return 0
	}

	// What was found by comparing with an old answer has to be found again.
	for index := range results {
		if result := &results[index]; result.Way != nil {
			result.Findings, result.Group = rules.Judge(result.Way, &result.Row.Want), Group{}
		}
	}

	for index, again := 0, Walk(ctx, follower, turns, rules, parallel, passed); index < len(again); index++ {
		results[places[index]] = again[index]
	}

	return len(turns)
}

func visit(ctx context.Context, follower *Follower, turn *Turn) (*Way, error) {
	visitor := turn.As.visitor()

	if turn.As == Browser || turn.As == Returning {
		jar, err := cookiejar.New(nil)
		if err != nil {
			return nil, fmt.Errorf("make room for cookies: %w", err)
		}

		visitor.Jar = jar
	}

	if turn.As == Returning {
		if _, err := follower.Follow(ctx, &turn.Row.Old, &visitor); err != nil {
			return nil, err
		}
	}

	return follower.Follow(ctx, &turn.Row.Old, &visitor)
}
