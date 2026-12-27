package page

import (
	"maps"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/umpty/redirproof/internal/address"
)

// Name says what of an address stands in the headline of its page.
type Name int

const (
	// NoName is a headline that has nothing of the address.
	NoName Name = iota
	// PartName is one with a word of a directory in the address, such as Shoes for /shoes/red.
	PartName
	// FullName is one with a word of the last part or of the query, as a page about one thing has.
	FullName
)

// Name looks for words of the address in the headline, or in the title when there is none. The words of the start page and
// of the host are on every page and say nothing about a directory.
func (p *Page) Name(at *address.Address, start *Page) Name {
	name := p.Headline
	if name == "" {
		name = p.Title
	}

	// A headline with the whole path in it is that of an error page.
	if whole := strings.TrimSuffix(at.Path(), "/"); whole != "" && strings.Contains(strings.ToLower(name), strings.ToLower(whole)) {
		return NoName
	}

	words := split(name)
	last := at.With("/" + path.Base(at.Path()))
	own := ownWords(&last)

	// An address such as /products has nothing but a word that says little elsewhere.
	if slices.ContainsFunc(slices.Collect(maps.Keys(own)), func(word string) bool { return !says(word) }) {
		words = slices.DeleteFunc(words, says)
	}

	if has(words, own) {
		return FullName
	}

	words = slices.DeleteFunc(words, says)
	common := split(at.Host())
	if start != nil {
		common = append(common, split(start.Title+" "+start.Headline)...)
	}

	words = slices.DeleteFunc(words, func(word string) bool { return slices.Contains(common, word) })
	if has(words, ownWords(at)) {
		return PartName
	}

	return NoName
}

func has(words []string, own map[string]bool) bool {
	return slices.ContainsFunc(words, func(word string) bool { return own[word] })
}

// says tells whether a word is in many headlines and in many addresses, whatever they are about.
func says(word string) bool {
	return utf8.RuneCountInString(word) == 1 && (word < "0" || word > "9") || slices.Contains([]string{
		"the", "and", "for", "of", "to", "in", "on", "is", "it", "we", "you", "your", "our", "this", "that", "with", "not", "no", "or", "an",
		"der", "die", "das", "und", "ein", "eine", "wir", "sie", "ist", "nicht", "de", "het", "een", "en", "van", "niet", "wij",
		"le", "la", "les", "des", "du", "un", "une", "et", "el", "los", "las", "il", "di", "da",
		"page", "seite", "pagina", "shop", "store", "product", "products", "category", "item", "items", "article", "articles", "blog", "html", "php",
	}, word)
}
