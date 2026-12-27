package app_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/umpty/redirproof/internal/fake"
	"github.com/umpty/redirproof/internal/report"
)

func list(t *testing.T, content string) string {
	t.Helper()

	name := filepath.Join(t.TempDir(), "known.txt")
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return name
}

func TestFindsWhatTheMapForgets(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, moved, oldHost, newHost)
	name := list(t, "/a\n/forgotten\n/forgotten\n/a/\n/logo.png\n")

	got := (&visit{site: site, table: tableA, arguments: []string{"--known", name, "--ignore", "*.png"}}).run(t.Context(), t)
	has(t, got, report.Faulty, "ok                1\nlost              1\n  http://old.example.test/forgotten is in "+name+" 2 times\n",
		"spelling          1\n  http://old.example.test/a/ is in "+name+", and the map has it with another slash: --also slash looks at that\n",
		"1 known address is not in the map, 1 line or spelling of known addresses not settled\n", "1 known address was left out by --ignore\n")

	for _, request := range site.Requests() {
		if request.URL == "http://"+oldHost+"/forgotten" {
			t.Error("an address that is only known was asked for")
		}
	}
}

func TestSettlesOtherSpellings(t *testing.T) {
	t.Parallel()

	slashed := []string{"--known", list(t, "/a\n/a/\n")}

	has(t, check(t, moved, tableA, slashed...), report.Unsettled, "spelling          1\n")
	has(t, check(t, moved, tableA, append(slashed, "--allow", "spelling")...), report.Right, "  allowed spelling: 1\n", "apart from what --allow")
	has(t, check(t, moved, tableA+"/a/,/new/a/\n", append(slashed, "--allow", "same-page", "--quiet")...), report.Right)
	has(t, check(t, moved, tableA, append(slashed, "--also", "slash")...), report.Faulty, "[slash] goes to https://new.example.test/new/a/")
}

func TestIsNotSureWithALineThatCannotBeRead(t *testing.T) {
	t.Parallel()

	name := list(t, "/a\nnonsense\n")
	has(t, check(t, moved, tableA, "--known", name), report.Unsettled, "unread            1\n  1 line could not be read\n",
		"1 line could not be read, the first is line 2", "1 line or spelling of known addresses not settled\n")
	has(t, check(t, moved, tableA, "--known", name, "--allow", "unread"), report.Right)
}
