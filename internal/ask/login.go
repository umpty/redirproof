package ask

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/umpty/redirproof/internal/address"
)

// ErrLogin means that a file with logins cannot be used. The errors never show what is in it.
var ErrLogin = errors.New("write one login on each line, as in https://www.example.com name:password")

// Login is a name and a password for one site.
type Login struct {
	User     string
	Password string
}

// Logins are the logins by the origin of the only site that gets them.
type Logins map[string]Login

// ReadLogins reads a file with one site and one login on each line.
func ReadLogins(from io.Reader) (Logins, []address.Address, error) {
	logins := Logins{}
	sites := []address.Address{}
	lines := bufio.NewScanner(from)

	for number := 1; lines.Scan(); number++ {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		place, secret, _ := strings.Cut(line, " ")
		user, password, found := strings.Cut(strings.TrimSpace(secret), ":")

		site, err := address.Parse(place)
		if err != nil || !found || site.Written() != site.Origin()+"/" {
			return nil, nil, fmt.Errorf("line %d: %w", number, ErrLogin)
		}

		if _, twice := logins[site.Origin()]; twice {
			return nil, nil, fmt.Errorf("line %d: a second login for the same site: %w", number, ErrLogin)
		}

		logins[site.Origin()] = Login{user, password}
		sites = append(sites, site)
	}

	if err := lines.Err(); err != nil {
		return nil, nil, fmt.Errorf("read: %w", err)
	}

	if len(sites) == 0 {
		return nil, nil, ErrLogin
	}

	return logins, sites, nil
}
