package command_test

import (
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/umpty/redirproof/internal/command"
	"github.com/umpty/redirproof/internal/look"
)

const checks = string(command.Check)

func TestReadsACheck(t *testing.T) {
	t.Parallel()

	input, err := command.Parse(strings.Fields("check --old=https://old.example --connect a.example=127.0.0.1 " +
		"--connect b.example=127.0.0.1:81 --host C.example --redirects 2 --rate 0.5 --parallel 8 --timeout 5s --max-wait 1h --agent me " +
		"--ca ca.pem --login l --also crawler --also language=nl --also crawler --known k --ignore *.css --resume r --allow noindex -a -q -v --show-values -- -map.csv"))
	if err != nil {
		t.Fatal(err)
	}

	if input.Old.Host() != "old.example" || input.New != input.Old || len(input.Connect) != 2 {
		t.Errorf("input = %+v", input)
	}

	input.Old, input.New, input.Connect = nil, nil, nil

	want := &command.Input{
		Command: command.Check, Argument: "-map.csv", Hosts: []string{"c.example"}, Redirects: 2, Rate: 0.5, Parallel: 8,
		Timeout: 5 * time.Second, MaxWait: time.Hour, Allow: []look.Kind{look.NoIndex}, Agent: "me", CA: "ca.pem", Login: "l", Known: []string{"k"}, Ignore: []string{"*.css"}, Resume: "r", Also: []look.Extra{look.Crawler, look.Language + "nl"}, All: true, Quiet: true, Verbose: true, ShowValues: true,
	}
	if !reflect.DeepEqual(input, want) {
		t.Errorf("input = %+v, want %+v", input, want)
	}
}

func TestIsPoliteByDefault(t *testing.T) {
	t.Parallel()

	input, err := command.Parse([]string{checks, "map.csv"})
	if err != nil || input.Rate != 5 || input.Parallel != 4 || input.Redirects != 1 {
		t.Errorf("input = %+v, %v", input, err)
	}
}

func TestExplainsWrongUsage(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ arguments, want string }{
		{"", "give a command"},
		{"checks", `unknown command "checks", did you mean check?`},
		{checks, "the file with the map is missing"},
		{"check a b", `unexpected argument "b"`},
		{"check a --rat 5", `unknown option "--rat", did you mean --rate?`},
		{"check a --rate", "--rate needs a value"},
		{"check a --rate 0", "--rate: \"0\" is not a number of requests"},
		{"check a --rate NaN", "is not a number of requests"},
		{"check a --rate 1001", "is not a number of requests"},
		{"check a --parallel 65", "from 1 to 64"},
		{"check a --redirects 0", "from 1 to 10"},
		{"check a --timeout 5", "is not a time"},
		{"check a --timeout -5s", "is not a time"},
		{"check a --old old.example", "the site does not start with http"},
		{"check a --old https://old.example/a", "is not a site"},
		{"check a --old https://me:hunter2@old.example", "holds a user name or a password"},
		{"check a --connect old.example", "give host=address:port"},
		{"check a --host https://old.example", "is not the name of a host"},
		{"check a --host old.example:80", "is not the name of a host"},
		{"check a --agent \u00e9", "visible ASCII"},
		{"check a --all=yes", "--all takes no value"},
		{"check a --allow wrong", "is none of the kinds that can be let through: slash, temporary"},
		{"check a --also robot", "is none of the ways to look: scheme, www"},
		{"check a --also language=", "is no language"},
		{"check a --also language=n\u00e4", "is no language"},
		{"check a --json --csv", "cannot be used together"},
		{"check a --json --quiet", "cannot be used together"},
		{"man --all", "--all does not belong to this command"},
		{"completions", "give bash, zsh or fish"},
		{"completions csh", "give bash, zsh or fish"},
		{"help checks", "did you mean check?"},
	} {
		_, err := command.Parse(strings.Fields(test.arguments))
		if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("Parse(%q) = %v, want %q", test.arguments, err, test.want)
		}
	}
}

func TestAnswersRequestsForHelp(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		arguments, argument string
		command             command.Name
	}{
		{"--help", "", command.Help},
		{"-h", "", command.Help},
		{"help", "", command.Help},
		{"help check", checks, command.Help},
		{"check --help", checks, command.Help},
		{"check a --nonsense --help", checks, command.Help},
		{"--version", "", command.Version},
		{"check --version", "", command.Version},
	} {
		input, err := command.Parse(strings.Fields(test.arguments))
		if err != nil || input.Command != test.command || input.Argument != test.argument {
			t.Errorf("Parse(%q) = %+v, %v", test.arguments, input, err)
		}
	}
}

func TestDescribesEveryOptionEverywhere(t *testing.T) {
	t.Parallel()

	help := command.Describe(command.Check)

	for _, name := range []string{
		"old", "new", "connect", "ca", "host", "redirects", "rate", "allow", "also", "login", "known", "ignore", "resume", "json", "csv", "parallel", "timeout", "max-wait", "agent", "all", "show-values", "quiet", "verbose",
	} {
		if !strings.Contains(help, "--"+name) {
			t.Errorf("the help has no --%s", name)
		}

		if !strings.Contains(command.Manual(), strings.ReplaceAll("--"+name, "-", `\-`)) {
			t.Errorf("the manual has no --%s", name)
		}

		for _, shell := range []string{"bash", "zsh", "fish"} {
			if !strings.Contains(command.Script(shell), " "+name) && !strings.Contains(command.Script(shell), "--"+name) {
				t.Errorf("the completions for %s have no --%s", shell, name)
			}
		}
	}

	for _, name := range []command.Name{command.None, command.Completions, command.Man, command.Help} {
		if !strings.Contains(command.Describe(name), "Exit codes: 0") {
			t.Errorf("the help of %q has no exit codes", name)
		}
	}
}

func TestCompletesInBash(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash here")
	}

	for line, want := range map[string]string{
		"redirproof ch": checks, "redirproof check --ra": "--rate", "redirproof completions f": "fish", "redirproof help ma": "man",
	} {
		words := strings.Fields(line)
		script := command.Script("bash") + "COMP_WORDS=(" + line + "); COMP_CWORD=" + strconv.Itoa(len(words)-1) +
			"; _redirproof; echo \"${COMPREPLY[*]}\"\n"

		output, err := exec.CommandContext(t.Context(), bash, "-c", script).CombinedOutput()
		if got := strings.TrimSpace(string(output)); err != nil || got != want {
			t.Errorf("%q completes to %q, %v, want %q", line, got, err, want)
		}
	}
}
