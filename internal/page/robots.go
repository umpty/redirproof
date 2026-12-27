package page

import (
	"strings"

	"github.com/umpty/redirproof/internal/address"
)

const (
	// longestRobots is how much of robots.txt counts. RFC 9309 asks for at least this.
	longestRobots = 500 << 10
	anywhere      = "https://a"
)

// Robots are the rules of a robots.txt that count for the robot of a search engine.
type Robots struct {
	rules []rule
}

type rule struct {
	path  string
	allow bool
}

// groups are the rules of a file while it is read.
type groups struct {
	robot    string
	names    []string
	own, all []rule
	found    bool
	inRules  bool
}

// ReadRobots reads a robots.txt as RFC 9309 says: the group for the robot, or else the one for everybody.
func ReadRobots(body []byte, robot string) *Robots {
	read := &groups{robot: robot}

	for line := range strings.Lines(string(body[:min(len(body), longestRobots)])) {
		line, _, _ = strings.Cut(strings.TrimPrefix(line, "\ufeff"), "#")
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)

		switch strings.ToLower(strings.TrimSpace(field)) {
		case "user-agent":
			read.name(value)
		case "allow":
			read.add(rule{normal(value), true})
		case "disallow":
			read.add(rule{normal(value), false})
		}
	}

	if read.found {
		return &Robots{read.own}
	}

	return &Robots{read.all}
}

func (g *groups) name(robot string) {
	if g.inRules {
		g.names, g.inRules = nil, false
	}

	// Googlebot/2.1 means googlebot.
	robot = strings.ToLower(robot)
	if end := strings.IndexFunc(robot, endsName); end >= 0 {
		robot = robot[:end]
	}

	g.names = append(g.names, robot)
	g.found = g.found || robot == g.robot
}

func endsName(letter rune) bool {
	return (letter < 'a' || letter > 'z') && !strings.ContainsRune("*-_", letter)
}

func (g *groups) add(one rule) {
	g.inRules = true

	if one.path == "" {
		return
	}

	for _, name := range g.names {
		switch name {
		case g.robot:
			g.own = append(g.own, one)
		case "*":
			g.all = append(g.all, one)
		}
	}
}

// Allows tells whether the robot may ask for an address. The longest rule wins, and of two equal ones the friendly one.
func (r *Robots) Allows(at *address.Address) bool {
	path := at.Path()
	if query, asks := at.Query(); asks {
		path += "?" + query
	}

	path = normal(path)
	longest, allowed := -1, true

	for _, one := range r.rules {
		if len(one.path) < longest || !matches(one.path, path) {
			continue
		}

		allowed = one.allow || allowed && len(one.path) == longest
		longest = len(one.path)
	}

	return allowed || path == "/robots.txt"
}

func normal(path string) string {
	if !strings.HasPrefix(path, "/") {
		return path
	}

	at, err := address.Parse(anywhere + path)
	if err != nil {
		return path
	}

	return strings.TrimPrefix(at.Key(), anywhere)
}

// matches knows * for any text and $ for the end.
func matches(pattern, path string) bool {
	pattern, atEnd := strings.CutSuffix(pattern, "$")
	parts := strings.Split(pattern, "*")

	if !strings.HasPrefix(path, parts[0]) {
		return false
	}

	path = path[len(parts[0]):]

	for index, part := range parts[1:] {
		if atEnd && index == len(parts)-2 {
			return strings.HasSuffix(path, part)
		}

		place := strings.Index(path, part)
		if place < 0 {
			return false
		}

		path = path[place+len(part):]
	}

	return !atEnd || path == ""
}
