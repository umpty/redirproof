package sheet

import (
	"errors"
	"regexp"
	"strings"
	"sync"
)

var (
	errStar = errors.New("a rule for many addresses, with a * in the place of a name: write out every address that it is for, " +
		"such as those of the old sitemap. When the * is really in the address, write it as %2A")
	errHolder = errors.New("a rule for many addresses, with a name such as :slug or {id} in the place of a value: write out every address " +
		"with its own value. When the sign is really in the address, write : as %3A and { as %7B")
	errExpression = errors.New("a rule for many addresses, with a regular expression in it: write out every address that it is for. " +
		"When the signs are really in the address, write ( as %28, [ as %5B and . as %2E")
	errCopied = errors.New("a rule for many addresses: the new one takes a part of the old one with $1 or :splat. Write out each old address " +
		"with its own new one. When the sign is really in the address, write $ as %24 and : as %3A")
)

type sign struct {
	pattern *regexp.Regexp
	fault   error
}

// signs are the ways in which servers write a rule for many addresses. Asking for such a text would test nothing. Single
// signs are in real addresses too, such as St.+Gallen, asp(.net) and C*-algebra, so only what is certainly a rule counts.
//
//nolint:gochecknoglobals // they never change
var signs = sync.OnceValue(func() []sign {
	return []sign{
		{regexp.MustCompile(`(\.\*|/\.\+|\(\.[*+]\)|\(\?[:=!<iP]|\[(\^|0-9|[aA]-[zZ])[^\]]*\]|\\[dDwWsS./-]|^\^)`), errExpression},
		{regexp.MustCompile(`/\*([/?.]|$)|=\*(&|$)`), errStar},
		{regexp.MustCompile(`/:splat\b|/\$\d([/?]|$)|\$\{\w+\}`), errCopied},
		{regexp.MustCompile(`/:[a-z_]+([/?]|$)|\{[A-Za-z_]\w*\}|<\w+>`), errHolder},
	}
})

// isRule tells whether a line is a rule of a server, and what to do then.
func isRule(old, target string) error {
	for _, sign := range signs() {
		// What stands in both addresses was not copied from one to the other.
		if errors.Is(sign.fault, errCopied) && strings.Contains(old, sign.pattern.FindString(target)) && sign.pattern.MatchString(target) {
			continue
		}

		if sign.pattern.MatchString(old) || sign.pattern.MatchString(target) {
			return sign.fault
		}
	}

	return nil
}
