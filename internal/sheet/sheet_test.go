package sheet_test

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/sheet"
)

const (
	plainMap = "https://old.example/a,https://new.example/b\n"
	first    = "1 https://old.example/a https://new.example/b"
	second   = "2 https://old.example/a https://new.example/b"
	pattern  = "line 2: a rule for many addresses"
	noTable  = "neither two addresses"
)

func site(t *testing.T, text string) *address.Address {
	t.Helper()

	parsed, err := address.Parse(text)
	if err != nil {
		t.Fatal(err)
	}

	return &parsed
}

// lines writes a map as text: line, old address, what is wanted.
func lines(table *sheet.Sheet) []string {
	texts := make([]string, 0, len(table.Rows))

	for index := range table.Rows {
		row := &table.Rows[index]
		want := strconv.Itoa(row.Want.Gone)

		if row.Want.Gone == 0 {
			want = row.Want.New.Written()
			if row.Want.New.Fragment() != "" {
				want += "#" + row.Want.New.Fragment()
			}
		}

		texts = append(texts, fmt.Sprintf("%d %s %s", row.Line, row.Old.Written(), want))
	}

	return texts
}

func TestReadsTables(t *testing.T) {
	t.Parallel()

	sites := sheet.Sites{Old: site(t, "https://old.example"), New: site(t, "https://new.example")}

	for _, test := range []struct {
		name, content string
		want          []string
	}{
		{"two columns", plainMap, []string{first}},
		{"no line break at the end", strings.TrimSpace(plainMap), []string{first}},
		{"paths", "/a,/b\n/c,410\n/d, 404 \n", []string{
			first, "2 https://old.example/c 410", "3 https://old.example/d 404",
		}},
		{"names in another order", "status;New URL;clicks;old_url\n301;/b;12;/a\n", []string{second}},
		{"tabs", "from\tto\n/a\t/b\n", []string{second}},
		{"semicolons with a comma in an address", "/a;/b,c\n", []string{"1 https://old.example/a https://new.example/b,c"}},
		{"quoted comma", "\"/a,b\",/c\n", []string{"1 https://old.example/a,b https://new.example/c"}},
		{"Excel", "sep=;\r\nold;new\r\n/a;/b\r\n;;\r\n\r\n/c;/d\r\n", []string{
			"3 https://old.example/a https://new.example/b", "6 https://old.example/c https://new.example/d",
		}},
		{"a mark in front", "\xef\xbb\xbfold,new\n/a,/b\n", []string{second}},
		{"UTF-16", "\xff\xfe/\x00a\x00\t\x00/\x00\xe9\x00\n\x00", []string{"1 https://old.example/a https://new.example/%C3%A9"}},
		{"numbers with a sign", "id,old,new\n#1,/a,/b\n# not yet\n#2,,\n3,/c,/d\n", []string{second, "5 https://old.example/c https://new.example/d"}},
		{"a sign above the numbers", "#,old,new\n#1,/a,/b\n", []string{second}},
		{"two ways to write one address", "/%C3%A9,/b\n/%c3%a9,/b\n", []string{
			"1 https://old.example/%C3%A9 https://new.example/b", "2 https://old.example/%c3%a9 https://new.example/b",
		}},
		{"signs that are no pattern", "/film_(1999)+x,/a%2A$b\n", []string{"1 https://old.example/film_(1999)+x https://new.example/a%2A$b"}},
		{"signs of a rule in a word", "/s?q=Dr.+Meier,/tag/St.+Gallen\n/asp(.net)-course,/save-$100-today\n/wiki/C*-algebra,/ke$\n/save-$5-off,/a\n/below/$5,/for/$5\n", []string{
			"1 https://old.example/s?q=Dr.+Meier https://new.example/tag/St.+Gallen",
			"2 https://old.example/asp(.net)-course https://new.example/save-$100-today",
			"3 https://old.example/wiki/C*-algebra https://new.example/ke$",
			"4 https://old.example/save-$5-off https://new.example/a",
			"5 https://old.example/below/$5 https://new.example/for/$5",
		}},
		{"line ends of an old Mac", "/a,/b\r/c,/d\r", []string{"1 https://old.example/a https://new.example/b", "2 https://old.example/c https://new.example/d"}},
		{"fragment", "/a,/b#c\n", []string{"1 https://old.example/a https://new.example/b#c"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			table, err := sheet.Read(strings.NewReader(test.content), sites)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}

			if got := lines(table); !reflect.DeepEqual(got, test.want) {
				t.Errorf("rows = %q, want %q", got, test.want)
			}
		})
	}
}

func TestSaysWhatItLeftOut(t *testing.T) {
	t.Parallel()

	table, err := sheet.Read(strings.NewReader(
		"# moved in May\nold,owner,new\nhttps://old.example/a,x,https://new.example/\xe9\nHTTPS://OLD.example/a,y,https://new.example/%E9\n",
	),
		sheet.Sites{})
	if err == nil {
		t.Fatalf("a letter in Windows-1252 and another byte in the address are not the same: %q", lines(table))
	}

	table, err = sheet.Read(strings.NewReader(
		"# moved in May\nold,owner,new\nhttps://old.example/a,x,https://new.example/\xe9\nHTTPS://OLD.example/a,y,https://new.example/%C3%A9\n",
	),
		sheet.Sites{})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	if len(table.Rows) != 1 || !table.Guessed || table.Repeated != 1 || table.Comments != 1 || !reflect.DeepEqual(table.Ignored, []string{"owner"}) {
		t.Errorf("sheet = %+v", table)
	}
}

func TestRefusesAMapWithFaults(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ name, content, want string }{
		{"empty", "", noTable},
		{"only names", "old,new\n", "holds no addresses"},
		{"no names", "/a,/b,301\n", noTable},
		{"other names", "a,b\n/a,/b\n", noTable},
		{"a name twice", "old,new,target\n/a,/b,/c\n", "names a column twice"},
		{"no site", "/a,/b\n", "line 1: the old address has no site in front of it: give one with --old"},
		{"no new address", plainMap + "https://old.example/c,\n", "line 2: no new address"},
		{"no old address", plainMap + ",https://old.example/c\n", "line 2: no old address"},
		{"too many columns", plainMap + "https://old.example/c,https://new.example/c,d\n", "line 2: another number of columns"},
		{"too few columns", plainMap + "https://old.example/c\n", "line 2: another number of columns"},
		{"no address", plainMap + "old.example/c,https://new.example/c\n", "line 2: the old address does not start with http"},
		{"other status", plainMap + "https://old.example/c,301\n", "line 2: the new address does not start with http"},
		{"fragment", plainMap + "https://old.example/c#d,https://new.example/c\n", "line 2: a server never sees"},
		{"conflict", plainMap + "https://OLD.example/%61,https://new.example/c\n", "line 2: the same old address as in line 1"},
		{"conflict with gone", plainMap + "https://old.example/a,410\n", "line 2: the same old address as in line 1"},
		{"a number with a sign and no scheme", "id,old,new\n#2,old.example/b,https://new.example/b\n", "line 2: the old address does not start"},
		{"a number with a sign and no address", "id,old,new\n#2,,https://new.example/b\n", "line 2: no old address"},
		{"a star", plainMap + "https://old.example/blog/*,https://new.example/blog\n", "with a * in the place of a name"},
		{"a star in the new address", plainMap + "https://old.example/c,https://new.example/*\n", pattern},
		{"a group", plainMap + "https://old.example/blog/(.*),https://new.example/blog/$1\n", pattern},
		{"a splat", plainMap + "https://old.example/c,https://new.example/news/:splat\n", pattern},
		{"a name in braces", plainMap + "https://old.example/c/{id},https://new.example/c\n", pattern},
		{"an expression", plainMap + "https://old.example/c/[^/]+$,https://new.example/c\n", "with a regular expression in it"},
		{"any letters", plainMap + "https://old.example/c/.*,https://new.example/c\n", "with a regular expression in it"},
		{"a file of any name", plainMap + "https://old.example/*.pdf,https://new.example/c\n", "with a * in the place of a name"},
		{"a value", plainMap + "https://old.example/c/:slug,https://new.example/c\n", "with a name such as :slug"},
		{"a copy", plainMap + "https://old.example/c,https://new.example/news/$1\n", "takes a part of the old one"},
		{"broken quote", plainMap + "\"https://old.example/c,https://new.example/c\n", "line 2: "},
		{"password", plainMap + "https://me:hunter2@old.example/c,https://new.example/c\n", "line 2: the old address holds a user name"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			table, err := sheet.Read(strings.NewReader(test.content), sheet.Sites{})
			if err == nil {
				t.Fatalf("Read = %q, want an error", lines(table))
			}

			if !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "hunter2") {
				t.Errorf("error = %q, want %q", err, test.want)
			}
		})
	}
}

func TestNamesAllFaultsAtOnce(t *testing.T) {
	t.Parallel()

	_, err := sheet.Read(strings.NewReader("old,new\n"+strings.Repeat("x,y\n", 25)), sheet.Sites{})
	if !errors.Is(err, sheet.ErrFaults) || !strings.Contains(err.Error(), "25 lines") ||
		!strings.Contains(err.Error(), "line 21:") || !strings.Contains(err.Error(), "and 5 more") {
		t.Errorf("error = %v", err)
	}
}

type endless struct{}

func (endless) Read(into []byte) (int, error) { return len(into), nil }

func TestRefusesAFileThatNeverEnds(t *testing.T) {
	t.Parallel()

	if _, err := sheet.Read(endless{}, sheet.Sites{}); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("error = %v", err)
	}
}

func FuzzRead(f *testing.F) {
	for _, seed := range []string{plainMap, "old;new\n/a;410\n", "sep=\t\n", "\"\n", "\xff\xfe/\x00", "#\n/a\t/b\n"} {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, content []byte) {
		both := site(t, "https://example.com")

		table, err := sheet.Read(strings.NewReader(string(content)), sheet.Sites{Old: both, New: both})
		if err != nil {
			return
		}

		for index := range table.Rows {
			row := &table.Rows[index]
			if row.Old.Host() == "" || row.Want.Gone == 0 && row.Want.New.Host() == "" ||
				row.Want.Gone != 0 && row.Want.Gone != http.StatusGone && row.Want.Gone != http.StatusNotFound {
				t.Errorf("row = %+v", row)
			}
		}
	})
}
