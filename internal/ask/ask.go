// Package ask sends the requests of a run: only GET, at the pace that the user allows, and never to a private address
// that the user did not name.
package ask

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/plain"
)

const (
	// Longest is how much of a page is read.
	Longest = 4 << 20

	leftover   = 64 << 10
	headers    = 1 << 20
	tries      = 5
	networkTry = 3
	patience   = 10 * time.Second
	strikes    = 5
	refusals   = 10
	// short is how many times shorter than Patience the wait is after a failure that is no request to wait.
	short = 10
)

// Kind says why there is no answer.
type Kind string

const (
	// Private is a host inside a private network.
	Private Kind = "private"
	// NoRule is a port of a host that --connect names with other ports only.
	NoRule Kind = "no rule"
	// Certificate is a connection that a browser refuses.
	Certificate Kind = "certificate"
	// NoHost is a name that does not exist.
	NoHost Kind = "no host"
	// Unnamed is a name that could not be looked up, which says nothing about the server.
	Unnamed Kind = "unnamed"
	// Silent is a server that cannot be reached, or that stops halfway.
	Silent Kind = "silent"
	// Limited is a server that keeps asking to wait.
	Limited Kind = "limited"
	// Packed is a page in a format that nobody asked for.
	Packed Kind = "packed"
	// late is a request that has to go back into the queue. It never leaves this package.
	late Kind = "late"
	// GaveUp is a host that is no longer asked.
	GaveUp Kind = "gave up"
)

// Failure is why there is no answer.
type Failure struct {
	Kind Kind
	Text string
}

// Answer is what a server said, or why it did not.
type Answer struct {
	Header  http.Header
	Failure *Failure
	Body    []byte
	Status  int
	// Cut tells that there is more than what was read.
	Cut     bool
	machine string
	// Page tells that this is a web page.
	Page bool
	// Empty tells that there was no body at all.
	Empty bool
}

// Settings are the choices of the user.
type Settings struct {
	Roots *x509.CertPool
	Log   func(moment time.Time, to *address.Address, result string)
	// Logins go only to the site that they belong to.
	Logins   Logins
	Agent    string
	Connect  []Connect
	Rate     float64
	Parallel int
	Timeout  time.Duration
	MaxWait  time.Duration
	// Patience is the first wait when a server gives no time, 10 seconds when it is 0.
	Patience time.Duration
}

type host struct {
	gaveUp  string
	silent  int
	refused int
}

// Client asks servers.
type Client struct {
	transport *http.Transport
	pace      *pace
	hosts     map[string]*host
	// closed are the machines that asked for a longer rest than the user allows, whatever name they are asked under.
	closed   map[string]string
	told     func(host, machine string, until time.Time)
	paced    func(slower float64)
	slower   float64
	settings Settings
	lock     sync.Mutex
	asked    int
}

// New makes a client.
func New(settings *Settings) *Client {
	client := &Client{settings: *settings, pace: newPace(settings.Rate), hosts: map[string]*host{}, closed: map[string]string{}, slower: 1}
	if client.settings.Patience == 0 {
		client.settings.Patience = patience
	}

	client.transport = &http.Transport{
		DialContext:     dial(settings.Connect),
		TLSClientConfig: &tls.Config{RootCAs: settings.Roots, MinVersion: tls.VersionTLS12},
		// With HTTP/2 many requests share a connection, and one that has to go back into the queue would take the others along.
		TLSNextProto:           map[string]func(string, *tls.Conn) http.RoundTripper{},
		MaxConnsPerHost:        settings.Parallel,
		MaxIdleConns:           settings.Parallel,
		MaxIdleConnsPerHost:    settings.Parallel,
		IdleConnTimeout:        time.Minute,
		MaxResponseHeaderBytes: headers,
		TLSHandshakeTimeout:    dialTimeout,
	}

	return client
}

// Close ends the connections that are open.
func (c *Client) Close() { c.transport.CloseIdleConnections() }

// Asked is the number of requests that were sent.
func (c *Client) Asked() int {
	c.lock.Lock()
	defer c.lock.Unlock()

	return c.asked
}

// Get asks for one address and does not follow a redirect. The error only says that the run was stopped.
func (c *Client) Get(ctx context.Context, to *address.Address, as *Visitor) (*Answer, error) {
	for try := 1; ; try++ {
		if reason := c.reason(to.Host(), ""); reason != "" {
			return failed(GaveUp, reason), nil
		}

		if err := c.pace.queue(ctx); err != nil {
			return nil, err
		}

		answer := c.once(ctx, to, as)
		if err := context.Cause(ctx); err != nil {
			return nil, fmt.Errorf("stopped: %w", err)
		}

		// Nothing was sent, so this was no try.
		if answer.Failure != nil && answer.Failure.Kind == late {
			try--

			continue
		}

		wait, again := c.consider(to.Host(), answer, try)
		c.announce()

		if !again {
			return answer, nil
		}

		if err := sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

func failed(kind Kind, text string) *Answer { return &Answer{Failure: &Failure{kind, text}} }

// obey rests when an answer that is no refusal asks for it, such as a redirect that is not to be followed at once.
func (c *Client) obey(name, machine string, answer *Answer) {
	wait, given := retryAfter(answer.Header, time.Now())
	if !given || refuses(answer) {
		return
	}

	c.passOn(name, machine, wait)

	if wait > c.settings.MaxWait {
		c.leave(name, machine, "it asks to wait "+plain.Duration(wait)+", --max-wait is "+plain.Duration(c.settings.MaxWait))

		return
	}

	c.pace.rest(time.Now().Add(wait))
}

func (c *Client) passOn(name, machine string, wait time.Duration) {
	if c.told != nil {
		c.told(name, machine, time.Now().Add(wait))
	}
}

// Tell names the function that hears until when a host and the machine behind it want to be left alone, so that a later
// run can keep to it.
func (c *Client) Tell(told func(host, machine string, until time.Time)) { c.told = told }

// Paced names the function that hears how many times slower than allowed the run goes, whenever that changes much.
func (c *Client) Paced(paced func(slower float64)) { c.paced = paced }

func (c *Client) announce() {
	c.lock.Lock()
	defer c.lock.Unlock()

	slower := c.pace.slower()
	if c.paced == nil || slower == c.slower || slower > 1 && slower < double*c.slower && slower*double > c.slower {
		return
	}

	c.slower = slower
	c.paced(slower)
}

// Rest keeps to what a host asked for in an earlier run, also under the other names of its machine.
func (c *Client) Rest(name, machine string, until time.Time) {
	switch wait := time.Until(until); {
	case wait <= 0:
	case wait > c.settings.MaxWait:
		c.leave(name, machine, "it asked an earlier run to wait, which is not over for "+plain.Duration(wait))
	default:
		c.pace.rest(until)
	}
}

func refuses(answer *Answer) bool {
	return answer.Status == http.StatusTooManyRequests || answer.Status == http.StatusServiceUnavailable && answer.Header.Get("Retry-After") != ""
}

// consider decides whether to ask again, and after how long. A wait that a server asks for holds up the whole run,
// because the old and the new site are often one machine.
func (c *Client) consider(name string, answer *Answer, try int) (wait time.Duration, again bool) {
	if answer.Failure != nil {
		return c.failure(name, answer.Failure, try)
	}

	switch {
	case refuses(answer):
		return 0, c.limited(name, answer, try)
	case answer.Status == http.StatusInternalServerError:
		return c.settings.Patience / short, try == 1
	case slices.Contains([]int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout}, answer.Status):
		c.pace.trouble()

		if try == 1 {
			return c.settings.Patience, true
		}

		c.strike(name, "it answers "+strconv.Itoa(answer.Status))

		return 0, false
	case answer.Status == http.StatusForbidden, answer.Status == http.StatusUnauthorized:
		c.refuse(name, answer.Status)

		return 0, false
	default:
		c.pace.fine()
		c.forgive(name)

		return 0, false
	}
}

func (c *Client) failure(name string, failure *Failure, try int) (wait time.Duration, again bool) {
	switch failure.Kind { //nolint:exhaustive // after the others there is nothing to try again
	case Silent:
		c.pace.trouble()
	case Unnamed:
	default:
		return 0, false
	}

	if try < networkTry {
		return time.Duration(try) * c.settings.Patience / short, true
	}

	c.strike(name, failure.Text)

	return 0, false
}

// limited lets the run rest as long as the server asks for. When that is too long the host is not asked again.
func (c *Client) limited(name string, answer *Answer, try int) (again bool) {
	said, given := retryAfter(answer.Header, time.Now())

	wait := max(said, time.Second)
	if !given {
		wait = c.settings.Patience << (try - 1)
	}

	status := strconv.Itoa(answer.Status)

	c.passOn(name, answer.machine, wait)

	if wait > c.settings.MaxWait {
		text := "it answers " + status + " and asks to wait " + plain.Duration(wait) + ", --max-wait is " +
			plain.Duration(c.settings.MaxWait)
		c.leave(name, answer.machine, text)

		*answer = *failed(Limited, text)

		return false
	}

	c.pace.refused(time.Now().Add(wait))

	if try < tries {
		return true
	}

	text := "it answers " + status + " after " + strconv.Itoa(tries) + " tries"
	c.leave(name, answer.machine, text)

	*answer = *failed(Limited, text)

	return false
}

// retryAfter reads the header, which holds a number of seconds or a date.
func retryAfter(header http.Header, now time.Time) (wait time.Duration, given bool) {
	const longest = 10 * 365 * 24 * 3600

	text := strings.TrimSpace(header.Get("Retry-After"))

	if text != "" && strings.Trim(text, "0123456789") == "" {
		seconds, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			seconds = longest
		}

		return time.Duration(min(seconds, longest)) * time.Second, true
	}

	moment, err := http.ParseTime(text)
	if err != nil {
		return 0, false
	}

	if theirs, err := http.ParseTime(header.Get("Date")); err == nil {
		now = theirs
	}

	return min(moment.Sub(now), longest*time.Second), true
}

func (c *Client) state(name string) *host {
	state, known := c.hosts[name]
	if !known {
		state = &host{}
		c.hosts[name] = state
	}

	return state
}

// reason says why a host or the machine behind it is not asked any more, or nothing.
func (c *Client) reason(name, machine string) string {
	c.lock.Lock()
	defer c.lock.Unlock()

	if reason := c.state(name).gaveUp; reason != "" {
		return reason
	}

	return c.closed[machine]
}

func (c *Client) leave(name, machine, reason string) {
	c.lock.Lock()
	defer c.lock.Unlock()

	reason = "not asked any more: " + reason
	c.state(name).gaveUp = reason

	if machine != "" {
		c.closed[machine] = reason
	}
}

func (c *Client) strike(name, reason string) {
	c.lock.Lock()
	defer c.lock.Unlock()

	state := c.state(name)
	state.silent++

	if state.silent >= strikes {
		state.gaveUp = "not asked any more after " + strconv.Itoa(strikes) + " addresses in a row: " + reason
	}
}

func (c *Client) refuse(name string, status int) {
	c.lock.Lock()
	defer c.lock.Unlock()

	state := c.state(name)
	state.refused++

	if state.refused >= refusals {
		state.gaveUp = "not asked any more after it refused " + strconv.Itoa(refusals) + " addresses in a row with " +
			strconv.Itoa(status)
	}
}

func (c *Client) forgive(name string) {
	c.lock.Lock()
	defer c.lock.Unlock()

	state := c.state(name)
	state.silent, state.refused = 0, 0
}

func (c *Client) once(ctx context.Context, to *address.Address, as *Visitor) *Answer {
	begin := time.Now()
	answer := c.exchange(ctx, to, as)

	if c.settings.Log != nil && (answer.Failure == nil || answer.Failure.Kind != late) {
		result := strconv.Itoa(answer.Status)
		if answer.Failure != nil {
			result = answer.Failure.Text
		}

		if as.Name != "" {
			result += " as " + as.Name
		}

		c.settings.Log(begin, to, result)
	}

	return answer
}

func (c *Client) exchange(ctx context.Context, to *address.Address, as *Visitor) *Answer {
	target, err := to.URL()
	if err != nil {
		return failed(Silent, err.Error())
	}

	gate := &gate{client: c, name: to.Host()}

	ctx, cancel := gate.open(ctx)
	defer cancel()

	request := (&http.Request{
		Method: http.MethodGet, URL: target, Host: to.Authority(), Header: http.Header{},
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
	}).WithContext(ctx)
	c.headers(request, to, as)

	response, err := c.transport.RoundTrip(request)
	if err != nil {
		return c.explain(ctx, err)
	}

	if as.Jar != nil {
		as.Jar.SetCookies(target, response.Cookies())
	}

	answer := &Answer{Status: response.StatusCode, Header: response.Header, machine: gate.machine}
	answer.Page = isPage(response.Header)

	// The rest begins with the headers. A body can take long, and others would go on asking meanwhile.
	c.obey(to.Host(), gate.machine, answer)

	if refuses(answer) {
		_ = response.Body.Close() //nolint:errcheck // nobody reads it

		return answer
	}

	if err := answer.read(response); err != nil {
		return c.explain(ctx, err)
	}

	if coding := response.Header.Get("Content-Encoding"); answer.Status == http.StatusOK && isPacking(coding) {
		return failed(Packed, "the page is packed with "+coding+", which nobody asked for")
	}

	return answer
}

// isPacking knows the ways to pack a page. Some servers write other words there, such as utf-8, and mean nothing by it.
func isPacking(coding string) bool {
	return slices.ContainsFunc(strings.Split(strings.ToLower(coding), ","), func(one string) bool {
		return slices.Contains([]string{"br", "deflate", "zstd", "compress", "x-compress", "gzip", "x-gzip", "dcb", "dcz"}, strings.TrimSpace(one))
	})
}

// read takes a page or another file, up to a limit: a file that breaks off is only noticed at its end. An answer that is
// no page says nothing, but as long as it is short it is read, so that the connection can be used again.
func (a *Answer) read(response *http.Response) error {
	most := int64(leftover)

	wanted := a.Status == http.StatusOK
	if wanted {
		most = Longest
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, most+1))
	if closed := response.Body.Close(); err == nil {
		err = closed
	}

	if !wanted {
		a.Body = body[:min(int64(len(body)), most)]

		return nil
	}

	if err != nil {
		return fmt.Errorf("read: %w", err)
	}

	a.Empty = len(body) == 0
	a.Page = a.Page || holdsPage(response.Header, body)
	a.Cut = int64(len(body)) > most
	a.Body = body[:min(int64(len(body)), most)]

	return nil
}

// isPage tells whether the headers announce a web page. An answer without a type counts as one, because a browser looks inside.
func isPage(header http.Header) bool {
	kind, _, _ := strings.Cut(strings.ToLower(header.Get("Content-Type")), ";")

	return slices.Contains([]string{"", "text/html", "application/xhtml+xml"}, strings.TrimSpace(kind))
}

// holdsPage knows the pages that are sent as XML.
func holdsPage(header http.Header, body []byte) bool {
	const start = 1024

	return strings.Contains(header.Get("Content-Type"), "xml") &&
		bytes.Contains(bytes.ToLower(body[:min(len(body), start)]), []byte("<html"))
}

// explain turns an error of the network into words. The errors of Go can hold the whole address, so only the cause is used.
func (c *Client) explain(ctx context.Context, err error) *Answer {
	if stopped, ok := errors.AsType[*leftError](context.Cause(ctx)); ok {
		return failed(GaveUp, stopped.reason)
	}

	if errors.Is(context.Cause(ctx), errLate) {
		return failed(late, "")
	}

	if answer := explainRefusal(err); answer != nil {
		return answer
	}

	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() || errors.Is(context.Cause(ctx), errSlow) {
		return failed(Silent, "no answer within "+plain.Duration(c.settings.Timeout))
	}

	if refused, ok := errors.AsType[*net.OpError](err); ok {
		return failed(Silent, "no connection: "+refused.Err.Error())
	}

	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return failed(Silent, "the connection broke before the end of the answer")
	}

	return failed(Silent, "the answer cannot be read as HTTP")
}

// explainRefusal knows the errors of before the request was sent.
func explainRefusal(err error) *Answer {
	if private, ok := errors.AsType[*PrivateError](err); ok {
		return failed(Private, private.Error())
	}

	if errors.Is(err, errRule) || errors.Is(err, errSibling) {
		return failed(NoRule, err.Error())
	}

	if certificate, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		text := "the certificate is refused: " + strings.TrimPrefix(certificate.Err.Error(), "x509: ")
		if _, unknown := errors.AsType[x509.UnknownAuthorityError](err); unknown {
			text += ", and --ca takes a certificate of your own"
		}

		return failed(Certificate, text)
	}

	if lookup, ok := errors.AsType[*net.DNSError](err); ok {
		if lookup.IsNotFound {
			return failed(NoHost, "there is no host with this name")
		}

		return failed(Unnamed, "the name of the host could not be looked up, because the DNS server gave no answer")
	}

	return nil
}
