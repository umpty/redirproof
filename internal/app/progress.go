package app

import (
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/umpty/redirproof/internal/command"
	"github.com/umpty/redirproof/internal/plain"
)

const (
	often = 500 * time.Millisecond
	erase = "\r\x1b[K"
	// perAddress is how many requests one address usually takes: the old one and the new one.
	perAddress = 2
)

// progress is one line on a terminal that says how far the run is.
type progress struct {
	begin   time.Time
	shown   time.Time
	to      io.Writer
	total   int
	done    int
	rate    float64
	slower  float64
	slowest float64
	// said is how many times slower the last line about it told.
	said    float64
	lock    sync.Mutex
	watched bool
	quiet   bool
}

func newProgress(around *Surroundings, total int, input *command.Input) *progress {
	watch := &progress{
		to: around.Errors, watched: around.Watched, quiet: input.Quiet, total: total, begin: time.Now(), rate: input.Rate, slower: 1, slowest: 1,
	}

	watch.print(plain.Count(total, "address", "addresses") + ", about " + plain.Duration(watch.left()))

	return watch
}

func (p *progress) print(text string) {
	if p.watched {
		_, _ = io.WriteString(p.to, erase+text) //nolint:errcheck // nobody misses a line that says how far it is
	}
}

// left is how long the rest takes at the pace of now.
func (p *progress) left() time.Duration {
	return time.Duration(float64((p.total-p.done)*perAddress) / p.rate * p.slower * float64(time.Second))
}

func (p *progress) step() {
	p.lock.Lock()
	defer p.lock.Unlock()

	p.done++

	now := time.Now()
	if now.Sub(p.shown) < often {
		return
	}

	p.shown = now
	left := max(p.left(), time.Duration(float64(now.Sub(p.begin))/float64(p.done)*float64(p.total-p.done)))

	if p.slower > 1 {
		left = p.left()
	}

	p.print(fmt.Sprintf("%s of %s, about %s left", plain.Number(p.done), plain.Number(p.total), plain.Duration(left)))
}

// pace says that a server is in trouble and the run became slower. Without that a run seems to hang. A server that is in
// trouble now and then would give a line each time, so the next one comes when it is much worse than what was said.
func (p *progress) pace(slower float64) {
	const much = 4

	p.lock.Lock()
	defer p.lock.Unlock()

	p.slower = slower
	p.slowest = max(p.slowest, slower)

	if slower == 1 || p.said > 0 && slower < much*p.said {
		return
	}

	p.said = slower
	p.say("a server is busy, refuses or gives no answer, so the run goes on with " + p.speed(slower) + " in place of " + p.speed(1) +
		", about " + plain.Duration(p.left()) + " left at this pace, and faster when the server answers well again")
}

func (p *progress) say(text string) {
	if p.quiet && !p.watched {
		return
	}

	p.print("")

	_, _ = io.WriteString(p.to, "redirproof: "+text+"\n") //nolint:errcheck // it is only about time
}

func (p *progress) speed(slower float64) string {
	speed := p.rate / slower
	if speed >= 10 { //nolint:mnd // two digits are enough
		return fmt.Sprintf("%.0f requests a second", speed)
	}

	return fmt.Sprintf("%.2g requests a second", speed)
}

func (p *progress) notes() []string {
	p.lock.Lock()
	defer p.lock.Unlock()

	if p.slowest == 1 {
		return nil
	}

	return []string{"a server was busy, refused or gave no answer, and the run went down to " + p.speed(p.slowest)}
}

func (p *progress) end() {
	p.lock.Lock()
	defer p.lock.Unlock()

	p.print("")

	if p.said > 0 {
		p.say("the run took " + plain.Duration(time.Since(p.begin)) + ", at the slowest with " + p.speed(p.slowest))
	}
}
