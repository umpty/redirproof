package ask

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const (
	// slowest is how many times slower than allowed the program becomes when a server is in trouble.
	slowest = 16
	// calm is how many good answers in a row it takes to go twice as fast again.
	calm = 20
	// margin keeps the requests apart when one is held up on its way and the next is not.
	margin = 1.05
	double = 2
)

// pace spaces the requests of the whole run. There are no bursts: after each request comes one full interval.
type pace struct {
	next     time.Time
	held     time.Time
	least    time.Duration
	interval time.Duration
	good     int
	lock     sync.Mutex
}

func newPace(rate float64) *pace {
	least := time.Duration(float64(time.Second) / rate * margin)

	return &pace{least: least, interval: least}
}

// wait returns when the next request may leave.
func (p *pace) wait(ctx context.Context) error {
	for {
		turn := p.reserve()

		if err := sleep(ctx, time.Until(turn)); err != nil {
			return err
		}

		if p.free(turn) {
			return nil
		}
	}
}

func (p *pace) reserve() time.Time {
	p.lock.Lock()
	defer p.lock.Unlock()

	turn := time.Now()

	for _, later := range []time.Time{p.next, p.held} {
		if later.After(turn) {
			turn = later
		}
	}

	p.next = turn.Add(p.interval)

	return turn
}

// free tells whether no server asked for rest since the turn was given.
func (p *pace) free(turn time.Time) bool {
	p.lock.Lock()
	defer p.lock.Unlock()

	return !p.held.After(turn)
}

// rest lets nothing leave before the moment.
func (p *pace) rest(until time.Time) {
	p.lock.Lock()
	defer p.lock.Unlock()

	if until.After(p.held) {
		p.held = until
	}
}

func (p *pace) trouble() {
	p.lock.Lock()
	defer p.lock.Unlock()

	p.good = 0
	p.interval = min(double*p.interval, slowest*p.least)
}

func (p *pace) fine() {
	p.lock.Lock()
	defer p.lock.Unlock()

	p.good++

	if p.good >= calm {
		p.good = 0
		p.interval = max(p.interval/double, p.least)
	}
}

func sleep(ctx context.Context, length time.Duration) error {
	timer := time.NewTimer(max(length, 0))
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("stopped: %w", context.Cause(ctx))
	}
}
