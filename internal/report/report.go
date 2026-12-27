// Package report writes what was found.
package report

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/look"
	"github.com/umpty/redirproof/internal/plain"
)

// examples is how many findings of one kind are printed without --all.
const examples = 10

// Outcome is what a run says as a whole.
type Outcome int

const (
	// Right means that every address was looked at and is right.
	Right Outcome = iota
	// Faulty means that something is certainly wrong.
	Faulty
	// Unsettled means that nothing is certainly wrong, but that not everything could be judged.
	Unsettled
)

// Known is a finding about an address that is known from elsewhere, and that is not in the map as it is written there.
type Known struct {
	look.Finding

	// Address is as it may be printed.
	Address string
	// File is where it stands.
	File string
	// Count is how many times it stands there.
	Count int
	// Allowed tells that the user lets it through.
	Allowed bool
}

// Report is a run with all its results.
type Report struct {
	Values  address.Values
	Version string
	// Requests is how many requests were sent.
	Requests int
	Notes    []string
	// Limits are notes about what was not seen, guessed or taken from an earlier run. They are named also with Quiet, because
	// without them the verdict says more than anybody knows.
	Limits []string
	// Left says what was left out on request. It is named also with Quiet.
	Left    []string
	Results []look.Result
	// Known are the findings about addresses that are not in the map.
	Known []Known
	// Addresses is how many old addresses were looked at, each in one way or more.
	Addresses int
	All       bool
	Quiet     bool
}

// Outcome judges the run as a whole.
func (r *Report) Outcome() Outcome {
	outcome := Right

	for index := range r.Known {
		switch known := &r.Known[index]; {
		case known.Allowed:
		case known.Kind.Certain():
			return Faulty
		default:
			outcome = Unsettled
		}
	}

	for index := range r.Results {
		result := &r.Results[index]
		if result.Way == nil {
			outcome = Unsettled
		}

		for _, finding := range result.Findings {
			if finding.Kind.Certain() {
				return Faulty
			}

			outcome = Unsettled
		}
	}

	return outcome
}

// Text writes the report for people. With Quiet it says only what is not right, and what limits the verdict.
func (r *Report) Text(to io.Writer) error {
	var text strings.Builder

	if !r.Quiet || r.Outcome() != Right {
		r.counts(&text)
	} else {
		r.allowed(&text)
	}

	for _, left := range r.Left {
		text.WriteString("left out: " + plain.Text(left) + "\n")
	}

	for _, note := range r.notes() {
		text.WriteString("note: " + plain.Text(note) + "\n")
	}

	if !r.Quiet || r.Outcome() != Right {
		text.WriteString(r.verdict() + "\n")
	}

	if _, err := io.WriteString(to, text.String()); err != nil {
		return fmt.Errorf("write the report: %w", err)
	}

	return nil
}

// notes are what stands between the findings and the verdict.
func (r *Report) notes() []string {
	if r.Quiet {
		return r.Limits
	}

	return slices.Concat(r.Notes, r.Limits)
}

func (r *Report) sorted() (byKind map[look.Kind][]*look.Result, right, skipped int) {
	byKind = make(map[look.Kind][]*look.Result)

	for index := range r.Results {
		result := &r.Results[index]

		switch {
		case result.Way == nil:
			skipped++
		case len(result.Findings) == 0:
			right++
		default:
			kind := result.Findings[0].Kind
			byKind[kind] = append(byKind[kind], result)
		}
	}

	return byKind, right, skipped
}

func (r *Report) counts(text *strings.Builder) {
	byKind, right, skipped := r.sorted()

	line := func(name string, count int) { fmt.Fprintf(text, "%-11s %7s\n", name, plain.Number(count)) }

	line("ok", right)
	r.allowed(text)

	for _, kind := range look.Kinds() {
		results := byKind[kind]
		if len(results) == 0 {
			continue
		}

		line(string(kind), len(results))

		if kind == look.SamePage {
			results = r.grouped(text, results)
		}

		shown := results
		if !r.All && len(results) > examples {
			shown = results[:examples]
		}

		for _, result := range shown {
			text.WriteString("  line " + fmt.Sprintf("%-6d", result.Row.Line) + plain.Text(r.explain(result)) + "\n")
		}

		if len(shown) < len(results) {
			text.WriteString("  and " + plain.Number(len(results)-len(shown)) + " more, --all prints them\n")
		}
	}

	r.known(text, line)

	if skipped > 0 {
		line("not reached", skipped)
	}
}

// grouped writes one line for the addresses that show one page, and returns the results that still need a line of their own.
func (r *Report) grouped(text *strings.Builder, results []*look.Result) []*look.Result {
	groups := map[string][]*look.Result{}
	names := []string{}

	for _, result := range results {
		name := result.Group.Name
		if len(groups[name]) == 0 {
			names = append(names, name)
		}

		groups[name] = append(groups[name], result)
	}

	slices.SortStableFunc(names, func(one, other string) int { return len(groups[other]) - len(groups[one]) })

	for index, name := range names {
		if index == examples && !r.All {
			text.WriteString("  and " + plain.Count(len(names)-index, "group", "groups") + " more, --all prints them\n")

			break
		}

		text.WriteString("  " + plain.Text(r.group(groups[name])) + "\n")
	}

	if r.All {
		return results
	}

	return nil
}

// group says what some addresses share, with two examples from the title that most of them have.
func (r *Report) group(results []*look.Result) string {
	heads := map[string][]*look.Result{}
	most := ""

	for _, result := range results {
		head := result.Group.Head
		heads[head] = append(heads[head], result)

		if len(heads[head]) > len(heads[most]) {
			most = head
		}
	}

	text := plain.Count(len(results), "address leads to a page", "addresses lead to pages") + " with " + heads[most][0].Group.Text
	if len(heads) > 1 {
		text += ", " + plain.Number(len(heads)) + " titles in all"
	}

	examples := []string{r.example(heads[most][0])}
	if last := len(heads[most]) - 1; last > 0 {
		examples = append(examples, r.example(heads[most][last]))
	}

	return text + ", such as " + strings.Join(examples, " and ") + ": --allow same-page lets this through"
}

func (r *Report) example(result *look.Result) string {
	return r.Values.Show(&result.Way.Place) + " (line " + strconv.Itoa(result.Row.Line) + ")"
}

func (r *Report) known(text *strings.Builder, line func(string, int)) {
	for _, kind := range look.Kinds() {
		found := []*Known{}

		for index := range r.Known {
			if one := &r.Known[index]; one.Kind == kind && !one.Allowed {
				found = append(found, one)
			}
		}

		if len(found) == 0 {
			continue
		}

		line(string(kind), len(found))

		for index, one := range found {
			if index == examples && !r.All {
				text.WriteString("  and " + plain.Number(len(found)-index) + " more, --all prints them\n")

				break
			}

			text.WriteString("  " + plain.Text(one.Address+" "+one.Text) + "\n")
		}
	}
}

func (r *Report) allowedKinds() map[look.Kind]int {
	counts := make(map[look.Kind]int)

	for index := range r.Results {
		for _, finding := range r.Results[index].Allowed {
			counts[finding.Kind]++
		}
	}

	for index := range r.Known {
		if r.Known[index].Allowed {
			counts[r.Known[index].Kind]++
		}
	}

	return counts
}

// allowed names what --allow let through, also when nothing else is said.
func (r *Report) allowed(text *strings.Builder) {
	counts := r.allowedKinds()

	for _, kind := range look.Allowable() {
		if counts[kind] > 0 {
			text.WriteString("  allowed " + string(kind) + ": " + plain.Number(counts[kind]) + "\n")
		}
	}
}

func (r *Report) explain(result *look.Result) string {
	var text strings.Builder

	text.WriteString(r.Values.Show(&result.Row.Old))

	if result.As != "" {
		text.WriteString(" [" + string(result.As) + "]")
	}

	for index := range result.Findings {
		finding := &result.Findings[index]

		switch {
		case index == 0:
			text.WriteString(" " + finding.Sentence())
		case finding.Place != "" && finding.Place == result.Findings[index-1].Place:
			text.WriteString(", and " + finding.Text)
		default:
			text.WriteString("; " + finding.Sentence())
		}
	}

	return text.String()
}

// faults counts the looks that found a fault, and those that could not be judged.
func (r *Report) faults() (faulty, unsettled int) {
	for index := range r.Results {
		result := &r.Results[index]

		switch outcome := resultOf(result); {
		case outcome == Faulty:
			faulty++
		case result.Way == nil, outcome == Unsettled:
			unsettled++
		}
	}

	return faulty, unsettled
}

// forgotten counts the known addresses that are not in the map, and what is not certain about the others.
func (r *Report) forgotten() (lost, open int) {
	for index := range r.Known {
		switch known := &r.Known[index]; {
		case known.Allowed:
		case known.Kind.Certain():
			lost++
		case known.Kind == look.Unread:
			open += known.Count
		default:
			open++
		}
	}

	return lost, open
}

func (r *Report) verdict() string {
	all := plain.Count(r.Addresses, "address", "addresses")
	if len(r.Results) != r.Addresses {
		all = plain.Number(len(r.Results)) + " looks at " + all
	}

	if r.Outcome() == Right {
		return r.praise(all)
	}

	faulty, unsettled := r.faults()
	lost, open := r.forgotten()
	parts := []string{}

	if faulty > 0 {
		parts = append(parts, plain.Number(faulty)+" of "+all+" "+plain.Choose(faulty, "is", "are")+" not right")
	}

	if unsettled > 0 {
		parts = append(parts, plain.Number(unsettled)+" of "+all+" could not be judged")
	}

	if lost > 0 {
		parts = append(parts, plain.Count(lost, "known address is", "known addresses are")+" not in the map")
	}

	if open > 0 {
		parts = append(parts, plain.Count(open, "line or spelling", "lines or spellings")+" of known addresses not settled")
	}

	return strings.Join(parts, ", ")
}

func (r *Report) praise(all string) string {
	text := "all " + all + " lead straight to their new one"
	if len(r.Results) == 1 {
		text = "the one address leads straight to its new one"
	}

	if slices.ContainsFunc(r.Results, func(result look.Result) bool { return len(result.Allowed) > 0 }) ||
		slices.ContainsFunc(r.Known, func(known Known) bool { return known.Allowed }) {
		text += ", apart from what --allow lets through"
	}

	return text
}
