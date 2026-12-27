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
	"sync"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"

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
	deepest       = 1000
	longestText   = 64 << 10
)

var (
	errIndex  = errors.New("is an index of sitemaps: give the sitemaps that it names, each with --known")
	errXML    = errors.New("is XML, and no sitemap")
	errJSON   = errors.New("holds JSON, which is not read: give a sitemap, an access log in the usual format, or a list with one address on each line")
	errFields = errors.New("is a log with a line of field names, as IIS and CloudFront write it, which is not read: give an access log in the usual format of Apache and nginx, or a list")
	errTable  = errors.New("is a table: give a list with nothing but one address on each line. When a comma or a semicolon is part of the addresses, write it as %2C or %3B")
	errLoad   = errors.New("is a log of a load balancer of AWS, which is not read, because it names the request in another place than Apache and nginx do: " +
		"give a list with the addresses, one on each line")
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
	hosts   map[string]bool
	near    map[string][]address.Address
	lost    map[string]*Entry
	site    *address.Address
	ignore  []*regexp.Regexp
	notes   []string
	limits  []string
	ignored int
	// Unread counts the lines that nobody could read.
	Unread int
	open   bool
}

// NewFinder makes a finder for the rows of a map. The site goes before a path in a log or a list.
// With open, parts of an address that look like a secret are shown.
func NewFinder(rows []sheet.Row, site *address.Address, ignore []*regexp.Regexp, open bool) *Finder {
	finder := &Finder{
		taken: map[string]bool{}, hosts: map[string]bool{}, near: map[string][]address.Address{}, lost: map[string]*Entry{}, site: site, ignore: ignore, open: open,
	}

	for index := range rows {
		row := &rows[index]
		finder.taken[row.Old.Key()] = true
		finder.hosts[row.Old.Host()] = true
		finder.hosts[address.Sibling(row.Old.Host())] = true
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
	comments  int
	others    int
	firstBad  int
}

// Read takes the addresses of one file: a sitemap, an access log or a list, also when it is packed with gzip.
func (f *Finder) Read(name string, from io.Reader) error {
	reader, err := unpack(from)
	if err != nil {
		return err
	}

	reader, start, err := peek(reader)
	if err != nil {
		return err
	}

	count := &counter{file: name}
	start = bytes.TrimSpace(bytes.TrimPrefix(start, []byte(utf8Mark)))

	if bytes.HasPrefix(start, []byte("<")) {
		err = f.sitemap(reader, count)
	} else if err = isOther(start); err == nil {
		err = f.lines(reader, count)
	}

	if err != nil {
		return err
	}

	if count.addresses == 0 {
		return errEmpty
	}

	f.Unread += count.unread

	if count.isWhole() {
		f.notes = append(f.notes, count.text())
	} else {
		f.limits = append(f.limits, count.text())
	}

	return nil
}

// unpack reads through gzip, and through the UTF-16 that spreadsheets on Windows write, with a mark in front.
func unpack(from io.Reader) (*bufio.Reader, error) {
	reader := bufio.NewReaderSize(from, head)

	if start, _ := reader.Peek(len(packed)); string(start) == packed { //nolint:errcheck // a short file has no mark
		unpacked, err := gzip.NewReader(reader)
		if err != nil {
			return nil, fmt.Errorf("unpack: %w", err)
		}

		reader = bufio.NewReaderSize(unpacked, head)
	}

	return bufio.NewReaderSize(transform.NewReader(reader, unicode.BOMOverride(encoding.Nop.NewDecoder())), head), nil
}

// peek looks at the start of a file. Old programs on a Mac end a line with a sign that nobody else uses for that.
func peek(reader *bufio.Reader) (from *bufio.Reader, start []byte, err error) {
	start, err = reader.Peek(head)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, fmt.Errorf("read: %w", err)
	}

	if bytes.Contains(start, []byte("\r")) && !bytes.Contains(start, []byte("\n")) {
		return bufio.NewReaderSize(&unixLines{reader}, head), bytes.ReplaceAll(start, []byte("\r"), []byte("\n")), nil
	}

	return reader, start, nil
}

// unixLines reads a file with the line ends of old Mac programs.
type unixLines struct{ from io.Reader }

func (u *unixLines) Read(into []byte) (int, error) {
	count, err := u.from.Read(into)

	for index := range count {
		if into[index] == '\r' {
			into[index] = '\n'
		}
	}

	return count, err //nolint:wrapcheck // it is a reader in between
}

// isOther knows files that hold addresses in a way that is not read.
func isOther(start []byte) error {
	switch {
	case bytes.HasPrefix(start, []byte("{")):
		return errJSON
	case bytes.HasPrefix(start, []byte("#")) && bytes.Contains(start, []byte("#Fields:")):
		return errFields
	case isLoad(start):
		return errLoad
	case isTable(start):
		return errTable
	default:
		return nil
	}
}

// isLoad knows the logs of the load balancers of AWS: a kind, a moment and the name of the balancer, or the last two only.
func isLoad(start []byte) bool {
	return regexp.MustCompile(`^((https?|h2|grpcs?|wss?|tls) )?\d{4}-\d\d-\d\dT[\d:.]+Z \S+ [\d.a-f:]+:\d+ `).Match(start)
}

// isTable knows an export with more columns: the first line has names in it, or every line has something behind the address
// that is no part of one.
func isTable(start []byte) bool {
	lines := strings.Split(strings.TrimSpace(string(start)), "\n")
	if len(lines) > 1 && len(start) >= head-len(utf8Mark)-1 {
		// The last one can be half.
		lines = lines[:len(lines)-1]
	}

	first, tables, others := "", 0, 0

	for _, line := range lines {
		line = strings.TrimSpace(line)

		switch {
		case line == "", strings.HasPrefix(line, "#"), mayHaveComma(line):
			continue
		case hasMore().MatchString(line):
			tables++
		default:
			others++
		}

		if first == "" {
			first = line
		}
	}

	return tables > 0 && others == 0 || hasNames(first)
}

// mayHaveComma tells whether an address has a query, because commas are usual in one.
func mayHaveComma(line string) bool {
	comma := strings.IndexAny(line, ",;")

	return comma >= 0 && strings.Contains(line[:comma], "?")
}

func hasNames(line string) bool {
	cells := strings.FieldsFunc(line, func(letter rune) bool { return letter == ',' || letter == ';' || letter == '\t' })

	return len(cells) > 1 && !strings.Contains(line, `" `) && !strings.Contains(cells[0], "/")
}

// hasMore finds a second cell behind an address: a number, a text in quotes or with a space in it, or another address.
//
//nolint:gochecknoglobals // it never changes
var hasMore = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^"?(https?:/)?/[^,;\t" ]*("?[,;] *(-?[\d.%]*|".*|https?://.*|/.*|[^,;]* .*|[^./=]*)$|"?\t| +\d+$)`)
})

// isWhole tells whether every line was taken as it stands.
func (c *counter) isWhole() bool {
	return c.errors+c.redirects+c.methods+c.queries+c.comments+c.unread+c.others == 0
}

func (c *counter) text() string {
	var text strings.Builder

	text.WriteString(c.file + ": " + plain.Count(c.addresses, "known address", "known addresses"))

	for _, left := range []struct {
		count int
		about string
	}{
		{c.errors, "answered with an error"}, {c.redirects, "answered with a redirect"}, {c.methods, "with another method than GET"}, {c.others, "for a host that is not in the map"},
	} {
		if left.count > 0 {
			text.WriteString(", left out " + plain.Count(left.count, "request", "requests") + " " + left.about)
		}
	}

	if c.comments > 0 {
		text.WriteString(", left out " + plain.Count(c.comments, "line", "lines") + " with # in front")
	}

	if c.queries > 0 {
		text.WriteString(", " + plain.Count(c.queries, "request", "requests") + " with a query counted as the address without it")
	}

	if c.unread > 0 {
		text.WriteString(", " + plain.Count(c.unread, "line", "lines") + " could not be read")
		if c.firstBad > 0 {
			text.WriteString(", the first is line " + plain.Number(c.firstBad))
		}
	}

	return text.String()
}

// decode reads the encoding that an XML file names. UTF-16 was read as such already, by its mark.
func decode(label string, input io.Reader) (io.Reader, error) {
	if strings.HasPrefix(strings.ToLower(label), "utf-16") {
		return input, nil
	}

	decoded, err := charset.NewReaderLabel(label, input)
	if err != nil {
		return nil, fmt.Errorf("the encoding %s: %w", label, err)
	}

	return decoded, nil
}

// place is where a sitemap is read.
type place struct {
	path []string
	text strings.Builder
}

func (f *Finder) sitemap(from io.Reader, count *counter) error {
	decoder := xml.NewDecoder(from)
	decoder.CharsetReader = decode

	at := &place{}

	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("read the sitemap: %w", err)
		}

		if err := f.part(token, at, count); err != nil {
			return err
		}
	}
}

func (f *Finder) part(token xml.Token, at *place, count *counter) error {
	switch part := token.(type) {
	case xml.StartElement:
		at.path = append(at.path, part.Name.Local)
		at.text.Reset()

		return isSitemap(at.path)
	case xml.CharData:
		if at.text.Len() < longestText {
			at.text.Write(part)
		}
	case xml.EndElement:
		isAddress := slices.Equal(at.path, []string{"urlset", "url", "loc"})
		at.path = at.path[:len(at.path)-1]

		if isAddress {
			return f.address(strings.TrimSpace(at.text.String()), count)
		}
	}

	return nil
}

func isSitemap(path []string) error {
	switch {
	case len(path) > deepest:
		return errXML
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
		count.comments++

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
	at, err := f.parse(unescape(target))
	if err != nil {
		return count.bad(err)
	}

	// A request that names another host was made to use this server as a way to it.
	if !strings.HasPrefix(target, "/") && !f.hosts[at.Host()] {
		count.others++

		return nil
	}

	bare := at.ReplaceQuery("")

	query, asks := at.Query()
	if asks && !f.taken[at.Key()] && (onlyTracks(query) || !f.taken[bare.Key()]) {
		count.queries++

		at, asks = bare, false
	}

	show := at.Written()
	if !f.open {
		show = at.Origin() + withoutSecrets(at.Path())
		if asks {
			show += "?" + withoutValues(query)
		}
	}

	return f.compare(&at, show, count)
}

// unescape turns the ways in which Apache and nginx write a strange byte into the way of an address.
func unescape(target string) string {
	if !strings.Contains(target, `\`) {
		return target
	}

	return strings.NewReplacer(`\x`, "%", `\"`, "%22", `\\`, "%5C").Replace(target)
}

// onlyTracks tells whether a query says where a visitor came from, and nothing about the page.
func onlyTracks(query string) bool {
	for part := range strings.SplitSeq(strings.ToLower(query), "&") {
		name, _, _ := strings.Cut(part, "=")
		if name != "" && !strings.HasPrefix(name, "utm_") && !slices.Contains([]string{"gclid", "fbclid", "msclkid", "dclid", "wbraid", "gbraid"}, name) {
			return false
		}
	}

	return true
}

func withoutValues(query string) string {
	parts := strings.Split(query, "&")
	for index, part := range parts {
		name, _, found := strings.Cut(part, "=")

		parts[index] = hidden
		if found {
			parts[index] = withoutSecrets(name) + "=" + hidden
		}
	}

	return strings.Join(parts, "&")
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

	// An address without its query is another page, and close enough to look at the map again.
	if bare := at.ReplaceQuery(""); bare.Key() != at.Key() && f.taken[bare.Key()] {
		least = []string{"query"}
	}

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
	parts := strings.Split(path, "/")
	for index, part := range parts {
		name, behind, found := strings.Cut(part, ";")

		pieces := strings.FieldsFunc(name, func(letter rune) bool { return strings.ContainsRune("-_.,+~=!%", letter) })
		if strings.Contains(name, "@") || strings.Contains(name, "%40") || slices.ContainsFunc(pieces, isToken) {
			name = hidden
		}

		// Behind a semicolon stands the session of a visitor, as in cart.php;jsessionid=1.
		if parts[index] = name; found && behind != "" {
			parts[index] += ";" + hidden
		}
	}

	return strings.Join(parts, "/")
}

// isToken tells whether a word was made by a machine: long, with letters and digits through each other or with capitals
// in its middle.
func isToken(word string) bool {
	const (
		short, long  = 10, 20
		many, enough = 3, 4
	)

	if len(word) < short {
		return false
	}

	upper := count(word, 'A', 'Z')
	lower := count(word, 'a', 'z')
	digits := count(word, '0', '9')

	if digits > 0 && upper > 0 && lower > 0 || turns(word) >= enough {
		return true
	}

	return len(word) >= long && (digits > 0 && digits < len(word) || upper >= many && lower >= many)
}

func count(word string, from, to byte) int {
	found := 0

	for index := range len(word) {
		if word[index] >= from && word[index] <= to {
			found++
		}
	}

	return found
}

// turns counts how often a word goes from letters to digits or back.
func turns(word string) int {
	found := 0

	for index := range len(word) - 1 {
		if count(word[index:index+1], '0', '9') != count(word[index+1:index+2], '0', '9') {
			found++
		}
	}

	return found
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

// Notes say which files were read to the last line.
func (f *Finder) Notes() []string { return f.notes }

// Limits say what was left out of the others, or counted in another way.
func (f *Finder) Limits() []string { return f.limits }

// Ignored is how many known addresses a pattern left out.
func (f *Finder) Ignored() int { return f.ignored }
