package look

import (
	"context"
	"slices"
	"sync"

	"github.com/umpty/redirproof/internal/sheet"
)

// Result is what became of one old address.
type Result struct {
	// Way is empty when the run was stopped before this address had its turn.
	Way *Way
	// Findings are what is not right, the most serious first.
	Findings []Finding
	// Allowed are findings that the user decided to let through.
	Allowed []Finding
	Row     sheet.Row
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
	return r.Row.Want.Gone == 0 && r.Way.Place.Key() == r.Row.Want.New.Key()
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

// Walk looks at every row, a few at the same time, and returns the results in the order of the map.
// It calls passed after each one.
func Walk(ctx context.Context, follower *Follower, rows []sheet.Row, rules *Rules, parallel int, passed func()) []Result {
	results := make([]Result, len(rows))
	turns := make(chan int)

	var workers sync.WaitGroup

	for range parallel {
		workers.Go(func() {
			for index := range turns {
				result := &results[index]

				way, err := follower.Follow(ctx, &result.Row.Old)
				if err != nil {
					continue
				}

				result.Way, result.Findings = way, rules.Judge(way, &result.Row.Want)

				passed()
			}
		})
	}

	for index := range rows {
		results[index].Row = rows[index]

		select {
		case turns <- index:
		case <-ctx.Done():
		}
	}

	close(turns)
	workers.Wait()

	return results
}
