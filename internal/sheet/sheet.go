// Package sheet reads the map of a move: a table with every old address and its new one.
package sheet

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/plain"
)

const (
	biggest = 64 << 20
	named   = 20
	pair    = 2

	utf8Mark    = "\xef\xbb\xbf"
	littleMark  = "\xff\xfe"
	bigMark     = "\xfe\xff"
	excelOption = "sep="
)

var (
	// ErrFaults means that lines of the map cannot be used.
	ErrFaults = errors.New("cannot be used")

	errBig     = errors.New("is larger than 64 MB")
	errEmpty   = errors.New("holds no addresses")
	errColumns = errors.New("the first line is neither two addresses nor a line with the names old and new, " +
		"with a comma, a semicolon or a tab between them")
	errTwice    = errors.New("the first line names a column twice")
	errFields   = errors.New("another number of columns than the first line: put quotes around an address with a comma or a semicolon in it")
	errNoTarget = errors.New("no new address: give one, or 410 when the page is gone on purpose")
	errPattern  = errors.New("a pattern and no address, such as /blog/*: write out every address, and a * that is really in one as %2A")
	errNoSource = errors.New("no old address")
	errFragment = errors.New("a server never sees what stands behind the #, so it cannot treat this old address in its own way")
)

// Want is what has to become of an old address.
type Want struct {
	// New is where it has to lead.
	New address.Address
	// Or is another address that is right too, or nothing.
	Or *address.Address
	// Gone is 410 or 404 when it has to be gone, and else 0.
	Gone int
}

func (w *Want) key() string {
	if w.Gone != 0 {
		return strconv.Itoa(w.Gone)
	}

	return w.New.Key() + "#" + w.New.Fragment()
}

// Row is one old address.
type Row struct {
	Want Want
	Old  address.Address
	Line int
}

// Sheet is a map without faults.
type Sheet struct {
	// Rows are the old addresses, each one once, in the order of the file.
	Rows []Row
	// Ignored are the names of columns that were not used.
	Ignored []string
	// Comments counts the lines that start with a number sign.
	Comments int
	// Repeated counts the lines that say the same as an earlier one.
	Repeated int
	// Guessed tells that the file is no UTF-8, and was read as Windows-1252.
	Guessed bool
}

// Sites are put before an address that starts with a slash.
type Sites struct {
	Old, New *address.Address
}

type reader struct {
	pattern *regexp.Regexp
	sites   Sites
	sheet   *Sheet
	first   map[string]*Row
	// written are the old addresses in the letters of the map.
	written map[string]bool
	faults  []string
	more    int
	old     int
	target  int
}

// Read reads a map. When a line cannot be used it reads the others too, and the error names them all.
func Read(from io.Reader, sites Sites) (*Sheet, error) {
	content, err := io.ReadAll(io.LimitReader(from, biggest+1))
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}

	if len(content) > biggest {
		return nil, errBig
	}

	sheet := &Sheet{}

	content, sheet.Guessed, err = decode(content)
	if err != nil {
		return nil, err
	}

	rows := &reader{sites: sites, sheet: sheet, first: map[string]*Row{}, pattern: patterns(), written: map[string]bool{}}
	if err := rows.read(content); err != nil {
		return nil, err
	}

	if len(sheet.Rows) == 0 {
		return nil, errEmpty
	}

	return sheet, nil
}

func decode(content []byte) (text []byte, guessed bool, err error) {
	switch {
	case bytes.HasPrefix(content, []byte(littleMark)), bytes.HasPrefix(content, []byte(bigMark)):
		text, err = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(content)
		if err != nil {
			return nil, false, fmt.Errorf("read as UTF-16: %w", err)
		}

		return text, false, nil
	case utf8.Valid(content):
		return bytes.TrimPrefix(content, []byte(utf8Mark)), false, nil
	default:
		text, err = charmap.Windows1252.NewDecoder().Bytes(content)
		if err != nil {
			return nil, false, fmt.Errorf("read as Windows-1252: %w", err)
		}

		return text, true, nil
	}
}

func (r *reader) read(content []byte) error {
	skipped := 0

	if strings.EqualFold(string(content[:min(len(content), len(excelOption))]), excelOption) {
		_, content, _ = bytes.Cut(content, []byte("\n"))
		skipped = 1
	}

	separator, columns, err := r.open(content)
	if err != nil {
		return err
	}

	table := newTable(content, separator)
	header := columns < 0

	for {
		record, err := table.Read()
		if err != nil {
			return r.end(err, skipped)
		}

		line, _ := table.FieldPos(0)

		switch {
		case isBlank(record):
		case r.isComment(record):
			r.sheet.Comments++
		case header:
			header, columns = false, len(record)
		default:
			if len(record) != columns {
				r.fault(line+skipped, errFields)

				continue
			}

			r.row(line+skipped, record)
		}
	}
}

func (r *reader) end(err error, skipped int) error {
	if fault, ok := errors.AsType[*csv.ParseError](err); ok {
		r.fault(fault.StartLine+skipped, fault.Err)
	} else if !errors.Is(err, io.EOF) {
		return fmt.Errorf("read: %w", err)
	}

	return r.result()
}

func newTable(content []byte, separator rune) *csv.Reader {
	table := csv.NewReader(bytes.NewReader(content))
	table.Comma = separator
	table.FieldsPerRecord = -1

	return table
}

// open finds the separator and the two columns in the first line. The number of columns is negative when that line has names.
func (r *reader) open(content []byte) (separator rune, columns int, err error) {
	for _, separator = range ",;\t" {
		record, err := firstLine(newTable(content, separator))
		if err != nil {
			continue
		}

		old, target := slices.IndexFunc(record, isOldName), slices.IndexFunc(record, isNewName)
		if old >= 0 && target >= 0 {
			if err := r.header(record, old, target); err != nil {
				return 0, 0, err
			}

			return separator, -1, nil
		}

		if len(record) == pair && looksLikeAddress(record[0]) && (looksLikeAddress(record[1]) || gone(record[1]) != 0) {
			r.old, r.target = 0, 1

			return separator, pair, nil
		}
	}

	return 0, 0, errColumns
}

func firstLine(table *csv.Reader) ([]string, error) {
	for {
		record, err := table.Read()
		if err != nil {
			return nil, fmt.Errorf("first line: %w", err)
		}

		if !isBlank(record) && (!startsWithSign(record) || slices.ContainsFunc(record, isOldName)) {
			return record, nil
		}
	}
}

func (r *reader) header(record []string, old, target int) error {
	r.old, r.target = old, target

	for index, name := range record {
		if index == old || index == target {
			continue
		}

		if isOldName(name) || isNewName(name) {
			return errTwice
		}

		r.sheet.Ignored = append(r.sheet.Ignored, strings.TrimSpace(name))
	}

	return nil
}

// isComment tells whether a line starts with a number sign and says nothing else. When the old addresses stand in another
// column, the sign can belong to a number, and then only a line without anything behind it is a comment.
func (r *reader) isComment(record []string) bool {
	return startsWithSign(record) && !slices.ContainsFunc(record, isOldName) && (r.old == 0 || isBlank(record[1:]))
}

func startsWithSign(record []string) bool {
	return strings.HasPrefix(strings.TrimSpace(record[0]), "#")
}

func isBlank(record []string) bool {
	return !slices.ContainsFunc(record, func(cell string) bool { return strings.TrimSpace(cell) != "" })
}

func isOldName(cell string) bool {
	return slices.Contains([]string{
		"old", "old url", "old address", "from", "source", "redirect from", "original",
	}, simple(cell))
}

func isNewName(cell string) bool {
	return slices.Contains([]string{
		"new", "new url", "new address", "to", "target", "destination", "redirect to", "expected",
	}, simple(cell))
}

func simple(cell string) string {
	return strings.NewReplacer("_", " ", "-", " ").Replace(strings.ToLower(strings.TrimSpace(cell)))
}

func looksLikeAddress(cell string) bool {
	cell = strings.ToLower(strings.TrimSpace(cell))

	return strings.HasPrefix(cell, "/") || strings.HasPrefix(cell, "http://") || strings.HasPrefix(cell, "https://")
}

func gone(cell string) int {
	switch strings.TrimSpace(cell) {
	case strconv.Itoa(http.StatusGone):
		return http.StatusGone
	case strconv.Itoa(http.StatusNotFound):
		return http.StatusNotFound
	default:
		return 0
	}
}

func (r *reader) row(line int, record []string) {
	row, err := r.parse(line, record)
	if err != nil {
		r.fault(line, err)

		return
	}

	key := row.Old.Key()
	earlier, known := r.first[key]

	if !known {
		r.first[key] = row
	}

	// %C3%A9 and %c3%a9 are the same address, and yet some servers know only one of them.
	if written := row.Old.Written(); !r.written[written] {
		r.written[written] = true

		if !known || earlier.Want.key() == row.Want.key() {
			r.sheet.Rows = append(r.sheet.Rows, *row)

			return
		}
	}

	if earlier.Want.key() != row.Want.key() {
		//nolint:err113 // it names the line, and nobody asks for this one
		r.fault(line, fmt.Errorf("the same old address as in line %d, with another new one", earlier.Line))

		return
	}

	r.sheet.Repeated++
}

func (r *reader) parse(line int, record []string) (*Row, error) {
	old, target := strings.TrimSpace(record[r.old]), strings.TrimSpace(record[r.target])
	if old == "" {
		return nil, errNoSource
	}

	if target == "" {
		return nil, errNoTarget
	}

	if r.pattern.MatchString(old) || r.pattern.MatchString(target) {
		return nil, errPattern
	}

	row := &Row{Line: line}

	var err error

	if row.Old, err = parse(old, r.sites.Old, "--old"); err != nil {
		return nil, fmt.Errorf("the old address %w", err)
	}

	if row.Old.Fragment() != "" {
		return nil, errFragment
	}

	if row.Want.Gone = gone(target); row.Want.Gone != 0 {
		return row, nil
	}

	if row.Want.New, err = parse(target, r.sites.New, "--new"); err != nil {
		return nil, fmt.Errorf("the new address %w", err)
	}

	return row, nil
}

// patterns finds the ways in which servers write a rule for many addresses. Asking for such a text would test nothing.
func patterns() *regexp.Regexp {
	return regexp.MustCompile(`\*|\$\d|\$\{|/:[A-Za-z_]|\(\.|\(\?|\.\+|\\[dDwWsS./]|\[\^|\[0-9|\[a-z|\{[A-Za-z_]\w*\}|<\w+>|\$$`)
}

func parse(cell string, site *address.Address, option string) (address.Address, error) {
	if strings.HasPrefix(cell, "/") && !strings.HasPrefix(cell, "//") {
		if site == nil {
			//nolint:err113 // it names the option, and nobody asks for this one
			return address.Address{}, fmt.Errorf("has no site in front of it: give one with %s", option)
		}

		cell = site.Origin() + cell
	}

	parsed, err := address.Parse(cell)
	if err != nil {
		return address.Address{}, fmt.Errorf("%w", err)
	}

	return parsed, nil
}

func (r *reader) fault(line int, err error) {
	if len(r.faults) == named {
		r.more++

		return
	}

	r.faults = append(r.faults, fmt.Sprintf("  line %d: %v", line, err))
}

func (r *reader) result() error {
	if len(r.faults) == 0 {
		return nil
	}

	text := plain.Count(len(r.faults)+r.more, "line", "lines")
	list := strings.Join(r.faults, "\n")

	if r.more > 0 {
		list += "\n  and " + plain.Number(r.more) + " more"
	}

	return fmt.Errorf("%s %w:\n%s", text, ErrFaults, list)
}
