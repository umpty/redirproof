package look_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/look"
	"github.com/umpty/redirproof/internal/sheet"
)

// survey walks over rows whose old addresses /0, /1, ... lead to the given new ones, and returns the kinds found for each.
func survey(t *testing.T, site server, goals ...string) (kinds []string, asked int, results []look.Result) {
	t.Helper()

	rows := make([]sheet.Row, len(goals))
	known := append(make([]address.Address, 0, len(goals)+1), parse(t, oldSite))

	for index, goal := range goals {
		rows[index] = sheet.Row{Line: index, Old: parse(t, fmt.Sprint(oldSite, "/", index)), Want: sheet.Want{New: parse(t, goal)}}
		known = append(known, rows[index].Want.New)
		site[rows[index].Old.Written()] = "301 " + goal
	}

	counted := &counter{server: site}
	follower := look.NewFollower(known, nil)
	follower.Use(counted)

	survey := look.NewSurvey(follower, rows)
	survey.Ask(t.Context(), 2)
	results = look.Walk(t.Context(), follower, as(rows), &look.Rules{Redirects: 1}, 2, func() {})
	survey.AskAgain(t.Context(), 2)
	survey.Compare(results, nil)

	for index := range results {
		names := make([]string, 0, len(results[index].Findings))
		for _, finding := range results[index].Findings {
			names = append(names, string(finding.Kind))
		}

		kinds = append(kinds, strings.Join(names, " "))
	}

	return kinds, int(counted.asked.Load()), results
}

func expectKinds(t *testing.T, got []string, want ...string) {
	t.Helper()

	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("found %q, want %q", got, want)
	}
}

// wild answers every address that is not in the map of the server with one text.
func wild(text string) server { return server{"*": text} }

const products = newSite + "/products/"

func TestKnowsAnErrorPageThatSaysNothing(t *testing.T) {
	t.Parallel()

	site := wild("page <title>Shop</title><h1>Oops</h1>We looked for {path} 3 times.")
	site[products+"2"] = "page <title>Shop</title><h1>Red shoe</h1>Nice."

	kinds, _, results := survey(t, site, products+"1", products+"2")
	expectKinds(t, kinds, softError, "")

	if text := results[0].Findings[0].Sentence(); !strings.Contains(text, "shows the same page as an address that does not exist") {
		t.Errorf("text = %q", text)
	}
}

func TestKnowsAnErrorPageThatNamesTheAddress(t *testing.T) {
	t.Parallel()

	kinds, _, _ := survey(t, wild("page <title>Shop {path}</title><h1>Hm, {path}</h1>Look around."), products+"1")
	expectKinds(t, kinds, softError)
}

func TestKnowsAnErrorThatIsNoPage(t *testing.T) {
	t.Parallel()

	site := wild(`file {"error":"unknown"}`)
	site[products+"2"] = `file {"name":"Red shoe"}`

	kinds, _, _ := survey(t, site, products+"1", products+"2")
	expectKinds(t, kinds, softError, "")
}

func TestKnowsAnErrorPageWithOtherTextEachTime(t *testing.T) {
	t.Parallel()

	site := wild("page <title>Shop</title><h1>Oops</h1>Try this instead: {random}")
	kinds, _, _ := survey(t, site, products+"1")
	expectKinds(t, kinds, softError)
}

func TestLetsTheStartPageBeTheStartPage(t *testing.T) {
	t.Parallel()

	kinds, _, _ := survey(t, wild("page <title>Shop</title><h1>Welcome</h1>"), newSite+"/")
	expectKinds(t, kinds, "")
}

func TestLetsPagesOfOneTemplateBe(t *testing.T) {
	t.Parallel()

	frame := func(title, text string) string {
		return "page <title>" + title + " | Shop</title><nav>" + strings.Repeat("Shoes Bags Hats ", 100) + "</nav><h1>" + title + "</h1>" + text
	}
	site := wild(frame("Everything", "Look around."))
	site[products+"1"] = frame("Product 1", "9 euro")
	site[products+"2"] = frame("Product 2", "9 euro")
	site[products+"list"] = frame("Products", "")

	kinds, _, _ := survey(t, site, products+"1", products+"2", products+"list")
	expectKinds(t, kinds, "", "", "")
}

func TestSeesOnePageUnderManyAddresses(t *testing.T) {
	t.Parallel()

	site := wild("404")
	site[products+"1"] = "page <h1>Closed today</h1>"
	site[products+"2"] = "page <h1>Closed  today</h1>"
	site[products+"3"] = "page <h1>Open</h1>"

	kinds, _, results := survey(t, site, products+"1", products+"2", products+"2", products+"3")
	expectKinds(t, kinds, "same-page", "same-page", "same-page", "")

	if text := results[0].Findings[0].Text; text != "shows the same text as 1 other new address, such as "+products+"2" {
		t.Errorf("text = %q", text)
	}
}

func TestDoubtsAPageWhenTheErrorPageCannotBeSeen(t *testing.T) {
	t.Parallel()

	for _, answer := range []string{"fail limited", "401", "502", "503"} {
		site := wild(answer)
		site[products+"1"] = "page <h1>Red shoe</h1>"

		kinds, _, _ := survey(t, site, products+"1")
		expectKinds(t, kinds, unanswered)
	}
}

func TestSaysWhenAHostBarsWhatDoesNotExist(t *testing.T) {
	t.Parallel()

	rows := []sheet.Row{{Old: parse(t, oldSite+"/a"), Want: sheet.Want{New: parse(t, products+"1")}}}

	for _, status := range []string{"403", "500"} {
		follower := look.NewFollower(known(rows), nil)
		follower.Use(wild(status))

		survey := look.NewSurvey(follower, rows)
		survey.Ask(t.Context(), 1)

		if notes := survey.Limits(); len(notes) != 1 || !strings.Contains(notes[0], "answers "+status+" for an address that does not exist") {
			t.Errorf("notes = %q", notes)
		}
	}
}

func TestKnowsTheStartPageUnderAnotherName(t *testing.T) {
	t.Parallel()

	const start = "page <title>Shop</title><h1>Welcome</h1>"

	site := wild("404")
	site[newSite+"/"] = start
	site[products+"1"] = start
	site[newSite+"/nl"] = start

	kinds, _, results := survey(t, site, products+"1")
	expectKinds(t, kinds, softError)

	if text := results[0].Findings[0].Text; text != "shows the start page" {
		t.Errorf("text = %q", text)
	}

	kinds, _, _ = survey(t, site, newSite+"/nl")
	expectKinds(t, kinds, "")

	site[newSite+"/"] = "302 " + newSite + "/start"
	site[newSite+"/start"] = start

	kinds, _, _ = survey(t, site, newSite+"/start")
	expectKinds(t, kinds, "")
}

func TestLetsAListBeWithoutItsQuery(t *testing.T) {
	t.Parallel()

	const shoes = "page <title>Shoes</title><h1>Shoes</h1>"

	site := wild("404")
	site[newSite+"/shoes"] = shoes + "Red, blue"
	site[newSite+"/shoes?page=2"] = shoes + "Green"
	site["query"] = shoes + "Red, blue"

	kinds, _, _ := survey(t, site, newSite+"/shoes", newSite+"/shoes?page=2")
	expectKinds(t, kinds, "", "")

	site["query"] = shoes + "Nothing here"
	site[newSite+"/shoes?page=9"] = shoes + "Nothing here"

	kinds, _, _ = survey(t, site, newSite+"/shoes?page=9")
	expectKinds(t, kinds, softError)
}

func TestKnowsTheErrorPageOfAScript(t *testing.T) {
	t.Parallel()

	const script = newSite + "/product.php"

	site := wild("404")
	site["query"] = "page <title>Shop</title><h1>Sorry</h1>Try {random}"
	site[script+"?id=1"] = "page <title>Shop</title><h1>Red shoe</h1>"

	kinds, _, _ := survey(t, site, script+"?id=1", script+"?id=2")
	expectKinds(t, kinds, "", softError)
}

func TestKeepsTheTroubleOfAScriptToItself(t *testing.T) {
	t.Parallel()

	for answer, want := range map[string]string{"500": "", "503": unanswered, "401": unanswered} {
		site := wild("404")
		site["query"] = answer
		site[newSite+"/a"] = "page <h1>A</h1>"
		site[newSite+"/item?id=1"] = "page <h1>B</h1>"

		kinds, _, _ := survey(t, site, newSite+"/a", newSite+"/item?id=1")
		expectKinds(t, kinds, "", want)
	}
}

func TestKnowsAnErrorThatRepeatsTheAddress(t *testing.T) {
	t.Parallel()

	page := wild("page <title>{plain} | Shop</title><h1>Shop</h1>We have nothing for {plain}")
	kinds, _, _ := survey(t, page, products+"gr%C3%B6%C3%9Fe")
	expectKinds(t, kinds, softError)

	kinds, _, _ = survey(t, wild(`file {"message":"No such product: {path}"}`), products+"x")
	expectKinds(t, kinds, softError)
}

func TestTriesEachPartOfASiteOnce(t *testing.T) {
	t.Parallel()

	site := wild("404")
	goals := []string{
		newSite + "/a", newSite + "/b/", newSite + "/shop/a", newSite + "/shop/b/c", newSite + "/shop/b.html?id=1", newSite + "/shop/b.html?id=2",
	}

	for index, goal := range goals {
		site[goal] = fmt.Sprintf("page <h1>%c</h1>", 'a'+index)
	}

	kinds, asked, _ := survey(t, site, goals...)
	expectKinds(t, kinds, "", "", "", "", "", "")

	if want := 2*len(goals) + 3 + 1 + 1; asked != want {
		t.Errorf("%d requests, want %d: each address, one more in 3 parts, one at the end and the start page", asked, want)
	}

	for asked := range site {
		if strings.Contains(asked, "/redirproof-") {
			t.Errorf("an address that does not exist is one of the map: %s", asked)
		}
	}
}

func TestSaysWhereItDidNotTry(t *testing.T) {
	t.Parallel()

	rows := make([]sheet.Row, 60)
	for index := range rows {
		rows[index].Want.New = parse(t, fmt.Sprintf("%s/%d/x", newSite, index))
	}

	notes := look.NewSurvey(look.NewFollower(nil, nil), rows).Limits()
	if len(notes) != 1 || !strings.Contains(notes[0], "in 50 of its 60 parts") {
		t.Errorf("notes = %q", notes)
	}
}

func TestLetsFindingsThrough(t *testing.T) {
	t.Parallel()

	_, _, results := survey(t, server{newSite + "/a": "page <meta name=robots content=noindex><link rel=canonical href=/b>x"}, newSite+"/a")
	results[0].Allow([]look.Kind{look.NoIndex, look.Empty})

	if len(results[0].Findings) != 1 || results[0].Findings[0].Kind != look.Canonical || len(results[0].Allowed) != 1 {
		t.Errorf("result = %+v", results[0])
	}
}
