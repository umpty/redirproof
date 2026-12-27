package report

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/umpty/redirproof/internal/look"
	"github.com/umpty/redirproof/internal/plain"
)

const note = "note"

type finding struct {
	Kind    look.Kind `json:"kind"`
	Text    string    `json:"text"`
	Certain bool      `json:"certain"`
}

type hop struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status int    `json:"status"`
}

type addressLine struct {
	Type     string    `json:"type"`
	Old      string    `json:"old"`
	As       string    `json:"as"`
	Expected string    `json:"expected"`
	Result   string    `json:"result"`
	End      string    `json:"end"`
	Hops     []hop     `json:"hops"`
	Findings []finding `json:"findings"`
	Allowed  []finding `json:"allowed"`
	Line     int       `json:"line"`
	Status   int       `json:"status"`
}

type knownLine struct {
	Type    string    `json:"type"`
	Address string    `json:"address"`
	File    string    `json:"file"`
	Kind    look.Kind `json:"kind"`
	Text    string    `json:"text"`
	Count   int       `json:"count"`
	Certain bool      `json:"certain"`
	Allowed bool      `json:"allowed"`
}

type noteLine struct {
	Type string `json:"type"`
	Text string `json:"text"`
	// Limit tells that the verdict holds only with this note.
	Limit bool `json:"limit"`
}

type summaryLine struct {
	Type       string            `json:"type"`
	Version    string            `json:"version"`
	Result     string            `json:"result"`
	Text       string            `json:"text"`
	Kinds      map[look.Kind]int `json:"kinds"`
	Allowed    map[look.Kind]int `json:"allowed"`
	Addresses  int               `json:"addresses"`
	Looks      int               `json:"looks"`
	OK         int               `json:"ok"`
	NotReached int               `json:"not_reached"`
	Requests   int               `json:"requests"`
}

// String is the word for programs.
func (o Outcome) String() string {
	switch o {
	case Right:
		return "ok"
	case Faulty:
		return "faulty"
	case Unsettled:
	}

	return "unsettled"
}

// JSON writes the report for programs, one object on each line, and the summary last.
func (r *Report) JSON(to io.Writer) error {
	encoder := json.NewEncoder(to)
	encoder.SetEscapeHTML(false)

	lines := make([]any, 0, len(r.Results)+len(r.Known)+len(r.Notes)+1)
	for index := range r.Results {
		lines = append(lines, r.address(&r.Results[index]))
	}

	for index := range r.Known {
		known := &r.Known[index]
		lines = append(lines, &knownLine{
			Type: "known", Address: plain.Text(known.Address), File: plain.Text(known.File), Kind: known.Kind,
			Text: plain.Text(known.Text), Count: known.Count, Certain: known.Kind.Certain(), Allowed: known.Allowed,
		})
	}

	for _, left := range r.Left {
		lines = append(lines, &noteLine{note, "left out: " + plain.Text(left), true})
	}

	for _, one := range r.Notes {
		lines = append(lines, &noteLine{note, plain.Text(one), false})
	}

	for _, limit := range r.Limits {
		lines = append(lines, &noteLine{note, plain.Text(limit), true})
	}

	for _, line := range append(lines, r.summary()) {
		if err := encoder.Encode(line); err != nil {
			return fmt.Errorf("write the report: %w", err)
		}
	}

	return nil
}

func (r *Report) address(result *look.Result) *addressLine {
	line := &addressLine{
		Type: "address", Old: r.Values.Show(&result.Row.Old), As: string(result.As), Expected: strconv.Itoa(result.Row.Want.Gone),
		Line: result.Row.Line, Hops: []hop{}, Findings: texts(result.Findings), Allowed: texts(result.Allowed), Result: "not reached",
	}

	if result.Row.Want.Gone == 0 {
		line.Expected = r.Values.Show(&result.Row.Want.New)
	}

	if result.Way == nil {
		return line
	}

	line.Result = resultOf(result).String()
	line.End = r.Values.Show(&result.Way.Place)

	if result.Way.End == look.Arrived {
		line.Status = result.Way.Last.Status
	}

	for index := range result.Way.Hops {
		one := &result.Way.Hops[index]
		line.Hops = append(line.Hops, hop{r.Values.Show(&one.From), r.Values.Show(&one.To), one.Status})
	}

	return line
}

func resultOf(result *look.Result) Outcome {
	switch {
	case len(result.Findings) == 0:
		return Right
	case slices.ContainsFunc(result.Findings, func(one look.Finding) bool { return one.Kind.Certain() }):
		return Faulty
	default:
		return Unsettled
	}
}

func texts(from []look.Finding) []finding {
	found := make([]finding, 0, len(from))
	for index := range from {
		found = append(found, finding{from[index].Kind, plain.Text(from[index].Sentence()), from[index].Kind.Certain()})
	}

	return found
}

func (r *Report) summary() *summaryLine {
	byKind, right, skipped := r.sorted()
	summary := &summaryLine{
		Type: "summary", Version: r.Version, Result: r.Outcome().String(), Text: r.verdict(), Kinds: make(map[look.Kind]int),
		Allowed: r.allowedKinds(), Addresses: r.Addresses, Looks: len(r.Results), OK: right, NotReached: skipped, Requests: r.Requests,
	}

	for kind, results := range byKind {
		summary.Kinds[kind] = len(results)
	}

	for index := range r.Known {
		if !r.Known[index].Allowed {
			summary.Kinds[r.Known[index].Kind]++
		}
	}

	return summary
}

// CSV writes a table for a spreadsheet, with a line for every look and for every known address that is not in the map.
func (r *Report) CSV(to io.Writer) error {
	table := csv.NewWriter(to)

	rows := make([][]string, 0, 1+len(r.Results)+len(r.Known))
	rows = append(rows, []string{"line", "old", "as", "expected", "result", "kind", "reason", "end", "status", "redirects"})

	for index := range r.Results {
		line := r.address(&r.Results[index])
		row := []string{strconv.Itoa(line.Line), line.Old, line.As, line.Expected, line.Result, "", "", line.End, "", strconv.Itoa(len(line.Hops))}

		if line.Status != 0 {
			row[8] = strconv.Itoa(line.Status)
		}

		if len(line.Findings) > 0 {
			reasons := make([]string, 0, len(line.Findings))
			for _, one := range line.Findings {
				reasons = append(reasons, one.Text)
			}

			row[5], row[6] = string(line.Findings[0].Kind), strings.Join(reasons, "; ")
		}

		rows = append(rows, row)
	}

	for index := range r.Known {
		known := &r.Known[index]

		result := Unsettled
		if known.Allowed {
			result = Right
		} else if known.Kind.Certain() {
			result = Faulty
		}

		rows = append(rows, []string{"", plain.Text(known.Address), "", "", result.String(), string(known.Kind), plain.Text(known.Text), "", "", ""})
	}

	if err := table.WriteAll(rows); err != nil {
		return fmt.Errorf("write the report: %w", err)
	}

	return nil
}

// Remarks writes the notes and the verdict, for when the report itself is a table.
func (r *Report) Remarks(to io.Writer) error {
	var text strings.Builder

	for _, left := range r.Left {
		text.WriteString("left out: " + plain.Text(left) + "\n")
	}

	for _, one := range r.notes() {
		text.WriteString("note: " + plain.Text(one) + "\n")
	}

	if _, err := io.WriteString(to, text.String()+r.verdict()+"\n"); err != nil {
		return fmt.Errorf("write the notes: %w", err)
	}

	return nil
}
