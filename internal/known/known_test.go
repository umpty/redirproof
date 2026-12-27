package known_test

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/known"
	"github.com/umpty/redirproof/internal/sheet"
)

const isTable = "is a table"

const (
	empty = "holds no addresses"
	site  = "https://old.example.com"
	line  = `192.0.2.7 - jane [10/Oct/2030:13:55:36 +0000] "%s" %s 2326 "https://a.example/?token=s3cret" "Mozilla/5.0 s3cret"` + "\n"
)

func parse(t *testing.T, text string) address.Address {
	t.Helper()

	parsed, err := address.Parse(text)
	if err != nil {
		t.Fatal(err)
	}

	return parsed
}

// finder knows a map with /a, /b/ and /c?id=1, that lead to /new.
func finder(t *testing.T, open bool, ignore ...string) *known.Finder {
	t.Helper()

	rows := make([]sheet.Row, 0, 3)
	for _, path := range []string{"/a", "/b/", "/c?id=1"} {
		rows = append(rows, sheet.Row{Old: parse(t, site+path), Want: sheet.Want{New: parse(t, site+"/new")}})
	}

	patterns := make([]*regexp.Regexp, 0, len(ignore))
	for _, text := range ignore {
		patterns = append(patterns, known.Pattern(text))
	}

	base := parse(t, site)

	return known.NewFinder(rows, &base, patterns, open)
}

func lost(finder *known.Finder) []string {
	entries := finder.Lost()
	found := make([]string, 0, len(entries))

	for _, entry := range entries {
		found = append(found, strings.TrimSpace(fmt.Sprint(entry.Count, " ", strings.TrimPrefix(entry.Show, site), " ", strings.Join(entry.Differs, "+"))))
	}

	return found
}

func read(t *testing.T, content string) *known.Finder {
	t.Helper()

	found := finder(t, false, "*.css", "/static/*")
	if err := found.Read("file", strings.NewReader(content)); err != nil {
		t.Fatalf("Read(%.80q): %v", content, err)
	}

	return found
}

func expect(t *testing.T, found *known.Finder, notes string, want ...string) {
	t.Helper()

	if got := lost(found); !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("lost = %q, want %q", got, want)
	}

	if got := strings.Join(slices.Concat(found.Notes(), found.Limits()), "; "); got != notes {
		t.Errorf("notes = %q, want %q", got, notes)
	}
}

func TestReadsAList(t *testing.T) {
	t.Parallel()

	found := read(t, "\xef\xbb\xbf"+site+"/a\r\n# old ones\n\n/b/\n/new\n/c?id=1\n/c?id=2\n/d\n/d\nHTTP://old.example.com/a\nhttps://www.old.example.com/b\n/style.css\nnonsense\n/static/x/y")
	expect(t, found, "file: 11 known addresses, left out 1 line with # in front, 1 line could not be read, the first is line 13",
		"2 /d", "1 /c?id=2", "1 http://old.example.com/a scheme", "1 https://www.old.example.com/b www+slash")

	if found.Unread != 1 {
		t.Errorf("unread = %d, want 1", found.Unread)
	}
}

func TestReadsASitemap(t *testing.T) {
	t.Parallel()

	content := `<?xml version="1.0" encoding="ISO-8859-1"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:image="http://www.google.com/schemas/sitemap-image/1.1">
<url><loc> https://old.example.com/a </loc><image:image><image:loc>https://old.example.com/picture.png</image:loc></image:image></url>
<url><loc>https://old.example.com/` + "\xe9" + `</loc></url><url><loc>https://old.example.com/<![CDATA[x?y=1&z=2]]></loc></url>
<url><loc>https://old.example.com/x?y=1&amp;z=3</loc></url><url><loc></loc></url></urlset>`

	want := []string{"1 /%C3%A9", "1 /x?y=1&z=2", "1 /x?y=1&z=3"}
	expect(t, read(t, content), "file: 4 known addresses, 1 line could not be read", want...)

	var packed bytes.Buffer

	writer := gzip.NewWriter(&packed)
	if _, err := writer.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	expect(t, read(t, packed.String()), "file: 4 known addresses, 1 line could not be read", want...)

	if err := finder(t, false).Read("file", bytes.NewReader(packed.Bytes()[:packed.Len()/2])); err == nil {
		t.Error("half a file went well")
	}
}

func TestReadsAnAccessLog(t *testing.T) {
	t.Parallel()

	var log strings.Builder

	for _, one := range [][2]string{
		{"GET /missing HTTP/1.1", "404"},
		{"GET /a HTTP/1.1", "200"},
		{"HEAD /d HTTP/2.0", "200"},
		{"GET /d?token=s3cret HTTP/1.1", "304"},
		{"GET /c?id=1 HTTP/1.1", "200"},
		{"GET /a?utm_source=x HTTP/1.1", "200"},
		{"GET /b HTTP/1.1", "301"},
		{"POST /login HTTP/1.1", "200"},
		{`GET /quote\"d HTTP/1.1`, "200"},
		{`\x16\x03\x01`, "400"},
		{"garbage", "200"},
		{"GET /style.css HTTP/1.1", "200"},
		{"GET /user/jane@example.com HTTP/1.1", "200"},
		{"GET /reset/s3cret8f2k1mzq7x5tw3 HTTP/1.1", "200"},
		{"GET /reset/3f2504e0-4f89-11d3-9a0c-0305e82c3301 HTTP/1.1", "200"},
		{"GET /a-long-title-of-2030-for-a-page HTTP/1.1", "200"},
		{"GET https://old.example.com/e HTTP/1.1", "200"},
	} {
		fmt.Fprintf(&log, line, one[0], one[1])
	}

	log.WriteString("cut off")

	found := read(t, log.String())
	expect(t, found, "file: 12 known addresses, left out 2 requests answered with an error, left out 1 request answered with a redirect, "+
		"left out 1 request with another method than GET, 2 requests with a query counted as the address without it, "+
		"2 lines could not be read, the first is line 11",
		"2 /d", "2 /reset/***", `1 /quote%22d`, "1 /user/***", "1 /a-long-title-of-2030-for-a-page", "1 /e")

	if text := fmt.Sprintf("%+v", found); strings.Contains(text, "jane") || strings.Contains(text, "s3cret") || strings.Contains(text, "192.0.2.7") {
		t.Errorf("something about a person was kept: %s", text)
	}

	shown := finder(t, true)
	if err := shown.Read("file", strings.NewReader(log.String())); err != nil || !strings.Contains(strings.Join(lost(shown), " "), "jane@example.com") {
		t.Errorf("lost = %q, %v, want all of it", lost(shown), err)
	}
}

func TestHidesWhatLooksLikeASecret(t *testing.T) {
	t.Parallel()

	for path, want := range map[string]string{
		"/reset/Ab3-xYz_91kLmNoPqRsTuVwXyZ": "/reset/***", "/s/a1b2c3d4e5f60718": "/s/***", "/u/key_of_51HxAbCdEfGhIj": "/u/***",
		"/in/Qwerty12Uiop34As.Zxcvbn56Mlkj78": "/in/***", "/cart.php;jsessionid=1A2B": "/cart.php;***",
		"/in/QWxhZGRpbjpvcGVuU2VzYW1lQWxs": "/in/***", "/me%40example.com/x": "/***/x",
		"/2030/12/a-long-title-about-iphone15-and-more.html": "/2030/12/a-long-title-about-iphone15-and-more.html",
		"/Products/ABC-1234/WinterJackets":                   "/Products/ABC-1234/WinterJackets",
	} {
		found := finder(t, false)
		if err := found.Read("file", strings.NewReader(fmt.Sprintf(line, "GET "+path+" HTTP/1.1", "200"))); err != nil {
			t.Fatal(err)
		}

		if got := lost(found); len(got) != 1 || got[0] != "1 "+want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
}

func TestDoubtsAQueryThatMayBeAPage(t *testing.T) {
	t.Parallel()

	content := fmt.Sprintf(line, "GET /a?p=s3cret HTTP/1.1", "200") + fmt.Sprintf(line, "GET /a?p=12 HTTP/1.1", "200") +
		fmt.Sprintf(line, "GET /a?utm_source=s3cret&gclid=1 HTTP/1.1", "200") + fmt.Sprintf(line, "GET /x?p=1 HTTP/1.1", "200")
	expect(t, read(t, content), "file: 4 known addresses, 2 requests with a query counted as the address without it", "2 /a?p=*** query", "1 /x")
}

func TestRefusesFilesWithoutAddresses(t *testing.T) {
	t.Parallel()

	for content, want := range map[string]string{
		"": empty, "\n\n": empty, "nonsense\n": empty,
		"<sitemapindex><sitemap><loc>https://old.example.com/s.xml</loc></sitemap></sitemapindex>": "index of sitemaps",
		"<html><body>": "is XML, and no sitemap", "<urlset><url>": "read the sitemap", "<urlset></urlset>": empty,
		`{"request":{"uri":"/a"}}`: "holds JSON", "#Software: IIS\n#Fields: date cs-uri\n2030-01-01 /a\n": "a line of field names",
		"Top pages,Clicks\nhttps://old.example.com/a,12\n": isTable, "https://old.example.com/a\t12\n": isTable,
		"https://old.example.com/a,12\nhttps://old.example.com/b,7\n": isTable, "/a;Home\n/b;Contact\n": isTable, "/a 12\n/b 7\n": isTable,
		"\"/a\",\"Home\"\n/b?x=1,2,14\n": isTable, "/a,/b\r/c,/d\r": isTable,
		"http 2030-01-01T10:00:00.123456Z app/shop/50dc6c 192.0.2.1:2817 10.0.0.1:80 0.0 0.0 0.0 200 200 34 366 \"GET http://old.example.com:80/a HTTP/1.1\" \"curl\" - -\n": "a load balancer of AWS",
		"2030-01-01T10:00:00.123456Z shop 192.0.2.1:2817 10.0.0.1:80 0.0 0.0 0.0 200 200 0 29 \"GET http://old.example.com:80/a HTTP/1.1\" \"curl\" - -\n":                   "a load balancer of AWS",
		"<urlset>" + strings.Repeat("<a>", 2000): "no sitemap", "\x1f\x8bnonsense": "unpack",
	} {
		if err := finder(t, false).Read("file", strings.NewReader(content)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Read(%q) = %v, want %q", content, err, want)
		}
	}

	if err := known.NewFinder(nil, nil, nil, false).Read("file", strings.NewReader("/a\n")); err == nil || !strings.Contains(err.Error(), "--old") {
		t.Errorf("a path without a site: %v", err)
	}
}

func TestReadsAddressesWithACommaAndOldLineEnds(t *testing.T) {
	t.Parallel()

	expect(t, read(t, "/thema,12.html\n/index.php?id=1,2,3\n"), "file: 2 known addresses", "1 /thema,12.html", "1 /index.php?id=1,2,3")
	expect(t, read(t, "/index.php?id=1,2\n/index.php?id=3,4\n"), "file: 2 known addresses", "1 /index.php?id=1,2", "1 /index.php?id=3,4")
	expect(t, read(t, "/c\r/d\r"), "file: 2 known addresses", "1 /c", "1 /d")
}

func TestSurvivesAVeryLongLine(t *testing.T) {
	t.Parallel()

	expect(t, read(t, site+"/"+strings.Repeat("x", 3<<20)+"\n/d\n"), "file: 1 known address, 1 line could not be read, the first is line 1", "1 /d")
}

func FuzzRead(f *testing.F) {
	for _, seed := range []string{"/a\n", fmt.Sprintf(line, "GET /x HTTP/1.1", "200"), "<urlset><url><loc>/a</loc></url></urlset>", "</a>"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, content string) {
		found := finder(t, false)
		if err := found.Read("file", strings.NewReader(content)); err != nil {
			return
		}

		for _, entry := range found.Lost() {
			if entry.Count == 0 || entry.Show == "" || entry.Key == "" {
				t.Errorf("entry = %+v", entry)
			}
		}
	})
}

func TestReadsUTF16(t *testing.T) {
	t.Parallel()

	wide := func(text string) string {
		var wider strings.Builder

		wider.WriteString("\xff\xfe")

		for _, letter := range []byte(text) {
			wider.Write([]byte{letter, 0})
		}

		return wider.String()
	}

	expect(t, read(t, wide(site+"/a\r\n"+site+"/x\r\n")), "file: 2 known addresses", "1 /x")
	expect(t, read(t, wide(`<?xml version="1.0" encoding="UTF-16"?><urlset><url><loc>`+site+`/x</loc></url></urlset>`)), "file: 1 known address", "1 /x")
}

func TestReadsTheEscapesOfALog(t *testing.T) {
	t.Parallel()

	content := fmt.Sprintf(line, `GET /gr\xC3\xBCn/\x22a\x22 HTTP/1.1`, "200") + fmt.Sprintf(line, `GET /a\\b HTTP/1.1`, "200")
	expect(t, read(t, content), "file: 2 known addresses", "1 /gr%C3%BCn/%22a%22", "1 /a%5Cb")
}

func TestPassesOverRequestsForOtherHosts(t *testing.T) {
	t.Parallel()

	content := fmt.Sprintf(line, "GET http://elsewhere.example/x HTTP/1.1", "200") + fmt.Sprintf(line, "GET http://www.old.example.com/y HTTP/1.1", "200")
	found := read(t, content)
	expect(t, found, "file: 1 known address, left out 1 request for a host that is not in the map", "1 http://www.old.example.com/y")
}
