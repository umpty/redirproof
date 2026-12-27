// Package known reads the old addresses that are known from elsewhere, and finds the ones that a map forgets.
package known

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html/charset"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/plain"
	"github.com/umpty/redirproof/internal/sheet"
)

const (
	mostAddresses = 2_000_000
	longestLine   = 1 << 20
	head          = 4096
	packed        = "\x1f\x8b"
	utf8Mark      = "\xef\xbb\xbf"
	hidden        = "***"
)

var (
	errIndex = errors.New("is an index of sitemaps: give the sitemaps that it names, each with --known")
	errXML   = errors.New("is XML, and no sitemap")
	errJSON  = errors.New("holds JSON, which is not read: give a sitemap, an access log in the usual format, or a list with one address on each line")
	errEmpty = errors.New("holds no addresses")
	errMany  = errors.New("holds more than 2,000,000 different addresses")
	errSite  = errors.New("holds addresses without a site: give it with --old")
)

// Entry is a known address that is not in the map.
type Entry struct {
	// Show is the address as it may be printed.
	Show string
	// Key is the address as it can be compared.
	Key string
	// File is where it was found first.
	File string
	// Differs says what else the map has, when that is nearly the same: scheme, www, slash.
	Differs []string
	// Count is how many times it stands there.
	Count int
	order int
}

// Finder compares known addresses with a map.
type Finder struct {
	taken   map[string]bool
	near    map[string][]address.Address
	lost    map[string]*Entry
	site    *address.Address
	ignore  []*regexp.Regexp
	notes   []string
	ignored int
	// Unread counts the lines that nobody could read.
	Unread int
	open   bool
}

// NewFinder makes a finder for the rows of a map. The site goes before a path in a log or a list.
// With open, parts of an address that look like a secret are shown.
func NewFinder(rows []sheet.Row, site *address.Address, ignore []*regexp.Regexp, open bool) *Finder {
	finder := &Finder{
		taken: map[string]bool{}, near: map[string][]address.Address{}, lost: map[string]*Entry{}, site: site, ignore: ignore, open: open,
	}

	for index := range rows {
		row := &rows[index]
		finder.taken[row.Old.Key()] = true
		finder.near[alike(&row.Old)] = append(finder.near[alike(&row.Old)], row.Old)

		if row.Want.Gone == 0 {
			finder.taken[row.Want.New.Key()] = true
		}
	}

	return finder
}

// Pattern reads a pattern for paths, in which * stands for any text.
func Pattern(text string) *regexp.Regexp {
	return regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(text), `\*`, ".*") + "$")
}

// alike is the same for addresses that differ in http or https, www, or a slash at the end.
func alike(at *address.Address) string {
	query, _ := at.Query()

	return strings.TrimPrefix(at.Authority(), "www.") + strings.TrimSuffix(at.Path(), "/") + "?" + query
}

type counter struct {
	file      string
	addresses int
	errors    int
	redirects int
	methods   int
	queries   int
	unread    int
	firstBad  int
}

// Read takes the addresses of one file: a sitemap, an access log or a list, also when it is packed with gzip.
func (f *Finder) Read(name string, from io.Reader) error {
	reader := bufio.NewReaderSize(from, head)

	if start, _ := reader.Peek(len(packed)); string(start) == packed { //nolint:errcheck // a short file has no mark
		unpacked, err := gzip.NewReader(reader)
		if err != nil {
			return fmt.Errorf("unpack: %w", err)
		}

		reader = bufio.NewReaderSize(unpacked, head)
	}

	start, err := reader.Peek(head)
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read: %w", err)
	}

	count := &counter{file: name}
	start = bytes.TrimSpace(bytes.TrimPrefix(start, []byte(utf8Mark)))

	switch {
	case bytes.HasPrefix(start, []byte("<")):
		err = f.sitemap(reader, count)
	case bytes.HasPrefix(start, []byte("{")):
		return errJSON
	default:
		err = f.lines(reader, count)
	}

	if err != nil {
		return err
	}

	if count.addresses == 0 {
		return errEmpty
	}

	f.Unread += count.unread
	f.notes = append(f.notes, count.text())

	return nil
}

func (c *counter) text() string {
	var text strings.Builder

	text.WriteString(c.file + ": " + plain.Count(c.addresses, "known address", "known addresses"))

	for _, left := range []struct {
		count int
		about string
	}{
		{c.errors, "answered with an error"}, {c.redirects, "answered with a redirect"}, {c.methods, "with another method than GET"},
	} {
		if left.count > 0 {
			text.WriteString(", left out " + plain.Count(left.count, "request", "requests") + " " + left.about)
		}
	}

	if c.queries > 0 {
		text.WriteString(", " + plain.Count(c.queries, "request", "requests") + " with a query that the map does not have counted as the address without it")
	}

	if c.unread > 0 {
		text.WriteString(", " + plain.Count(c.unread, "line", "lines") + " could not be read")
		if c.firstBad > 0 {
			text.WriteString(", the first is line " + plain.Number(c.firstBad))
		}
	}

	return text.String()
}

func (f *Finder) sitemap(from io.Reader, count *counter) error {
	decoder := xml.NewDecoder(from)
	decoder.CharsetReader = charset.NewReaderLabel

	var (
		path []string
		text strings.Builder
	)

	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("read the sitemap: %w", err)
		}

		switch part := token.(type) {
		case xml.StartElement:
			path = append(path, part.Name.Local)
			if err := isSitemap(path); err != nil {
				return err
			}

			text.Reset()
		case xml.CharData:
			text.Write(part)
		case xml.EndElement:
			if slices.Equal(path, []string{"urlset", "url", "loc"}) {
				if err := f.address(strings.TrimSpace(text.String()), count); err != nil {
					return err
				}
			}

			path = path[:len(path)-1]
		}
	}
}

func isSitemap(path []string) error {
	switch {
	case len(path) > 1 || path[0] == "urlset":
		return nil
	case path[0] == "sitemapindex":
		return errIndex
	default:
		return errXML
	}
}

func (f *Finder) lines(from *bufio.Reader, count *counter) error {
	log := regexp.MustCompile(`"((?:[^"\\]|\\.)*)" (\d{3})(?: |$)`)
	isLog := false

	for number := 1; ; number++ {
		line, err := readLine(from)
		if err != nil && line == "" {
			return end(err)
		}

		line = strings.TrimSpace(strings.TrimPrefix(line, utf8Mark))
		found := log.FindStringSubmatch(line)
		isLog = isLog || found != nil && count.addresses == 0

		if err := f.line(line, found, isLog, count); err != nil {
			return err
		}

		if count.firstBad == 0 && count.unread > 0 {
			count.firstBad = number
		}
	}
}

func (f *Finder) line(line string, found []string, isLog bool, count *counter) error {
	switch {
	case line == "":
		return nil
	case isLog && found == nil:
		count.unread++

		return nil
	case isLog:
		return f.request(found[1], found[2], count)
	case strings.HasPrefix(line, "#"):
		return nil
	default:
		return f.address(line, count)
	}
}

func end(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}

	return fmt.Errorf("read: %w", err)
}

// readLine reads one line, and gives up on the rest of one that is too long.
func readLine(from *bufio.Reader) (string, error) {
	var line []byte

	for {
		part, more, err := from.ReadLine()
		if err != nil {
			return string(line), err
		}

		if len(line) < longestLine {
			line = append(line, part...)
		}

		if !more {
			return string(line), nil
		}
	}
}

// request takes one line of an access log. Of the line only the path is kept: the rest is about people.
func (f *Finder) request(request, status string, count *counter) error {
	words := strings.Split(request, " ")

	switch {
	case status >= "400":
		count.errors++
	case status >= "300" && status != "304":
		count.redirects++
	case len(words) != 3 || !strings.HasPrefix(words[2], "HTTP/"):
		count.unread++
	case words[0] != http.MethodGet && words[0] != http.MethodHead:
		count.methods++
	default:
		return f.visited(words[1], count)
	}

	return nil
}

// visited takes an address that somebody asked for. A query that the map does not have is dropped at once.
func (f *Finder) visited(target string, count *counter) error {
	at, err := f.parse(target)
	if err != nil {
		return count.bad(err)
	}

	if _, asks := at.Query(); asks && !f.taken[at.Key()] {
		count.queries++

		at = at.ReplaceQuery("")
	}

	show := at.Written()
	if !f.open {
		show = at.Origin() + withoutSecrets(at.Path())
	}

	return f.compare(&at, show, count)
}

// address takes an address that the user wrote down.
func (f *Finder) address(text string, count *counter) error {
	at, err := f.parse(text)
	if err != nil {
		return count.bad(err)
	}

	return f.compare(&at, at.Written(), count)
}

// bad counts what cannot be read. Without a site nothing can be, and that is worth stopping for.
func (c *counter) bad(err error) error {
	if errors.Is(err, errSite) {
		return err
	}

	c.unread++

	return nil
}

func (f *Finder) parse(text string) (address.Address, error) {
	if strings.HasPrefix(text, "/") {
		if f.site == nil {
			return address.Address{}, errSite
		}

		text = f.site.Origin() + text
	}

	at, err := address.Parse(text)
	if err != nil {
		return address.Address{}, fmt.Errorf("%w", err)
	}

	return at, nil
}

// compare keeps an address that is not in the map, under the text that may be printed.
func (f *Finder) compare(at *address.Address, show string, count *counter) error {
	count.addresses++

	if f.taken[at.Key()] {
		return nil
	}

	if slices.ContainsFunc(f.ignore, func(pattern *regexp.Regexp) bool { return pattern.MatchString(at.Path()) }) {
		f.ignored++

		return nil
	}

	if entry, found := f.lost[show]; found {
		entry.Count++

		return nil
	}

	if len(f.lost) >= mostAddresses {
		return errMany
	}

	f.lost[show] = &Entry{Show: show, Key: at.Key(), File: count.file, Count: 1, Differs: f.differs(at), order: len(f.lost)}

	return nil
}

// differs says in what the nearest address of the map differs, or nothing when there is none near.
func (f *Finder) differs(at *address.Address) []string {
	var least []string

	for index := range f.near[alike(at)] {
		other := &f.near[alike(at)][index]
		differs := []string{}

		if at.Scheme() != other.Scheme() {
			differs = append(differs, "scheme")
		}

		if strings.HasPrefix(at.Host(), "www.") != strings.HasPrefix(other.Host(), "www.") {
			differs = append(differs, "www")
		}

		if strings.HasSuffix(at.Path(), "/") != strings.HasSuffix(other.Path(), "/") {
			differs = append(differs, "slash")
		}

		if len(differs) > 0 && (least == nil || len(differs) < len(least)) {
			least = differs
		}
	}

	return least
}

// withoutSecrets hides the parts of a path that look like a mail address or a token.
func withoutSecrets(path string) string {
	const token = 20

	parts := strings.Split(path, "/")
	for index, part := range parts {
		letters := strings.ContainsAny(strings.ToLower(part), "abcdefghijklmnopqrstuvwxyz")
		digits := strings.ContainsAny(part, "0123456789")
		whole := strings.Trim(strings.ToLower(part), "0123456789abcdef-") == "" || !strings.ContainsAny(part, "-_.,+")

		if strings.Contains(part, "@") || strings.Contains(part, "%40") || len(part) >= token && letters && digits && whole {
			parts[index] = hidden
		}
	}

	return strings.Join(parts, "/")
}

// Lost are the known addresses that the map does not have, the most asked for first.
func (f *Finder) Lost() []*Entry {
	entries := make([]*Entry, 0, len(f.lost))
	for _, entry := range f.lost {
		entries = append(entries, entry)
	}

	slices.SortFunc(entries, func(one, other *Entry) int {
		return cmp.Or(cmp.Compare(other.Count, one.Count), cmp.Compare(one.order, other.order))
	})

	return entries
}

// Notes say what was read and what was left out.
func (f *Finder) Notes() []string {
	if f.ignored == 0 {
		return f.notes
	}

	return append(slices.Clone(f.notes), plain.Count(f.ignored, "known address was", "known addresses were")+" left out by --ignore")
}
