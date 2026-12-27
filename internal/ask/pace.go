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
	// crawl is the slowest pace for a server that keeps refusing, however fast the user allows.
	crawl = 2 * time.Second
)

// pace spaces the requests of the whole run. There are no bursts: after each request comes one full interval.
type pace struct {
	next time.Time
	held time.Time
	// allowed is the shortest time between two requests that the user allows, and least the one that the servers bear.
	allowed  time.Duration
	least    time.Duration
	interval time.Duration
	good     int
	lock     sync.Mutex
}

func newPace(rate float64) *pace {
	least := time.Duration(float64(time.Second) / rate * margin)

	return &pace{allowed: least, least: least, interval: least}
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
	p.interval = min(double*p.interval, slowest*p.allowed)
}

// refused is trouble that comes from the pace itself, so the run never goes as fast as that again. Requests that were
// under way together are refused together, and count once: the first of them makes the run rest until the moment.
func (p *pace) refused(until time.Time) {
	p.lock.Lock()
	defer p.lock.Unlock()

	if !p.held.After(time.Now()) {
		p.good = 0
		p.interval = min(double*p.interval, max(slowest*p.allowed, crawl))
		p.least = p.interval
	}

	if until.After(p.held) {
		p.held = until
	}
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
