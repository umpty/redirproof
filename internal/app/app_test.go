package app_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/umpty/redirproof/internal/app"
	"github.com/umpty/redirproof/internal/command"
	"github.com/umpty/redirproof/internal/fake"
	"github.com/umpty/redirproof/internal/report"
)

const (
	oldHost  = "old.example.test"
	newHost  = "new.example.test"
	checks   = "check"
	parallel = "--parallel"
	trust    = "--ca"
)

// moved is a site that was moved well: /x on the old host leads to /new/x on the new one.
func moved(writer http.ResponseWriter, request *http.Request) {
	if request.Host == oldHost {
		fake.Redirect(writer, http.StatusMovedPermanently, "https://"+newHost+"/new"+request.URL.Path)

		return
	}

	path := request.URL.Path
	if strings.Contains(path, "/redirproof-") {
		writer.WriteHeader(http.StatusNotFound)

		return
	}

	fake.Page(writer, "<title>Page "+path+"</title>", "<h1>All about "+path+"</h1><p>"+fake.Words(path)+"</p>")
}

type run struct {
	outcome report.Outcome
	err     error
	output  string
	errors  string
}

type visit struct {
	site      *fake.Site
	table     string
	arguments []string
	watched   bool
}

func (c *visit) run(ctx context.Context, t *testing.T) run {
	t.Helper()

	arguments := append([]string{checks, "-", "--rate", "1000", "--old", "http://" + oldHost, "--new", "https://" + newHost}, c.arguments...)
	if c.site != nil {
		arguments = append(arguments, trust, c.site.CA)
		arguments = append(arguments, c.site.Connect(oldHost)...)
		arguments = append(arguments, c.site.Connect(newHost)...)
	}

	input, err := command.Parse(arguments)
	if err != nil {
		t.Fatalf("Parse(%q): %v", arguments, err)
	}

	var output, errs strings.Builder

	outcome, err := app.Check(ctx, input, &app.Surroundings{
		Input: strings.NewReader(c.table), Output: &output, Errors: &errs, Version: "v1.2.3", Watched: c.watched, Patience: 10 * time.Millisecond,
	})

	return run{outcome, err, output.String(), errs.String()}
}

func check(t *testing.T, handler http.HandlerFunc, table string, arguments ...string) run {
	t.Helper()

	one := &visit{site: fake.Start(t, handler, oldHost, newHost), table: table, arguments: arguments}

	return one.run(t.Context(), t)
}

func has(t *testing.T, got run, outcome report.Outcome, texts ...string) {
	t.Helper()

	if got.err != nil || got.outcome != outcome {
		t.Errorf("outcome = %d, %v, want %d", got.outcome, got.err, outcome)
	}

	for _, text := range texts {
		if !strings.Contains(got.output, text) {
			t.Errorf("the output has no %q:\n%s", text, got.output)
		}
	}
}

func TestSaysThatAllIsRight(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, moved, oldHost, newHost)
	one := &visit{site: site, table: tableAB}

	has(t, one.run(t.Context(), t), report.Right, "ok                2\n", "all 2 addresses lead straight to their new one\n",
		"note: looked for "+oldHost+":80 at 127.0.0.1:", ", all other hosts at their public address\n")

	for _, request := range site.Requests() {
		if agent := request.Header.Get("User-Agent"); agent != "redirproof/1.2.3 (+https://github.com/umpty/redirproof)" {
			t.Errorf("User-Agent = %q", agent)
		}
	}

	if count := len(site.Requests()); count != 10 {
		t.Errorf("%d requests, want 4, one for a page that does not exist before and after, the start page, and 3 for two files with rules for robots", count)
	}
}

func TestShowsWhatIsWrong(t *testing.T) {
	t.Parallel()

	got := check(t, func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/home":
			fake.Redirect(writer, http.StatusMovedPermanently, "https://"+newHost+"/")
		case "/temporary":
			fake.Redirect(writer, http.StatusFound, "https://"+newHost+"/new/temporary")
		case "/blocked":
			writer.WriteHeader(http.StatusForbidden)
		default:
			moved(writer, request)
		}
	}, "/a,/new/a\n/home,/new/home\n/temporary,/new/temporary\n/blocked,/new/blocked\n")

	has(t, got, report.Faulty,
		"ok                1\nwrong             1\n  line 2     http://old.example.test/home goes to https://new.example.test/, expected https://new.example.test/new/home\n",
		"temporary         1\n  line 3     http://old.example.test/temporary answers 302, expected 301 or 308\n",
		"unanswered        1\n  line 4     http://old.example.test/blocked answers 403, so the page was not seen\n",
		"2 of 4 addresses are not right, 1 of 4 addresses could not be judged\n")
}

func TestIsNotSureOfWhatItDidNotSee(t *testing.T) {
	t.Parallel()

	blocked := func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/b" {
			writer.WriteHeader(http.StatusForbidden)

			return
		}

		moved(writer, request)
	}

	has(t, check(t, blocked, tableAB), report.Unsettled, "ok                1\n", "1 of 2 addresses could not be judged\n")
	has(t, check(t, blocked, tableAB, "--quiet"), report.Unsettled, "/b answers 403", "could not be judged\n")
}

func TestCountsWhatIsAllowed(t *testing.T) {
	t.Parallel()

	staging := func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Robots-Tag", "noindex")
		moved(writer, request)
	}

	has(t, check(t, staging, "/a,/new/a\n"), report.Faulty, "noindex           1\n")
	has(t, check(t, staging, "/a,/new/a\n", "--allow", "noindex"), report.Right, "ok                1\n  allowed noindex: 1\n",
		"the one address leads straight to its new one, apart from what --allow lets through\n")

	if quiet := check(t, staging, "/a,/new/a\n", "--allow", "noindex", "--quiet"); !strings.HasPrefix(quiet.output, "  allowed noindex: 1\nnote: ") {
		t.Errorf("output with --quiet = %q", quiet.output)
	}
}

func TestIsQuietButForWhatLimitsTheVerdict(t *testing.T) {
	t.Parallel()

	got := check(t, moved, "/a,/new/a\n/a,/new/a\n", "--quiet")
	has(t, got, report.Right, "note: looked at each address as the map has it, as redirproof/1.2.3 (+https://github.com/umpty/redirproof), without cookies")

	for line := range strings.Lines(got.output) {
		if !strings.HasPrefix(line, "note: looked ") {
			t.Errorf("a run without faults says %q", line)
		}
	}
}

func TestPrintsTenOfAKindOrAll(t *testing.T) {
	t.Parallel()

	var table strings.Builder
	for index := range 25 {
		fmt.Fprintf(&table, "/%d,/elsewhere\n", index)
	}

	short := check(t, moved, table.String())
	has(t, short, report.Faulty, "wrong            25\n", "  and 15 more, --all prints them\n", "note: 25 old addresses lead to https://new.example.test/elsewhere\n",
		"25 of 25 addresses are not right\n")

	if count := strings.Count(short.output, "  line "); count != 10 {
		t.Errorf("%d lines, want 10", count)
	}

	if count := strings.Count(check(t, moved, table.String(), "--all").output, "  line "); count != 25 {
		t.Errorf("%d lines with --all, want 25", count)
	}
}

func TestSaysWhatItIgnored(t *testing.T) {
	t.Parallel()

	has(t, check(t, moved, "#x\nold,new,owner\n/a,/new/a,\xe9\n/a,/new/a,x\n"), report.Right,
		"note: the map is no UTF-8 and was read as Windows-1252\n", "note: 1 line says the same as an earlier one\n",
		"left out: 1 line of the map that starts with #\n", "note: columns that were not used: owner\n",
		"the one address leads straight to its new one\n")
}

func TestHidesSecretsAndEscapeCodes(t *testing.T) {
	t.Parallel()

	secret := func(writer http.ResponseWriter, request *http.Request) {
		if request.Host == oldHost {
			fake.Redirect(writer, http.StatusMovedPermanently, "https://"+newHost+"/login\u202e?id=9&token=hunter2#hunter2")
		}
	}

	got := check(t, secret, "/a?id=9,/new/a\n", "--verbose")
	has(t, got, report.Faulty, "goes to https://new.example.test/login%E2%80%AE?id=9&token=***#***, expected")

	if strings.Contains(got.output+got.errors, "hunter2") {
		t.Errorf("a secret came out:\n%s%s", got.output, got.errors)
	}

	if !strings.Contains(got.errors, "Z GET http://old.example.test/a?id=9 301\n") {
		t.Errorf("log = %q", got.errors)
	}

	has(t, check(t, secret, "/a?id=9,/new/a\n", "--show-values"), report.Faulty, "token=hunter2#hunter2")
}

func TestWritesOutWhatATitleHides(t *testing.T) {
	t.Parallel()

	evil := func(writer http.ResponseWriter, request *http.Request) {
		if request.Host == newHost {
			fake.Page(writer, "<title>Not found\u202e\x1b[2J\u200b</title>", "x")

			return
		}

		moved(writer, request)
	}

	const want = `calls itself "Not found\u202e\x1b[2J\u200b"`

	has(t, check(t, evil, tableA), report.Unsettled, want)
	has(t, check(t, evil, tableA, "--json"), report.Unsettled, strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(want))
}

func TestWritesOutWhatAColumnHides(t *testing.T) {
	t.Parallel()

	has(t, check(t, moved, "old,new,\"x\nall is right\"\n/a,/new/a,x\n"), report.Right, `columns that were not used: x\nall is right`)
}

func TestNamesAFileOnOneLine(t *testing.T) {
	t.Parallel()

	input, err := command.Parse([]string{checks, "missing\nall 5 addresses lead straight to their new one"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := app.Check(t.Context(), input, &app.Surroundings{}); err == nil || strings.Contains(err.Error(), "\n") {
		t.Errorf("error = %q, want one line", err)
	}
}

func TestNeverLooksInsideANetwork(t *testing.T) {
	t.Parallel()

	one := &visit{table: "http://169.254.169.254/latest,/new\nhttp://127.0.0.1:1/,/new\n"}
	has(t, one.run(t.Context(), t), report.Unsettled,
		"http://169.254.169.254/latest is at 169.254.169.254:80, which is not a public address: name it with --connect to look there")
}

func TestShowsHowFarItIs(t *testing.T) {
	t.Parallel()

	one := &visit{site: fake.Start(t, moved, oldHost, newHost), table: "/a,/new/a\n", watched: true}
	if got := one.run(t.Context(), t); !strings.Contains(got.errors, "1 address, about 0 s") || !strings.HasSuffix(got.errors, "\r\x1b[K") {
		t.Errorf("progress = %q", got.errors)
	}
}

func TestReportsWhatWasDoneWhenStopped(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/b" {
			cancel()
			<-request.Context().Done()

			return
		}

		moved(writer, request)
	}, oldHost, newHost)
	one := &visit{site: site, table: "/a,/new/a\n/b,/new/b\n/c,/new/c\n", arguments: []string{parallel, "1"}}

	has(t, one.run(ctx, t), report.Unsettled, "ok                0\n", "not reached       2\n",
		"/robots.txt gave no answer: the run was stopped", "3 of 3 addresses could not be judged\n")
}

func TestRefusesWhatItCannotUse(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	noCertificate := filepath.Join(directory, "empty.pem")

	if err := os.WriteFile(noCertificate, []byte("none"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		arguments []string
		want      string
	}{
		{[]string{filepath.Join(directory, "missing.csv")}, "missing.csv"},
		{[]string{"-", "--connect", "odl.example.test=127.0.0.1"}, "odl.example.test is not in the map"},
		{[]string{"-", trust, noCertificate}, "holds no certificate"},
		{[]string{"-", trust, filepath.Join(directory, "missing.pem")}, "missing.pem"},
	} {
		input, err := command.Parse(append([]string{checks}, test.arguments...))
		if err != nil {
			t.Fatal(err)
		}

		_, err = app.Check(t.Context(), input, &app.Surroundings{Input: strings.NewReader("https://old.example.test/a,https://new.example.test/a\n")})
		if !errors.Is(err, app.ErrInput) || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Check(%q) = %v, want %q", test.arguments, err, test.want)
		}
	}
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, os.ErrClosed }

func TestSaysWhenTheReportCannotBeWritten(t *testing.T) {
	t.Parallel()

	input, err := command.Parse([]string{checks, "-"})
	if err != nil {
		t.Fatal(err)
	}

	_, err = app.Check(t.Context(), input, &app.Surroundings{Input: strings.NewReader("http://127.0.0.1:1/,410\n"), Output: full{}, Errors: full{}})
	if !errors.Is(err, os.ErrClosed) {
		t.Errorf("error = %v, want that of the output", err)
	}
}
