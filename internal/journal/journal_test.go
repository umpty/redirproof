package journal_test

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/journal"
	"github.com/umpty/redirproof/internal/look"
	"github.com/umpty/redirproof/internal/page"
)

const (
	version  = "v1.0.0"
	settings = "abc"
	broken   = "cannot be read"
	strange  = "is no file of an interrupted run"
)

func parse(t *testing.T, text string) *address.Address {
	t.Helper()

	parsed, err := address.Parse(text)
	if err != nil {
		t.Fatal(err)
	}

	return &parsed
}

func open(t *testing.T, name string, now time.Time) (book *journal.Journal, facts map[string]*look.Fact, err error) {
	t.Helper()

	facts = map[string]*look.Fact{}

	book, err = journal.Open(name, version, settings, now, &journal.Reader{
		Recall: func(key string, _ time.Time, fact *look.Fact) { facts[key] = fact },
		Rest: func(host, machine string, until time.Time) {
			facts["rest "+host+" "+machine] = &look.Fact{Broken: until.Format(time.RFC3339)}
		},
	})

	return book, facts, err //nolint:wrapcheck // the tests look at it
}

func mustOpen(t *testing.T, name string, now time.Time) (book *journal.Journal, facts map[string]*look.Fact) {
	t.Helper()

	book, facts, err := open(t, name, now)
	if err != nil {
		t.Fatal(err)
	}

	return book, facts
}

func shut(t *testing.T, book *journal.Journal) {
	t.Helper()

	if err := book.Close(); err != nil {
		t.Fatal(err)
	}
}

// written makes a file with two answers.
func written(t *testing.T) (name string, facts map[string]*look.Fact) {
	t.Helper()

	name = filepath.Join(t.TempDir(), "run")
	facts = map[string]*look.Fact{
		"a": {Status: 301, Next: parse(t, "https://example.com/%7e?x=%2f&&#y"), Varies: []string{"cookie"}},
		"b": {Status: 200, Page: &page.Page{
			Title: "\u202eA\n", Headline: "B", NoIndex: "C", Error: "D", Block: "E", Refresh: parse(t, "https://example.com/r"),
			Canonical: []address.Address{*parse(t, "https://example.com/c#d")}, Text: page.Sum{1, 2}, Shape: page.Sum{3},
			Empty: true, Unlike: true, Cut: true, HTML: true,
		}},
		"c": {Status: 302, Broken: "F"},
	}

	book, _ := mustOpen(t, name, time.Now())
	for key, fact := range facts {
		book.Keep(key, fact)
	}

	shut(t, book)

	return name, facts
}

func TestGivesBackEveryAnswer(t *testing.T) {
	t.Parallel()

	name, want := written(t)

	book, got := mustOpen(t, name, time.Now())
	defer shut(t, book)

	if !reflect.DeepEqual(got, want) {
		t.Errorf("facts = %+v, want %+v", got, want)
	}

	if about, err := os.Stat(name); err != nil || runtime.GOOS != "windows" && about.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", about.Mode(), err)
	}
}

func TestClosesAFileThatOthersCanRead(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such modes")
	}

	name := filepath.Join(t.TempDir(), "run")
	if err := os.WriteFile(name, nil, 0o644); err != nil { //nolint:gosec // that is the point
		t.Fatal(err)
	}

	book, _ := mustOpen(t, name, time.Now())
	shut(t, book)

	if about, err := os.Stat(name); err != nil || about.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", about.Mode(), err)
	}
}

func TestForgetsOldAnswers(t *testing.T) {
	t.Parallel()

	name, _ := written(t)

	for _, now := range []time.Time{time.Now().Add(25 * time.Hour), time.Now().Add(-time.Hour)} {
		book, facts := mustOpen(t, name, now)
		shut(t, book)

		if len(facts) != 0 {
			t.Errorf("%d answers at %v, want none", len(facts), now)
		}
	}
}

func TestGoesOnAfterItWasKilledHalfway(t *testing.T) {
	t.Parallel()

	name, want := written(t)

	file, err := os.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // it is in a directory of the test
	if err != nil {
		t.Fatal(err)
	}

	if _, err := file.WriteString(`{"moment":"2030-` + strings.Repeat("x", 5000)); err != nil {
		t.Fatal(err)
	}

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	book, facts := mustOpen(t, name, time.Now())

	if left, err := os.ReadFile(name); err != nil || !strings.HasSuffix(string(left), "}\n") { //nolint:gosec // it is in a directory of the test
		t.Errorf("the cut line is still in the file, %v", err)
	}

	book.Keep("d", &look.Fact{Status: 404})
	shut(t, book)

	if len(facts) != len(want) {
		t.Errorf("%d answers, want %d", len(facts), len(want))
	}

	book, facts = mustOpen(t, name, time.Now())
	shut(t, book)

	if facts["d"] == nil || facts["d"].Status != 404 {
		t.Errorf("the answer after the cut line is %+v", facts["d"])
	}
}

func TestRemembersWhoWantsToBeLeftAlone(t *testing.T) {
	t.Parallel()

	name := filepath.Join(t.TempDir(), "run")
	until := time.Now().Add(48 * time.Hour).UTC()

	book, _ := mustOpen(t, name, time.Now())
	book.Rest("www.example.com", "192.0.2.7", until)
	shut(t, book)

	book, facts := mustOpen(t, name, time.Now())
	shut(t, book)

	if got := facts["rest www.example.com 192.0.2.7"]; got == nil || got.Broken != until.Format(time.RFC3339) {
		t.Errorf("rest = %+v, want %v", got, until)
	}
}

func TestLeavesOtherFilesAlone(t *testing.T) {
	t.Parallel()

	for content, want := range map[string]string{
		"old,new\n/a,/b\n": strange, "x": strange, "{}\n": strange,
		`{"redirproof":"v0.9.0","settings":"abc"}` + "\n":                                                                              "belongs to a run with another version",
		`{"redirproof":"v1.0.0","settings":"other"}` + "\n":                                                                            "belongs to a run with another version",
		`{"redirproof":"v1.0.0","settings":"abc"}` + "\nnonsense\n":                                                                    broken,
		`{"redirproof":"v1.0.0","settings":"abc"}` + "\n{}\n":                                                                          broken,
		`{"redirproof":"v1.0.0","settings":"abc"}` + "\n" + `{"moment":"2030-01-01T00:00:00Z","key":"a","fact":{"status":200}}` + "\n": broken,
		`{"redirproof":"v1.0.0","settings":"abc"}` + "\n" + `{"moment":"2030-01-01T00:00:00Z","key":"a","fact":{"status":301}}` + "\n": broken,
	} {
		name := filepath.Join(t.TempDir(), "run")
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		if _, _, err := open(t, name, time.Now()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Open(%q) = %v, want %q", content, err, want)
		}

		//nolint:gosec // it is in a directory of the test
		if left, err := os.ReadFile(name); err != nil || string(left) != content {
			t.Errorf("%q became %q, %v", content, left, err)
		}
	}
}

func TestIsForOneRunAtATime(t *testing.T) {
	t.Parallel()

	name, _ := written(t)
	book, _ := mustOpen(t, name, time.Now())

	if _, _, err := open(t, name, time.Now()); err == nil || !strings.Contains(err.Error(), "is in use by another run") {
		t.Errorf("a second run: %v", err)
	}

	shut(t, book)

	book, _ = mustOpen(t, name, time.Now())
	shut(t, book)
}

func TestRemovesTheFileAtTheEnd(t *testing.T) {
	t.Parallel()

	name, _ := written(t)

	book, _ := mustOpen(t, name, time.Now())
	if err := book.Remove(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Errorf("the file is still there: %v", err)
	}

	if _, _, err := open(t, filepath.Join(name, "x", "y"), time.Now()); err == nil {
		t.Error("a file in a directory that is not there was opened")
	}
}
