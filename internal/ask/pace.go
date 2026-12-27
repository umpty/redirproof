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
	last time.Time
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

// wait returns when the next request may leave. It has to be called right before that, because it looks at the clock when it
// returns and not before: also after the machine slept, two requests are one interval apart.
func (p *pace) wait(ctx context.Context) error {
	for {
		left := p.take()
		if left <= 0 {
			return nil
		}

		if err := sleep(ctx, left); err != nil {
			return err
		}
	}
}

// take says how long to wait, or takes the turn when that is over.
func (p *pace) take() time.Duration {
	p.lock.Lock()
	defer p.lock.Unlock()

	now := time.Now()

	left := p.held.Sub(now)
	if !p.last.IsZero() {
		left = max(left, p.last.Add(p.interval).Sub(now))
	}

	if left <= 0 {
		p.last = now
	}

	return left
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
