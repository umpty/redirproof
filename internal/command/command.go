// Package command knows the commands and options of the program: it reads them and describes them.
package command

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/look"
)

// Name is a command of the program.
type Name string

const (
	// None is no command at all.
	None Name = ""
	// Check tests a map.
	Check Name = "check"
	// Completions prints a completion script.
	Completions Name = "completions"
	// Man prints the manual page.
	Man Name = "man"
	// Help prints a description.
	Help Name = "help"
	// Version prints the version.
	Version Name = "version"
)

const (
	bash   = "bash"
	zsh    = "zsh"
	fish   = "fish"
	number = "number"
	length = "time"
	site   = "site"
	file   = "file"
)

const (
	defaultRate      = 5
	defaultParallel  = 4
	defaultRedirects = 1
	defaultTimeout   = 30 * time.Second
	defaultMaxWait   = 5 * time.Minute

	mostRate      = 1000
	mostParallel  = 64
	mostRedirects = 10
)

var (
	errOption    = errors.New("unknown option")
	errCommand   = errors.New("unknown command")
	errNothing   = errors.New("give a command, as in redirproof check map.csv")
	errValue     = errors.New("needs a value")
	errNoValue   = errors.New("takes no value")
	errElsewhere = errors.New("does not belong to this command")
	errArgument  = errors.New("unexpected argument")
	errMissing   = errors.New("is missing")
	errDuration  = errors.New("is not a time such as 30s or 5m")
	errRate      = errors.New("is not a number of requests a second, from 0.01 to 1000")
	errRange     = errors.New("is not a whole number in the range")
	errSite      = errors.New("is not a site such as https://www.example.com")
	errHost      = errors.New("is not the name of a host")
	errTogether  = errors.New("--json, --csv and --quiet cannot be used together")
	errAlso      = errors.New("is none of the ways to look")
	errLanguage  = errors.New("is no language")
	errAllow     = errors.New("is none of the kinds that can be let through")
	errAgent     = errors.New("may only hold visible ASCII characters")
	errShell     = errors.New("give bash, zsh or fish")
)

// Input is what the user asks for.
type Input struct {
	// Old and New stand in front of an address in the map that starts with a slash.
	Old, New *address.Address
	// Command is what to do.
	Command Name
	// Argument is the one thing it is about, or nothing.
	Argument string
	// Login is a file with names and passwords.
	Login string
	// CA is a file with certificates to trust as well.
	CA string
	// Agent is the name that servers see.
	Agent string
	// Connect says which hosts are somewhere else.
	Connect []ask.Connect
	// Known are files with addresses that are known from elsewhere.
	Known []string
	// Ignore are patterns for known addresses that need no new place.
	Ignore []string
	// Also are more ways to look at each old address.
	Also []look.Extra
	// Allow are the kinds of findings that are let through.
	Allow []look.Kind
	// Hosts may be asked too.
	Hosts []string
	// Rate is the number of requests a second.
	Rate float64
	// Parallel is the number of requests at the same time.
	Parallel int
	// Redirects is how many of them are allowed on the way.
	Redirects int
	// Timeout is how long one answer may take.
	Timeout time.Duration
	// MaxWait is the longest rest that a server may ask for.
	MaxWait time.Duration
	// Resume is a file that keeps the answers of an interrupted run.
	Resume string
	// JSON prints one object on each line.
	JSON bool
	// CSV prints a table.
	CSV bool
	// All prints every finding.
	All bool
	// ShowValues prints the values in queries.
	ShowValues bool
	// Quiet prints nothing when all is right.
	Quiet bool
	// Verbose prints each request.
	Verbose bool
}

type option struct {
	long     string
	short    string
	value    string
	about    string
	commands []Name
	set      func(input *Input, value string) error
}

type description struct {
	name     Name
	argument string
	about    string
}

func commands() []description {
	return []description{
		{Check, "<map.csv>", "test every old address in a map, - reads it from standard input"},
		{Completions, "<bash|zsh|fish>", "print a completion script"},
		{Man, "", "print the manual page"},
		{Help, "[command]", "describe a command"},
	}
}

func options() []option {
	check := []Name{Check}

	return []option{
		{
			"old", "", site, "goes before an old address that starts with a slash", check,
			setSite(func(input *Input) **address.Address { return &input.Old }),
		},
		{
			"new", "", site, "goes before a new address that starts with a slash (default: the site of --old)", check,
			setSite(func(input *Input) **address.Address { return &input.New }),
		},
		{
			"connect", "", "host=place", "look for a host at another place, as in www.example.com:443=127.0.0.1:8443, can be repeated",
			check, setConnect,
		},
		{
			"ca", "", file, "trust the certificates in this PEM file too", check,
			text(func(input *Input) *string { return &input.CA }),
		},
		{
			"login", "", file, "a file with https://www.example.com name:password on each line, for that site only", check,
			text(func(input *Input) *string { return &input.Login }),
		},
		{
			"known", "", file, "a sitemap, an access log or a list with addresses that the map has to have, can be repeated", check,
			more(func(input *Input) *[]string { return &input.Known }),
		},
		{
			"ignore", "", "pattern", "leave known addresses out whose path is like this, as in '*.css', can be repeated", check,
			more(func(input *Input) *[]string { return &input.Ignore }),
		},
		{
			"also", "", "way", "look at every old address in this way too, can be repeated: " + ways(), check, setAlso,
		},
		{"host", "", "name", "also follow redirects over this host, can be repeated", check, setHost},
		{"allow", "", "kind", "let findings of this kind through and only count them, can be repeated: " + allowable(), check, setAllow},
		{"redirects", "", number, "how many redirects are allowed on the way (default 1)", check, setRedirects},
		{"rate", "", number, "requests a second, for all hosts together (default 5)", check, setRate},
		{"parallel", "", number, "requests at the same time (default 4)", check, setParallel},
		{
			"timeout", "", length, "how long an answer may take (default 30s)", check,
			duration(func(input *Input) *time.Duration { return &input.Timeout }),
		},
		{
			"max-wait", "", length, "leave a host alone that asks to wait longer (default 5m)", check,
			duration(func(input *Input) *time.Duration { return &input.MaxWait }),
		},
		{"agent", "", "text", "the name that servers see (default redirproof with its version and address)", check, setAgent},
		{
			"resume", "", file, "keep the answers in this file until all are seen, and go on from it after an interruption", check,
			text(func(input *Input) *string { return &input.Resume }),
		},
		{"json", "", "", "print one JSON object on each line, and the summary last", check, on(func(input *Input) *bool { return &input.JSON })},
		{"csv", "", "", "print a table with every address", check, on(func(input *Input) *bool { return &input.CSV })},
		{"all", "a", "", "print every finding, not only ten of each kind", check, on(func(input *Input) *bool { return &input.All })},
		{
			"show-values", "", "", "print values in queries that are not in the map, and not ***", check,
			on(func(input *Input) *bool { return &input.ShowValues }),
		},
		{
			"quiet", "q", "", "print only what is not right, and what limits the verdict", check,
			on(func(input *Input) *bool { return &input.Quiet }),
		},
		{
			"verbose", "v", "", "print each request on standard error", check,
			on(func(input *Input) *bool { return &input.Verbose }),
		},
	}
}

func text(field func(*Input) *string) func(*Input, string) error {
	return func(input *Input, value string) error {
		*field(input) = value

		return nil
	}
}

func more(field func(*Input) *[]string) func(*Input, string) error {
	return func(input *Input, value string) error {
		*field(input) = append(*field(input), value)

		return nil
	}
}

func on(field func(*Input) *bool) func(*Input, string) error {
	return func(input *Input, _ string) error {
		*field(input) = true

		return nil
	}
}

func duration(field func(*Input) *time.Duration) func(*Input, string) error {
	return func(input *Input, value string) error {
		length, err := time.ParseDuration(value)
		if err != nil || length <= 0 {
			return fmt.Errorf("%q %w", value, errDuration)
		}

		*field(input) = length

		return nil
	}
}

func setSite(field func(*Input) **address.Address) func(*Input, string) error {
	return func(input *Input, value string) error {
		site, err := address.Parse(value)
		if err != nil {
			return fmt.Errorf("the site %w", err)
		}

		if _, query := site.Query(); site.Path() != "/" || query || site.Fragment() != "" {
			return fmt.Errorf("%q %w", value, errSite)
		}

		*field(input) = &site

		return nil
	}
}

func setConnect(input *Input, value string) error {
	rule, err := ask.ParseConnect(value)
	if err != nil {
		return fmt.Errorf("%w", err)
	}

	input.Connect = append(input.Connect, rule)

	return nil
}

func setHost(input *Input, value string) error {
	host, err := address.Parse("http://" + value)
	if err != nil || host.Written() != "http://"+host.Host()+"/" || strings.LastIndexByte(value, ':') > strings.LastIndexByte(value, ']') {
		return errHost
	}

	input.Hosts = append(input.Hosts, host.Host())

	return nil
}

func allowable() string {
	names := make([]string, 0, len(look.Allowable()))
	for _, kind := range look.Allowable() {
		names = append(names, string(kind))
	}

	return strings.Join(names, ", ")
}

func setAllow(input *Input, value string) error {
	if !slices.Contains(look.Allowable(), look.Kind(value)) {
		return fmt.Errorf("%q %w: %s", value, errAllow, allowable())
	}

	input.Allow = append(input.Allow, look.Kind(value))

	return nil
}

func ways() string {
	names := make([]string, 0, len(look.Extras()))
	for _, extra := range look.Extras() {
		names = append(names, string(extra))
	}

	return strings.Join(names, ", ") + "nl"
}

func setAlso(input *Input, value string) error {
	extra := look.Extra(value)

	if language, found := strings.CutPrefix(value, string(look.Language)); found {
		if language == "" || strings.Trim(strings.ToLower(language), "abcdefghijklmnopqrstuvwxyz0123456789-,;=.*") != "" {
			return fmt.Errorf("%q %w, as in language=nl or language=fr-CA", value, errLanguage)
		}
	} else if !slices.Contains(look.Extras(), extra) {
		return fmt.Errorf("%q %w: %s", value, errAlso, ways())
	}

	if !slices.Contains(input.Also, extra) {
		input.Also = append(input.Also, extra)
	}

	return nil
}

func setAgent(input *Input, value string) error {
	if strings.ContainsFunc(value, func(letter rune) bool { return letter < ' ' || letter > '~' }) {
		return errAgent
	}

	input.Agent = value

	return nil
}

func setRate(input *Input, value string) error {
	const least = 0.01

	rate, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(rate) || rate < least || rate > mostRate {
		return fmt.Errorf("%q %w", value, errRate)
	}

	input.Rate = rate

	return nil
}

func setParallel(input *Input, value string) error {
	return whole(&input.Parallel, value, 1, mostParallel)
}

func setRedirects(input *Input, value string) error {
	return whole(&input.Redirects, value, 1, mostRedirects)
}

func whole(field *int, value string, least, most int) error {
	given, err := strconv.Atoi(value)
	if err != nil || given < least || given > most {
		return fmt.Errorf("%q %w from %d to %d", value, errRange, least, most)
	}

	*field = given

	return nil
}

// Parse reads the arguments of the program.
func Parse(arguments []string) (*Input, error) {
	input := &Input{
		Rate: defaultRate, Parallel: defaultParallel, Redirects: defaultRedirects, Timeout: defaultTimeout, MaxWait: defaultMaxWait,
	}

	given, err := split(arguments)
	words := input.command(given)

	if err != nil {
		return input, err
	}

	switch {
	case input.Command != None && !known(input.Command):
		return input, fmt.Errorf("%w %q%s", errCommand, input.Command, closest(string(input.Command), names()))
	case given.help:
		return &Input{Command: Help, Argument: helped(input.Command, words)}, nil
	case given.version:
		return &Input{Command: Version}, nil
	case input.Command == None:
		return input, errNothing
	}

	if err := input.set(given.options); err != nil {
		return input, err
	}

	if err := input.finish(words); err != nil {
		return input, err
	}

	return input, nil
}

// command takes the first word for the command, and returns the others.
func (i *Input) command(given *given) []string {
	if len(given.words) == 0 || given.help && !known(Name(given.words[0])) {
		return given.words
	}

	i.Command = Name(given.words[0])

	return given.words[1:]
}

func (i *Input) set(options []givenOption) error {
	for _, one := range options {
		if !slices.Contains(one.option.commands, i.Command) {
			return fmt.Errorf("--%s %w", one.option.long, errElsewhere)
		}

		if err := one.option.set(i, one.value); err != nil {
			return fmt.Errorf("--%s: %w", one.option.long, err)
		}
	}

	if i.JSON && i.CSV || i.Quiet && (i.JSON || i.CSV) {
		return errTogether
	}

	if i.New == nil {
		i.New = i.Old
	}

	return nil
}

func helped(command Name, words []string) string {
	if command == Help && len(words) > 0 {
		return words[0]
	}

	if command == None || command == Help {
		return ""
	}

	return string(command)
}

func known(name Name) bool {
	return slices.ContainsFunc(commands(), func(one description) bool { return one.name == name })
}

func names() []string {
	all := make([]string, 0, len(commands()))
	for _, one := range commands() {
		all = append(all, string(one.name))
	}

	return all
}

// finish takes the word that belongs to the command.
func (i *Input) finish(words []string) error {
	if len(words) > 0 && slices.Contains([]Name{Check, Completions, Help}, i.Command) {
		i.Argument = words[0]
		words = words[1:]
	}

	if len(words) > 0 {
		return fmt.Errorf("%w %q", errArgument, words[0])
	}

	if i.Command == Check {
		if i.Argument == "" {
			return fmt.Errorf("the file with the map %w", errMissing)
		}

		return nil
	}

	allowed := values(i.Command)
	if slices.Contains(allowed, i.Argument) || i.Argument == "" && i.Command != Completions {
		return nil
	}

	if i.Command == Completions {
		return errShell
	}

	return fmt.Errorf("%w %q%s", errCommand, i.Argument, closest(i.Argument, allowed))
}

type givenOption struct {
	option *option
	value  string
}

type given struct {
	words   []string
	options []givenOption
	help    bool
	version bool
}

// split parts the arguments into words and options. Options may stand anywhere before a double dash.
func split(arguments []string) (*given, error) {
	found := &given{}

	arguments, literal := cut(arguments)
	asked := slices.Contains(arguments, "--help") || slices.Contains(arguments, "-h")

	for len(arguments) > 0 {
		argument := arguments[0]
		arguments = arguments[1:]

		switch {
		case len(argument) < 2 || argument[0] != '-':
			found.words = append(found.words, argument)
		case argument == "--help", argument == "-h":
		case argument == "--version":
			found.version = true
		default:
			rest, err := found.option(argument, arguments)

			// A request for help is answered whatever else is wrong.
			if err != nil && !asked {
				return found, err
			}

			arguments = rest
		}
	}

	found.help = asked
	found.words = append(found.words, literal...)

	return found, nil
}

// cut parts the arguments at the double dash that ends the options.
func cut(arguments []string) (before, after []string) {
	if place := slices.Index(arguments, "--"); place >= 0 {
		return arguments[:place], arguments[place+1:]
	}

	return arguments, nil
}

// option reads one option, and its value from the arguments behind it. It returns the arguments that are left.
func (g *given) option(argument string, arguments []string) ([]string, error) {
	name, value, attached := strings.Cut(argument, "=")

	one, err := find(name)
	if err != nil {
		return arguments, err
	}

	if one.value == "" {
		if attached {
			return arguments, fmt.Errorf("--%s %w", one.long, errNoValue)
		}

		g.options = append(g.options, givenOption{one, ""})

		return arguments, nil
	}

	if !attached && len(arguments) > 0 {
		value, arguments = arguments[0], arguments[1:]
	}

	if value == "" {
		return arguments, fmt.Errorf("--%s %w", one.long, errValue)
	}

	g.options = append(g.options, givenOption{one, value})

	return arguments, nil
}

func find(name string) (*option, error) {
	all := []string{"--help", "--version"}

	for _, one := range options() {
		if name == "--"+one.long || one.short != "" && name == "-"+one.short {
			return &one, nil
		}

		all = append(all, "--"+one.long)
	}

	return nil, fmt.Errorf("%w %q%s", errOption, name, closest(name, all))
}

// closest names the one that was probably meant.
func closest(given string, all []string) string {
	const far = 3

	best, distance := "", far

	for _, one := range all {
		if changes := edits(given, one); changes < distance {
			best, distance = one, changes
		}
	}

	if best == "" {
		return ""
	}

	return ", did you mean " + best + "?"
}

// edits counts the letters to change, add or remove to get from one word to the other.
func edits(from, to string) int {
	row := make([]int, len(to)+1)
	for index := range row {
		row[index] = index
	}

	for first := range len(from) {
		diagonal := row[0]
		row[0] = first + 1

		for second := range len(to) {
			change := diagonal
			if from[first] != to[second] {
				change++
			}

			diagonal = row[second+1]
			row[second+1] = min(change, row[second]+1, row[second+1]+1)
		}
	}

	return row[len(to)]
}
