// Package page reads what a web page says about itself to a browser and to a search engine.
package page

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"

	"github.com/umpty/redirproof/internal/address"
)

// longestTitle is how much of a title or a headline is kept.
const longestTitle = 200

// mostHeadings is how many of the smaller headings are looked at.
const mostHeadings = 20

var errSum = errors.New("a sum has another length")

// Sum tells texts apart without keeping them.
type Sum [sha256.Size]byte

// MarshalText writes the sum in hexadecimal digits.
func (s Sum) MarshalText() ([]byte, error) { return hex.AppendEncode(nil, s[:]), nil }

// UnmarshalText reads what MarshalText wrote.
func (s *Sum) UnmarshalText(text []byte) error {
	if hex.DecodedLen(len(text)) != len(s) {
		return errSum
	}

	if _, err := hex.Decode(s[:], text); err != nil {
		return fmt.Errorf("read a sum: %w", err)
	}

	return nil
}

// Page is what is kept of a page.
type Page struct {
	// Refresh is where the page sends its visitors by itself, when that is another address.
	Refresh *address.Address `json:"refresh,omitzero"`
	// Title is what stands in the bar of a browser.
	Title string `json:"title,omitzero"`
	// Headline is the first heading.
	Headline string `json:"headline,omitzero"`
	// NoIndex says where search engines are told to leave the page out.
	NoIndex string `json:"noindex,omitzero"`
	// Error is the title or the headline that says there is no such page.
	Error string `json:"error,omitzero"`
	// Unclear is something that the page says to a browser or a search engine, and that nobody can read.
	Unclear string `json:"unclear,omitzero"`
	// Block is the title or the header that says that a robot was stopped, or that the site is closed.
	Block string `json:"block,omitzero"`
	// Canonical are the addresses that the page calls the original, when they are not its own.
	Canonical []address.Address `json:"canonical,omitzero"`
	// Sketch is a picture of the words outside the navigation, to compare pages that are new in part each time.
	Sketch Sketch `json:"sketch,omitzero"`
	// Prose is a picture of the words that are in no link and no list either, and Words is how many those are.
	Prose Sketch `json:"prose,omitzero"`
	Words int    `json:"words,omitzero"`
	// NoScript tells that only a visitor without JavaScript is sent on by Refresh.
	NoScript bool `json:"noscript,omitzero"`
	// Text is the sum of all that can be read, or of the start of a file that is no page.
	Text Sum `json:"text,omitzero"`
	// Shape is the sum of the text without what may differ on an error page: numbers, dates, tokens, and words of the address.
	Shape Sum `json:"shape,omitzero"`
	// Empty tells that there is nothing to see without JavaScript.
	Empty bool `json:"empty,omitzero"`
	// Unlike tells that this is a page where the address promises a file.
	Unlike bool `json:"unlike,omitzero"`
	// Cut tells that not all of the page could be read.
	Cut bool `json:"cut,omitzero"`
	// HTML tells that this is a web page and no other file.
	HTML bool `json:"html,omitzero"`
}

// Source is an answer with status 200.
type Source struct {
	At     *address.Address
	Header http.Header
	Body   []byte
	// HTML tells that the body is a web page. Of other files it is only the start.
	HTML bool
	Cut  bool
	// Empty tells that nothing at all was sent.
	Empty bool
}

type reader struct {
	at       *address.Address
	page     *Page
	base     *address.Address
	text     strings.Builder
	body     strings.Builder
	prose    strings.Builder
	lower    []string
	pictures bool
}

// Read reads a page.
func Read(source *Source) *Page {
	reader := &reader{at: source.At, base: source.At, page: &Page{Cut: source.Cut, HTML: source.HTML, Empty: source.Empty}}
	reader.header(source.Header)

	if !source.HTML {
		reader.page.Text = sha256.Sum256(source.Body)
		reader.page.Shape = reader.page.Text

		if isText(source.Header.Get("Content-Type")) {
			reader.page.Shape = sumOf(lasting(string(source.Body), ownWords(source.At)))
		}

		return reader.page
	}

	reader.page.Unlike = source.Header.Get("Content-Type") != "" && promisesFile(source.At.Path())

	if root := parse(source); root != nil {
		reader.walk(root)
	} else {
		reader.page.Cut = true
	}

	reader.finish()

	return reader.page
}

func isText(kind string) bool {
	kind, _, _ = strings.Cut(strings.ToLower(kind), ";")

	return strings.HasPrefix(kind, "text/") || strings.Contains(kind, "json") || strings.Contains(kind, "xml")
}

func parse(source *Source) *html.Node {
	var from io.Reader = bytes.NewReader(source.Body)

	if decoded, err := charset.NewReader(from, source.Header.Get("Content-Type")); err == nil {
		from = decoded
	}

	root, err := html.Parse(from)
	if err != nil {
		return nil
	}

	return root
}

// promisesFile tells whether the name in a path is that of a document, a picture or a sound. Names such as vue.js and
// File:Logo.png are also those of pages.
func promisesFile(at string) bool {
	name := path.Base(at)

	return !strings.Contains(name, ":") && slices.Contains([]string{
		".pdf", ".jpg", ".jpeg", ".png", ".gif", ".webp", ".zip", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".mp3", ".mp4", ".csv", ".xml",
	}, strings.ToLower(path.Ext(name)))
}

func (r *reader) header(header http.Header) {
	for _, value := range header.Values("X-Robots-Tag") {
		if forbidsIndex(value) {
			r.page.NoIndex = "the header X-Robots-Tag"
		}
	}

	for _, value := range header.Values("Link") {
		for _, link := range links(value) {
			if isCanonical(link.parameters) {
				r.canonical(link.target)
			}
		}
	}

	r.refresh(header.Get("Refresh"))

	if header.Get("Cf-Mitigated") != "" {
		r.page.Block = "cf-mitigated: " + header.Get("Cf-Mitigated")
	}
}

type link struct{ target, parameters string }

// links reads the header Link. The addresses in it can hold commas and semicolons.
func links(value string) []link {
	var found []link

	for {
		_, rest, more := strings.Cut(value, "<")
		if !more {
			return found
		}

		target, rest, closed := strings.Cut(rest, ">")
		if !closed {
			return found
		}

		end := strings.IndexByte(rest, '<')
		if end < 0 {
			end = len(rest)
		}

		found = append(found, link{target, strings.TrimRight(rest[:end], ", \t")})
		value = rest[end:]
	}
}

func isCanonical(parameters string) bool {
	for parameter := range strings.SplitSeq(strings.ToLower(parameters), ";") {
		name, value, _ := strings.Cut(strings.TrimSpace(parameter), "=")
		if strings.TrimSpace(name) == "rel" && slices.Contains(strings.Fields(strings.Trim(strings.TrimSpace(value), `"'`)), "canonical") {
			return true
		}
	}

	return false
}

// forbidsIndex reads a value such as "googlebot: noindex, nofollow". A name counts until the next one.
func forbidsIndex(value string) bool {
	robot := ""

	for part := range strings.SplitSeq(strings.ToLower(value), ",") {
		rule := strings.TrimSpace(part)

		name, rest, found := strings.Cut(rule, ":")
		if found && !strings.HasPrefix(name, "max-") && name != "unavailable_after" {
			robot, rule = strings.TrimSpace(name), strings.TrimSpace(rest)
		}

		if (rule == "noindex" || rule == "none") && (robot == "" || isSearchEngine(robot)) {
			return true
		}
	}

	return false
}

func isSearchEngine(robot string) bool { return robot == "googlebot" || robot == "bingbot" }

func (r *reader) walk(root *html.Node) {
	node := root

	for node != nil {
		if r.visit(node) && node.FirstChild != nil {
			node = node.FirstChild

			continue
		}

		for node != nil && node.NextSibling == nil {
			node = node.Parent
		}

		if node != nil {
			node = node.NextSibling
		}
	}
}

// visit takes what matters from a node, and tells whether to look inside.
func (r *reader) visit(node *html.Node) bool {
	if node.Type == html.TextNode {
		r.write(node)

		return false
	}

	if node.Type != html.ElementNode {
		return node.Type == html.DocumentNode
	}

	if node.Namespace != "" {
		r.pictures = true

		return false
	}

	if node.DataAtom == atom.Noscript {
		r.withoutScript(inner(node))

		return false
	}

	r.words(node)

	return !slices.Contains([]atom.Atom{atom.Script, atom.Style, atom.Template, atom.Title}, node.DataAtom)
}

// write keeps a text, and also apart when it belongs to the page itself and not to the frame around it.
func (r *reader) write(node *html.Node) {
	text := node.Data + " "
	r.text.WriteString(text)

	inList := false

	for parent := range node.Ancestors() {
		switch parent.DataAtom { //nolint:exhaustive // the others hold text of the page
		case atom.Nav, atom.Header, atom.Footer, atom.Select, atom.Button, atom.H1:
			return
		case atom.A, atom.Li:
			inList = true
		}
	}

	r.body.WriteString(text)

	if !inList {
		r.prose.WriteString(text)
	}
}

func (r *reader) words(node *html.Node) {
	switch node.DataAtom { //nolint:exhaustive // there are hundreds, and the others only hold these
	case atom.Title:
		if r.page.Title == "" {
			r.page.Title = short(inner(node))
		}
	case atom.H1:
		if r.page.Headline == "" {
			r.page.Headline = short(inner(node))
		}
	case atom.H2, atom.H3, atom.H4:
		if len(r.lower) < mostHeadings {
			r.lower = append(r.lower, short(inner(node)))
		}
	case atom.Img, atom.Video, atom.Object, atom.Embed, atom.Iframe, atom.Canvas, atom.Frame:
		r.pictures = true
	default:
		r.orders(node)
	}
}

// withoutScript looks for a refresh in what only a visitor without JavaScript gets, and a search engine is often one.
func (r *reader) withoutScript(text string) {
	root, err := html.Parse(strings.NewReader(text))
	if err != nil || r.page.Refresh != nil {
		return
	}

	for node := range root.Descendants() {
		if node.DataAtom == atom.Meta && isRefresh(node) {
			r.refresh(attribute(node, "content"))
			r.page.NoScript = r.page.Refresh != nil
		}
	}
}

func isRefresh(node *html.Node) bool {
	return strings.EqualFold(strings.TrimSpace(attribute(node, "http-equiv")), "refresh")
}

// orders are what a page tells a browser or a search engine to do.
func (r *reader) orders(node *html.Node) {
	switch node.DataAtom { //nolint:exhaustive // the others say nothing
	case atom.Base:
		if next, err := r.at.Resolve(attribute(node, "href")); err == nil {
			r.base = &next
		}
	case atom.Meta:
		r.meta(node)
	case atom.Link:
		if inHead(node) && slices.Contains(strings.Fields(strings.ToLower(attribute(node, "rel"))), "canonical") {
			r.canonical(attribute(node, "href"))
		}
	}
}

func inHead(node *html.Node) bool {
	return node.Parent != nil && node.Parent.DataAtom == atom.Head
}

func attribute(node *html.Node, name string) string {
	for _, one := range node.Attr {
		if one.Key == name && one.Namespace == "" {
			return one.Val
		}
	}

	return ""
}

func inner(node *html.Node) string {
	var text strings.Builder

	for child := range node.Descendants() {
		if child.Type == html.TextNode {
			text.WriteString(child.Data + " ")
		}
	}

	return text.String()
}

func short(text string) string {
	letters := []rune(strings.Join(strings.Fields(text), " "))

	return string(letters[:min(len(letters), longestTitle)])
}

func (r *reader) meta(node *html.Node) {
	content := attribute(node, "content")

	switch strings.ToLower(strings.TrimSpace(attribute(node, "name"))) {
	case "robots", "googlebot", "bingbot":
		if forbidsIndex(strings.Join(strings.Fields(content), ",")) {
			r.page.NoIndex = "the page"
		}
	}

	if isRefresh(node) {
		r.refresh(content)
	}
}

func (r *reader) canonical(target string) {
	if strings.TrimSpace(target) == "" {
		return
	}

	named, err := r.base.Resolve(target)
	if err != nil {
		r.page.Unclear = "an original address that cannot be read"

		return
	}

	if named.Key() == r.at.Key() {
		return
	}

	if !slices.ContainsFunc(r.page.Canonical, func(one address.Address) bool { return one.Key() == named.Key() }) {
		r.page.Canonical = append(r.page.Canonical, named)
	}
}

// refresh reads a value such as "0; url=/other" the way a browser does. Without an address the page only loads itself again.
func (r *reader) refresh(value string) {
	target := refreshTarget(value)
	if target == "" || r.page.Refresh != nil {
		return
	}

	next, err := r.base.Resolve(target)
	r.page.NoScript = false

	switch {
	case err != nil:
		r.page.Unclear = "a refresh to an address that cannot be read"
	case next.Key() != r.at.Key():
		r.page.Refresh = &next
	}
}

func refreshTarget(value string) string {
	rest := strings.TrimLeft(strings.TrimSpace(value), "0123456789.")
	if rest == strings.TrimSpace(value) {
		return ""
	}

	target := strings.TrimSpace(rest)
	separated := strings.TrimLeft(target, ";,")

	// Something other than a separator follows the number, so a browser passes over the whole value.
	if target == rest && separated == target {
		return ""
	}

	if separated != target {
		target = strings.TrimSpace(target[1:])
	}

	if name := "url"; len(target) >= len(name) && strings.EqualFold(target[:len(name)], name) {
		if behind, found := strings.CutPrefix(strings.TrimSpace(target[len(name):]), "="); found {
			target = strings.TrimSpace(behind)
		}
	}

	return unquoted(target)
}

func unquoted(text string) string {
	if text == "" || text[0] != '"' && text[0] != '\'' {
		return text
	}

	inner, _, _ := strings.Cut(text[1:], text[:1])

	return strings.TrimSpace(inner)
}

func (r *reader) finish() {
	words := strings.Fields(r.text.String())
	whole := r.page.Title + "\n" + strings.Join(words, " ")

	r.page.Text = sha256.Sum256([]byte(whole))
	own := ownWords(r.at)
	prose := lasting(r.prose.String(), own)
	r.page.Shape = sumOf(lasting(whole, own))
	r.page.Sketch = draw(lasting(r.body.String(), own))
	r.page.Prose, r.page.Words = draw(prose), len(prose)
	r.page.Empty = len(words) == 0 && !r.pictures

	for _, line := range []string{r.page.Title, r.page.Headline} {
		if r.page.Error == "" && saysMissing(line, own) {
			r.page.Error = line
		}

		if r.page.Block == "" && saysBlocked(line) {
			r.page.Block = line
		}
	}

	r.smaller()
}

// smaller looks at the headings below the first one. A page has many of them, about many things, so only a short sentence
// that says it in full counts.
func (r *reader) smaller() {
	const longest = 10

	for _, line := range r.lower {
		if r.page.Error == "" && len(strings.Fields(line)) <= longest && saysSo(line) {
			r.page.Error = line
		}
	}
}

// lasting are the words of a text without what an error page repeats, counts or makes up.
func lasting(text string, own map[string]bool) []string {
	const token = 24

	return slices.DeleteFunc(split(text), func(word string) bool {
		return own[word] || len(word) >= token && isASCII(word) || isDate(word) || strings.ContainsFunc(word, unicode.IsDigit)
	})
}

func isASCII(word string) bool {
	return !strings.ContainsFunc(word, func(letter rune) bool { return letter > unicode.MaxASCII })
}

func sumOf(words []string) Sum { return sha256.Sum256([]byte(strings.Join(words, " "))) }

func ownWords(at *address.Address) map[string]bool {
	query, _ := at.Query()
	own := map[string]bool{}

	for _, text := range []string{at.Path(), strings.ReplaceAll(query, "+", " ")} {
		if plain, err := url.PathUnescape(text); err == nil {
			text = plain
		}

		for _, word := range split(text) {
			own[word] = true
		}
	}

	return own
}

func split(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(letter rune) bool { return !unicode.IsLetter(letter) && !unicode.IsDigit(letter) })
}
