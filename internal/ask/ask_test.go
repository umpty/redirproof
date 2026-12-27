package ask_test

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/x509"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/fake"
)

const (
	name     = "www.example.test"
	patience = 20 * time.Millisecond
)

func settings(t *testing.T, site *fake.Site) *ask.Settings {
	t.Helper()

	pem, err := os.ReadFile(site.CA)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pem)

	chosen := &ask.Settings{
		Roots: roots, Agent: "test", Rate: 1000, Parallel: 4, Timeout: 20 * time.Second, MaxWait: time.Minute, Patience: patience,
	}

	for index, option := range site.Connect(name) {
		if index%2 == 0 {
			continue
		}

		rule, err := ask.ParseConnect(option)
		if err != nil {
			t.Fatal(err)
		}

		chosen.Connect = append(chosen.Connect, rule)
	}

	return chosen
}

func get(t *testing.T, client *ask.Client, text string) *ask.Answer {
	t.Helper()

	to, err := address.Parse(text)
	if err != nil {
		t.Fatal(err)
	}

	answer, err := client.Get(t.Context(), &to, &ask.Visitor{})
	if err != nil {
		t.Fatalf("Get(%q): %v", text, err)
	}

	return answer
}

func open(t *testing.T, chosen *ask.Settings) *ask.Client {
	t.Helper()

	client := ask.New(chosen)
	t.Cleanup(client.Close)

	return client
}

func fails(t *testing.T, answer *ask.Answer, kind ask.Kind, text string) {
	t.Helper()

	if answer.Failure == nil || answer.Failure.Kind != kind || !strings.Contains(answer.Failure.Text, text) {
		t.Errorf("answer = %d, %+v, want %s with %q", answer.Status, answer.Failure, kind, text)
	}
}

func TestAsksLikeAVisitorAndNothingElse(t *testing.T) {
	t.Parallel()

	const secure = "https://" + name + "/a%2Fb?c"

	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Set-Cookie", "a=b")
		fake.Page(writer, "", "hello")
	}, name)
	client := open(t, settings(t, site))

	targets := []string{secure, secure, "http://" + name + "/a%2Fb?c"}
	for _, target := range targets {
		if answer := get(t, client, target); !strings.Contains(string(answer.Body), "hello") {
			t.Errorf("answer = %+v", answer)
		}
	}

	for index, request := range site.Requests() {
		if request.Method != http.MethodGet || request.URL != targets[index] || request.Header.Get("User-Agent") != "test" {
			t.Errorf("request = %+v, want %s", request, targets[index])
		}

		for _, header := range []string{"Cookie", "Referer", "Authorization"} {
			if value := request.Header.Get(header); value != "" {
				t.Errorf("%s: %s", header, value)
			}
		}
	}

	if client.Asked() != len(site.Requests()) {
		t.Errorf("asked %d times, the server saw %d", client.Asked(), len(site.Requests()))
	}
}

func TestWaitsAsLongAsTheServerAsks(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			t.Parallel()

			var asked atomic.Int32

			site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) {
				if asked.Add(1) == 1 {
					writer.Header().Set("Retry-After", "1")
					writer.WriteHeader(status)
				}
			}, name)

			if answer := get(t, open(t, settings(t, site)), "http://"+name+"/"); answer.Status != http.StatusOK {
				t.Fatalf("answer = %+v", answer)
			}

			if requests := site.Requests(); len(requests) != 2 || requests[1].Moment.Sub(requests[0].Moment) < time.Second {
				t.Errorf("%d requests, want a second one after at least a second", len(requests))
			}
		})
	}
}

func TestWaitsBeforeItFollowsARedirect(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Retry-After", "1")
		fake.Redirect(writer, http.StatusMovedPermanently, "/b")
	}, name)
	client := open(t, settings(t, site))

	get(t, client, "http://"+name+"/a")
	get(t, client, "http://"+name+"/b")

	if requests := site.Requests(); len(requests) != 2 || requests[1].Moment.Sub(requests[0].Moment) < time.Second {
		t.Errorf("%d requests, want the second one after at least a second", len(requests))
	}
}

func TestLeavesAHostAloneThatAsksForTooMuch(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Retry-After", "3600")
		writer.WriteHeader(http.StatusTooManyRequests)
	}, name)
	client := open(t, settings(t, site))

	fails(t, get(t, client, "http://"+name+"/a"), ask.Limited, "asks to wait 1 h 0 min, --max-wait is 1 min 0 s")
	fails(t, get(t, client, "http://"+name+"/b"), ask.GaveUp, "not asked any more: it answers 429")

	if count := len(site.Requests()); count != 1 {
		t.Errorf("%d requests, want 1", count)
	}
}

func TestGivesUpOnAHostThatKeepsRefusing(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		status, addresses, requests int
		kind                        ask.Kind
	}{
		{http.StatusTooManyRequests, 1, 5, ask.Limited},
		{http.StatusForbidden, 10, 10, ""},
		{http.StatusBadGateway, 5, 10, ""},
	} {
		t.Run(strconv.Itoa(test.status), func(t *testing.T) {
			t.Parallel()

			site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(test.status) }, name)
			client := open(t, settings(t, site))

			for index := range test.addresses {
				answer := get(t, client, "http://"+name+"/"+strconv.Itoa(index))
				if test.kind != "" {
					fails(t, answer, test.kind, "after 5 tries")
				} else if answer.Status != test.status {
					t.Errorf("answer = %+v", answer)
				}
			}

			fails(t, get(t, client, "http://"+name+"/last"), ask.GaveUp, "not asked any more")

			if count := len(site.Requests()); count != test.requests {
				t.Errorf("%d requests, want %d", count, test.requests)
			}
		})
	}
}

func TestAsksASecondTimeAfterAnError(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) {
		if asked.Add(1) == 1 {
			writer.WriteHeader(http.StatusInternalServerError)
		}
	}, name)

	if answer := get(t, open(t, settings(t, site)), "http://"+name+"/"); answer.Status != http.StatusOK {
		t.Errorf("answer = %+v, want that of the second time", answer)
	}
}

func TestExplainsWhatWentWrong(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/slow":
			<-request.Context().Done()
		case "/half":
			writer.Header().Set("Content-Length", "1000")
			fake.Page(writer, "", "half")
		default:
			hijack(t, writer, strings.TrimPrefix(request.URL.Path, "/"))
		}
	}, "other.example.test")

	for _, test := range []struct {
		target string
		kind   ask.Kind
		text   string
	}{
		{"https://" + name + "/", ask.Certificate, "the certificate is refused"},
		{"http://" + name + "/slow", ask.Silent, "no answer within"},
		{"http://" + name + "/half", ask.Silent, "broke before the end"},
		{"http://" + name + "/nonsense", ask.Silent, "cannot be read as HTTP"},
		{"http://" + name + ":8080/", ask.NoRule, "has a --connect for another port"},
		{"http://127.0.0.1:1/", ask.Private, "127.0.0.1:1, which is not a public address"},
		{"http://169.254.169.254/latest", ask.Private, "not a public address"},
		{"http://[::ffff:127.0.0.1]:1/", ask.Private, "not a public address"},
		{"http://nowhere.invalid/", ask.NoHost, "no host with this name"},
	} {
		chosen := settings(t, site)
		if strings.HasSuffix(test.target, "/slow") {
			chosen.Timeout = 300 * time.Millisecond
		}

		answer := get(t, open(t, chosen), test.target)
		if test.kind == ask.NoHost && answer.Failure != nil && answer.Failure.Kind == ask.Silent {
			continue // This machine has no name server.
		}

		fails(t, answer, test.kind, test.text)
	}
}

// hijack answers with bytes that are no HTTP.
func hijack(t *testing.T, writer http.ResponseWriter, text string) {
	t.Helper()

	taker, ok := writer.(http.Hijacker)
	if !ok {
		return
	}

	connection, _, err := taker.Hijack()
	if err != nil {
		return
	}

	if _, err := connection.Write([]byte(text + "\r\n\r\n")); err != nil {
		t.Logf("write: %v", err)
	}

	closeConnection(t, connection)
}

func closeConnection(t *testing.T, connection net.Conn) {
	t.Helper()

	if err := connection.Close(); err != nil {
		t.Logf("close: %v", err)
	}
}

func TestSaysWhenNobodyListens(t *testing.T) {
	t.Parallel()

	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	where := listener.Addr().String()
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}

	site := fake.Start(t, nil, name)
	chosen := settings(t, site)

	rule, err := ask.ParseConnect("gone.example.test=" + where)
	if err != nil {
		t.Fatal(err)
	}

	chosen.Connect = append(chosen.Connect, rule)
	fails(t, get(t, open(t, chosen), "http://gone.example.test/"), ask.Silent, "no connection: ")
}

func TestReadsOnlyTheBeginningOfAHugePage(t *testing.T) {
	t.Parallel()

	const most = 256

	var sent atomic.Int32

	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", strings.TrimPrefix(request.URL.Path, "/"))
		writer.Header().Set("Content-Encoding", "gzip")

		noise := make([]byte, 1<<20)
		_, _ = rand.Read(noise)

		packed := gzip.NewWriter(writer)
		defer packed.Close() //nolint:errcheck // the client leaves early

		for range most {
			if _, err := packed.Write(noise); err != nil {
				return
			}

			sent.Add(1)
		}
	}, name)
	client := open(t, settings(t, site))

	if answer := get(t, client, "http://"+name+"/text/html"); len(answer.Body) != ask.Longest || !answer.Cut {
		t.Errorf("read %d bytes, cut = %t", len(answer.Body), answer.Cut)
	}

	if count := sent.Load(); count == most {
		t.Error("the program took all of a page that is far too long")
	}

	if answer := get(t, client, "http://"+name+"/application/pdf"); len(answer.Body) != ask.Longest || !answer.Cut || answer.Status != http.StatusOK {
		t.Errorf("read %d bytes of a file that is no page", len(answer.Body))
	}
}

func TestStopsAtOnce(t *testing.T) {
	t.Parallel()

	arrived := make(chan struct{})
	site := fake.Start(t, func(_ http.ResponseWriter, request *http.Request) {
		close(arrived)
		<-request.Context().Done()
	}, name)

	ctx, cancel := context.WithCancel(t.Context())

	go func() {
		<-arrived
		cancel()
	}()

	to, err := address.Parse("http://" + name + "/")
	if err != nil {
		t.Fatal(err)
	}

	if answer, err := open(t, settings(t, site)).Get(ctx, &to, &ask.Visitor{}); err == nil {
		t.Errorf("answer = %+v, want that it was stopped", answer)
	}
}

func TestLogsEachRequest(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusNotFound) }, name)

	var lines []string

	chosen := settings(t, site)
	chosen.Log = func(_ time.Time, to *address.Address, result string) { lines = append(lines, to.Written()+" "+result) }

	client := open(t, chosen)
	get(t, client, "http://"+name+"/a")
	get(t, client, "http://10.0.0.1/a")

	if len(lines) != 2 || lines[0] != "http://"+name+"/a 404" || !strings.Contains(lines[1], "http://10.0.0.1/a is at 10.0.0.1:80") {
		t.Errorf("log = %q", lines)
	}
}
