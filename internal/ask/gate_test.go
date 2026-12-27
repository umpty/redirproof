package ask_test

import (
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/fake"
)

// all asks for many addresses at the same time.
func all(t *testing.T, client *ask.Client, hosts ...string) {
	t.Helper()

	var workers sync.WaitGroup

	for index, host := range hosts {
		to, err := address.Parse(schemeOf(host) + host + "/" + strconv.Itoa(index))
		if err != nil {
			t.Fatal(err)
		}

		workers.Go(func() {
			if _, err := client.Get(t.Context(), &to, &ask.Visitor{}); err != nil {
				t.Errorf("Get: %v", err)
			}
		})
	}

	workers.Wait()
}

func schemeOf(host string) string {
	if strings.HasPrefix(host, "late.") {
		return "https://"
	}

	return "http://"
}

// apart checks that the requests did not come all at once. A busy machine can hold up the first one, so a third is enough.
func apart(t *testing.T, site *fake.Site, interval time.Duration) {
	t.Helper()

	requests := site.Requests()
	want := interval * time.Duration(len(requests)-1)

	if took := requests[len(requests)-1].Moment.Sub(requests[0].Moment); took < want/3 {
		t.Errorf("%d requests came within %v, want about %v", len(requests), took, want)
	}
}

func hang(t *testing.T, writer http.ResponseWriter) {
	t.Helper()

	taker, ok := writer.(http.Hijacker)
	if !ok {
		return
	}

	if connection, _, err := taker.Hijack(); err == nil {
		closeConnection(t, connection)
	}
}

func TestCountsWhatTheLibrarySendsAgain(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	// A good answer, and after that the same connection is closed when it is used again.
	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) {
		if asked.Add(1)%2 == 0 {
			hang(t, writer)
		}
	}, name)

	const interval = 100 * time.Millisecond

	chosen := settings(t, site)
	chosen.Rate = float64(time.Second / interval)
	client := open(t, chosen)

	for index := range 5 {
		get(t, client, "http://"+name+"/"+strconv.Itoa(index))
	}

	if sent, arrived := client.Asked(), len(site.Requests()); sent != arrived || arrived < 9 {
		t.Errorf("counted %d requests and %d arrived, want the same, and some of them twice", sent, arrived)
	}

	apart(t, site, interval)
}

func TestTakesTheTurnWhenTheConnectionIsThere(t *testing.T) {
	t.Parallel()

	const interval = 100 * time.Millisecond

	site := fake.Start(t, func(http.ResponseWriter, *http.Request) {}, "late.example.test")
	where := strings.Split(site.Connect(name)[3], "=")[1]

	// The handshakes hang for a while, and then all of them end at once.
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if closed := listener.Close(); closed != nil {
			t.Logf("close: %v", closed)
		}
	})

	go forward(listener, where, 8)

	rule, err := ask.ParseConnect("late.example.test=" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	chosen := settings(t, site)
	chosen.Rate, chosen.Parallel = float64(time.Second/interval), 8
	chosen.Connect = append(chosen.Connect, rule)

	hosts := make([]string, 8)
	for index := range hosts {
		hosts[index] = "late.example.test"
	}

	all(t, open(t, chosen), hosts...)
	apart(t, site, interval)
}

// forward opens the way to another place when enough connections wait.
func forward(listener net.Listener, where string, enough int) {
	waiting := make([]net.Conn, 0, enough)

	for range enough {
		connection, err := listener.Accept()
		if err != nil {
			return
		}

		waiting = append(waiting, connection)
	}

	for _, connection := range waiting {
		go func() {
			onward, err := new(net.Dialer).Dial("tcp", where)
			if err != nil {
				return
			}

			go pipe(onward, connection)

			pipe(connection, onward)
		}()
	}
}

func pipe(to, from net.Conn) {
	buffer := make([]byte, 4096)

	for {
		count, err := from.Read(buffer)
		if _, failed := to.Write(buffer[:count]); err != nil || failed != nil {
			_ = to.Close() //nolint:errcheck // the test is over

			return
		}
	}
}

func TestLeavesTheWholeMachineAlone(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Host == name {
			writer.Header().Set("Retry-After", "3600")
			writer.WriteHeader(http.StatusTooManyRequests)
		}
	}, name)
	chosen := settings(t, site)
	chosen.Rate = 1

	second, err := ask.ParseConnect("other.example.test=" + strings.Split(site.Connect(name)[1], "=")[1])
	if err != nil {
		t.Fatal(err)
	}

	chosen.Connect = append(chosen.Connect, second)
	client := open(t, chosen)

	// Some of them wait for their turn on an open connection when the machine asks for rest.
	all(t, client, name, name, name)
	fails(t, get(t, client, "http://other.example.test/"), ask.GaveUp, "not asked any more")

	if count := len(site.Requests()); count != 1 {
		t.Errorf("%d requests, want none after the machine asked for rest", count)
	}
}

func TestKeepsNoConnectionOpenWhileItRests(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	site := fake.StartHasty(t, func(writer http.ResponseWriter, _ *http.Request) {
		if asked.Add(1) == 1 {
			writer.Header().Set("Retry-After", "3")
			writer.WriteHeader(http.StatusTooManyRequests)
		}
	}, 500*time.Millisecond, name)

	client := open(t, settings(t, site))
	all(t, client, name, name, name, name, name, name)

	if sent, arrived := client.Asked(), len(site.Requests()); arrived != 7 || sent > arrived+3 {
		t.Errorf("%d requests were counted and %d arrived, want 7 and hardly more", sent, arrived)
	}
}

func TestReadsAPageWithAWrongWordForItsPacking(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Encoding", "utf-8")
		fake.Page(writer, "", "hello")
	}, name)

	if answer := get(t, open(t, settings(t, site)), "http://"+name+"/"); !strings.Contains(string(answer.Body), "hello") {
		t.Errorf("answer = %+v", answer)
	}
}

func TestRestsFromTheHeadersOn(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		if asked.Add(1) > 1 {
			return
		}

		writer.Header().Set("Retry-After", "2")
		writer.WriteHeader(http.StatusTooManyRequests)

		// The body comes slowly.
		for range 20 {
			if _, err := writer.Write([]byte(".")); err != nil || http.NewResponseController(writer).Flush() != nil {
				return
			}

			select {
			case <-request.Context().Done():
				return
			case <-time.After(75 * time.Millisecond):
			}
		}
	}, name)
	chosen := settings(t, site)
	chosen.Rate = 1

	all(t, open(t, chosen), name, name)

	requests := site.Requests()
	if gap := requests[1].Moment.Sub(requests[0].Moment); gap < 1900*time.Millisecond {
		t.Errorf("the second request came after %v, want the rest of two seconds", gap)
	}
}

func TestKeepsFewConnectionsOpen(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(http.ResponseWriter, *http.Request) {}, name)
	chosen := settings(t, site)
	hosts := make([]string, 0, 60)

	for index := range 20 {
		host := "h" + strconv.Itoa(index) + ".example.test"

		rule, err := ask.ParseConnect(host + "=" + strings.Split(site.Connect(name)[1], "=")[1])
		if err != nil {
			t.Fatal(err)
		}

		chosen.Connect = append(chosen.Connect, rule)
		hosts = append(hosts, host, host, host)
	}

	client := open(t, chosen)
	for part := range slices.Chunk(hosts, chosen.Parallel) {
		all(t, client, part...)
	}

	if most := site.MostOpen(); most > 2*chosen.Parallel+1 {
		t.Errorf("%d connections were open at the same time with %d requests at most", most, chosen.Parallel)
	}
}

func TestRefusesHeadersWithoutEnd(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) {
		for index := range 40 {
			writer.Header().Set("X-Long-"+strconv.Itoa(index), strings.Repeat("x", 50<<10))
		}
	}, name)

	fails(t, get(t, open(t, settings(t, site)), "http://"+name+"/"), ask.Silent, "cannot be read as HTTP")
}

func TestNoticesAFileThatBreaksOff(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/pdf")
		writer.Header().Set("Content-Length", "500000")

		if _, err := writer.Write(make([]byte, 100<<10)); err != nil {
			t.Logf("write: %v", err)
		}
	}, name)

	fails(t, get(t, open(t, settings(t, site)), "http://"+name+"/"), ask.Silent, "broke before the end")
}

func TestSaysWhenAPageIsPacked(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Encoding", "deflate")
		fake.Page(writer, "", "x")
	}, name)

	fails(t, get(t, open(t, settings(t, site)), "http://"+name+"/"), ask.Packed, "packed with deflate, which nobody asked for")
}

func TestKnowsAPageThatIsSentAsXML(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/xml")

		text := "<urlset></urlset>"
		if request.URL.Path == "/page" {
			text = `<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml"></html>`
		}

		if _, err := writer.Write([]byte(text)); err != nil {
			t.Logf("write: %v", err)
		}
	}, name)
	client := open(t, settings(t, site))

	if !get(t, client, "http://"+name+"/page").Page || get(t, client, "http://"+name+"/list").Page {
		t.Error("a page as XML is a page, and a list is none")
	}
}
