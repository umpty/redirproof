package ask

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/umpty/redirproof/internal/address"
)

const (
	dialTimeout = 15 * time.Second
	ipv4Length  = 4
	anyPort     = ""
)

var (
	errConnect = errors.New("give host=address:port or host:port=address:port, as in www.example.com:443=127.0.0.1:8443")
	errSibling = errors.New("has no --connect, and the same name with or without www has one: give one for this name too")
	errRule    = errors.New("has a --connect for another port, and is not asked at its public address")
)

// Connect sends the requests for a host to another place. The request itself stays the same.
type Connect struct {
	host, port     string
	toHost, toPort string
}

// ParseConnect reads the value of --connect.
func ParseConnect(text string) (Connect, error) {
	from, to, found := strings.Cut(text, "=")
	if !found || from == "" || to == "" {
		return Connect{}, errConnect
	}

	source, err := address.Parse("http://" + from)
	if err != nil || source.Path() != "/" {
		return Connect{}, errConnect
	}

	target, err := address.Parse("http://" + to)
	if err != nil || target.Path() != "/" {
		return Connect{}, errConnect
	}

	rule := Connect{host: source.Host(), port: written(from, &source), toHost: target.Host(), toPort: written(to, &target)}

	return rule, nil
}

// written is the port, or nothing when the text has none.
func written(text string, parsed *address.Address) string {
	if strings.LastIndexByte(text, ':') > strings.LastIndexByte(text, ']') {
		return parsed.Port()
	}

	return anyPort
}

// Host is the host whose requests go elsewhere.
func (c *Connect) Host() string { return c.host }

// Text says what goes where.
func (c *Connect) Text() string {
	from, to := c.host, c.toHost
	if c.port != anyPort {
		from += ":" + c.port
	}

	if c.toPort != anyPort {
		to += ":" + c.toPort
	}

	return from + " at " + to
}

// place is where a connection goes.
type place struct {
	address string
	// named tells that the user gave this place, so that it may be a private one.
	named bool
}

func find(rules []Connect, host, port string) (place, error) {
	other := false

	for index := range rules {
		rule := &rules[index]
		if rule.host != host {
			continue
		}

		if rule.port != anyPort && rule.port != port {
			other = true

			continue
		}

		if rule.toPort != anyPort {
			port = rule.toPort
		}

		return place{net.JoinHostPort(strings.Trim(rule.toHost, "[]"), port), true}, nil
	}

	if other {
		return place{}, fmt.Errorf("%s:%s %w", host, port, errRule)
	}

	if slices.ContainsFunc(rules, func(rule Connect) bool { return address.Sibling(rule.host) == host }) {
		return place{}, fmt.Errorf("%s %w", host, errSibling)
	}

	return place{net.JoinHostPort(strings.Trim(host, "[]"), port), false}, nil
}

// PrivateError tells that a host is inside a private network.
type PrivateError struct {
	// Place is the address with its port.
	Place string
}

// Error names the address.
func (p *PrivateError) Error() string { return "is at " + p.Place + ", which is not a public address" }

func dial(rules []Connect) func(ctx context.Context, network, target string) (net.Conn, error) {
	return func(ctx context.Context, network, target string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return nil, fmt.Errorf("connect: %w", err)
		}

		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}

		to, err := find(rules, host, port)
		if err != nil {
			return nil, err
		}

		dialer := &net.Dialer{Timeout: dialTimeout}
		if !to.named {
			dialer.Control = refusePrivate
		}

		connection, err := dialer.DialContext(ctx, network, to.address)
		if err != nil {
			return nil, fmt.Errorf("connect: %w", err)
		}

		return connection, nil
	}
}

// refusePrivate looks at the address that is really connected to, after the name was looked up.
func refusePrivate(_, target string, _ syscall.RawConn) error {
	where, err := netip.ParseAddrPort(target)
	if err != nil || !public(where.Addr()) {
		return &PrivateError{Place: target}
	}

	return nil
}

func reserved() []netip.Prefix {
	texts := []string{
		"0.0.0.0/8", "::/96", "::ffff:0:0:0/96", "fec0::/10", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "3fff::/20", "5f00::/16",
	}

	prefixes := make([]netip.Prefix, 0, len(texts))
	for _, text := range texts {
		prefixes = append(prefixes, netip.MustParsePrefix(text))
	}

	return prefixes
}

func public(ip netip.Addr) bool {
	const translated, sixToFour = "64:ff9b::/96", "2002::/16"

	ip = ip.WithZone("").Unmap()

	bytes := ip.As16()

	switch {
	case ip.Is6() && netip.MustParsePrefix(translated).Contains(ip):
		return public(netip.AddrFrom4([ipv4Length]byte(bytes[len(bytes)-ipv4Length:])))
	case ip.Is6() && netip.MustParsePrefix(sixToFour).Contains(ip):
		return public(netip.AddrFrom4([ipv4Length]byte(bytes[2 : 2+ipv4Length])))
	case !ip.IsGlobalUnicast() || ip.IsPrivate():
		return false
	}

	for _, prefix := range reserved() {
		if prefix.Contains(ip) {
			return false
		}
	}

	return true
}
