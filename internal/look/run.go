package look

import (
	"context"
	"sync"

	"github.com/umpty/redirproof/internal/sheet"
)

// Result is what became of one old address.
type Result struct {
	// Way is empty when the run was stopped before this address had its turn.
	Way      *Way
	Findings []Finding
	Row      sheet.Row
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
