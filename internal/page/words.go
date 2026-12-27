package page

import (
	"slices"
	"strings"
)

// saysMissing tells whether a title is that of an error page.
func saysMissing(title string) bool {
	title = strings.ToLower(title)

	return containsAny(title, []string{
		"not found", "cannot be found", "can't be found", "couldn't find", "could not find", "no longer available", "no longer exists",
		"does not exist", "doesn't exist", "doesn\u2019t exist", "nicht gefunden", "existiert nicht", "niet gevonden", "bestaat niet",
		"introuvable", "n'existe pas", "n\u2019existe pas", "no encontrad", "no existe", "non trovat", "non esiste", "n\u00e3o encontrad", "nie znaleziono",
		"nie istnieje", "hittades inte", "finns inte", "ikke fundet", "ikke funnet", "ei l\u00f6ydy", "nenalezen", "nem tal\u00e1lhat\u00f3",
		"bulunamad\u0131", "\u043d\u0435 \u043d\u0430\u0439\u0434\u0435\u043d", "\u898b\u3064\u304b\u308a\u307e\u305b\u3093", "\u4e0d\u5b58\u5728",
	}) || saysNumber(title)
}

// saysNumber knows "404", "Error 404" and "404 - Shop", and leaves the Peugeot 404 alone.
func saysNumber(title string) bool {
	words := split(title)
	if !slices.Contains(words, "404") && !slices.Contains(words, "410") {
		return false
	}

	return words[0] == "404" || words[0] == "410" || slices.ContainsFunc(words, func(word string) bool {
		return slices.Contains([]string{"page", "oops", "http", "status", "fehler", "seite", "pagina", "p\u00e1gina", "fout"}, word) ||
			strings.HasPrefix(word, "err")
	})
}

// saysBlocked tells whether a title is that of a page for robots, or of a site that is closed.
func saysBlocked(title string) bool {
	return containsAny(strings.ToLower(title), []string{
		"just a moment", "attention required", "access denied", "access to this page has been denied", "are you a robot", "are you human",
		"captcha", "security check", "human verification", "verify you are human", "robot check", "bot verification", "pardon our interruption",
		"checking your browser", "ddos-guard", "too many requests", "rate limit", "request blocked", "service unavailable",
		"temporarily unavailable", "under maintenance", "maintenance mode",
	})
}

func containsAny(text string, words []string) bool {
	return slices.ContainsFunc(words, func(word string) bool { return strings.Contains(text, word) })
}
