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
// groups with + between them. A title is one when it has a phrase from every group. Behind a stem stand its endings.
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
			var all []string
			for phrase := range strings.SplitSeq(group, "|") {
				all = append(all, inflect(phrase)...)
			}

			groups = append(groups, all)
		}

		rules = append(rules, groups)
	}

	return rules
})

// inflect writes out a stem with its endings: page(,s) is page and pages.
func inflect(phrase string) []string {
	stem, rest, found := strings.Cut(phrase, "(")
	if !found {
		return []string{plainly(phrase)}
	}

	endings, behind, _ := strings.Cut(rest, ")")

	var all []string

	for ending := range strings.SplitSeq(endings, ",") {
		for _, tail := range inflect("." + behind) {
			all = append(all, plainly(stem+ending+tail[1:]))
		}
	}

	return all
}

// saysMissing tells whether a title is that of an error page. A number that is in the address too says nothing.
func saysMissing(title string, own map[string]bool) bool {
	return saysSo(title) || saysNumber(title, "404", own) || saysNumber(title, "410", own)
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

// containsPhrase looks for a phrase of whole words.
func containsPhrase(title string, group []string) bool {
	return slices.ContainsFunc(group, func(phrase string) bool {
		for from := 0; ; {
			place := strings.Index(title[from:], phrase)
			if place < 0 {
				return false
			}

			if begins(title[:from+place], phrase) && ends(title[from+place+len(phrase):], phrase) {
				return true
			}

			_, first := utf8.DecodeRuneInString(phrase)
			from += place + first
		}
	})
}

// begins tells whether a phrase stands at the start of a word. Arabic and Hebrew write small words such as "the" and "and"
// against the next one.
func begins(before, phrase string) bool {
	const small = 3

	first, _ := utf8.DecodeRuneInString(phrase)
	attached := []rune(before[strings.LastIndexFunc(before, isNoLetter)+1:])

	return unicode.In(first, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai) || len(attached) == 0 ||
		unicode.In(first, unicode.Arabic, unicode.Hebrew) && len(attached) <= small
}

// ends tells whether a phrase stands at the end of a word. Korean writes its endings against the word, and Chinese, Japanese
// and Thai have no spaces.
func ends(behind, phrase string) bool {
	last, _ := utf8.DecodeLastRuneInString(phrase)
	next, _ := utf8.DecodeRuneInString(behind)

	return behind == "" || isNoLetter(next) || unicode.In(last, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Hangul)
}

func isNoLetter(letter rune) bool { return !unicode.IsLetter(letter) && !unicode.IsMark(letter) }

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
	}) || containsPhrase(title, []string{
		"access to this page has been denied", "are you a robot", "are you human", "human verification", "verify you are human", "bot verification",
		"pardon our interruption", "checking your browser", "ddos-guard", "temporarily unavailable", "is under maintenance",
	})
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
