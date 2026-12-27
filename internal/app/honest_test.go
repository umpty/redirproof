package app_test

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/umpty/redirproof/internal/fake"
	"github.com/umpty/redirproof/internal/report"
)

const (
	allow      = "--allow"
	browsing   = "/about"
	closed     = "/closed"
	robotsFile = "/robots.txt"
)

// shop moves /x to /x on the new host, where the function shows the page.
func shop(show http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if request.Host == oldHost {
			fake.Redirect(writer, http.StatusMovedPermanently, "https://"+newHost+request.RequestURI)

			return
		}

		show(writer, request)
	}
}

func TestReadsThePageBehindAnotherSlash(t *testing.T) {
	t.Parallel()

	slashed := func(writer http.ResponseWriter, request *http.Request) {
		path := request.URL.Path

		switch {
		case request.Host == oldHost:
			fake.Redirect(writer, http.StatusMovedPermanently, "https://"+newHost+path+"/")
		case strings.HasPrefix(path, "/gone"):
			fake.Page(writer, "<title>Page not found</title>", fake.Words(path))
		case strings.HasPrefix(path, "/hidden"):
			fake.Page(writer, "<title>B</title><meta name=robots content=noindex>", fake.Words(path))
		case strings.HasPrefix(path, "/fine"):
			fake.Page(writer, "<title>C</title>", fake.Words(path))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}

	const table = "/gone,/gone\n/hidden,/hidden\n/fine,/fine\n"

	has(t, check(t, slashed, table), report.Faulty, "slash             3\n", `calls itself "Page not found"`, "is kept out of search engines")
	has(t, check(t, slashed, table, allow, "slash"), report.Faulty, "  allowed slash: 3\n", "ok                1\n", "noindex           1\n", "soft-404          1\n")
	has(t, check(t, slashed, table, allow, "slash", allow, "noindex"), report.Unsettled, "ok                2\n", "soft-404          1\n")
}

func TestAllowsOneKindWithoutHidingAnother(t *testing.T) {
	t.Parallel()

	both := shop(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/a" {
			writer.WriteHeader(http.StatusNotFound)

			return
		}

		fake.Page(writer, "<title>Access denied</title>", "<h1>Page not found</h1>")
	})

	has(t, check(t, both, "/a,/a\n", allow, "blocked"), report.Unsettled, `calls itself "Page not found"`)
	has(t, check(t, both, "/a,/a\n", allow, "soft-404"), report.Unsettled, "blocked           1\n")

	check403 := func(writer http.ResponseWriter, _ *http.Request) {
		fake.Page(writer, "<title>Just a moment...</title>", "x")
	}
	has(t, check(t, check403, "/a,/new/a\n", allow, "blocked"), report.Unsettled, "unanswered        1\n")
}

// changing are the ways in which one page is another text each time.
func changing(kind string, turn int, request *http.Request) string {
	number := strconv.Itoa(1000 + 7*turn)

	switch kind {
	case "number":
		return "Welcome, " + number + " people were here"
	case "date":
		return "Welcome on " + []string{"Monday 3 March", "Tuesday 4 April", "Friday 5 May"}[turn%3]
	case "token":
		return "Welcome " + strings.Repeat(string(rune('a'+turn%26)), 32)
	case "list":
		return "Welcome to the shop, today we picked these for you out of all that we have " + fake.Words(number)
	default:
		return "Welcome, you asked for " + request.URL.Path
	}
}

func TestKnowsAPageThatChangesEachTime(t *testing.T) {
	t.Parallel()

	const table = "/red-shoe,/red-shoe\n/blue-bag,/blue-bag\n/green-hat,/green-hat\n/real,/real\n"

	for _, kind := range []string{"number", "date", "token", "list", "address"} {
		for _, start := range []bool{true, false} {
			t.Run(kind+" "+strconv.FormatBool(start), func(t *testing.T) {
				t.Parallel()

				var asked atomic.Int32

				site := shop(func(writer http.ResponseWriter, request *http.Request) {
					switch path := request.URL.Path; {
					case strings.Contains(path, "/redirproof-"), path == robotsFile:
						writer.WriteHeader(http.StatusNotFound)
					case path == "/real":
						fake.Page(writer, "<title>Real</title>", "<h1>Real</h1>"+fake.Words(path))
					case path == "/" && !start:
						fake.Page(writer, "<title>Start</title>", "<h1>Hello</h1>")
					default:
						fake.Page(writer, "<title>Shop</title>", "<p>"+changing(kind, int(asked.Add(1)), request))
					}
				})

				has(t, check(t, site, table), report.Unsettled, "ok                1\n", "3 of 4 addresses could not be judged\n")
			})
		}
	}
}

func TestKnowsTwoPagesThatDifferByANumber(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	site := shop(func(writer http.ResponseWriter, request *http.Request) {
		switch path := request.URL.Path; path {
		case "/red-shoe", "/blue-bag":
			fake.Page(writer, "<title>Shop</title>", "<h1>Sold out</h1>Visitor "+strconv.Itoa(int(asked.Add(1))))
		case "/named":
			fake.Page(writer, "<title>Shop "+path+"</title>", "Hello there")
		case "/":
			fake.Page(writer, "<title>Shop</title>", "Hello there")
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	})

	has(t, check(t, site, "/red-shoe,/red-shoe\n/blue-bag,/blue-bag\n/named,/named\n"), report.Unsettled,
		"shows the start page", "same-page         2\n", "2 addresses lead to pages with the same text but for numbers, dates and the words of the address as others, such as")
}

func TestLetsATitleBeThatIsOnEveryPage(t *testing.T) {
	t.Parallel()

	site := shop(func(writer http.ResponseWriter, request *http.Request) {
		path := request.URL.Path
		if path != "/" && path != "/red-shoe" && path != "/blue-bag" && path != "/green-hat" {
			writer.Header().Set("Content-Type", "text/html")
			writer.WriteHeader(http.StatusNotFound)
		}

		fake.Page(writer, "<title>Shop</title>", "<h1>Shop</h1>"+fake.Words(path))
	})

	has(t, check(t, site, "/red-shoe,/red-shoe\n/blue-bag,/blue-bag\n/green-hat,/green-hat\n", "--quiet"), report.Right,
		"note: 3 new addresses have the title and headline of another one, and passed because the text is another one")
}

func TestLetsAShopOfNumbersBe(t *testing.T) {
	t.Parallel()

	site := shop(func(writer http.ResponseWriter, request *http.Request) {
		number, isItem := strings.CutPrefix(request.URL.Path, "/item/")
		if _, err := strconv.Atoi(number); !isItem || err != nil {
			writer.WriteHeader(http.StatusNotFound)
			fake.Page(writer, "<title>Shop</title>", "<h1>Shop</h1>Nothing")

			return
		}

		fake.Page(writer, "<title>Shop</title>", "<h1>Item "+number+"</h1>Price "+number+"9 euro")
	})

	has(t, check(t, site, "/item/1,/item/1\n/item/2,/item/2\n/item/3,/item/3\n", "--quiet"), report.Right,
		"note: 3 new addresses differ from another one only in numbers")
}

// numbered are the addresses /p/1 to /p/count, each to the same one on the new host.
func numbered(kind string, count int) string {
	var table strings.Builder

	for number := range count {
		at := kind + strconv.Itoa(number+1)
		table.WriteString(at + "," + at + "\n")
	}

	return table.String()
}

func TestFindsWhatIsGoneAmongNumbers(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	// Every tenth thing is gone, and there are two sizes of each shoe.
	site := shop(func(writer http.ResponseWriter, request *http.Request) {
		number, err := strconv.Atoi(strings.TrimPrefix(request.URL.Path, "/p/"))
		list := "<p>" + fake.Words(strconv.Itoa(int(asked.Add(1)))+"list")

		switch {
		case err != nil:
			writer.WriteHeader(http.StatusNotFound)
		case number%10 == 0:
			fake.Page(writer, "<title>Shop</title>", "<h1>Sorry</h1>"+list)
		default:
			name := "Shoe " + strings.Repeat("a", 1+number/2)
			fake.Page(writer, "<title>"+name+"</title>", "<h1>"+name+"</h1>"+fake.Words(request.URL.Path)+list)
		}
	})

	has(t, check(t, site, numbered("/p/", 100)), report.Unsettled,
		"ok               90\n", "same-page        10\n", "note: 80 new addresses have the title and headline of another one, and passed")
}

func TestComparesTheTextWhenThereIsNoHeadline(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	site := shop(func(writer http.ResponseWriter, request *http.Request) {
		switch path := request.URL.Path; {
		case strings.HasPrefix(path, "/real"):
			fake.Page(writer, "<title>Shop</title>", fake.Words(path))
		case strings.HasPrefix(path, "/gone"):
			fake.Page(writer, "<title>Shop</title>", changing("list", int(asked.Add(1)), request))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	})

	const table = "/real1,/real1\n/real2,/real2\n/real3,/real3\n/gone1,/gone1\n/gone2,/gone2\n"

	has(t, check(t, site, table), report.Unsettled, "ok                3\n", "same-page         2\n")
	has(t, check(t, site, table+"/gone3,/gone3\n"), report.Unsettled, "ok                3\n", "same-page         3\n", "3 addresses lead to pages with the same title and headline and ")
}

func TestLetsThingsBeThatNameTheirAddress(t *testing.T) {
	t.Parallel()

	site := shop(func(writer http.ResponseWriter, request *http.Request) {
		if !strings.HasSuffix(request.URL.Path, "/shoe") {
			writer.WriteHeader(http.StatusNotFound)

			return
		}

		fake.Page(writer, "<title>Shoe</title>", "<h1>Shoe</h1>"+fake.Words(request.URL.Path))
	})

	has(t, check(t, site, "/red/shoe,/red/shoe\n/blue/shoe,/blue/shoe\n/green/shoe,/green/shoe\n"), report.Right, "ok                3\n")
}

func TestKnowsTheRealErrorPageWithStatus200(t *testing.T) {
	t.Parallel()

	site := shop(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/gone" {
			writer.WriteHeader(http.StatusNotFound)
		}

		fake.Page(writer, "<title>Hm</title>", "<h1>Hoppla</h1>"+fake.Words(request.URL.Path))
	})

	has(t, check(t, site, "/gone,/gone\n"), report.Unsettled, "shows the same page as an address that does not exist")
}

func TestLetsThePagesOfAListBe(t *testing.T) {
	t.Parallel()

	site := shop(func(writer http.ResponseWriter, request *http.Request) {
		if !strings.HasPrefix(request.URL.Path, "/news/page/") || strings.Contains(request.URL.Path, "redirproof") {
			writer.WriteHeader(http.StatusNotFound)

			return
		}

		fake.Page(writer, "<title>News</title>", "<h1>News</h1>"+fake.Words(request.URL.Path))
	})

	has(t, check(t, site, numbered("/news/page/", 20), "--quiet"), report.Right, "note: 20 new addresses have the title and headline of another one, and passed")
}

func TestSaysWhatLimitsTheVerdictAlsoWhenQuiet(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		site := shop(func(writer http.ResponseWriter, request *http.Request) {
			switch request.URL.Path {
			case "/a":
				fake.Page(writer, "", "Hello")
			case robotsFile:
				writer.WriteHeader(http.StatusNotFound)
			default:
				writer.WriteHeader(status)
			}
		})

		has(t, check(t, site, "/a,/a\n", "--quiet"), report.Right,
			"answers "+strconv.Itoa(status)+" for an address that does not exist", "without cookies and without a language")
	}
}

func TestSaysAlsoWhenQuietThatAnswersAreOld(t *testing.T) {
	t.Parallel()

	var broken, open atomic.Bool

	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/b" && !open.Load():
			writer.WriteHeader(http.StatusForbidden)
		case request.URL.Path == "/a" && broken.Load():
			writer.WriteHeader(http.StatusNotFound)
		default:
			moved(writer, request)
		}
	}, oldHost, newHost)
	one := &visit{site: site, table: tableAB, arguments: []string{resume, filepath.Join(t.TempDir(), "run"), "--quiet"}}

	has(t, one.run(t.Context(), t), report.Unsettled)
	broken.Store(true)
	open.Store(true)
	has(t, one.run(t.Context(), t), report.Right, "note: 2 answers are of an earlier run, the oldest of 20")
}

func TestAsksAgainForWhatWasRepaired(t *testing.T) {
	t.Parallel()

	var repaired atomic.Bool

	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		if !repaired.Load() {
			switch request.URL.Path {
			case "/wrong":
				fake.Redirect(writer, http.StatusMovedPermanently, "https://"+newHost+"/")

				return
			case "/new/error":
				fake.Page(writer, "<title>Page not found</title>", "x")

				return
			case closed:
				writer.WriteHeader(http.StatusForbidden)

				return
			}
		}

		moved(writer, request)
	}, oldHost, newHost)
	one := &visit{
		site: site, table: "/wrong,/new/wrong\n/error,/new/error\n/closed,/new/closed\n/a,/new/a\n",
		arguments: []string{resume, filepath.Join(t.TempDir(), "run")},
	}

	has(t, one.run(t.Context(), t), report.Faulty, "wrong             1\n", "soft-404          1\n", "unanswered        1\n")
	repaired.Store(true)
	has(t, one.run(t.Context(), t), report.Right, "ok                4\n", "note: 2 answers are of an earlier run")
}

// repairable shows pages that belong to others until it is repaired.
func repairable(repaired *atomic.Bool) http.HandlerFunc {
	return shop(func(writer http.ResponseWriter, request *http.Request) {
		path := request.URL.Path

		switch {
		case path == "/" || !repaired.Load() && strings.HasPrefix(path, "/gone"):
			fake.Page(writer, "<title>Shop</title>", "<h1>Welcome</h1>"+fake.Words("start"))
		case path == closed && !repaired.Load():
			writer.WriteHeader(http.StatusForbidden)
		case path == "/moved" && !repaired.Load(), path == "/gone1":
			fake.Page(writer, "<title>One</title>", fake.Words("one"))
		case strings.Contains(path, "/redirproof-"), path == robotsFile:
			writer.WriteHeader(http.StatusNotFound)
		default:
			fake.Page(writer, "<title>Own</title>", fake.Words(path))
		}
	})
}

func TestComparesOnlyWithAnswersThatStillCount(t *testing.T) {
	t.Parallel()

	var repaired atomic.Bool

	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		// An error of the server is not kept, so all about this one is new in the second run.
		if request.Host == oldHost && request.URL.Path == "/" && !repaired.Load() {
			writer.WriteHeader(http.StatusInternalServerError)

			return
		}

		repairable(&repaired)(writer, request)
	}, oldHost, newHost)
	one := &visit{
		site: site, table: "/,/\n/gone1,/gone1\n/gone2,/gone2\n/moved,/moved\n/closed,/closed\n",
		arguments: []string{resume, filepath.Join(t.TempDir(), "run")},
	}

	has(t, one.run(t.Context(), t), report.Faulty, "ok                1\n", "dead              1\n")
	repaired.Store(true)
	has(t, one.run(t.Context(), t), report.Right, "ok                5\n")
}

func TestLetsAServerLookWhetherCookiesAreKept(t *testing.T) {
	t.Parallel()

	looking := func(writer http.ResponseWriter, request *http.Request) {
		if request.Host == oldHost && strings.Contains(request.UserAgent(), "Chrome") && request.Header.Get("Cookie") == "" {
			writer.Header().Set("Set-Cookie", "ok=1")
			fake.Redirect(writer, http.StatusMovedPermanently, request.URL.Path)

			return
		}

		moved(writer, request)
	}

	has(t, check(t, looking, tableA, "--also", "browser", "--redirects", "2"), report.Right, "all 2 looks at 1 address")

	circle := func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Set-Cookie", "ok=1")
		fake.Redirect(writer, http.StatusMovedPermanently, request.URL.Path)
	}

	has(t, check(t, circle, tableA, "--also", "browser"), report.Faulty, "[browser] goes round in circles")
}

func TestSaysThatItBecameSlower(t *testing.T) {
	t.Parallel()

	var (
		asked atomic.Int32
		tired sync.Map
	)

	// Now and then it is too much, and never twice for the same address.
	site := func(writer http.ResponseWriter, request *http.Request) {
		if count := asked.Add(1); count%40 == 4 {
			if _, before := tired.LoadOrStore(request.URL.Path, true); !before {
				writer.WriteHeader(http.StatusServiceUnavailable)

				return
			}
		}

		moved(writer, request)
	}

	var table strings.Builder
	for index := range 200 {
		fmt.Fprintf(&table, "/%d,/new/%d\n", index, index)
	}

	got := check(t, site, table.String(), "--rate", "200")
	has(t, got, report.Right, "note: a server was busy, refused or gave no answer, and the run went down to ")

	for _, text := range []string{" requests a second in place of 200 requests a second, about ", " left at this pace", "redirproof: the run took "} {
		if !strings.Contains(got.errors, text) {
			t.Errorf("nothing says %q: %s", text, got.errors)
		}
	}

	if count := strings.Count(got.errors, "redirproof: "); count > 3 {
		t.Errorf("%d lines about the pace: %s", count, got.errors)
	}
}

func TestLetsAQueryBeThatNamesNothing(t *testing.T) {
	t.Parallel()

	site := shop(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case browsing:
			fake.Page(writer, "<title>About us</title>", "<h1>About us</h1>We sell shoes")
		case "/product.php":
			fake.Page(writer, "<title>Shop</title>", "<h1>Sorry</h1>We looked everywhere")
		case "/":
			fake.Page(writer, "<title>Shop</title>", "<h1>Hello</h1>")
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	})

	has(t, check(t, site, browsing+"?ref=menu,"+browsing+"?ref=menu\n"+browsing+","+browsing+"\n"), report.Right,
		"note: 1 new address shows the same page as without the query, and passed\n")
	has(t, check(t, site, "/product.php?id=7,/product.php?id=7\n"), report.Unsettled, "soft-404          1\n")
}

func TestSeesARefreshWithoutJavaScript(t *testing.T) {
	t.Parallel()

	site := shop(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/a" {
			writer.WriteHeader(http.StatusNotFound)

			return
		}

		fake.Page(writer, `<title>A</title><noscript><meta http-equiv="refresh" content="0;url=/plain"></noscript>`, "Hello")
	})

	has(t, check(t, site, "/a,/a\n"), report.Faulty, "sends visitors without JavaScript on to https://new.example.test/plain")
}

func TestKnowsARunThroughAnotherPlace(t *testing.T) {
	t.Parallel()

	site := fake.Start(t, func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusForbidden) }, oldHost, newHost)
	name := filepath.Join(t.TempDir(), "run")
	again := func(more ...string) run {
		return (&visit{site: site, table: tableA, arguments: append([]string{resume, name, "--host", "third.example.test"}, more...)}).run(t.Context(), t)
	}

	has(t, again(), report.Unsettled)

	got := again("--connect", "third.example.test=127.0.0.1:1")
	if got.err == nil || !strings.Contains(got.err.Error(), "other options") {
		t.Errorf("error = %v, want that the answers came from another place", got.err)
	}
}
