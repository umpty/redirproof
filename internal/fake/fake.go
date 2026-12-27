// Package fake is a web server for the tests, with and without TLS, that remembers what it was asked.
package fake

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Request is one that arrived.
type Request struct {
	Moment time.Time
	Header http.Header
	Method string
	// URL is the scheme, the host and the target as they arrived.
	URL string
}

// Site is a server with a port for http and one for https.
type Site struct {
	plain    *httptest.Server
	secure   *httptest.Server
	CA       string
	requests []Request
	open     int
	most     int
	lock     sync.Mutex
}

// Start starts a server whose certificate holds the names.
func Start(tb testing.TB, handler http.HandlerFunc, names ...string) *Site {
	tb.Helper()

	return StartHasty(tb, handler, 0, names...)
}

// StartHasty starts a server that closes a connection on which nothing arrives for a while, as many do.
func StartHasty(tb testing.TB, handler http.HandlerFunc, after time.Duration, names ...string) *Site {
	tb.Helper()

	site := &Site{CA: filepath.Join(tb.TempDir(), "ca.pem")}
	certificate := site.certify(tb, names)

	listen := func(scheme string) *httptest.Server {
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			site.remember(scheme, request)
			handler(writer, request)
		}))
		server.Config.ConnState = site.count
		server.Config.ReadHeaderTimeout, server.Config.IdleTimeout = after, after

		return server
	}

	site.plain = listen("http")
	site.plain.Start()

	site.secure = listen("https")
	site.secure.TLS = &tls.Config{Certificates: []tls.Certificate{*certificate}, MinVersion: tls.VersionTLS12}
	site.secure.StartTLS()

	tb.Cleanup(func() {
		site.plain.Close()
		site.secure.Close()
	})

	return site
}

func (s *Site) certify(tb testing.TB, names []string) *tls.Certificate {
	tb.Helper()

	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatalf("make a key: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake"}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}

	signed, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		tb.Fatalf("make a certificate: %v", err)
	}

	const ownerOnly = 0o600

	text := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: signed})
	if err := os.WriteFile(s.CA, text, ownerOnly); err != nil {
		tb.Fatalf("write the certificate: %v", err)
	}

	return &tls.Certificate{Certificate: [][]byte{signed}, PrivateKey: private}
}

func (s *Site) remember(scheme string, request *http.Request) {
	s.lock.Lock()
	defer s.lock.Unlock()

	s.requests = append(s.requests, Request{
		Moment: time.Now(), Header: request.Header.Clone(), Method: request.Method,
		URL: scheme + "://" + request.Host + request.RequestURI,
	})
}

func (s *Site) count(_ net.Conn, state http.ConnState) {
	s.lock.Lock()
	defer s.lock.Unlock()

	switch state {
	case http.StateNew:
		s.open++
		s.most = max(s.most, s.open)
	case http.StateClosed, http.StateHijacked:
		s.open--
	case http.StateActive, http.StateIdle:
	}
}

// MostOpen is how many connections were open at the same time.
func (s *Site) MostOpen() int {
	s.lock.Lock()
	defer s.lock.Unlock()

	return s.most
}

// Requests are those that arrived until now.
func (s *Site) Requests() []Request {
	s.lock.Lock()
	defer s.lock.Unlock()

	return append([]Request(nil), s.requests...)
}

// Connect are the options that bring the program here for a host.
func (s *Site) Connect(host string) []string {
	return []string{
		"--connect", host + ":80=" + s.plain.Listener.Addr().String(),
		"--connect", host + ":443=" + s.secure.Listener.Addr().String(),
	}
}

// Page writes a web page.
func Page(writer http.ResponseWriter, head, body string) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	//nolint:errcheck // a client that went away is part of some tests
	_, _ = fmt.Fprintf(writer, "<!doctype html><html><head>%s</head><body>%s</body></html>", head, body)
}

// Words are a few words that belong to one path only, as the text of a real page does.
func Words(path string) string {
	const letters, length = "abcdefghijklmnop", 12

	sum := sha256.Sum256([]byte(path))

	text := make([]byte, 0, length+1)
	for index := range length {
		if index == length/2 {
			text = append(text, ' ')
		}

		text = append(text, letters[sum[index]%byte(len(letters))])
	}

	return string(text)
}

// Redirect sends the client on, with the target exactly as it is given.
func Redirect(writer http.ResponseWriter, status int, target string) {
	writer.Header()["Location"] = []string{target}
	writer.WriteHeader(status)
}
