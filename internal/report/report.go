// Package report writes what was found.
package report

import (
	"fmt"
	"io"
	"slices"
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

// Report is a run with all its results.
type Report struct {
	Values  address.Values
	Notes   []string
	Results []look.Result
	All     bool
	Quiet   bool
}

// Outcome judges the run as a whole.
func (r *Report) Outcome() Outcome {
	outcome := Right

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

// Text writes the report for people. With Quiet it is silent when everything is right.
func (r *Report) Text(to io.Writer) error {
	var text strings.Builder

	if !r.Quiet || r.Outcome() != Right {
		r.counts(&text)
	} else {
		r.allowed(&text)
	}

	if !r.Quiet {
		for _, note := range r.Notes {
			text.WriteString("note: " + note + "\n")
		}
	}

	if !r.Quiet || r.Outcome() != Right {
		text.WriteString(r.verdict() + "\n")
	}

	if _, err := io.WriteString(to, plain.Lines(text.String())); err != nil {
		return fmt.Errorf("write the report: %w", err)
	}

	return nil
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

		shown := results
		if !r.All && len(results) > examples {
			shown = results[:examples]
		}

		for _, result := range shown {
			text.WriteString("  line " + fmt.Sprintf("%-6d", result.Row.Line) + r.explain(result) + "\n")
		}

		if len(shown) < len(results) {
			text.WriteString("  and " + plain.Number(len(results)-len(shown)) + " more, --all prints them\n")
		}
	}

	if skipped > 0 {
		line("not reached", skipped)
	}
}

// allowed names what --allow let through, also when nothing else is said.
func (r *Report) allowed(text *strings.Builder) {
	counts := make(map[look.Kind]int)

	for index := range r.Results {
		for _, finding := range r.Results[index].Allowed {
			counts[finding.Kind]++
		}
	}

	for _, kind := range look.Allowable() {
		if counts[kind] > 0 {
			text.WriteString("  allowed " + string(kind) + ": " + plain.Number(counts[kind]) + "\n")
		}
	}
}

func (r *Report) explain(result *look.Result) string {
	var text strings.Builder

	text.WriteString(r.Values.Show(&result.Row.Old))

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

func (r *Report) verdict() string {
	faulty, unsettled := 0, 0

	for index := range r.Results {
		result := &r.Results[index]

		switch {
		case slices.ContainsFunc(result.Findings, func(finding look.Finding) bool { return finding.Kind.Certain() }):
			faulty++
		case result.Way == nil, len(result.Findings) > 0:
			unsettled++
		}
	}

	all := plain.Count(len(r.Results), "address", "addresses")

	if faulty == 0 && unsettled == 0 {
		text := "all " + all + " lead straight to their new one"
		if len(r.Results) == 1 {
			text = "the one address leads straight to its new one"
		}

		if slices.ContainsFunc(r.Results, func(result look.Result) bool { return len(result.Allowed) > 0 }) {
			text += ", apart from what --allow lets through"
		}

		return text
	}

	parts := []string{}
	if faulty > 0 {
		parts = append(parts, plain.Number(faulty)+" of "+all+" "+are(faulty)+" not right")
	}

	if unsettled > 0 {
		parts = append(parts, plain.Number(unsettled)+" of "+all+" could not be judged")
	}

	return strings.Join(parts, ", ")
}

func are(count int) string {
	if count == 1 {
		return "is"
	}

	return "are"
}
