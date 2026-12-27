package ask

import (
	"context"
	"errors"
	"net"
	"net/http/httptrace"
	"time"
)

// brief is how long a request waits for its turn on an open connection. For longer it goes back into the queue, because
// servers close a connection on which nothing happens.
const brief = time.Second

var errSlow = errors.New("no answer in time")

type leftError struct{ reason string }

func (l *leftError) Error() string { return l.reason }

// gate stands between an open connection and the request that is about to leave over it. The turn is taken there and not
// before, because opening a connection can take long, and because the library sends a request again by itself when a
// connection turns out to be closed: that is one more request for the server, and has to wait for its own turn.
type gate struct {
	client  *Client
	name    string
	machine string
}

// open gives the context for one exchange.
func (g *gate) open(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	timer := time.AfterFunc(g.client.settings.Timeout, func() { cancel(errSlow) })

	pass := func(connection httptrace.GotConnInfo) {
		g.machine = machineOf(connection.Conn)

		err := g.client.pace.turn(ctx, brief)
		if reason := g.client.reason(g.name, g.machine); reason != "" {
			err = &leftError{reason}
		}

		if err != nil {
			cancel(err)
			// The library can still write now. Over a closed connection nothing arrives. Each request has a connection
			// of its own, so no other one suffers.
			_ = connection.Conn.Close() //nolint:errcheck // it is gone either way

			return
		}

		g.client.count()
	}

	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: pass}), func() {
		timer.Stop()
		cancel(nil)
	}
}

func machineOf(connection net.Conn) string {
	host, _, err := net.SplitHostPort(connection.RemoteAddr().String())
	if err != nil {
		return ""
	}

	return host
}

func (c *Client) count() {
	c.lock.Lock()
	defer c.lock.Unlock()

	c.asked++
}
