package app

import (
	"fmt"
	"io"
	"sync"
	"time"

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
	lock    sync.Mutex
	watched bool
}

func newProgress(around *Surroundings, total int, rate float64) *progress {
	watch := &progress{to: around.Errors, watched: around.Watched, total: total, begin: time.Now()}

	length := time.Duration(float64(total*perAddress) / rate * float64(time.Second))
	watch.print(plain.Count(total, "address", "addresses") + ", about " + plain.Duration(length))

	return watch
}

func (p *progress) print(text string) {
	if p.watched {
		_, _ = io.WriteString(p.to, erase+text) //nolint:errcheck // nobody misses a line that says how far it is
	}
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
	left := time.Duration(float64(now.Sub(p.begin)) / float64(p.done) * float64(p.total-p.done))
	p.print(fmt.Sprintf("%s of %s, about %s left", plain.Number(p.done), plain.Number(p.total), plain.Duration(left)))
}

func (p *progress) end() { p.print("") }
