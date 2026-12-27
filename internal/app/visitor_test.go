package app_test

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/umpty/redirproof/internal/fake"
	"github.com/umpty/redirproof/internal/report"
)

const (
	tableA    = "/a,/new/a\n"
	tableAB   = tableA + "/b,/new/b\n"
	firstLine = "line 1: write one login"
)

func TestLooksInOtherWays(t *testing.T) {
	t.Parallel()

	away := func(writer http.ResponseWriter) {
		fake.Redirect(writer, http.StatusMovedPermanently, "https://"+newHost+"/")
	}

	for _, test := range []struct {
		way  string
		trap func(request *http.Request) bool
	}{
		{"scheme", func(request *http.Request) bool { return request.TLS != nil }},
		{"slash", func(request *http.Request) bool { return request.URL.Path == "/a/" }},
		{"query", func(request *http.Request) bool { return request.URL.RawQuery == "utm_source=redirproof" }},
		{"case", func(request *http.Request) bool { return request.URL.Path == "/A" }},
		{"crawler", func(request *http.Request) bool { return strings.Contains(request.UserAgent(), "Googlebot") }},
		{"browser", func(request *http.Request) bool { return strings.Contains(request.UserAgent(), "Chrome") }},
		{"returning", func(request *http.Request) bool { return request.Header.Get("Cookie") != "" }},
		{"language=nl", func(request *http.Request) bool { return request.Header.Get("Accept-Language") == "nl" }},
	} {
		t.Run(test.way, func(t *testing.T) {
			t.Parallel()

			site := func(writer http.ResponseWriter, request *http.Request) {
				if request.Host != oldHost {
					moved(writer, request)

					return
				}

				writer.Header().Set("Set-Cookie", "seen=1")

				if test.trap(request) {
					away(writer)
				} else {
					fake.Redirect(writer, http.StatusMovedPermanently, "https://"+newHost+"/new/a")
				}
			}

			has(t, check(t, site, tableA), report.Right, "--also looks in other ways, such as that of Googlebot\n")
			has(t, check(t, site, tableA, "--also", test.way), report.Faulty, "ok                1\nwrong             1\n",
				" ["+test.way+"] goes to https://new.example.test/, expected https://new.example.test/new/a\n", "1 of 2 looks at 1 address is not right\n")
		})
	}
}

func TestAcceptsAQueryThatComesAlong(t *testing.T) {
	t.Parallel()

	along := func(writer http.ResponseWriter, request *http.Request) {
		if request.Host == oldHost {
			target := "https://" + newHost + "/new/a"
			if request.URL.RawQuery != "" {
				target += "?" + request.URL.RawQuery
			}

			fake.Redirect(writer, http.StatusMovedPermanently, target)

			return
		}

		fake.Page(writer, `<title>A</title><link rel="canonical" href="https://`+newHost+`/new/a">`, "A")
	}

	has(t, check(t, along, tableA, "--also", "query", "--allow", "soft-404"), report.Right, "all 2 looks at 1 address lead straight")
}

func TestLetsATrialQueryBe(t *testing.T) {
	t.Parallel()

	shop := func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.Host == oldHost:
			fake.Redirect(writer, http.StatusMovedPermanently, "https://"+newHost+request.RequestURI)
		case request.URL.Path == "/", request.URL.Path == "/shoes":
			fake.Page(writer, "<title>Shop "+request.URL.Path+"</title>", "Red and blue "+fake.Words(request.URL.Path)+request.URL.Query().Get("page"))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}

	has(t, check(t, shop, "/,/\n/shoes,/shoes\n/shoes?page=2,/shoes?page=2\n", "--also", "query", "--allow", "soft-404"), report.Right)

	got := check(t, shop, "/,/\n/shoes,/shoes\n", "--also", "query")
	has(t, got, report.Right, "all 4 looks at 2 addresses lead straight")
}

func TestFollowsACircleThatOnlyACookieBreaks(t *testing.T) {
	t.Parallel()

	circle := func(writer http.ResponseWriter, request *http.Request) {
		if request.Host == oldHost && request.Header.Get("Cookie") == "" {
			writer.Header().Set("Set-Cookie", "seen=1")
			fake.Redirect(writer, http.StatusMovedPermanently, request.URL.Path)

			return
		}

		moved(writer, request)
	}

	has(t, check(t, circle, tableA), report.Faulty, "loop              1\n")
}

func TestDoubtsARedirectThatDependsOnTheVisitor(t *testing.T) {
	t.Parallel()

	varying := func(writer http.ResponseWriter, request *http.Request) {
		if request.Host == oldHost {
			writer.Header().Set("Vary", "Accept-Encoding, Accept-Language")
		}

		moved(writer, request)
	}

	has(t, check(t, varying, tableA), report.Unsettled, "depends           1\n", "for another accept-language, as it says: --also language=de looks at that")
	has(t, check(t, varying, tableA, "--also", "language=de"), report.Right)
}

func loginFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()

	name := filepath.Join(t.TempDir(), "my login")
	if err := os.WriteFile(name, []byte(content), mode); err != nil {
		t.Fatal(err)
	}

	return name
}

func TestGivesALoginOnlyToItsOwnSite(t *testing.T) {
	t.Parallel()

	locked := func(writer http.ResponseWriter, request *http.Request) {
		_, password, _ := request.BasicAuth()

		switch {
		case request.Host == newHost && password != "hunter2:x":
			writer.WriteHeader(http.StatusUnauthorized)
		case request.URL.Path == "/new/leave":
			fake.Redirect(writer, http.StatusMovedPermanently, "http://"+newHost+"/new/leave")
		default:
			moved(writer, request)
		}
	}
	site := fake.Start(t, locked, oldHost, newHost)
	table := "/a,/new/a\n/leave,/new/leave\n"

	has(t, (&visit{site: site, table: table}).run(t.Context(), t), report.Unsettled, "answers 401, so the page was not seen")

	login := loginFile(t, "# staging\n\nhttps://"+newHost+" me:hunter2:x\n", 0o600)
	got := (&visit{site: site, table: table, arguments: []string{"--login", login, "--verbose", "--show-values"}}).run(t.Context(), t)
	has(t, got, report.Faulty, "ok                1\n")

	given := logins(t, site, "Basic "+base64.StdEncoding.EncodeToString([]byte("me:hunter2:x")))
	if given == 0 || strings.Contains(got.output+got.errors, "hunter2") {
		t.Errorf("the login was given %d times, output:\n%s%s", given, got.output, got.errors)
	}
}

// logins counts how often the login arrived, and no other request may have one.
func logins(t *testing.T, site *fake.Site, secret string) int {
	t.Helper()

	given := 0

	for _, request := range site.Requests() {
		switch value := request.Header.Get("Authorization"); {
		case value == secret && strings.HasPrefix(request.URL, "https://"+newHost+"/"):
			given++
		case value != "":
			t.Errorf("%s got %q", request.URL, value)
		}
	}

	return given
}

func TestRefusesALoginFileThatCannotBeUsed(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		content, want string
		mode          os.FileMode
	}{
		{"https://" + newHost + " me:hunter2", "can be read by others: chmod 600 '", 0o644},
		{"https://" + newHost + " hunter2", "line 1: write one login on each line", 0o600},
		{"me:hunter2", firstLine, 0o600},
		{"https://me:hunter2@" + newHost + " a:b", firstLine, 0o600},
		{"https://" + newHost + "/a me:hunter2", firstLine, 0o600},
		{"https://" + newHost + " a:b\nhttps://" + newHost + " me:hunter2", "line 2: a second login", 0o600},
		{"https://elsewhere.example.test me:hunter2", "elsewhere.example.test is not in the map", 0o600},
		{"# none", "write one login on each line", 0o600},
	} {
		if test.mode != 0o600 && runtime.GOOS == "windows" {
			continue
		}

		got := (&visit{table: tableA, arguments: []string{"--login", loginFile(t, test.content, test.mode)}}).run(t.Context(), t)
		if got.err == nil || !strings.Contains(got.err.Error(), test.want) || strings.Contains(got.err.Error(), "hunter2") {
			t.Errorf("a file with %q: %v, want %q", test.content, got.err, test.want)
		}
	}
}
