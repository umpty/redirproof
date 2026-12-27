package app_test

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/umpty/redirproof/internal/fake"
	"github.com/umpty/redirproof/internal/report"
)

const (
	mixed    = "/a,/new/a\n/home,/new/home\n/blocked,410\n"
	lostPage = "/lost\n"
	resume   = "--resume"
)

func troubled(writer http.ResponseWriter, request *http.Request) {
	switch request.URL.Path {
	case "/home":
		fake.Redirect(writer, http.StatusFound, "https://"+newHost+"/?s=hunter2")
	case "/blocked":
		writer.WriteHeader(http.StatusForbidden)
	default:
		moved(writer, request)
	}
}

func TestWritesJSONForPrograms(t *testing.T) {
	t.Parallel()

	got := check(t, troubled, mixed, "--json", "--known", list(t, lostPage+lostPage))
	if got.outcome != report.Faulty || got.errors != "" {
		t.Errorf("run = %+v", got)
	}

	lines := strings.Split(strings.TrimSpace(got.output), "\n")
	want := []string{
		`{"type":"address","old":"http://old.example.test/a","as":"","expected":"https://new.example.test/new/a","result":"ok",` +
			`"end":"https://new.example.test/new/a","hops":[{"from":"http://old.example.test/a","to":"https://new.example.test/new/a","status":301}],` +
			`"findings":[],"allowed":[],"line":1,"status":200}`,
		`{"type":"address","old":"http://old.example.test/home","as":"","expected":"https://new.example.test/new/home","result":"faulty",` +
			`"end":"https://new.example.test/?s=***","hops":[{"from":"http://old.example.test/home","to":"https://new.example.test/?s=***","status":302}],` +
			`"findings":[{"kind":"wrong","text":"goes to https://new.example.test/?s=***, expected https://new.example.test/new/home","certain":true},` +
			`{"kind":"temporary","text":"answers 302, expected 301 or 308","certain":true}],"allowed":[],"line":2,"status":200}`,
		`{"type":"address","old":"http://old.example.test/blocked","as":"","expected":"410","result":"unsettled",` +
			`"end":"http://old.example.test/blocked","hops":[],` +
			`"findings":[{"kind":"unanswered","text":"answers 403, so the page was not seen","certain":false}],"allowed":[],"line":3,"status":403}`,
	}

	for index := range want {
		if lines[index] != want[index] {
			t.Errorf("line %d = %s\nwant %s", index+1, lines[index], want[index])
		}
	}

	if !strings.HasPrefix(lines[3], `{"type":"known","address":"http://old.example.test/lost","file":"`) ||
		!strings.HasSuffix(lines[3], ` 2 times","count":2,"certain":true,"allowed":false}`) {
		t.Errorf("line 4 = %s", lines[3])
	}

	expectSummary(t, lines[len(lines)-1])
}

func expectSummary(t *testing.T, line string) {
	t.Helper()

	var last map[string]any
	if err := json.Unmarshal([]byte(line), &last); err != nil {
		t.Fatal(err)
	}

	delete(last, "requests")

	want := map[string]any{
		"type": "summary", "version": "v1.2.3", "result": "faulty", "addresses": 3.0, "looks": 3.0, "ok": 1.0, "not_reached": 0.0,
		"kinds": map[string]any{"wrong": 1.0, "unanswered": 1.0, "lost": 1.0}, "allowed": map[string]any{},
		"text": "1 of 3 addresses is not right, 1 of 3 addresses could not be judged, 1 known address is not in the map",
	}
	if !reflect.DeepEqual(last, want) {
		t.Errorf("summary = %v, want %v", last, want)
	}
}

func TestWritesATable(t *testing.T) {
	t.Parallel()

	got := check(t, troubled, mixed, "--csv", "--known", list(t, lostPage))

	rows, err := csv.NewReader(strings.NewReader(got.output)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}

	want := [][]string{
		{"line", "old", "as", "expected", "result", "kind", "reason", "end", "status", "redirects"},
		{"1", "http://old.example.test/a", "", "https://new.example.test/new/a", "ok", "", "", "https://new.example.test/new/a", "200", "1"},
		{
			"2", "http://old.example.test/home", "", "https://new.example.test/new/home", "faulty", "wrong",
			"goes to https://new.example.test/?s=***, expected https://new.example.test/new/home; answers 302, expected 301 or 308",
			"https://new.example.test/?s=***", "200", "1",
		},
		{
			"3", "http://old.example.test/blocked", "", "410", "unsettled", "unanswered", "answers 403, so the page was not seen",
			"http://old.example.test/blocked", "403", "0",
		},
	}
	if !reflect.DeepEqual(rows[:4], want) || rows[4][5] != "lost" {
		t.Errorf("table = %q, want %q", rows, want)
	}

	if !strings.Contains(got.errors, "note: ") || !strings.HasSuffix(got.errors, "1 known address is not in the map\n") {
		t.Errorf("errors = %q", got.errors)
	}
}

func TestGoesOnAfterAnInterruption(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	stopped := false
	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/b" && !stopped {
			stopped = true

			cancel()
			<-request.Context().Done()

			return
		}

		moved(writer, request)
	}, oldHost, newHost)

	name := filepath.Join(t.TempDir(), "run")
	one := &visit{site: site, table: "/a,/new/a\n/b,/new/b\n", arguments: []string{parallel, "1", resume, name}}
	has(t, one.run(ctx, t), report.Unsettled, "not reached       1\n", "note: kept what was seen in "+name+", the same command goes on from there\n")

	before := len(site.Requests())
	has(t, one.run(t.Context(), t), report.Right, "ok                2\n", "note: 3 answers are of an earlier run, the oldest of 20")

	for _, request := range site.Requests()[before:] {
		if strings.HasSuffix(request.URL, "/a") {
			t.Errorf("%s was asked for again", request.URL)
		}
	}

	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Errorf("the file is still there after a whole run: %v", err)
	}
}

func TestAsksAgainForAPageThatWasBlocked(t *testing.T) {
	t.Parallel()

	var over atomic.Bool

	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/new/a" && !over.Load() {
			fake.Page(writer, "<title>Just a moment...</title>", "x")

			return
		}

		moved(writer, request)
	}, oldHost, newHost)
	one := &visit{site: site, table: tableA + "/blocked,/new/blocked\n", arguments: []string{resume, filepath.Join(t.TempDir(), "run")}}

	has(t, one.run(t.Context(), t), report.Unsettled, "blocked           1\n", "note: kept what was seen in ")
	over.Store(true)
	has(t, one.run(t.Context(), t), report.Right, "of an earlier run")
}

func TestSaysThatAFileWasNotReadToItsEnd(t *testing.T) {
	t.Parallel()

	files := func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/new/a" {
			moved(writer, request)

			return
		}

		writer.Header().Set("Content-Type", "application/pdf")

		if _, err := writer.Write(make([]byte, 100<<10)); err != nil {
			t.Logf("write: %v", err)
		}
	}

	has(t, check(t, files, tableA), report.Right, "note: read only the first 64 kB of 1 file that is no web page\n")
}

func TestKeepsToTheRestThatAnEarlierRunWasAskedFor(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Host == oldHost {
			writer.Header().Set("Retry-After", "3600")
			writer.WriteHeader(http.StatusTooManyRequests)

			return
		}

		moved(writer, request)
	}, oldHost, newHost)
	one := &visit{site: site, table: tableA, arguments: []string{resume, filepath.Join(t.TempDir(), "run")}}

	has(t, one.run(t.Context(), t), report.Unsettled, "asks to wait 1 h 0 min, --max-wait is 5 min 0 s")

	before := len(site.Requests())
	has(t, one.run(t.Context(), t), report.Unsettled, "it asked an earlier run to wait, which is not over for ")

	for _, request := range site.Requests()[before:] {
		if strings.Contains(request.URL, oldHost) {
			t.Errorf("%s was asked for before the hour was over", request.URL)
		}
	}
}

func TestAsksAgainForWhatWasNotSeen(t *testing.T) {
	t.Parallel()

	open := false
	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Host == newHost && !open {
			writer.WriteHeader(http.StatusForbidden)

			return
		}

		moved(writer, request)
	}, oldHost, newHost)
	one := &visit{site: site, table: tableA, arguments: []string{resume, filepath.Join(t.TempDir(), "run")}}

	has(t, one.run(t.Context(), t), report.Unsettled, "unanswered        1\n")

	open = true

	has(t, one.run(t.Context(), t), report.Right, "note: 1 answer is of an earlier run")
}

func TestRefusesAnotherFileForAnswers(t *testing.T) {
	t.Parallel()

	name := list(t, "/a,/b\n")

	got := (&visit{table: tableA, arguments: []string{resume, name}}).run(t.Context(), t)
	if got.err == nil || !strings.Contains(got.err.Error(), "is no file of an interrupted run") {
		t.Errorf("error = %v", got.err)
	}
}
