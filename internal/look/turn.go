package look

import (
	"slices"
	"strings"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/sheet"
)

// Extra is another way to look at each old address.
type Extra string

const (
	// Scheme is http in place of https, and the other way round.
	Scheme Extra = "scheme"
	// WWW is with www in front when it was without, and the other way round.
	WWW Extra = "www"
	// OtherSlash is with a slash at the end when it was without, and the other way round.
	OtherSlash Extra = "slash"
	// Query is with a query such as a newsletter adds.
	Query Extra = "query"
	// Case is with the path in capitals.
	Case Extra = "case"
	// Crawler calls itself the robot of a search engine.
	Crawler Extra = "crawler"
	// Browser calls itself a browser and keeps cookies on the way.
	Browser Extra = "browser"
	// Returning is a browser that comes back with the cookies of its first visit.
	Returning Extra = "returning"
	// Language is the start of the name of a visitor that wants to read another language.
	Language Extra = "language="

	added = "utm_source=redirproof"
)

// Extras are all of them.
func Extras() []Extra {
	return []Extra{Scheme, WWW, OtherSlash, Query, Case, Crawler, Browser, Returning, Language}
}

// Turn is one look at one old address.
type Turn struct {
	// As says how it is looked at, or nothing when it is as the map has it.
	As  Extra
	Row sheet.Row
}

// Plan makes the turns for every row: as it is written, and in each extra way. Not every address has every other spelling:
// skipped says how many have not. A spelling that the map has itself is looked at once.
func Plan(rows []sheet.Row, extras []Extra) (turns []Turn, skipped map[Extra]int) {
	written := map[string]bool{}
	for index := range rows {
		written[rows[index].Old.Key()] = true
	}

	skipped = make(map[Extra]int)

	for index := range rows {
		turns = append(turns, Turn{Row: rows[index]})

		for _, extra := range extras {
			row, possible := spell(&rows[index], extra)

			switch {
			case !possible:
				skipped[extra]++
			case row.Old.Key() == rows[index].Old.Key(), !written[row.Old.Key()]:
				turns = append(turns, Turn{extra, row})
			}
		}
	}

	return turns, skipped
}

// spell writes the old address of a row in another way. A visitor sees the same address.
func spell(from *sheet.Row, extra Extra) (sheet.Row, bool) {
	possible := true
	row, old := *from, &from.Old

	switch extra {
	case Scheme:
		row.Old, possible = old.OtherScheme()
	case WWW:
		row.Old, possible = old.OtherHost(address.Sibling(old.Host()))
	case OtherSlash:
		if row.Old, possible = old.Slash(); strings.Contains(old.Path()[strings.LastIndexByte(old.Path(), '/'):], ".") {
			return row, false
		}
	case Query:
		row.Old = old.WithQuery(added)

		if row.Want.Gone == 0 {
			other := row.Want.New.WithQuery(added)
			row.Want.Or = &other
		}
	case Case:
		path := capitals(old.Path())
		row.Old, possible = old.With(path), path != old.Path()
	case Crawler, Browser, Returning, Language:
	}

	return row, possible
}

// capitals leaves escapes such as %c3 as they are.
func capitals(path string) string {
	parts := strings.Split(path, "%")
	for index, part := range parts {
		if index == 0 {
			parts[index] = strings.ToUpper(part)
		} else {
			parts[index] = part[:2] + strings.ToUpper(part[2:])
		}
	}

	return strings.Join(parts, "%")
}

// visitor is who looks in this way.
func (e Extra) visitor() ask.Visitor {
	if language, found := strings.CutPrefix(string(e), string(Language)); found {
		return ask.Visitor{Name: string(e), Language: language}
	}

	switch e {
	case Crawler:
		return ask.Crawler()
	case Browser, Returning:
		return ask.Browser()
	case Scheme, WWW, OtherSlash, Query, Case, Language:
	}

	return ask.Visitor{}
}

// unsettled names the headers that the answer depends on, and that no look has tried. A redirect says so in Vary.
func unsettled(varies []string, extras []Extra) []string {
	tried := map[string]bool{}

	for _, extra := range extras {
		switch {
		case extra == Crawler:
			tried["user-agent"] = true
		case extra == Browser, extra == Returning:
			tried["cookie"] = true
		case strings.HasPrefix(string(extra), string(Language)):
			tried["accept-language"] = true
		}
	}

	return slices.DeleteFunc(slices.Clone(varies), func(name string) bool { return tried[name] })
}

func remedy(name string) string {
	switch name {
	case "accept-language":
		return "--also language=de"
	case "cookie":
		return "--also returning"
	default:
		return "--also crawler"
	}
}

func shares(one, other *address.Address) bool { return one != nil && one.Key() == other.Key() }
