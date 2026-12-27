package ask

import (
	"net/http"

	"github.com/umpty/redirproof/internal/address"
)

// Visitor is who a request seems to come from.
type Visitor struct {
	// Jar keeps the cookies that servers hand out. Without one they are dropped.
	Jar http.CookieJar
	// Name tells visitors apart. The program itself has none.
	Name string
	// Agent is the User-Agent, or nothing for the usual one.
	Agent string
	// Language is what the visitor wants to read, or nothing.
	Language string
	// Whole asks for all of a file, also when it is no page.
	Whole bool
}

// Crawler is a visitor that calls itself the robot of a search engine.
func Crawler() Visitor {
	return Visitor{Name: "crawler", Agent: "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"}
}

// Robot is a visitor that wants to read robots.txt.
func Robot() Visitor { return Visitor{Name: "robots", Whole: true} }

// Browser is a visitor that calls itself a browser. It keeps cookies when it gets a jar.
func Browser() Visitor {
	return Visitor{
		Name: "browser", Language: "en-US,en;q=0.9",
		Agent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36",
	}
}

func (c *Client) headers(request *http.Request, to *address.Address, visitor *Visitor) {
	request.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	request.Header.Set("User-Agent", c.settings.Agent)

	if visitor.Agent != "" {
		request.Header.Set("User-Agent", visitor.Agent)
	}

	if visitor.Language != "" {
		request.Header.Set("Accept-Language", visitor.Language)
	}

	if visitor.Jar != nil {
		for _, cookie := range visitor.Jar.Cookies(request.URL) {
			request.AddCookie(cookie)
		}
	}

	if login, known := c.settings.Logins[to.Origin()]; known {
		request.SetBasicAuth(login.User, login.Password)
	}
}
