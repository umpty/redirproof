package ask

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// slowest is how many times slower than allowed the program becomes when a server is in trouble.
	slowest = 16
	// calm is how many good answers in a row it takes to go twice as fast again.
	calm = 20
	// trust is how many good answers in a row it takes to try a pace again that was refused. It doubles with each refusal.
	trust = 40
	// distrust is the most that trust becomes.
	distrust = 5000
	// together is within what time several failures are one, because they were under way at the same time.
	together = time.Second
	// margin keeps the requests apart when one is held up on its way and the next is not.
	margin = 1.05
	double = 2
	// crawl is the slowest pace for a server that keeps refusing, however fast the user allows.
	crawl = 2 * time.Second
	// brief is how long a request waits for its turn on an open connection. For longer it goes back into the queue, because
	// servers close a connection on which nothing happens.
	brief = time.Second
)

var errLate = errors.New("it is not the turn of this request yet")

// pace spaces the requests of the whole run. There are no bursts: after each request comes one full interval.
//
// A request passes two points. It waits for its place in the queue before a connection is opened, so that no connection
// stays open for nothing until the server closes it. And it takes its turn on the open connection, right before it leaves,
// because only that moment counts for the server.
type pace struct {
	next time.Time
	last time.Time
	held time.Time
	// allowed is the shortest time between two requests that the user allows, and least the one that the servers bear.
	allowed  time.Duration
	least    time.Duration
	interval time.Duration
	brief    time.Duration
	troubled time.Time
	good     int
	trust    int
	lock     sync.Mutex
}

func newPace(rate float64) *pace {
	least := time.Duration(float64(time.Second) / rate * margin)

	return &pace{allowed: least, least: least, interval: least, brief: brief, trust: trust}
}

// slower is how many times slower than allowed the run goes now.
func (p *pace) slower() float64 {
	p.lock.Lock()
	defer p.lock.Unlock()

	return float64(p.interval) / float64(p.allowed)
}

// queue returns when it is about time to open a connection.
func (p *pace) queue(ctx context.Context) error {
	for {
		place := p.reserve()

		if err := sleep(ctx, time.Until(place)); err != nil {
			return err
		}

		if !p.resting() {
			return nil
		}
	}
}

func (p *pace) reserve() time.Time {
	p.lock.Lock()
	defer p.lock.Unlock()

	place := time.Now()

	for _, later := range []time.Time{p.next, p.held} {
		if later.After(place) {
			place = later
		}
	}

	p.next = place.Add(p.interval)

	return place
}

func (p *pace) resting() bool {
	p.lock.Lock()
	defer p.lock.Unlock()

	return p.held.After(time.Now())
}

// turn waits a short time for the moment to send, or says that it takes longer.
func (p *pace) turn(ctx context.Context) error {
	for {
		left := p.take()

		switch {
		case left <= 0:
			return nil
		case left > p.brief:
			return errLate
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

	if now := time.Now(); now.Sub(p.troubled) >= together {
		p.troubled = now
		p.interval = max(p.interval, min(double*p.interval, slowest*p.allowed))
	}
}

// refused is trouble that comes from the pace itself, so it takes long before the run goes as fast as that again. Requests
// that were under way together are refused together, and count once: the first of them makes the run rest until the moment.
func (p *pace) refused(until time.Time) {
	p.lock.Lock()
	defer p.lock.Unlock()

	if !p.held.After(time.Now()) {
		p.good = 0
		p.interval = min(double*p.interval, max(slowest*p.allowed, crawl))
		p.least = p.interval
		p.trust = min(double*p.trust, distrust)
	}

	if until.After(p.held) {
		p.held = until
	}
}

func (p *pace) fine() {
	p.lock.Lock()
	defer p.lock.Unlock()

	p.good++

	switch {
	case p.interval > p.least && p.good >= calm:
		p.good = 0
		p.interval = max(p.interval/double, p.least)
	case p.least > p.allowed && p.good >= p.trust:
		p.good = 0
		p.least = max(p.least/double, p.allowed)
		p.interval = p.least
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
