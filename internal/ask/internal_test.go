package ask

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/netip"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/umpty/redirproof/internal/address"
)

// pass goes through both points.
func (p *pace) pass(ctx context.Context) error {
	for {
		if err := p.queue(ctx); err != nil {
			return err
		}

		if err := p.turn(ctx); !errors.Is(err, errLate) {
			return err
		}
	}
}

func TestSpacesRequests(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		pace := newPace(5)
		moments := make(chan time.Time, 100)

		for range 4 {
			go func() {
				for range 25 {
					if pace.pass(t.Context()) == nil {
						moments <- time.Now()
					}
				}
			}()
		}

		last := <-moments

		for range 99 {
			next := <-moments
			if apart := next.Sub(last); apart < time.Second/5 {
				t.Fatalf("two requests are %v apart", apart)
			}

			last = next
		}
	})
}

func TestRestsWhenAskedTo(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		pace := newPace(5)
		begin := time.Now()
		left := make(chan time.Duration, 8)

		for range 8 {
			go func() {
				if pace.pass(t.Context()) == nil {
					left <- time.Since(begin)
				}
			}()
		}

		time.Sleep(300 * time.Millisecond)
		pace.refused(begin.Add(time.Minute))
		pace.refused(begin.Add(time.Second))

		early := 0

		for range 8 {
			if <-left < time.Minute {
				early++
			}
		}

		if early != 2 {
			t.Errorf("%d requests left before the end of the rest, want the 2 of before it", early)
		}
	})
}

func TestSendsARequestBackWhenItsTurnIsFar(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		pace := newPace(5)
		begin := time.Now()

		if err := pace.turn(t.Context()); err != nil {
			t.Fatal(err)
		}

		if err := pace.turn(t.Context()); err != nil || time.Since(begin) < time.Second/5 {
			t.Errorf("a short wait ended after %v with %v", time.Since(begin), err)
		}

		pace.rest(time.Now().Add(time.Minute))

		if err := pace.turn(t.Context()); !errors.Is(err, errLate) || time.Since(begin) > time.Second {
			t.Errorf("a long wait ended after %v with %v, want %v at once", time.Since(begin), err, errLate)
		}
	})
}

func TestNeverGoesFasterThanAllowed(t *testing.T) {
	t.Parallel()

	pace := newPace(10)
	usual := pace.interval

	for range 10 {
		pace.trouble()
		pace.troubled = time.Time{}
	}

	if pace.interval != slowest*usual {
		t.Errorf("interval in trouble = %v, want %v", pace.interval, slowest*usual)
	}

	for range 10 * calm {
		pace.fine()
	}

	if pace.interval != usual {
		t.Errorf("interval after the trouble = %v, want %v", pace.interval, usual)
	}

	for range 4 {
		pace.refused(time.Now().Add(time.Minute))
	}

	for range 2*trust - 1 {
		pace.fine()
	}

	if pace.interval != 2*usual {
		t.Errorf("interval after a refusal = %v, want %v for a long time", pace.interval, 2*usual)
	}

	pace.fine()

	if pace.interval != usual {
		t.Errorf("interval long after a refusal = %v, want %v again", pace.interval, usual)
	}
}

func TestCountsTroubleAtTheSameTimeOnce(t *testing.T) {
	t.Parallel()

	pace := newPace(50)
	for range 4 {
		pace.trouble()
	}

	if slower := pace.slower(); slower != double {
		t.Errorf("the run is %v times slower after four failures at once, want %d", slower, double)
	}
}

func TestClosesAConnectionThatWasGivenUp(t *testing.T) {
	t.Parallel()

	ours, theirs := net.Pipe()
	if err := theirs.SetReadDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	client := New(&Settings{Rate: 1000, Parallel: 1, Timeout: time.Minute, MaxWait: time.Minute})
	client.leave("www.example.test", "", "it asked for that")

	gate := &gate{client: client, name: "www.example.test"}

	ctx, cancel := gate.open(t.Context())
	defer cancel()

	httptrace.ContextClientTrace(ctx).GotConn(httptrace.GotConnInfo{Conn: ours})

	if _, err := theirs.Read(make([]byte, 1)); !errors.Is(err, io.EOF) || client.Asked() != 0 {
		t.Errorf("reading from the other end = %v after %d requests, want that it is closed", err, client.Asked())
	}
}

func TestCountsNoTryForARequestThatNeverLeft(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		if asked.Add(1) == 1 {
			writer.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	t.Cleanup(server.Close)

	rule, err := ParseConnect("www.example.test=" + server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	client := New(&Settings{Connect: []Connect{rule}, Rate: 1000, Parallel: 1, Timeout: time.Minute, MaxWait: time.Minute, Patience: time.Millisecond})
	client.pace.brief = 0

	// Each time a connection opens, the run has to rest a little, so the request goes back into the queue.
	open, opened := client.transport.DialContext, 0
	client.transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		opened++

		if opened <= tries+1 {
			client.pace.rest(time.Now().Add(400 * time.Millisecond))
		}

		return open(ctx, network, address)
	}

	to, err := address.Parse("http://www.example.test/")
	if err != nil {
		t.Fatal(err)
	}

	answer, err := client.Get(t.Context(), &to, &Visitor{})
	if err != nil || answer.Status != http.StatusOK {
		t.Errorf("answer = %+v, %v, want the page after one refusal", answer, err)
	}
}

func TestStopsWaiting(t *testing.T) {
	t.Parallel()

	pace := newPace(0.01)
	ctx, cancel := context.WithCancel(t.Context())

	if err := pace.pass(ctx); err != nil {
		t.Fatal(err)
	}

	cancel()

	if err := pace.pass(ctx); err == nil {
		t.Error("a stopped run still waits for its turn")
	}
}

func TestReadsRetryAfter(t *testing.T) {
	t.Parallel()

	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	date := func(moment time.Time) string { return moment.Format(http.TimeFormat) }

	for _, test := range []struct {
		value, date string
		want        time.Duration
		given       bool
	}{
		{value: "120", want: 2 * time.Minute, given: true},
		{value: " 0 ", given: true},
		{value: date(now.Add(time.Hour)), want: time.Hour, given: true},
		{value: date(now.Add(time.Hour)), date: date(now.Add(59 * time.Minute)), want: time.Minute, given: true},
		{value: "99999999999999999999999", want: 10 * 365 * 24 * time.Hour, given: true},
		{value: ""},
		{value: "soon"},
		{value: "-5"},
		{value: "1.5"},
	} {
		header := http.Header{}
		header.Set("Retry-After", test.value)
		header.Set("Date", test.date)

		if wait, given := retryAfter(header, now); wait != test.want || given != test.given {
			t.Errorf("Retry-After %q = %v, %t, want %v, %t", test.value, wait, given, test.want, test.given)
		}
	}
}

func TestKnowsPublicAddresses(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]bool{
		"93.184.215.14": true, "1.1.1.1": true, "2606:4700::1111": true, "64:ff9b::101:101": true, "2002:101:101::1": true,
		"::ffff:1.1.1.1": true,

		"127.0.0.1": false, "127.9.9.9": false, "10.1.2.3": false, "172.16.0.1": false, "172.31.255.255": false, "192.168.1.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "0.1.2.3": false, "224.0.0.1": false, "255.255.255.255": false,
		"198.18.0.1": false, "192.0.2.1": false, "::1": false, "::": false, "fe80::1": false, "fe80::1%en0": false, "fd00::1": false,
		"ff02::1": false, "::ffff:127.0.0.1": false, "::ffff:169.254.169.254": false, "64:ff9b::a9fe:a9fe": false,
		"64:ff9b:1::1": false, "2002:7f00:1::1": false, "2001:db8::1": false, "fec0::1": false, "::127.0.0.1": false, "::10.0.0.1": false, "::ffff:0:10.0.0.1": false,
	} {
		if got := public(netip.MustParseAddr(text)); got != want {
			t.Errorf("public(%s) = %t, want %t", text, got, want)
		}
	}
}

func TestFindsThePlaceOfAHost(t *testing.T) {
	t.Parallel()

	rules := make([]Connect, 0, 3)

	for _, text := range []string{"a.example=127.0.0.1", "b.example:443=[::1]:8443", "c.example=staging:8080"} {
		rule, err := ParseConnect(text)
		if err != nil {
			t.Fatalf("ParseConnect(%q): %v", text, err)
		}

		rules = append(rules, rule)
	}

	for _, test := range []struct {
		host, port, want string
		named, refused   bool
	}{
		{host: "a.example", port: "80", want: "127.0.0.1:80", named: true},
		{host: "b.example", port: "443", want: "[::1]:8443", named: true},
		{host: "b.example", port: "80", refused: true},
		{host: "c.example", port: "443", want: "staging:8080", named: true},
		{host: "www.a.example", port: "443", refused: true},
		{host: "d.example", port: "443", want: "d.example:443"},
	} {
		where, err := find(rules, test.host, test.port)
		if where.address != test.want || where.named != test.named || (err != nil) != test.refused {
			t.Errorf("find(%s:%s) = %+v, %v, want %s", test.host, test.port, where, err, test.want)
		}
	}

	for _, text := range []string{
		"", "a.example", "a.example=", "=127.0.0.1", "a.example=127.0.0.1/x", "a.example/x=127.0.0.1", "a.example=127.0.0.1:99999", "a b=c",
	} {
		if _, err := ParseConnect(text); err == nil {
			t.Errorf("ParseConnect(%q) went well", text)
		}
	}

	if got := rules[1].Text(); got != "b.example:443 at [::1]:8443" {
		t.Errorf("Text() = %q", got)
	}
}

func TestIsNoSlowerWhenANameCannotBeLookedUp(t *testing.T) {
	t.Parallel()

	client := New(&Settings{Rate: 5, Parallel: 1, MaxWait: time.Minute})

	if _, again := client.failure("old.example.test", &Failure{Kind: Unnamed}, 1); !again || client.pace.slower() != 1 {
		t.Errorf("again = %t, slower = %v", again, client.pace.slower())
	}

	if _, again := client.failure("old.example.test", &Failure{Kind: Silent}, 1); !again || client.pace.slower() == 1 {
		t.Errorf("a server that is silent: again = %t, slower = %v", again, client.pace.slower())
	}
}
