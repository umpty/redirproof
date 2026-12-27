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
	// Allowed are findings that the user decided to let through.
	Allowed []Finding
}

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

// Arrives tells whether the way ends at the address in the map.
func (r *Result) Arrives() bool {
	return reaches(&r.Way.Place, &r.Row.Want)
}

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
