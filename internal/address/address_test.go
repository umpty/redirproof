package address_test

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/umpty/redirproof/internal/address"
)

const (
	letterA = "https://example.com/a"
	letterB = "https://example.com/b"
	letterC = "https://example.com/c"
	part    = "part"
)

func parse(t *testing.T, text string) *address.Address {
	t.Helper()

	parsed, err := address.Parse(text)
	if err != nil {
		t.Fatalf("Parse(%q): %v", text, err)
	}

	return &parsed
}

func TestTellsSpellingsFromOtherAddresses(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		one, other string
		same       bool
	}{
		{"https://example.com", "https://example.com/", true},
		{"HTTPS://Example.COM/a", "https://example.com:443/a", true},
		{"http://example.com:80/a", "http://example.com:0080/a", true},
		{"https://example.com/%7Eme", "https://example.com/~me", true},
		{"https://example.com/ol%c3%a9", "https://example.com/ol\u00e9", true},
		{"https://b\u00fccher.example/a", "https://xn--bcher-kva.example/a", true},
		{"https://example.com/a/../b/./c", "https://example.com/b/c", true},
		{"https://example.com/a/%2e%2E/b", letterB, true},
		{"https://example.com/a b", "https://example.com/a%20b", true},
		{"https://example.com/a#x", letterA, true},
		{"https://[::1]/a", "https://[0:0::1]:443/a", true},

		{"http://example.com/a", letterA, false},
		{letterA, "https://example.com/A", false},
		{letterA, "https://example.com/a/", false},
		{letterA, "https://www.example.com/a", false},
		{"https://example.com/a%2Fb", "https://example.com/a/b", false},
		{"https://example.com/a?x=1&y=2", "https://example.com/a?y=2&x=1", false},
		{"https://example.com/a?", letterA, false},
		{"https://example.com/a//b", "https://example.com/a/b", false},
		{"https://example.com:8443/a", letterA, false},
		{"http://example.com:443/a", "http://example.com/a", false},
		{"https://example.com./a", letterA, false},
	} {
		if got := parse(t, test.one).Key() == parse(t, test.other).Key(); got != test.same {
			t.Errorf("%q and %q: same = %t, want %t", test.one, test.other, got, test.same)
		}
	}
}

func TestRefusesWhatIsNoAddress(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"", "example.com/a", "/a", "//example.com/a", "ftp://example.com/", "https:///a", "https:/example.com", "https://", "https://a..b/",
		"https://example.com:0/", "https://example.com:65536/", "https://example.com:+80/", "https://example.com:x/",
		"https://exa mple.com/", "https://example.com/100%", "https://example.com/%zz", "https://example.com/a\nb",
		"https://example.com/a\u200bb", "https://example.com/a\u00a0b", "https://example.com/\u202eb", "https://example.com/\xff",
		"https://[::1/", "https://[1.2.3.4]/", "https://[fe80::1%25en0]/", "https://exa<mple.com/",
		"https://example.com/" + strings.Repeat("a", 17000), "https://" + strings.Repeat("a.", 200) + "com/",
	} {
		if parsed, err := address.Parse(text); err == nil {
			t.Errorf("Parse(%.60q) = %q, want an error", text, parsed.Written())
		}
	}
}

func TestNeverRepeatsAPassword(t *testing.T) {
	t.Parallel()

	_, err := address.Parse("https://somebody:hunter2@example.com/a")
	if !errors.Is(err, address.ErrSecret) || strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "somebody") {
		t.Errorf("error = %v, want one that hides the name and the password", err)
	}

	if next, err := parse(t, "https://example.com/").Resolve("https://a:hunter2@example.com/"); !errors.Is(err, address.ErrSecret) {
		t.Errorf("Resolve = %q, %v, want %v", next.Written(), err, address.ErrSecret)
	}
}

func TestResolvesReferences(t *testing.T) {
	t.Parallel()

	const base = "https://example.com/a/b?q=1#part"

	for _, test := range []struct{ reference, want, fragment string }{
		{"/c", letterC, part},
		{"c", "https://example.com/a/c", part},
		{"../c", letterC, part},
		{"?q=2", "https://example.com/a/b?q=2", part},
		{"", "https://example.com/a/b?q=1", part},
		{"#other", "https://example.com/a/b?q=1", "other"},
		{"//www.example.com/c", "https://www.example.com/c", part},
		{"http://www.example.com", "http://www.example.com/", part},
		{"HTTP://www.example.com/c#new", "http://www.example.com/c", "new"},
		{" /c\t", letterC, part},
		{"/ol\xc3\xa9 au lait", "https://example.com/ol%C3%A9%20au%20lait", part},
		{"/ol\xe9", "https://example.com/ol%E9", part},
		{"/a%2Fb c", "https://example.com/a%2Fb%20c", part},
		{`\c`, "https://example.com/a/%5Cc", part},
		{"/c:d", "https://example.com/c:d", part},
	} {
		next, err := parse(t, base).Resolve(test.reference)
		if err != nil {
			t.Errorf("Resolve(%q): %v", test.reference, err)

			continue
		}

		if next.Written() != test.want || next.Fragment() != test.fragment {
			t.Errorf("Resolve(%q) = %q#%s, want %q#%s", test.reference, next.Written(), next.Fragment(), test.want, test.fragment)
		}
	}

	for _, reference := range []string{"mailto:a@example.com", "javascript:x", "https:c", "https:/c", "https://", "/%", "/a\x00b", "//a b/"} {
		if next, err := parse(t, base).Resolve(reference); err == nil {
			t.Errorf("Resolve(%q) = %q, want an error", reference, next.Written())
		}
	}
}

func TestAsksForTheBytesThatWereWritten(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"/a%2Fb", "/%7Eme", "/ol%c3%a9", "/a;b=1,2", "/a//b", "//a", "/(a)[b]'!*", "/a?b=%2f&c+d", "/a?", "/%2e./x%2Ey",
	} {
		target, err := parse(t, "https://example.com"+text).URL()
		if err != nil {
			t.Fatalf("URL of %q: %v", text, err)
		}

		want := strings.Replace(text, "/%2e./", "/", 1)
		if got := target.RequestURI(); got != want {
			t.Errorf("request for %q = %q, want %q", text, got, want)
		}
	}
}

func TestHidesValuesThatTheUserDidNotWrite(t *testing.T) {
	t.Parallel()

	values := address.Values{}
	values.Add(parse(t, "https://example.com/a;known?id=9&plain#here"))

	for _, test := range []struct{ text, want string }{
		{"https://example.com/b?id=9&token=s3cret&s3cret&x=&plain", "https://example.com/b?id=9&token=***&***&x=&plain"},
		{"https://example.com/b#token=s3cret", "https://example.com/b#***"},
		{"https://example.com/b#here", "https://example.com/b#here"},
		{"https://example.com/b;id=s3cret/c;known?x=", "https://example.com/b;***/c;known?x="},
		{letterB, letterB},
	} {
		if got := values.Show(parse(t, test.text)); got != test.want {
			t.Errorf("Show(%q) = %q, want %q", test.text, got, test.want)
		}

		if got := address.Values(nil).Show(parse(t, test.text)); got != test.text {
			t.Errorf("Show(%q) = %q, want all of it", test.text, got)
		}
	}
}

func TestTurnsTheSlash(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ text, want string }{
		{letterA, "https://example.com/a/"},
		{"https://example.com/a/?b", "https://example.com/a?b"},
	} {
		if other, possible := parse(t, test.text).Slash(); !possible || other.Written() != test.want {
			t.Errorf("Slash(%q) = %q, %t, want %q", test.text, other.Written(), possible, test.want)
		}
	}

	if other, possible := parse(t, "https://example.com/").Slash(); possible {
		t.Errorf("the start page has no other spelling, got %q", other.Written())
	}
}

func FuzzParse(f *testing.F) {
	for _, seed := range []string{"https://example.com/a?b#c", "http://[::1]:80/%7e", "https://b\u00fccher.example/\u00e9", "https://a/%2e%2e/.."} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, text string) {
		parsed, err := address.Parse(text)
		if err != nil {
			return
		}

		again, err := address.Parse(parsed.Written())
		if err != nil || again.Key() != parsed.Key() || again.Written() != parsed.Written() {
			t.Errorf("%q became %q and then %q, %v", text, parsed.Written(), again.Written(), err)
		}

		target, err := parsed.URL()
		if err != nil {
			t.Fatalf("URL of %q: %v", parsed.Written(), err)
		}

		if got := parsed.Origin() + target.RequestURI(); got != parsed.Written() {
			t.Errorf("the request for %q is %q", parsed.Written(), got)
		}
	})
}

func FuzzResolve(f *testing.F) {
	for _, seed := range []string{"/a", "../a?b", "//other/x", "#y", "?z", "https://example.com/%2e/a", "a:b", ""} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, reference string) {
		const text = "https://example.com/one/two?three"

		next, err := parse(t, text).Resolve(reference)
		if err != nil {
			return
		}

		base, err := url.Parse(text)
		if err != nil {
			t.Fatal(err)
		}

		other, err := base.Parse(strings.Trim(reference, " \t\r\n"))
		if err != nil || strings.Contains(strings.ToLower(reference), "%2e") || other.Hostname() != strings.ToLower(other.Hostname()) {
			return
		}

		want, err := address.Parse(other.Scheme + "://" + other.Host + "/" + strings.TrimPrefix(other.EscapedPath(), "/"))
		if err != nil {
			return
		}

		got, _ := url.PathUnescape(next.Path())    //nolint:errcheck // both were made from valid escapes
		wanted, _ := url.PathUnescape(want.Path()) //nolint:errcheck // both were made from valid escapes

		if got != wanted || next.Origin() != want.Origin() {
			t.Errorf("Resolve(%q) = %q, the library says %q", reference, next.Key(), want.Key())
		}
	})
}
