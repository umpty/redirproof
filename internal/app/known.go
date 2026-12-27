package app

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/command"
	"github.com/umpty/redirproof/internal/known"
	"github.com/umpty/redirproof/internal/look"
	"github.com/umpty/redirproof/internal/plain"
	"github.com/umpty/redirproof/internal/report"
	"github.com/umpty/redirproof/internal/sheet"
)

func readKnown(input *command.Input, table *sheet.Sheet) (*known.Finder, error) {
	patterns := make([]*regexp.Regexp, 0, len(input.Ignore))
	for _, text := range input.Ignore {
		patterns = append(patterns, known.Pattern(text))
	}

	site := input.Old
	if site == nil {
		site = onlySite(table)
	}

	finder := known.NewFinder(table.Rows, site, patterns, input.ShowValues)

	for _, name := range input.Known {
		file, err := os.Open(name) //nolint:gosec // the user names this file
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInput, err)
		}

		err = finder.Read(name, file)
		if closed := file.Close(); err == nil {
			err = closed
		}

		if err != nil {
			return nil, fmt.Errorf("%w: %s %w", ErrInput, name, err)
		}
	}

	return finder, nil
}

// onlySite is the site of all old addresses, or nothing when there are more.
func onlySite(table *sheet.Sheet) *address.Address {
	first := &table.Rows[0].Old

	for index := range table.Rows {
		if table.Rows[index].Old.Origin() != first.Origin() {
			return nil
		}
	}

	return first
}

// missing turns what the finder has into findings, except for what --also looked at.
func missing(finder *known.Finder, input *command.Input, turns []look.Turn) []report.Known {
	var found []report.Known

	looked := make(map[string]bool, len(turns))
	for index := range turns {
		looked[turns[index].Row.Old.Key()] = true
	}

	for _, entry := range finder.Lost() {
		if looked[entry.Key] {
			continue
		}

		finding := look.Finding{Kind: look.Lost, Text: "is in " + entry.File}
		if entry.Count > 1 {
			finding.Text += " " + plain.Number(entry.Count) + " times"
		}

		if len(entry.Differs) > 0 {
			finding.Kind = look.Spelling
			finding.Text += ", and the map has it with another " + strings.Join(entry.Differs, " and ") + ": " + settles(entry.Differs, input.Also)
		}

		found = append(found, report.Known{
			Finding: finding, Address: entry.Show, File: entry.File, Count: entry.Count, Allowed: slices.Contains(input.Allow, finding.Kind),
		})
	}

	if finder.Unread > 0 {
		found = append(found, report.Known{
			Kind: look.Unread, Text: "could not be read", Count: finder.Unread,
			Address: plain.Count(finder.Unread, "line", "lines"), Allowed: slices.Contains(input.Allow, look.Unread),
		})
	}

	return found
}

func settles(differs []string, also []look.Extra) string {
	if len(differs) == 1 && !slices.Contains(also, look.Extra(differs[0])) {
		return "--also " + differs[0] + " looks at that"
	}

	return "add it to the map"
}
