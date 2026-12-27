// Package app runs one check from the map to the report.
package app

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/command"
	"github.com/umpty/redirproof/internal/known"
	"github.com/umpty/redirproof/internal/look"
	"github.com/umpty/redirproof/internal/plain"
	"github.com/umpty/redirproof/internal/report"
	"github.com/umpty/redirproof/internal/sheet"
)

const (
	stdin = "-"
	// crowd is how many old addresses on one new address are worth a note.
	crowd = 10
)

var (
	// ErrInput means that what the user gave cannot be used.
	ErrInput = errors.New("cannot start")

	errNoCertificate = errors.New("holds no certificate")
	errReadable      = errors.New("can be read by others")
	errUnknownSite   = errors.New("is not in the map, so nobody would use this login")
	errUnknownHost   = errors.New("is not in the map: --connect is for a host that is, or that --host names")
)

// Surroundings are what the program works with.
type Surroundings struct {
	Input   io.Reader
	Output  io.Writer
	Errors  io.Writer
	Version string
	// Watched tells that somebody reads the errors on a terminal.
	Watched bool
	// Patience is the first wait when a server gives no time. 0 is the usual one.
	Patience time.Duration
}

// Check tests a map and writes the report.
func Check(ctx context.Context, input *command.Input, around *Surroundings) (report.Outcome, error) {
	table, err := readMap(input, around)
	if err != nil {
		return report.Unsettled, err
	}

	places, values := collect(table)

	finder, err := readKnown(input, table)
	if err != nil {
		return report.Unsettled, err
	}

	follower := look.NewFollower(places, input.Hosts)
	err = checkRules(input.Connect, follower)
	if err != nil {
		return report.Unsettled, err
	}

	turns, skipped := look.Plan(table.Rows, input.Also)

	if input.ShowValues {
		values = nil
	}

	settings, err := settle(input, around, values, follower)
	if err != nil {
		return report.Unsettled, err
	}

	client := ask.New(settings)
	defer client.Close()

	follower.Use(client)

	book, err := remember(input, settings, client, around.Version, follower)
	if err != nil {
		return report.Unsettled, err
	}

	watch := newProgress(around, len(turns), input)
	client.Paced(watch.pace)

	rules := &look.Rules{Redirects: input.Redirects, Values: values, Extras: input.Also}
	survey := look.NewSurvey(follower, table.Rows)
	survey.Ask(ctx, input.Parallel)

	results := look.Walk(ctx, follower, turns, rules, input.Parallel, watch.step)

	survey.AskRobots(ctx, results, input.Parallel)

	if count, _ := follower.Earlier(); count > 0 {
		renew(ctx, follower, survey, results, rules, input.Parallel)
	}

	survey.AskAgain(ctx, input.Parallel)
	survey.AskTwice(ctx, results, input.Parallel)
	survey.Compare(results, values)

	for index := range results {
		results[index].Allow(input.Allow)
	}

	watch.end()

	found := &report.Report{
		Results: results, Addresses: len(table.Rows), Values: values, All: input.All, Quiet: input.Quiet, Version: around.Version,
		Requests: client.Asked(), Left: left(table, finder), Known: missing(finder, input, turns),
		Notes:  slices.Concat(notes(table, values), finder.Notes(), watch.notes()),
		Limits: slices.Concat(guesses(table, input), survey.Limits(), files(results), finder.Limits(), manners(input.Also, skipped, settings.Agent)),
	}

	if book != nil {
		found.Limits = append(found.Limits, finish(book, follower, input.Resume, results)...)
	}

	return found.Outcome(), write(found, input, around)
}

// renew asks again for what is faulty with an answer of an earlier run. A new answer can show that an old one is wrong too.
func renew(ctx context.Context, follower *look.Follower, survey *look.Survey, results []look.Result, rules *look.Rules, parallel int) {
	survey.AskTwice(ctx, results, parallel)
	survey.Compare(results, rules.Values)

	for look.Again(ctx, follower, results, rules, parallel, func() {}) > 0 {
		survey.AskRobots(ctx, results, parallel)
		survey.AskTwice(ctx, results, parallel)
		survey.Compare(results, rules.Values)
	}
}

func write(found *report.Report, input *command.Input, around *Surroundings) error {
	switch {
	case input.JSON:
		return found.JSON(around.Output) //nolint:wrapcheck // it says what it was doing
	case input.CSV:
		return errors.Join(found.CSV(around.Output), found.Remarks(around.Errors))
	default:
		return found.Text(around.Output) //nolint:wrapcheck // it says what it was doing
	}
}

// unusable names the file that stops the run. A name with a line break in it could pass for a line of the program.
func unusable(name string, err error) error {
	if about, ok := errors.AsType[*fs.PathError](err); ok {
		err = about.Err
	}

	return fmt.Errorf("%w: %s: %w", ErrInput, plain.Text(name), err)
}

func readMap(input *command.Input, around *Surroundings) (*sheet.Sheet, error) {
	from := around.Input

	if input.Argument != stdin {
		file, err := os.Open(input.Argument)
		if err != nil {
			return nil, unusable(input.Argument, err)
		}

		defer file.Close() //nolint:errcheck // it was only read

		from = file
	}

	table, err := sheet.Read(from, sheet.Sites{Old: input.Old, New: input.New})
	if err != nil {
		return nil, unusable(input.Argument, err)
	}

	return table, nil
}

func collect(table *sheet.Sheet) (places []address.Address, values address.Values) {
	values = address.Values{}

	for index := range table.Rows {
		row := &table.Rows[index]

		places = append(places, row.Old)
		values.Add(&row.Old)

		if row.Want.Gone == 0 {
			places = append(places, row.Want.New)
			values.Add(&row.Want.New)
		}
	}

	// This one comes from --also query.
	values["redirproof"] = true

	return places, values
}

// checkRules refuses a rule for a host that is not there, because with a typing error the public server would be tested.
func checkRules(rules []ask.Connect, follower *look.Follower) error {
	for index := range rules {
		if !follower.Inside(rules[index].Host()) {
			return fmt.Errorf("%w: %s %w", ErrInput, rules[index].Host(), errUnknownHost)
		}
	}

	return nil
}

func settle(input *command.Input, around *Surroundings, values address.Values, follower *look.Follower) (*ask.Settings, error) {
	settings := &ask.Settings{
		Agent: input.Agent, Connect: input.Connect, Rate: input.Rate, Parallel: input.Parallel,
		Timeout: input.Timeout, MaxWait: input.MaxWait, Patience: around.Patience,
	}

	if settings.Agent == "" {
		settings.Agent = "redirproof/" + strings.TrimPrefix(around.Version, "v") + " (+https://github.com/umpty/redirproof)"
	}

	if input.Verbose {
		var lock sync.Mutex

		settings.Log = func(moment time.Time, to *address.Address, result string) {
			line := moment.UTC().Format(time.RFC3339) + " GET " + values.Show(to) + " " + result

			lock.Lock()
			defer lock.Unlock()

			//nolint:errcheck // the request was sent, and a log that cannot be written changes nothing about the result
			_, _ = fmt.Fprintln(around.Errors, plain.Text(line))
		}
	}

	if input.Login != "" {
		logins, err := readLogins(input.Login, follower)
		if err != nil {
			return nil, err
		}

		settings.Logins = logins
	}

	if input.CA == "" {
		return settings, nil
	}

	pem, err := os.ReadFile(input.CA)
	if err != nil {
		return nil, unusable(input.CA, err)
	}

	if settings.Roots, err = x509.SystemCertPool(); err != nil {
		settings.Roots = x509.NewCertPool()
	}

	if !settings.Roots.AppendCertsFromPEM(pem) {
		return nil, unusable(input.CA, errNoCertificate)
	}

	return settings, nil
}

func readLogins(name string, follower *look.Follower) (ask.Logins, error) {
	file, err := os.Open(name) //nolint:gosec // the user names this file
	if err != nil {
		return nil, unusable(name, err)
	}

	defer file.Close() //nolint:errcheck // it was only read

	about, err := file.Stat()
	if err != nil {
		return nil, unusable(name, err)
	}

	const others = 0o077
	if runtime.GOOS != "windows" && about.Mode().IsRegular() && about.Mode().Perm()&others != 0 {
		return nil, unusable(name, fmt.Errorf("%w: chmod 600 %s", errReadable, plain.Quote(name)))
	}

	logins, sites, err := ask.ReadLogins(file)
	if err != nil {
		return nil, unusable(name, err)
	}

	for index := range sites {
		if !follower.Inside(sites[index].Host()) {
			return nil, unusable(name, fmt.Errorf("%s %w", sites[index].Host(), errUnknownSite))
		}
	}

	return logins, nil
}

// manners says in which ways nobody looked.
func manners(also []look.Extra, skipped map[look.Extra]int, agent string) []string {
	plainly := "looked at each address as the map has it, as " + agent + ", without cookies and without a language"
	if len(also) == 0 {
		return []string{plainly + ": --also looks in other ways, such as that of Googlebot"}
	}

	names := make([]string, 0, len(also))
	for _, extra := range also {
		names = append(names, string(extra))
	}

	said := []string{plainly + ", and also: " + strings.Join(names, ", ")}

	for _, extra := range also {
		if skipped[extra] > 0 {
			said = append(said, plain.Count(skipped[extra], "address has", "addresses have")+" no other spelling for "+string(extra))
		}
	}

	return said
}

// left is what the user left out, in the map or with --ignore.
func left(table *sheet.Sheet, finder *known.Finder) []string {
	var said []string

	if table.Comments > 0 {
		said = append(said, plain.Count(table.Comments, "line of the map that starts", "lines of the map that start")+" with #")
	}

	if count := finder.Ignored(); count > 0 {
		said = append(said, plain.Count(count, "known address", "known addresses")+" by --ignore")
	}

	return said
}

// files says that a file is not read to its end, so that nobody takes it for whole.
func files(results []look.Result) []string {
	count := 0

	for index := range results {
		if way := results[index].Way; way != nil && way.Last.Page != nil && !way.Last.Page.HTML && way.Last.Page.Cut {
			count++
		}
	}

	if count == 0 {
		return nil
	}

	return []string{plain.Count(count, "file was", "files were") + " not read to the end, but only the first 4 MB"}
}

// guesses say what the answers are about when that is not certain, or not what the map says.
func guesses(table *sheet.Sheet, input *command.Input) []string {
	var said []string

	if table.Guessed {
		said = append(said, "the map is no UTF-8 and was read as Windows-1252")
	}

	if len(input.Connect) > 0 {
		places := make([]string, 0, len(input.Connect))
		for index := range input.Connect {
			places = append(places, input.Connect[index].Text())
		}

		said = append(said, "looked for "+strings.Join(places, ", ")+", all other hosts at their public address")
	}

	return said
}

func notes(table *sheet.Sheet, values address.Values) []string {
	var said []string

	if table.Repeated > 0 {
		said = append(said, plain.Count(table.Repeated, "line says", "lines say")+" the same as an earlier one")
	}

	if len(table.Ignored) > 0 {
		said = append(said, "columns that were not used: "+strings.Join(table.Ignored, ", "))
	}

	return append(said, crowds(table, values)...)
}

// crowds names the new addresses that take many old ones. Search engines treat such a target as an error page.
func crowds(table *sheet.Sheet, values address.Values) []string {
	const most = 5

	counts := map[string]int{}
	names := map[string]string{}

	for index := range table.Rows {
		if want := &table.Rows[index].Want; want.Gone == 0 {
			counts[want.New.Key()]++
			names[want.New.Key()] = values.Show(&want.New)
		}
	}

	keys := []string{}

	for key, count := range counts {
		if count >= crowd {
			keys = append(keys, key)
		}
	}

	slices.SortFunc(keys, func(one, other string) int {
		if counts[one] != counts[other] {
			return counts[other] - counts[one]
		}

		return strings.Compare(one, other)
	})

	said := []string{}
	for _, key := range keys[:min(len(keys), most)] {
		said = append(said, plain.Number(counts[key])+" old addresses lead to "+names[key])
	}

	if len(keys) > most {
		said = append(said, plain.Number(len(keys)-most)+" more new addresses take "+plain.Number(crowd)+" old ones or more")
	}

	return said
}
