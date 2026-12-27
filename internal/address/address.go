// Package address reads, resolves and compares web addresses by RFC 3986.
package address

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

const (
	// HTTP is the scheme without encryption.
	HTTP = "http"
	// HTTPS is the scheme with encryption.
	HTTPS = "https"

	longest   = 16 << 10
	upperHex  = "0123456789ABCDEF"
	hexDigits = 2
	highest   = 1<<16 - 1
	root      = "/"
	secret    = "***"
)

var (
	// ErrSecret means that the address holds a user name or a password. The error never shows it.
	ErrSecret = errors.New("holds a user name or a password")

	errRelative = errors.New("does not start with http:// or https://")
	errScheme   = errors.New("is neither http nor https")
	errHost     = errors.New("has no host that can be read")
	errPort     = errors.New("has a port that is not a number from 1 to 65535")
	errPercent  = errors.New("has a % that is not followed by two hexadecimal digits")
	errLong     = errors.New("is longer than 16 kB")
	errHidden   = errors.New("has a character that cannot be seen")
	errText     = errors.New("is not valid UTF-8 text")
)

// Address is the address of a page. Two of them name the same page when their Key is equal.
type Address struct { //nolint:recvcheck // only what writes it as text takes a value
	scheme   string
	host     string
	port     string
	path     string
	query    string
	fragment string
	hasQuery bool
}

// parts is an address split by the expression in appendix B of RFC 3986.
type parts struct {
	scheme, authority, path, query, fragment       string
	hasScheme, hasAuthority, hasQuery, hasFragment bool
}

// Parse reads a complete address.
func Parse(text string) (Address, error) {
	if err := legible(text); err != nil {
		return Address{}, err
	}

	split := cut(text)
	if !split.hasScheme || !split.hasAuthority {
		return Address{}, errRelative
	}

	return build(&split)
}

// Resolve reads the value of a Location header, or a link in a page, as seen from this address.
// An address without a fragment keeps the one it came with, as RFC 9110 says in 10.2.2.
func (a *Address) Resolve(reference string) (Address, error) {
	reference = strings.Trim(reference, " \t\r\n")
	if err := encodable(reference); err != nil {
		return Address{}, err
	}

	split := cut(reference)

	switch {
	case split.hasScheme && !split.hasAuthority:
		if !strings.EqualFold(split.scheme, HTTP) && !strings.EqualFold(split.scheme, HTTPS) {
			return Address{}, errScheme
		}

		return Address{}, errHost
	case split.hasScheme:
	case split.hasAuthority:
		split.scheme = a.scheme
	default:
		split.scheme, split.authority = a.scheme, a.Authority()
		a.inherit(&split)
	}

	if !split.hasFragment {
		split.fragment = a.fragment
	}

	return build(&split)
}

func (a *Address) inherit(split *parts) {
	if split.path == "" {
		split.path = a.path

		if !split.hasQuery {
			split.query, split.hasQuery = a.query, a.hasQuery
		}

		return
	}

	if !strings.HasPrefix(split.path, root) {
		split.path = a.path[:strings.LastIndexByte(a.path, '/')+1] + split.path
	}
}

func legible(text string) error {
	if strings.ToValidUTF8(text, "") != text {
		return errText
	}

	for _, letter := range text {
		if !unicode.IsGraphic(letter) || unicode.IsSpace(letter) && letter != ' ' ||
			unicode.In(letter, unicode.Other_Default_Ignorable_Code_Point, unicode.Zs) && letter != ' ' {
			return fmt.Errorf("%w: %U", errHidden, letter)
		}
	}

	return encodable(text)
}

func encodable(text string) error {
	if len(text) > longest {
		return errLong
	}

	for index := range len(text) {
		if text[index] < ' ' || text[index] == '\x7f' {
			return fmt.Errorf("%w: %U", errHidden, text[index])
		}
	}

	return nil
}

func cut(text string) parts {
	var split parts

	text, split.fragment, split.hasFragment = strings.Cut(text, "#")
	text, split.query, split.hasQuery = strings.Cut(text, "?")

	if colon := strings.IndexAny(text, ":/"); colon > 0 && text[colon] == ':' && isScheme(text[:colon]) {
		split.scheme, split.hasScheme = text[:colon], true
		text = text[colon+1:]
	}

	if rest, found := strings.CutPrefix(text, "//"); found {
		split.hasAuthority = true
		text = ""

		split.authority = rest
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			split.authority, text = rest[:slash], rest[slash:]
		}
	}

	split.path = text

	return split
}

func isScheme(text string) bool {
	for index := range len(text) {
		letter := text[index] | ' '
		if (letter < 'a' || letter > 'z') && (index == 0 || !strings.ContainsRune("0123456789+-.", rune(text[index]))) {
			return false
		}
	}

	return true
}

func build(split *parts) (Address, error) {
	built := Address{scheme: strings.ToLower(split.scheme), hasQuery: split.hasQuery}
	if built.scheme != HTTP && built.scheme != HTTPS {
		return Address{}, errScheme
	}

	var err error

	if built.host, built.port, err = readAuthority(split.authority); err != nil {
		return Address{}, err
	}

	if built.port == usual(built.scheme) {
		built.port = ""
	}

	if built.path, err = encode(split.path); err != nil {
		return Address{}, err
	}

	built.path = withoutDots(built.path)

	if built.query, err = encode(split.query); err != nil {
		return Address{}, err
	}

	if built.fragment, err = encode(split.fragment); err != nil {
		return Address{}, err
	}

	return built, nil
}

func usual(scheme string) string {
	if scheme == HTTPS {
		return "443"
	}

	return "80"
}

func readAuthority(authority string) (host, port string, err error) {
	if strings.Contains(authority, "@") {
		return "", "", ErrSecret
	}

	host = authority

	if colon := strings.LastIndexByte(authority, ':'); colon > strings.LastIndexByte(authority, ']') {
		host, port = authority[:colon], authority[colon+1:]
	}

	if host, err = readHost(host); err != nil {
		return "", "", err
	}

	if port == "" {
		return host, "", nil
	}

	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 || number > highest || strings.Trim(port, "0123456789") != "" {
		return "", "", errPort
	}

	return host, strconv.FormatUint(number, 10), nil
}

func readHost(host string) (string, error) {
	if strings.HasPrefix(host, "[") {
		return readNumber(host)
	}

	ascii := strings.ToLower(host)

	if strings.IndexFunc(host, func(letter rune) bool { return letter > unicode.MaxASCII }) >= 0 {
		var err error

		profile := idna.New(idna.MapForLookup(), idna.BidiRule(), idna.StrictDomainName(false))
		if ascii, err = profile.ToASCII(host); err != nil {
			return "", errHost
		}
	}

	if !isName(strings.TrimSuffix(ascii, ".")) {
		return "", errHost
	}

	return ascii, nil
}

func readNumber(host string) (string, error) {
	inner, closed := strings.CutSuffix(host[1:], "]")

	ip, err := netip.ParseAddr(inner)
	if err != nil || !closed || !ip.Is6() || ip.Zone() != "" {
		return "", errHost
	}

	return "[" + ip.String() + "]", nil
}

func isName(name string) bool {
	const longestName = 253

	return name != "" && len(name) <= longestName && !strings.Contains("."+name+".", "..") && !strings.ContainsFunc(name, odd)
}

func odd(letter rune) bool {
	return (letter < 'a' || letter > 'z') && (letter < '0' || letter > '9') && !strings.ContainsRune("-_.", letter)
}

// encode writes what may not stand in an address as %XX, and leaves everything else as it was written.
func encode(text string) (string, error) {
	var encoded strings.Builder

	for index := range len(text) {
		letter := text[index]

		switch {
		case letter == '%':
			if index+hexDigits >= len(text) || !isHex(text[index+1]) || !isHex(text[index+hexDigits]) {
				return "", errPercent
			}

			encoded.WriteByte(letter)
		case letter <= ' ' || letter >= unicode.MaxASCII || strings.IndexByte("\"<>\\^`{|}", letter) >= 0:
			encoded.WriteByte('%')
			encoded.WriteByte(upperHex[letter>>4])
			encoded.WriteByte(upperHex[letter&0x0f])
		default:
			encoded.WriteByte(letter)
		}
	}

	return encoded.String(), nil
}

func isHex(letter byte) bool {
	return letter >= '0' && letter <= '9' || letter|' ' >= 'a' && letter|' ' <= 'f'
}

// withoutDots takes . and .. out of a path, as a browser does before it asks.
func withoutDots(path string) string {
	kept := []string{}
	segments := strings.Split(strings.TrimPrefix(path, root), root)

	for index, segment := range segments {
		last := index == len(segments)-1

		switch strings.ReplaceAll(strings.ToLower(segment), "%2e", ".") {
		case ".":
			if last {
				kept = append(kept, "")
			}
		case "..":
			kept = kept[:max(0, len(kept)-1)]

			if last {
				kept = append(kept, "")
			}
		default:
			kept = append(kept, segment)
		}
	}

	return root + strings.Join(kept, root)
}

// Key is equal for two spellings of the same address: %7E and ~ are the same, %2F and / are not.
// The fragment is not part of it, because it is never sent.
func (a *Address) Key() string {
	key := a.Origin() + decode(a.path)
	if a.hasQuery {
		key += "?" + decode(a.query)
	}

	return key
}

// decode takes away the escapes that change nothing, and writes the others in capitals.
func decode(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}

	var decoded strings.Builder

	for index := 0; index < len(text); index++ {
		if text[index] != '%' {
			decoded.WriteByte(text[index])

			continue
		}

		value, err := strconv.ParseUint(text[index+1:index+1+hexDigits], 16, 8)
		if letter := byte(value); err == nil && isUnreserved(letter) {
			decoded.WriteByte(letter)
		} else {
			decoded.WriteString(strings.ToUpper(text[index : index+1+hexDigits]))
		}

		index += hexDigits
	}

	return decoded.String()
}

func isUnreserved(letter byte) bool {
	return letter|' ' >= 'a' && letter|' ' <= 'z' || letter >= '0' && letter <= '9' || strings.IndexByte("-._~", letter) >= 0
}

// Origin is the scheme, the host and the port.
func (a *Address) Origin() string { return a.scheme + "://" + a.Authority() }

// Authority is the host, and the port when it is not the usual one.
func (a *Address) Authority() string {
	if a.port == "" {
		return a.host
	}

	return a.host + ":" + a.port
}

// Scheme is http or https.
func (a *Address) Scheme() string { return a.scheme }

// Host is the name or the number of the server.
func (a *Address) Host() string { return a.host }

// Port is the port that is asked, also when it is the usual one.
func (a *Address) Port() string {
	if a.port == "" {
		return usual(a.scheme)
	}

	return a.port
}

// Path is the path as it was written.
func (a *Address) Path() string { return a.path }

// Query is what stands behind the question mark, and whether there is one.
func (a *Address) Query() (string, bool) { return a.query, a.hasQuery }

// Fragment is what stands behind the number sign, in the spelling that can be compared.
func (a *Address) Fragment() string { return decode(a.fragment) }

// Written is the whole address without its fragment, as it is asked.
func (a *Address) Written() string {
	written := a.Origin() + a.path
	if a.hasQuery {
		written += "?" + a.query
	}

	return written
}

// URL is the address for a request, with the path and the query in the bytes that were written.
func (a *Address) URL() (*url.URL, error) {
	path, err := url.PathUnescape(a.path)
	if err != nil {
		return nil, errPercent
	}

	return &url.URL{
		Scheme: a.scheme, Host: a.Authority(), Path: path, RawPath: a.path,
		RawQuery: a.query, ForceQuery: a.hasQuery && a.query == "",
	}, nil
}

// With is the same address with another path, which has to be the path of an address already.
func (a *Address) With(path string) Address {
	other := *a
	other.path = path

	return other
}

// WithQuery is the same address with one part more in its query.
func (a *Address) WithQuery(part string) Address {
	other := *a
	if other.query != "" {
		part = other.query + "&" + part
	}

	other.query, other.hasQuery = part, true

	return other
}

// ReplaceQuery is the same address with another query.
func (a *Address) ReplaceQuery(query string) Address {
	other := *a
	other.query, other.hasQuery = query, query != ""

	return other
}

// OtherScheme is http for https and the other way round. An address with a port of its own has no other one.
func (a *Address) OtherScheme() (Address, bool) {
	other := *a

	other.scheme = HTTP
	if a.scheme == HTTP {
		other.scheme = HTTPS
	}

	return other, a.port == ""
}

// OtherHost is the same address on another host. A number has no other one.
func (a *Address) OtherHost(host string) (Address, bool) {
	other := *a
	other.host = host

	_, err := netip.ParseAddr(strings.Trim(a.host, "[]"))

	return other, err != nil && strings.Contains(a.host, ".")
}

// Sibling is the same host with www in front, or without it.
func Sibling(host string) string {
	if bare, found := strings.CutPrefix(host, "www."); found {
		return bare
	}

	return "www." + host
}

// Slash is the same address with a slash at the end when it has none, and without it when it has one.
func (a *Address) Slash() (Address, bool) {
	other := *a

	other.path = strings.TrimSuffix(a.path, root)
	if other.path == a.path {
		other.path += root
	}

	return other, other.path != ""
}

// MarshalText writes the address with its fragment.
func (a Address) MarshalText() ([]byte, error) { //nolint:gocritic // with a pointer an address in a list is not written
	if a.fragment == "" {
		return []byte(a.Written()), nil
	}

	return []byte(a.Written() + "#" + a.fragment), nil
}

// UnmarshalText reads what MarshalText wrote.
func (a *Address) UnmarshalText(text []byte) error {
	parsed, err := Parse(string(text))
	if err != nil {
		return err
	}

	*a = parsed

	return nil
}

// Values are the values of queries that may be shown, because the user wrote them down.
type Values map[string]bool

// Add makes the values in the query of an address known.
func (v Values) Add(from *Address) {
	for part := range strings.SplitSeq(from.query, "&") {
		name, value, found := strings.Cut(part, "=")
		if !found {
			value = name
		}

		v[decode(value)] = true
	}

	v["#"+decode(from.fragment)] = true

	for part := range strings.SplitSeq(from.path, "/") {
		_, behind, _ := strings.Cut(part, ";")
		v[";"+decode(behind)] = true
	}
}

// Show writes the whole address. A value that is not known becomes ***, because a server can put a secret there.
// When there are no known values at all, not even an empty set, everything is shown.
func (v Values) Show(address *Address) string {
	shown := address.Origin() + v.path(address.path)

	if address.hasQuery {
		parts := strings.Split(address.query, "&")
		for index, part := range parts {
			parts[index] = v.part(part)
		}

		shown += "?" + strings.Join(parts, "&")
	}

	if address.fragment == "" {
		return shown
	}

	if v == nil || v["#"+decode(address.fragment)] {
		return shown + "#" + address.fragment
	}

	return shown + "#" + secret
}

// path hides the session that some servers write behind a semicolon.
func (v Values) path(path string) string {
	if v == nil || !strings.Contains(path, ";") {
		return path
	}

	parts := strings.Split(path, "/")
	for index, part := range parts {
		if name, behind, found := strings.Cut(part, ";"); found && !v[";"+decode(behind)] {
			parts[index] = name + ";" + secret
		}
	}

	return strings.Join(parts, "/")
}

func (v Values) part(part string) string {
	name, value, found := strings.Cut(part, "=")
	if !found {
		name, value = "", part
	}

	switch {
	case v == nil, value == "", v[decode(value)]:
		return part
	case found:
		return name + "=" + secret
	default:
		return secret
	}
}
