package command

import (
	"fmt"
	"slices"
	"strings"
)

const (
	program = "redirproof"
	purpose = "Tests after a website move whether every old address leads straight to the right new one."
	codes   = "Exit codes: 0 every address was looked at and is right, 1 something is wrong, 2 wrong usage or a map that\n" +
		"cannot be used, 3 nothing is certainly wrong but not everything could be judged or the output could not be\n" +
		"written, 128 plus the number of the signal that stopped it"
)

// Usage is the line that says how a command is called.
func Usage(name Name) string {
	for _, one := range commands() {
		if one.name == name {
			line := "usage: " + program + " " + string(name)
			if len(belongs(name)) > 0 {
				line += " [options]"
			}

			if one.argument != "" {
				line += " " + one.argument
			}

			return line + "\n"
		}
	}

	return "usage: " + program + " <command>\n"
}

func belongs(name Name) []option {
	return slices.DeleteFunc(options(), func(one option) bool { return !slices.Contains(one.commands, name) })
}

func (o *option) spelled() string {
	text := "--" + o.long
	if o.value != "" {
		text += " <" + o.value + ">"
	}

	if o.short != "" {
		return "-" + o.short + ", " + text
	}

	return "    " + text
}

// Describe is the help of one command, or of the program.
func Describe(name Name) string {
	var help strings.Builder

	help.WriteString(Usage(name))

	about := purpose

	for _, one := range commands() {
		if one.name == name {
			about = strings.ToUpper(one.about[:1]) + one.about[1:] + "."
		}
	}

	help.WriteString("\n" + about + "\n")

	if name == None {
		help.WriteString("\nCommands:\n")

		for _, one := range commands() {
			fmt.Fprintf(&help, "  %-13s %s\n", one.name, one.about)
		}
	}

	if more := notes(name); more != "" {
		help.WriteString("\n" + more + "\n")
	}

	help.WriteString("\nOptions:\n")

	for _, one := range belongs(name) {
		fmt.Fprintf(&help, "  %-28s %s\n", one.spelled(), one.about)
	}

	fmt.Fprintf(&help, "  %-28s %s\n", "-h, --help", "print this help")
	fmt.Fprintf(&help, "  %-28s %s\n", "    --version", "print the version")
	help.WriteString("\n" + codes + "\n\nExample: " + example(name) + "\n")

	return help.String()
}

func example(name Name) string {
	switch name {
	case Completions:
		return "redirproof completions bash"
	case Man:
		return "redirproof man > redirproof.1"
	case Help:
		return "redirproof help check"
	case None, Check, Version:
	}

	return "redirproof check map.csv --connect www.example.com:443=127.0.0.1:8443"
}

func notes(name Name) string {
	if name != Check {
		return ""
	}

	return "The map is a table with an old and a new address on each line, with commas, semicolons or tabs. A page that is\n" +
		"gone on purpose has 410 or 404 as its new address. An address is right when one permanent redirect leads to the\n" +
		"new one, and that answers 200 with a page of its own. Addresses that do not exist are asked for too, to know what\n" +
		"an error page of the new site looks like.\n" +
		"  loop        goes round in circles or never ends\n" +
		"  dead        ends at an error\n" +
		"  wrong       ends at another address\n" +
		"  unmoved     answers itself\n" +
		"  slash       ends at the right address but for the slash at its end\n" +
		"  chain       takes more redirects than allowed\n" +
		"  temporary   has a 302, 303 or 307 on its way\n" +
		"  robots      passes an address that robots.txt closes for Googlebot\n" +
		"  lost        is known from a file of --known, and not in the map\n" +
		"  refresh     ends at a page that sends its visitors on, also when only without JavaScript\n" +
		"  canonical   ends at a page that calls another address the original\n" +
		"  noindex     ends at a page that search engines are told to leave out\n" +
		"These are doubts, and somebody has to look:\n" +
		"  unanswered  was not seen or not understood: no answer, a login, too long, or not to be read\n" +
		"  blocked     ends at a page for robots or a site that is closed\n" +
		"  soft-404    ends at a page that looks like an error page, or like the start page under another name\n" +
		"  same-page   ends at a page with the same text as another new address, also when numbers, dates or a list in it differ,\n" +
		"              or with the same title and headline and another text each time it is asked for\n" +
		"  empty       ends at a page that shows nothing without JavaScript\n" +
		"  depends     has a redirect that says that others may be sent elsewhere, and nobody looked\n" +
		"  spelling    is known in another spelling or with another query than the map has, and nobody looked\n" +
		"  unread      is a line in a file of --known that cannot be read\n" +
		"JavaScript is never run, so a page that sends its visitors on with it is not noticed.\n\n" +
		"Every address is looked at as the map has it, by a visitor without cookies and without a language. With --also it is\n" +
		"looked at again, and has to lead to the same new address:\n" +
		"  scheme       with http in place of https, or the other way round\n" +
		"  www          with www in front of the host, or without it\n" +
		"  slash        with a slash at the end, or without it\n" +
		"  query        with ?utm_source=redirproof, which may come along to the new address\n" +
		"  case         with the path in capitals\n" +
		"  crawler      calling itself Googlebot\n" +
		"  browser      calling itself Chrome, in English, with the cookies it gets on the way\n" +
		"  returning    the same, a second time, with the cookies of the first\n" +
		"  language=nl  asking for this language"
}

// Manual is the manual page.
func Manual() string {
	var page strings.Builder

	escape := strings.NewReplacer("\\", "\\e", "-", "\\-", "\n.", "\n\\&.").Replace

	page.WriteString(".TH REDIRPROOF 1\n.SH NAME\nredirproof \\- " + escape(strings.ToLower(purpose[:1])+purpose[1:len(purpose)-1]) + "\n")
	page.WriteString(".SH SYNOPSIS\n.B redirproof\n<command> [options]\n.SH DESCRIPTION\n" + escape(purpose) + "\n")
	page.WriteString(".SH COMMANDS\n")

	for _, one := range commands() {
		page.WriteString(".TP\n.B " + escape(strings.TrimSpace(string(one.name)+" "+one.argument)) + "\n" + escape(one.about) + "\n")

		if more := notes(one.name); more != "" {
			page.WriteString(".nf\n" + escape(more) + "\n.fi\n")
		}
	}

	page.WriteString(".SH OPTIONS\n")

	for _, one := range options() {
		where := make([]string, 0, len(one.commands))
		for _, name := range one.commands {
			where = append(where, string(name))
		}

		page.WriteString(".TP\n.B " + escape(strings.TrimSpace(one.spelled())) + "\n" + escape(one.about) + ". For " +
			escape(strings.Join(where, ", ")) + ".\n")
	}

	page.WriteString(".SH EXIT STATUS\n" + escape(strings.TrimPrefix(codes, "Exit codes: ")) + ".\n")
	return page.String()
}

// Script is the completion script for a shell.
func Script(shell string) string {
	switch shell {
	case bash:
		return forBash()
	case zsh:
		return "#compdef " + program + "\nautoload -U +X bashcompinit && bashcompinit\n" + forBash()
	default:
		return forFish()
	}
}

func forBash() string {
	var script strings.Builder

	script.WriteString("_redirproof() {\n  local word=${COMP_WORDS[COMP_CWORD]} words\n  case ${COMP_WORDS[1]} in\n")

	for _, name := range names() {
		words := values(Name(name))
		for _, one := range belongs(Name(name)) {
			words = append(words, "--"+one.long)
		}

		script.WriteString("    " + name + ") words=\"" + strings.Join(append(words, "--help"), " ") + "\" ;;\n")
	}

	script.WriteString("  esac\n  [ \"$COMP_CWORD\" = 1 ] && words=\"" + strings.Join(names(), " ") + " --help --version\"\n")
	script.WriteString("  COMPREPLY=($(compgen -W \"$words\" -- \"$word\"))\n}\ncomplete -o default -F _redirproof redirproof\n")

	return script.String()
}

func values(name Name) []string {
	switch name {
	case Completions:
		return []string{bash, zsh, fish}
	case Help:
		return names()
	case None, Check, Man, Version:
	}

	return nil
}

func forFish() string {
	var script strings.Builder

	for _, one := range commands() {
		script.WriteString("complete -c redirproof -n __fish_use_subcommand -f -a " + string(one.name) + " -d '" + one.about + "'\n")

		for _, value := range values(one.name) {
			script.WriteString("complete -c redirproof -n '__fish_seen_subcommand_from " + string(one.name) + "' -a " + value + "\n")
		}
	}

	for _, one := range options() {
		line := "complete -c redirproof -n '__fish_seen_subcommand_from check' -l " + one.long
		if one.short != "" {
			line += " -s " + one.short
		}

		if one.value != "" {
			line += " -x"
		}

		script.WriteString(line + " -d '" + one.about + "'\n")
	}

	return script.String()
}
