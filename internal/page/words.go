package page

import (
	_ "embed" // the phrases are in a file
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// The titles that the error pages of shops, blogs and other systems carry, in their translations. Each line is a language and
// groups with + between them. A title is one when it has a phrase from every group.
//
//go:embed missing.txt
var missing string

// phrases are the lines of the file, split once.
//
//nolint:gochecknoglobals // it is made from the file above and never changes
var phrases = sync.OnceValue(func() [][][]string {
	var rules [][][]string

	for line := range strings.Lines(missing) {
		_, text, _ := strings.Cut(strings.TrimSpace(line), " ")

		var groups [][]string
		for group := range strings.SplitSeq(text, " + ") {
			groups = append(groups, strings.Split(group, "|"))
		}

		rules = append(rules, groups)
	}

	return rules
})

// saysMissing tells whether a title is that of an error page. A number that is in the address too says nothing.
func saysMissing(title string, own map[string]bool) bool {
	return saysSo(title) || containsAny(plainly(title), []string{
		"not found", "cannot be found", "can't be found", "no longer available", "no longer exists", "does not exist", "doesn't exist",
		"nicht gefunden", "existiert nicht", "niet gevonden", "bestaat niet", "introuvable", "n'existe pas", "no encontrad", "no existe",
		"non trovat", "non esiste", "inesistente", "n\u00e3o encontrad", "nie znaleziono", "nie istnieje", "hittades inte", "finns inte",
		"ikke fundet", "ikke funnet", "nenalezen", "bulunamad\u0131", "\u043d\u0435 \u043d\u0430\u0439\u0434\u0435\u043d",
		"\u898b\u3064\u304b\u308a\u307e\u305b\u3093", "\u4e0d\u5b58\u5728", "\u627e\u4e0d\u5230",
	}) || saysNumber(title, "404", own) || saysNumber(title, "410", own)
}

// saysSo looks for a whole sentence, such as that a page does not exist.
func saysSo(title string) bool {
	title = plainly(title)

	return slices.ContainsFunc(phrases(), func(groups [][]string) bool {
		return !slices.ContainsFunc(groups, func(group []string) bool { return !containsPhrase(title, group) })
	})
}

// plainly writes a title in small letters, with one sort of apostrophe and single spaces.
func plainly(title string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\u2019", "'", "\u2018", "'", "`", "'").Replace(strings.ToLower(title))), " ")
}

// containsPhrase looks for a phrase that begins where a word begins. Writing without spaces has no such places.
func containsPhrase(title string, group []string) bool {
	return slices.ContainsFunc(group, func(phrase string) bool {
		phrase = plainly(phrase)

		for from := 0; ; {
			place := strings.Index(title[from:], phrase)
			if place < 0 {
				return false
			}

			before, _ := utf8.DecodeLastRuneInString(title[:from+place])
			if first, _ := utf8.DecodeRuneInString(phrase); !unicode.IsLetter(before) || !spaced(first) {
				return true
			}

			from += place + len(phrase)
		}
	})
}

// spaced tells whether a letter is from a writing that has spaces between its words. In Arabic and Hebrew small words are
// written against the next one.
func spaced(letter rune) bool {
	return !unicode.In(letter, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai, unicode.Arabic, unicode.Hebrew)
}

// saysNumber knows "404", "Error 404" and "404 - Shop", and leaves the Peugeot 404 alone.
func saysNumber(title, number string, own map[string]bool) bool {
	words := split(title)
	if !slices.Contains(words, number) || own[number] {
		return false
	}

	return words[0] == number || slices.ContainsFunc(words, func(word string) bool {
		return slices.Contains([]string{"page", "oops", "http", "status", "fehler", "seite", "pagina", "p\u00e1gina", "fout"}, word) ||
			strings.HasPrefix(word, "err")
	})
}

// saysBlocked tells whether a title is that of a page for robots, or of a site that is closed. Short words count only when
// they are the whole title, because a page can also be about them.
func saysBlocked(title string) bool {
	title = strings.ToLower(title)

	parts := []string{title}
	for _, between := range []string{" | ", " - ", " \u2013 ", " \u2014 ", " \u00bb ", " \u00b7 ", " \u2022 ", ": "} {
		parts = strings.Split(strings.Join(parts, "\n"), between)
		parts = strings.Split(strings.Join(parts, "\n"), "\n")
	}

	return slices.ContainsFunc(parts, func(part string) bool {
		return slices.Contains([]string{
			"just a moment", "attention required", "access denied", "access forbidden", "403 forbidden", "request blocked", "captcha",
			"security check", "too many requests", "429 too many requests", "rate limit exceeded", "service unavailable",
			"503 service unavailable", "under maintenance", "site under maintenance", "maintenance mode", "robot check",
		}, strings.Trim(part, " .!\u2026"))
	}) || containsAny(title, []string{
		"access to this page has been denied", "are you a robot", "are you human", "human verification", "verify you are human", "bot verification",
		"pardon our interruption", "checking your browser", "ddos-guard", "temporarily unavailable", "is under maintenance",
	})
}

func containsAny(text string, words []string) bool {
	return slices.ContainsFunc(words, func(word string) bool { return strings.Contains(text, word) })
}

// dates are the names of months and days, and what belongs to a time. Such words change by themselves.
//
//nolint:gochecknoglobals // it is made once and never changes
var dates = sync.OnceValue(func() map[string]bool {
	words := map[string]bool{}
	for word := range strings.FieldsSeq("january february march april may june july august september october november december " +
		"monday tuesday wednesday thursday friday saturday sunday am pm utc gmt cet cest est edt pst pdt " +
		"januar februar m\u00e4rz mai juni juli oktober dezember montag dienstag mittwoch donnerstag freitag samstag sonntag uhr " +
		"januari februari maart mei augustus maandag dinsdag woensdag donderdag vrijdag zaterdag zondag uur " +
		"janvier f\u00e9vrier mars avril juin juillet ao\u00fbt septembre octobre novembre d\u00e9cembre lundi mardi mercredi jeudi vendredi samedi dimanche " +
		"enero febrero marzo abril mayo junio julio agosto septiembre octubre noviembre diciembre lunes martes mi\u00e9rcoles jueves viernes s\u00e1bado domingo " +
		"gennaio febbraio aprile maggio giugno luglio settembre ottobre dicembre luned\u00ec marted\u00ec mercoled\u00ec gioved\u00ec venerd\u00ec sabato domenica " +
		"janeiro fevereiro mar\u00e7o maio junho julho setembro outubro novembro dezembro " +
		"jan feb mar apr jun jul aug sep sept oct nov dec okt dez dic mon tue wed thu fri sat sun") {
		words[word] = true
	}

	return words
})

func isDate(word string) bool { return dates()[word] }
