package app_test

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/umpty/redirproof/internal/fake"
	"github.com/umpty/redirproof/internal/report"
)

const (
	vocabulary = "delivery cotton window morning river garden simple quality winter colour detail travel kitchen market bridge letter " +
		"history music paper silver forest station method result answer village harbour engine pocket summer corner blanket mirror ladder " +
		"button thread needle basket candle pepper onion barrel copper marble timber gravel meadow valley canyon island desert " +
		"system update version install server client folder network printer monitor battery charger adapter cable socket switch " +
		"doctor teacher farmer painter writer singer dancer baker butcher tailor sailor driver pilot miner hunter fisher weaver potter " +
		"quick narrow heavy bright quiet gentle famous ancient modern hollow frozen broken hidden golden wooden stormy cloudy sunny " +
		"carry follow measure deliver receive protect improve explain compare discover repair collect prepare arrange support provide " +
		"always never often seldom together apart inside outside before after almost nearly mostly partly fully hardly"
	shopName, siteName, manual, welcome = "Shop", "My site", "Manual", "Welcome"

	usual  = "<header>Shop</header><nav><a href=/>Home</a> <a href=/bags>Bags</a> <a href=/hats>Hats</a> <a href=/contact>Contact</a></nav>"
	bottom = "<div>Free delivery above fifty euro. Ask us about returns.</div><footer>Shop, since 1998</footer>"
)

// prose is a text that belongs to a name, as long as asked.
func prose(name string, length int) string {
	sum := fnv.New64a()
	_, _ = sum.Write([]byte(name))

	chance := rand.New(rand.NewPCG(sum.Sum64(), 1)) //nolint:gosec // the same text each time is what it is for
	words := strings.Fields(vocabulary)
	text := make([]string, 0, length)

	for range length {
		text = append(text, words[chance.IntN(len(words))])
	}

	return strings.Join(text, " ")
}

// cards are links to products, as a shop shows them below each page.
func cards(name string) string {
	var list strings.Builder
	for index := range 6 {
		list.WriteString("<div class=card><a href=/x>" + prose(name+strconv.Itoa(index), 2) + "</a></div>")
	}

	return list.String()
}

func show(writer http.ResponseWriter, title, headline, body string) {
	if headline != "" {
		headline = "<h1>" + headline + "</h1>"
	}

	fake.Page(writer, "<title>"+title+"</title>", usual+headline+body+bottom)
}

func each(one, other []string, form string) []string {
	all := make([]string, 0, len(one)*len(other))

	for _, first := range one {
		for _, second := range other {
			all = append(all, fmt.Sprintf(form, first, second))
		}
	}

	return all
}

func names(count int) []string {
	all := make([]string, 0, count)
	for index := range count {
		all = append(all, strings.ReplaceAll(prose("name "+strconv.Itoa(index), 2), " ", "-")+strings.Repeat("e", index%7))
	}

	slices.Sort(all)

	return slices.Compact(all)
}

func digits(from, to int) []string {
	all := make([]string, 0, to-from)
	for index := from; index < to; index++ {
		all = append(all, strconv.Itoa(index))
	}

	return all
}

func title(name string) string {
	name = strings.ReplaceAll(name, "-", " ")

	return strings.ToUpper(name[:1]) + name[1:]
}

func mapOf(paths []string) string {
	var table strings.Builder
	for _, path := range paths {
		table.WriteString(path + "," + path + "\n")
	}

	return table.String()
}

// site is a new site with some pages. Every other address is a plain 404, and the start page is one of its own.
type site struct {
	name  string
	paths []string
	start [2]string
	// noisy puts a counter and a list that is new each time on every page.
	noisy bool
	// news tells that the start page is hardly anything but such a list.
	news bool
	show func(writer http.ResponseWriter, path string)
}

func goodSites() []site {
	colours := []string{"red", "blue", "green", "black", "white", "olive"}
	articles, chapters := names(300), names(10)

	return []site{
		{
			name: "colours share title and headline", paths: each(names(10), colours[:3], "/%s/%s"), start: [2]string{shopName, welcome},
			show: func(writer http.ResponseWriter, path string) {
				parts := strings.Split(path, "/")
				show(writer, title(parts[1])+" | Shop", title(parts[1]), "<p>"+prose(parts[1], 40)+"</p><p>"+parts[2]+" "+prose(path, 6)+"</p>")
			},
		},
		{
			name: "numbers only, five colours each", paths: each([]string{"/product/"}, digits(1000, 1200), "%s%s"), start: [2]string{shopName, welcome},
			show: func(writer http.ResponseWriter, path string) {
				number, _ := strconv.Atoi(strings.TrimPrefix(path, "/product/")) //nolint:errcheck // the paths are given
				name := names(60)[number/5%40]
				show(writer, title(name)+" | Shop", title(name), "<p>"+prose(name, 40)+"</p><p>"+colours[number%5]+" "+prose(path, 6)+"</p>")
			},
		},
		{
			name:  "?colour=red&size=42",
			paths: each(each(names(5), colours, "/%s?colour=%s"), digits(41, 44), "%s&size=%s"), start: [2]string{shopName, welcome},
			show: func(writer http.ResponseWriter, path string) {
				name, query, _ := strings.Cut(strings.Trim(path, "/"), "?")
				show(writer, title(name)+" | Shop", title(name), "<p>"+prose(name, 40)+"</p><p>"+strings.NewReplacer("&", " ", "=", " ").Replace(query)+"</p>")
			},
		},
		{
			name: "one title and headline everywhere", paths: each([]string{"/"}, articles, "%s%s"), start: [2]string{siteName, siteName},
			show: func(writer http.ResponseWriter, path string) {
				show(writer, siteName, siteName, "<p>"+prose(path, 60)+"</p>")
			},
		},
		{
			name: "one title everywhere, no headline", paths: each([]string{"/"}, articles, "%s%s"), start: [2]string{siteName, ""},
			show: func(writer http.ResponseWriter, path string) {
				show(writer, siteName, "", "<p>"+prose(path, 60)+"</p>")
			},
		},
		{
			name: "blog /page/2 to /page/29", paths: each([]string{"/page/"}, digits(2, 30), "%s%s"), start: [2]string{"My blog", "My blog"},
			show: func(writer http.ResponseWriter, path string) {
				show(writer, "My blog", "My blog", "<p>Notes about living near the sea</p><article><h2><a href=/x>"+prose(path, 4)+"</a></h2><p>"+prose(path+"1", 30)+"</p></article>")
			},
		},
		{
			name: "manual in five languages", paths: each([]string{"en", "nl", "de", "fr", "pt-br"}, chapters, "/%s/%s"), start: [2]string{manual, manual},
			show: func(writer http.ResponseWriter, path string) {
				name := strings.Split(path, "/")[2]
				head := title(prose(path, 3))

				if slices.Index(chapters, name) < 2 {
					head = title(prose("head "+name, 2))
				}

				show(writer, head+" | Manual", head, "<p>"+prose(path, 60)+"</p>")
			},
		},
		{
			name: "manual in five versions", paths: each([]string{"v1", "v2", "v3.1", "4.0", "latest"}, chapters, "/%s/%s"), start: [2]string{manual, manual},
			show: func(writer http.ResponseWriter, path string) {
				parts := strings.Split(path, "/")
				name := parts[2]
				head := title(name)

				if slices.Index(chapters, name) < 4 {
					head = title(prose("head "+name, 2))
				}

				if slices.Index(chapters, name) < 2 {
					show(writer, head+" | Manual", head, "<p>"+prose(name, 50)+" since 20"+strconv.Itoa(len(parts[1]))+"</p>")

					return
				}

				show(writer, head+" | Manual", head, "<p>"+prose(name, 50)+" "+prose(path, 8)+"</p>")
			},
		},
	}
}

// oddSites are good too, and each has something that looks like a fault.
func oddSites() []site {
	return []site{
		{
			name: "blog with nothing but links", paths: each([]string{"/page/"}, digits(2, 30), "%s%s"), start: [2]string{siteName, siteName},
			show: func(writer http.ResponseWriter, path string) {
				show(writer, siteName, siteName, "<p>"+prose("start", 40)+"</p>"+cards(path))
			},
		},
		{
			name: "one title, and a start page of news", paths: each([]string{"/"}, names(60), "%s%s"), start: [2]string{siteName, siteName}, news: true,
			show: func(writer http.ResponseWriter, path string) {
				show(writer, siteName, siteName, "<p>"+prose(path, 60)+"</p>")
			},
		},
		{
			name: "two lists with one title", paths: []string{"/spring", "/autumn"}, start: [2]string{shopName, welcome},
			show: func(writer http.ResponseWriter, path string) {
				show(writer, "Price list", "Price list", "<ul><li>"+strings.ReplaceAll(prose(path, 60), " ", "</li><li>")+"</li></ul>")
			},
		},
	}
}

func write(writer http.ResponseWriter, text string) {
	_, _ = io.WriteString(writer, text) //nolint:errcheck,gosec // the text is from here, and a client can go away
}

// serve shows a site. A bad page is shown for the paths that are gone.
func (s *site) serve(gone map[string]bool, bad func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	var asked atomic.Int64

	known := map[string]bool{}
	for _, path := range s.paths {
		known[path] = true
	}

	return shop(func(writer http.ResponseWriter, request *http.Request) {
		switch path := request.RequestURI; {
		case gone[path]:
			bad(writer, request)
		case known[path]:
			s.show(writer, path)
		case path == "/":
			text := "<p>" + prose("start", 40) + "</p>"
			if s.news {
				text = "<p>" + prose(strconv.FormatInt(asked.Add(1), 10), 60) + "</p>"
			}

			show(writer, s.start[0], s.start[1], text)
		default:
			writer.WriteHeader(http.StatusNotFound)
			write(writer, "<html><head><title>404 Not Found</title></head><body><center><h1>404 Not Found</h1></center><hr><center>nginx</center></body></html>")
		}

		if s.noisy {
			number := strconv.FormatInt(asked.Add(1), 10)
			write(writer, "<aside>Visitor "+number+"</aside><section>You may like "+cards(number)+"</section>")
		}
	})
}

// doubted counts what was not fine, and the lines that say so.
func doubted(got run) (count, lines int, first string) {
	for line := range strings.Lines(got.output) {
		switch fields := strings.Fields(line); {
		case strings.HasPrefix(line, "  "):
			lines++

			first = cmp.Or(first, strings.TrimSpace(line))
		case len(fields) == 2 && fields[0] != "ok":
			number, _ := strconv.Atoi(strings.ReplaceAll(fields[1], ",", "")) //nolint:errcheck // another line counts for nothing
			count += number
		}
	}

	return count, lines, first
}

func TestLetsOrdinarySitesBe(t *testing.T) {
	t.Parallel()

	for index, one := range append(goodSites(), oddSites()...) {
		for _, noisy := range []bool{false, true} {
			one := one
			one.noisy = noisy

			t.Run(one.name+" "+strconv.FormatBool(noisy), func(t *testing.T) {
				t.Parallel()

				got := check(t, one.serve(nil, nil), mapOf(one.paths))
				count, lines, first := doubted(got)
				t.Logf("| %s, noisy %t | %d of %d | %d | %s |", one.name, noisy, count, len(one.paths), lines, first)

				if index == 1 && lines == 1 && strings.Contains(first, "--allow same-page lets this through") {
					return
				}

				if count > 0 || got.outcome != report.Right {
					t.Errorf("%d are doubted:\n%s", count, got.output)
				}
			})
		}
	}
}

const (
	startPage = "start page"
	sorryPage = "sorry page"

	eachItsCards = "cards for each address"
)

// badPages are the ways in which one page stands under many addresses, and is another text each time.
func badPages() []string {
	return []string{"nothing", "a number", "a date", "a token", "the address", "a list", "a list of cards", "a line of words", eachItsCards}
}

func changed(kind, path string, turn int) string {
	number := strconv.Itoa(1000 + 7*turn)

	switch kind {
	case "a number":
		return "<p>" + number + " visitors were here</p>"
	case "a date":
		return "<p>Today is " + []string{"Monday 3 March", "Tuesday 4 April", "Friday 5 May"}[turn%3] + " 2025</p>"
	case "a token":
		return "<p>" + strings.Repeat(string(rune('a'+turn%26)), 32) + "</p>"
	case "the address":
		return "<p>You asked for " + path + "</p>"
	case "a list":
		return "<ul><li>" + strings.ReplaceAll(prose(number, 12), " ", "</li><li>") + "</li></ul>"
	case "a list of cards":
		return cards(number)
	case "a line of words":
		return "<p>" + prose(number, 20) + "</p>"
	case eachItsCards:
		return cards(path)
	default:
		return ""
	}
}

func badPage(what, kind, headline string) func(http.ResponseWriter, *http.Request) {
	var asked atomic.Int32

	text := "<p>What you are looking for has moved on. Perhaps you like one of these.</p>"
	if what == startPage {
		text = "<p>" + prose("start", 40) + "</p>"
	}

	return func(writer http.ResponseWriter, request *http.Request) {
		show(writer, shopName, headline, text+changed(kind, request.URL.Path, int(asked.Add(1))))
	}
}

func TestFindsBadPagesAmongGoodOnes(t *testing.T) {
	t.Parallel()

	for _, kind := range badPages() {
		for _, what := range []string{startPage, sorryPage} {
			for _, headline := range []string{"", welcome} {
				for _, count := range []int{12, 3, 1} {
					// Of one page nobody can know that it stands for others, unless it is the start page.
					if count == 1 && what == sorryPage {
						continue
					}

					name := fmt.Sprintf("%s with %s, headline %q, %d times", what, kind, headline, count)
					t.Run(name, func(t *testing.T) {
						t.Parallel()
						findsBad(t, name, count, what == startPage, badPage(what, kind, headline))
					})
				}
			}
		}
	}
}

func findsBad(t *testing.T, name string, count int, start bool, bad func(http.ResponseWriter, *http.Request)) {
	t.Helper()

	gone := each([]string{"/gone-"}, digits(1, 1+count), "%sthing%s")
	one := site{
		paths: append(each([]string{"/"}, names(8), "%s%s"), gone...), start: [2]string{shopName, "Hello"},
		show: func(writer http.ResponseWriter, path string) {
			show(writer, title(path[1:])+" | Shop", title(path[1:]), "<p>"+prose(path, 60)+"</p>")
		},
	}
	bads := map[string]bool{"/": start}

	for _, path := range gone {
		bads[path] = true
	}

	got := check(t, one.serve(bads, bad), mapOf(one.paths))
	found, lines, first := doubted(got)
	t.Logf("| %s | %d of %d | %d | %s |", name, found, len(gone), lines, first)

	if found != len(gone) || got.outcome != report.Unsettled {
		t.Errorf("%d of %d are found:\n%s", found, len(gone), got.output)
	}
}

func TestFindsAFewBadPagesAtTheEndOfALargeMap(t *testing.T) {
	t.Parallel()

	one := goodSites()[3]
	one.paths = each([]string{"/"}, names(450), "%s%s")
	bads := map[string]bool{"/": true}

	for _, path := range one.paths[len(one.paths)-12:] {
		bads[path] = true
	}

	one.show = func(writer http.ResponseWriter, path string) {
		show(writer, shopName, welcome, "<p>"+prose(path, 60)+"</p>")
	}

	site := fake.Start(t, one.serve(bads, badPage(startPage, "a line of words", welcome)), oldHost, newHost)
	got := (&visit{site: site, table: mapOf(one.paths)}).run(t.Context(), t)

	if count, _, _ := doubted(got); count != 12 {
		t.Errorf("%d of 12 are found:\n%s", count, got.output)
	}

	if more := len(site.Requests()) - 2*len(one.paths); more > 60+7 {
		t.Errorf("%d more requests than two for each address, want 60 for a second look and a few for the site", more)
	}
}

func TestFindsAListOfWhichEveryPageIsTheSame(t *testing.T) {
	t.Parallel()

	one := site{paths: each([]string{"/news/page/"}, digits(2, 12), "%s%s"), start: [2]string{siteName, welcome}}

	for _, kind := range badPages() {
		if kind == eachItsCards {
			continue
		}

		bad := badPage(sorryPage, kind, "News")
		one.show = func(writer http.ResponseWriter, path string) { bad(writer, &http.Request{URL: &url.URL{Path: path}}) }

		has(t, check(t, one.serve(nil, nil), mapOf(one.paths)), report.Unsettled, "same-page        10\n")
	}
}

func TestFindsAPageThatIsNamedLikeTheWholeSite(t *testing.T) {
	t.Parallel()

	one := site{paths: each([]string{"/shoes/"}, names(6), "%s%s"), start: [2]string{"Shoes", "Welcome to Shoes"}, show: func(writer http.ResponseWriter, path string) {
		show(writer, shopName, "Shoes", "<p>What you are looking for has moved on. Perhaps you like one of these.</p>"+cards(path))
	}}

	has(t, check(t, one.serve(nil, nil), mapOf(one.paths)), report.Unsettled, "same-page         6\n", "most of the text as others")
}

func TestDoubtsWhatCannotBeSeenASecondTime(t *testing.T) {
	t.Parallel()

	var seen sync.Map

	one := site{paths: []string{"/red", "/blue"}, start: [2]string{shopName, welcome}, show: func(writer http.ResponseWriter, path string) {
		if _, again := seen.LoadOrStore(path, true); again {
			writer.WriteHeader(http.StatusForbidden)

			return
		}

		show(writer, siteName, siteName, "<p>"+prose(path, 60)+"</p>")
	}}

	has(t, check(t, one.serve(nil, nil), mapOf(one.paths)), report.Unsettled, "same-page         2\n")
}

func TestSaysWhatANumberInAHeadlineHides(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	one := site{paths: each([]string{"/item/"}, digits(30, 40), "%s%s"), start: [2]string{shopName, "Hello"}, show: func(writer http.ResponseWriter, path string) {
		show(writer, "Item "+path[6:], "Item "+path[6:], "<p>We have no such thing any more. "+prose(strconv.Itoa(int(asked.Add(1))), 9)+"</p>")
	}}

	has(t, check(t, one.serve(nil, nil), mapOf(one.paths), "--quiet"), report.Right, "note: 10 new addresses differ from another one only in numbers", "is gone would not be known")
}

func TestFindsTheStartPageOnASiteWithOneTitle(t *testing.T) {
	t.Parallel()

	for _, kind := range badPages() {
		for _, noisy := range []bool{false, true} {
			t.Run(kind+" "+strconv.FormatBool(noisy), func(t *testing.T) {
				t.Parallel()

				one := goodSites()[3]
				one.noisy, one.paths = noisy, one.paths[:100]
				bads := map[string]bool{"/": true}
				gone := one.paths[:30]

				for _, path := range gone {
					bads[path] = true
				}

				bad := badPage(startPage, kind, welcome)
				one.show = func(writer http.ResponseWriter, path string) {
					show(writer, shopName, welcome, "<p>"+prose(path, 60)+"</p>")
				}

				got := check(t, one.serve(bads, bad), mapOf(one.paths))
				count, lines, first := doubted(got)
				t.Logf("| 30 of 100 with one title, %s, noisy %t | %d of %d | %d | %s |", kind, noisy, count, len(gone), lines, first)

				if count != len(gone) || got.outcome != report.Unsettled {
					t.Errorf("%d of %d are found:\n%s", count, len(gone), got.output)
				}
			})
		}
	}
}
