package page_test

import (
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/fake"
	"github.com/umpty/redirproof/internal/page"
)

const (
	place    = "https://www.example.com/shop/a"
	besideIt = "https://www.example.com/shop/b"
	letterB  = "https://www.example.com/b"
	missing  = "error"
	blocked  = "block"
)

func read(t *testing.T, body string, header ...string) *page.Page {
	t.Helper()

	at, err := address.Parse(place)
	if err != nil {
		t.Fatal(err)
	}

	source := &page.Source{At: &at, Body: []byte(body), HTML: true, Header: http.Header{"Content-Type": {"text/html"}}}
	for pair := range slices.Chunk(header, 2) {
		source.Header.Add(pair[0], pair[1])
	}

	return page.Read(source)
}

// head puts tags in the head of a page that is fine otherwise.
func head(tags string) string { return "<!doctype html><head>" + tags + "</head><h1>Red shoe</h1>" }

func TestFindsNoIndex(t *testing.T) {
	t.Parallel()

	for body, want := range map[string]bool{
		`<meta name="robots" content="noindex">`:                    true,
		`<META NAME=Robots CONTENT="Follow, NoIndex">`:              true,
		`<meta name="googlebot" content="none">`:                    true,
		`<meta content="noindex nofollow" name=" robots ">`:         true,
		`<meta name="robots" content="index, follow">`:              false,
		`<meta name="robots" content="nofollow, noimageindex">`:     false,
		`<!-- <meta name="robots" content="noindex"> -->`:           false,
		`<script>'<meta name="robots" content="noindex">'</script>`: false,
		`<meta name="description" content="noindex">`:               false,
	} {
		if got := read(t, head(body)).NoIndex != ""; got != want {
			t.Errorf("noindex in %s = %t, want %t", body, got, want)
		}
	}

	if read(t, head("")+`<p><meta name="robots" content="noindex">`).NoIndex == "" {
		t.Error("search engines obey noindex in the body too")
	}

	for value, want := range map[string]bool{
		"noindex": true, "NOINDEX, nofollow": true, "none": true, "googlebot: nofollow, noindex": true, "max-snippet: 5, noindex": true,
		"otherbot: noindex": false, "nofollow": false, "otherbot: nofollow, googlebot: noindex": true, "unavailable_after: 25 Jun 2010": false,
	} {
		if got := read(t, head(""), "X-Robots-Tag", value).NoIndex != ""; got != want {
			t.Errorf("X-Robots-Tag: %s = %t, want %t", value, got, want)
		}
	}
}

func canonical(one *page.Page) string {
	all := make([]string, 0, len(one.Canonical))
	for index := range one.Canonical {
		all = append(all, one.Canonical[index].Written())
	}

	return strings.Join(all, " ")
}

func TestFindsAnotherCanonicalAddress(t *testing.T) {
	t.Parallel()

	for tags, want := range map[string]string{
		`<link rel="canonical" href="https://www.example.com/shop/a">`: "",
		`<link rel="canonical" href="/shop/%61#x">`:                    "",
		`<link rel="canonical" href="">`:                               "",
		`<link rel="stylesheet" href="/b">`:                            "",
		`<link rel="canonical" href="/shop/b">`:                        besideIt,
		`<LINK HREF="b" REL="nofollow Canonical">`:                     besideIt,
		`<link rel="canonical" href="http://www.example.com/shop/a">`:  "http://www.example.com/shop/a",
		`<link rel="canonical" href="/shop/a/">`:                       "https://www.example.com/shop/a/",
		`<base href="/other/"><link rel="canonical" href="a">`:         "https://www.example.com/other/a",
		`<link rel=canonical href=/b><link rel=canonical href=/c>`:     "https://www.example.com/b https://www.example.com/c",
	} {
		if got := canonical(read(t, head(tags))); got != want {
			t.Errorf("canonical of %s = %q, want %q", tags, got, want)
		}
	}

	if got := canonical(read(t, head("")+`<p><link rel="canonical" href="/b">`)); got != "" {
		t.Errorf("canonical in the body = %q, search engines pass over that", got)
	}

	if got := canonical(read(t, head(""), "Link", `</style.css>; rel=preload, </b>; rel="canonical"`)); got != letterB {
		t.Errorf("canonical in the header = %q", got)
	}
}

func TestSplitsLinksOutsideAnAddress(t *testing.T) {
	t.Parallel()

	const link = `</1,99,other;x.html>; rel="canonical"; title="a, b", </next>; rel=next`
	if got := canonical(read(t, head(""), "Link", link)); got != "https://www.example.com/1,99,other;x.html" {
		t.Errorf("canonical = %q", got)
	}
}

func TestSaysWhatNobodyCanRead(t *testing.T) {
	t.Parallel()

	for _, tags := range []string{
		`<link rel=canonical href="https:///b">`, `<link rel=canonical href="https://me:x@www.example.com/shop/a">`,
		`<meta http-equiv=refresh content="0;url=javascript:go()">`,
	} {
		if read(t, head(tags)).Unclear == "" {
			t.Errorf("%s passed for nothing", tags)
		}
	}
}

func TestFindsARefreshToElsewhere(t *testing.T) {
	t.Parallel()

	for content, want := range map[string]string{
		"0; url=/b": letterB, "0;URL='/b'": letterB, "5, url = b": besideIt,
		"0;/b": letterB, "0 url=/b": letterB, "0,/b": letterB, "0 ; url='/b' x": letterB, "0;url=/1,20": "https://www.example.com/1,20",
		"60;url=/shop/a?": "https://www.example.com/shop/a?", "x;url=/b": "", "0x;url=/b": "", "url=/b": "", "30": "", "0; url=": "", "60; url=/shop/a": "", "60; url=https://www.example.com:443/shop/a#x": "",
	} {
		for _, got := range []*page.Page{read(t, head(`<meta http-equiv="Refresh" content="`+content+`">`)), read(t, head(""), "Refresh", content)} {
			found := ""
			if got.Refresh != nil {
				found = got.Refresh.Written()
			}

			if found != want {
				t.Errorf("refresh %q = %q, want %q", content, found, want)
			}
		}
	}
}

func TestKnowsErrorPagesAndRobotChecks(t *testing.T) {
	t.Parallel()

	for title, want := range map[string]string{
		"404": missing, "Erreur 404": missing, "Error 404": missing, "404 - Shop": missing, "Page not found | Shop": missing, "Seite nicht gefunden": missing,
		"Pagina niet gevonden": missing, "Page introuvable": missing, "P\u00e1gina no encontrada": missing, "This product is no longer available": missing,
		"Just a moment...": blocked, "Attention Required! | Cloudflare": blocked, "Access Denied": blocked, "Site under maintenance": blocked, "Shop - Access Denied": blocked, "Shop | Under maintenance": blocked, "Shop \u00bb Service Unavailable": blocked,
		"Peugeot 404 Coup\u00e9": "", "Lost and found": "", "Room 410": "", "Captain Hook": "", "Rate limits | API docs": "", "Add a CAPTCHA to a form": "", "Access denied errors explained": "", "Maintenance | Bikes": "", "Shop - Captchas compared": "", "": "",
	} {
		for _, got := range []*page.Page{read(t, head("<title>"+title+"</title>")), read(t, "<h1><b>"+title+"</b></h1><p>x")} {
			found := ""

			switch {
			case got.Error != "":
				found = missing
			case got.Block != "":
				found = blocked
			}

			if found != want {
				t.Errorf("%q is %q, want %q", title, found, want)
			}
		}
	}

	if read(t, head("<svg><title>404</title></svg>")).Error != "" {
		t.Error("the title of a picture is not that of the page")
	}

	if read(t, head(""), "Cf-Mitigated", "challenge").Block == "" {
		t.Error("the header of a robot check was missed")
	}
}

func TestLetsPageFourHundredAndFourBe(t *testing.T) {
	t.Parallel()

	at, err := address.Parse("https://www.example.com/news/page/404")
	if err != nil {
		t.Fatal(err)
	}

	source := &page.Source{At: &at, Body: []byte("<title>News, page 404</title>"), HTML: true, Header: http.Header{}}
	if got := page.Read(source).Error; got != "" {
		t.Errorf("error = %q, and that number is in the address", got)
	}
}

func TestKnowsWhenThereIsNothingToSee(t *testing.T) {
	t.Parallel()

	for body, want := range map[string]bool{
		"": true, "<title>Shop</title><div id=root></div><script>go()</script>": true, "<noscript>Turn on JavaScript</noscript>": true,
		"<style>a{}</style><!-- hello -->": true, "hello": false, "<img src=a.png>": false, "<svg></svg>": false, "<iframe src=/b></iframe>": false,
	} {
		if got := read(t, body).Empty; got != want {
			t.Errorf("empty of %q = %t, want %t", body, got, want)
		}
	}
}

func TestComparesTextAndShape(t *testing.T) {
	t.Parallel()

	one := read(t, head("<title>Shop</title>")+"<p>You asked for /shop/a at 10:01")
	two := read(t, head("<title>Shop</title>")+"<p>You asked for /shop at 10:02 <script>x</script>")

	if one.Text == two.Text || one.Shape != two.Shape {
		t.Error("numbers and words of the address belong to the text, and not to the shape")
	}

	if one.Shape == read(t, head("<title>Shop</title>")+"<p>You found it").Shape {
		t.Error("another text has the same shape")
	}
}

func TestReadsOldEncodings(t *testing.T) {
	t.Parallel()

	if got := read(t, "<title>Sch\xf6n</title>", "Content-Type", "").Title; got != "Sch\u00f6n" {
		t.Errorf("title = %q", got)
	}
}

func TestSaysWhenAFileIsAPage(t *testing.T) {
	t.Parallel()

	at, err := address.Parse("https://www.example.com/a.PDF")
	if err != nil {
		t.Fatal(err)
	}

	for kind, want := range map[string]bool{"text/html": true, "application/pdf": false, "": false} {
		source := &page.Source{At: &at, HTML: kind != "application/pdf", Header: http.Header{"Content-Type": {kind}}, Body: []byte("x")}
		if got := page.Read(source).Unlike; got != want {
			t.Errorf("unlike with %q = %t, want %t", kind, got, want)
		}
	}
}

func FuzzRead(f *testing.F) {
	for _, seed := range []string{head(""), "<title>404", "<base href=//x><link rel=canonical href=y>", "<meta http-equiv=refresh content=0;url=%>"} {
		f.Add(seed, "noindex")
	}

	f.Fuzz(func(t *testing.T, body, header string) {
		if got := read(t, body, "X-Robots-Tag", header, "Link", header, "Refresh", header); len([]rune(got.Title)) > 200 {
			t.Errorf("title of %d letters", len(got.Title))
		}
	})
}

func TestKnowsTheTitlesOfErrorPagesInManyLanguages(t *testing.T) {
	t.Parallel()

	content, err := os.ReadFile("testdata/titles.txt")
	if err != nil {
		t.Fatal(err)
	}

	for line := range strings.Lines(string(content)) {
		sign, title, _ := strings.Cut(strings.TrimSpace(line), " ")

		for place, body := range map[string]string{
			"title": "<title>" + title + "</title>x", "h1": "<title>Shop</title><h1>" + title + "</h1>", "h2": "<title>Shop</title><h1>Shop</h1><h2>" + title + "</h2>",
		} {
			if got := read(t, body).Error != ""; got != (sign == "+") {
				t.Errorf("%q as %s is an error page = %t", title, place, got)
			}
		}
	}
}

func TestLooksForARefreshBesideJavaScript(t *testing.T) {
	t.Parallel()

	got := read(t, head(`<noscript><meta http-equiv="refresh" content="0;url=/b"></noscript>`))
	if got.Refresh == nil || got.Refresh.Written() != letterB || !got.NoScript {
		t.Errorf("page = %+v", got)
	}

	got = read(t, head(`<noscript><meta http-equiv="refresh" content="0;url=/c"></noscript><meta http-equiv="refresh" content="0;url=/shop/a">`))
	if got.Refresh == nil || !got.NoScript {
		t.Errorf("page = %+v, want the refresh for visitors without JavaScript", got)
	}
}

func TestGuessesHowMuchPagesShare(t *testing.T) {
	t.Parallel()

	words := func(from, to int) string {
		var text strings.Builder
		for index := from; index < to; index++ {
			text.WriteString(fake.Words(strconv.Itoa(index)) + " ")
		}

		return text.String()
	}

	one := read(t, words(0, 200))
	for _, test := range []struct {
		from, to    int
		least, most float64
	}{{0, 200, 1, 1}, {20, 220, 0.55, 1}, {200, 400, 0, 0.15}} {
		other := read(t, words(test.from, test.to))
		if share := one.Sketch.Shares(&other.Sketch); share < test.least || share > test.most {
			t.Errorf("words %d to %d share %.2f, want %.2f to %.2f", test.from, test.to, share, test.least, test.most)
		}
	}
}
