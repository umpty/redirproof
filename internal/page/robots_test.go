package page_test

import (
	"strings"
	"testing"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/page"
)

func TestObeysRobotsTxt(t *testing.T) {
	t.Parallel()

	const everything = "User-agent: *\nDisallow: /\n"

	for _, test := range []struct {
		name, file string
		closed     string
		open       string
	}{
		{"empty", "", "", "/ /a"},
		{"a page", "<!doctype html><title>Shop</title>", "", "/a"},
		{"everything", everything, "/ /a /a?b", "/robots.txt"},
		{"nothing", "User-agent: *\nDisallow:\n", "", "/ /a"},
		{"another robot", "User-agent: other\nDisallow: /\n", "", "/a"},
		{"own group wins", everything + "\nUser-Agent: GoogleBot\nDisallow: /b\n", "/b /b/c /bc", "/a"},
		{"a robot with its version", everything + "User-agent: Googlebot/2.1\nDisallow: /b", "/b", "/a"},
		{"own group is empty", everything + "User-agent: googlebot\n", "", "/a"},
		{"two names", "User-agent: other\nUser-agent: googlebot\nDisallow: /a\nUser-agent: third\nDisallow: /b", "/a", "/b"},
		{"longest rule", "User-agent: *\nDisallow: /a\nAllow: /a/b\n", "/a /a/c", "/a/b /a/b/c"},
		{"equal rules", "User-agent: *\nDisallow: /a\nAllow: /a\nDisallow: /a", "", "/a"},
		{"stars", "User-agent: *\nDisallow: /*.pdf$\nDisallow: /x*y*z", "/a.pdf /b/c.pdf /xyz /x1y2z3", "/a.pdf?b /a.pdfs /xzy"},
		{"star at the end", "User-agent: *\nDisallow: *a*b$", "/ab /a/b/ab", "/abc"},
		{"query", "User-agent: *\nDisallow: /*?id=", "/a?id=1", "/a /a?x"},
		{"escapes and case", "User-agent: *\nDisallow: /%7eme\nDisallow: /Up", "/~me /Up", "/up"},
		{"comments and a mark", "\ufeffuser-agent : * # all\r\n disallow : /a # not this\r\n", "/a", "/b"},
		{"beyond the limit", strings.Repeat("#\n", 300<<10) + everything, "", "/a"},
	} {
		rules := page.ReadRobots([]byte(test.file), "googlebot")

		for path := range strings.FieldsSeq(test.closed + " | " + test.open) {
			if path == "|" {
				continue
			}

			at, err := address.Parse("https://www.example.com" + path)
			if err != nil {
				t.Fatal(err)
			}

			want := !strings.Contains(" "+test.closed+" ", " "+path+" ")
			if got := rules.Allows(&at); got != want {
				t.Errorf("%s: %s is allowed = %t, want %t", test.name, path, got, want)
			}
		}
	}
}
