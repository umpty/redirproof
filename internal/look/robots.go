package look

import (
	"context"
	"net/http"
	"slices"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/page"
)

const (
	robotsPath = "/robots.txt"
	googlebot  = "googlebot"
)

// AskRobots reads the robots.txt of every host on the ways. A search engine that may not ask for an old address never
// finds out that it moved.
func (s *Survey) AskRobots(ctx context.Context, results []Result, parallel int) {
	seen := map[string]bool{}

	var files []address.Address

	for index := range results {
		for _, place := range results[index].places() {
			if origin := place.Origin(); !seen[origin] {
				seen[origin] = true
				file := place.With(robotsPath)
				files = append(files, file.ReplaceQuery(""))
			}
		}
	}

	spread(ctx, files, parallel, s.readRobots)
}

// places are the addresses on the way that answered.
func (r *Result) places() []*address.Address {
	if r.Way == nil {
		return nil
	}

	places := make([]*address.Address, 0, len(r.Way.Hops)+1)
	for index := range r.Way.Hops {
		places = append(places, &r.Way.Hops[index].From)
	}

	if r.Way.End == Arrived {
		places = append(places, &r.Way.Place)
	}

	return places
}

func (s *Survey) readRobots(ctx context.Context, file *address.Address) {
	robot := ask.Robot()

	way, err := s.follow.Follow(ctx, file, &robot)

	s.lock.Lock()
	defer s.lock.Unlock()

	switch {
	case err != nil:
		s.silent[file.Origin()] = "the run was stopped"
	case way.End == Failed:
		s.silent[file.Origin()] = way.Last.Failure.Text
	case way.End == Outside:
		s.silent[file.Origin()] = "it leads to a host that is not in the map"
	case way.End == Arrived && way.Last.Status >= http.StatusInternalServerError:
		s.silent[file.Origin()] = "it answers with an error of the server"
	case way.End == Arrived && way.Last.Robots != nil:
		s.robots[file.Origin()] = way.Last.Robots
	}
}

// closed says which address on the way is closed for search engines.
func (s *Survey) closed(result *Result, values address.Values) {
	for index, place := range result.places() {
		shown := ""
		if index > 0 {
			shown = values.Show(place)
		}

		if reason, silent := s.silent[place.Origin()]; silent && result.Way.End != Failed {
			result.about(Unanswered, shown, "may be closed for search engines: "+robotsPath+" gave no answer: "+reason)
		}

		if rules, known := s.robots[place.Origin()]; known && !rules.Allows(place) {
			result.about(RobotsKind, shown, "is closed for search engines by "+robotsPath)
		}
	}
}

func (r *Result) about(kind Kind, place, text string) {
	finding := Finding{Kind: kind, Place: place, Text: text}
	if !slices.Contains(r.Findings, finding) {
		r.Findings = append(r.Findings, finding)
		arrange(r.Findings)
	}
}

func readRobots(body []byte) *page.Robots { return page.ReadRobots(body, googlebot) }
