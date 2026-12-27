package look

import (
	"cmp"
	"context"
	"slices"

	"github.com/umpty/redirproof/internal/address"
	"github.com/umpty/redirproof/internal/page"
)

const (
	// mostTwice is how many pages of a run are asked for a second time.
	mostTwice = 60
	// slack is how much a guess about what two pages share can be off.
	slack = 0.1
)

// verdict says of a page that was asked for twice whether it is another one each time.
type verdict struct {
	key  string
	page *page.Page
	// self is which part of its text the page has in common with its second answer.
	self float64
	// stays tells that it is certainly one of its own, and changes that it is as new the second time as the others are.
	stays   bool
	changes bool
}

// AskTwice asks once more for pages that have the title and headline of others, and another text. When a page is as new the
// second time as the others are, the address changes nothing: it is one page with a list or a counter in it. When it is still
// what it was, it is a page of its own.
func (s *Survey) AskTwice(ctx context.Context, results []Result, parallel int) {
	spread(ctx, s.pick(gather(results)), parallel, func(ctx context.Context, at *address.Address) {
		var second *page.Page
		if fact, err := s.follow.Afresh(ctx, at); err == nil {
			second = fact.Page
		}

		s.lock.Lock()
		defer s.lock.Unlock()

		s.again[thing(at).Key()] = second
	})
}

// pick chooses the start pages that matter, and from each group in turn the page that is most like another.
func (s *Survey) pick(all groups) []address.Address {
	var (
		picked []address.Address
		places []*address.Address
	)

	rows := s.unsure(all)
	for _, row := range rows {
		places = append(places, s.startOf(row)...)
	}

	for turn := range compared {
		for _, row := range rows {
			if turn < len(row) {
				places = append(places, row[turn].place)
			}
		}
	}

	taken := map[string]bool{}

	for _, place := range places {
		key := thing(place).Key()
		if _, asked := s.again[key]; !asked && !taken[key] && len(s.again)+len(picked) < mostTwice {
			taken[key] = true

			picked = append(picked, *place)
		}
	}

	return picked
}

// startOf are the start pages with the title and headline of these pages.
func (s *Survey) startOf(row []member) []*address.Address {
	var places []*address.Address

	for index := range row {
		if start := s.starts[row[index].at.Origin()]; start != nil && sameHead(start.Last.Page, row[index].page) {
			places = append(places, &start.Place)
		}
	}

	return places
}

// unsure are the pages of each group that a second look can say something about, the largest group first.
func (s *Survey) unsure(all groups) [][]member {
	var rows [][]member

	for _, one := range all {
		if row := s.open(one, all); len(row) > 0 {
			rows = append(rows, row)
		}
	}

	slices.SortFunc(rows, func(one, other []member) int {
		return cmp.Or(cmp.Compare(len(other), len(one)), cmp.Compare(one[0].at.Key(), other[0].at.Key()))
	})

	return rows
}

func (s *Survey) open(same *group, all groups) []member {
	if !same.byHead {
		return nil
	}

	type near struct {
		member

		shares float64
	}

	var found []near

	for index := range same.some {
		one := &same.some[index]
		alone := len(all[shapeKey(one.page)].places) == 1

		if isRoot(one.at) || !alone || s.name(one.at, one.page) == page.FullName {
			continue
		}

		if others := s.namesOf(one, same); len(others) > 0 {
			found = append(found, near{*one, nearest(one.page, others)})
		}
	}

	slices.SortStableFunc(found, func(one, other near) int { return cmp.Compare(other.shares, one.shares) })

	row := make([]member, 0, len(found))
	for index := range found {
		row = append(row, found[index].member)
	}

	return row
}

// namesOf are the other pages with the same title and headline: of the map, the start page, and that of an error.
func (s *Survey) namesOf(one *member, same *group) []*page.Page {
	var others []*page.Page

	for index := range same.some {
		if other := &same.some[index]; other.at.Key() != one.at.Key() {
			others = append(others, other.page)
		}
	}

	origin := one.at.Origin()
	if start := s.starts[origin]; start != nil && sameHead(start.Last.Page, one.page) {
		others = append(others, start.Last.Page)
	}

	for index := range s.missing[origin] {
		if other := s.missing[origin][index].page; sameHead(other, one.page) {
			others = append(others, other)
		}
	}

	return others
}

func nearest(one *page.Page, others []*page.Page) float64 {
	most := 0.0
	for _, other := range others {
		most = max(most, one.Sketch.Shares(&other.Sketch))
	}

	return most
}

// staysItself tells whether what a page says outside its links and lists is the same twice, and not what another says.
func staysItself(first, second *page.Page, others []*page.Page) bool {
	most := 0.0
	for _, other := range others {
		most = max(most, first.Prose.Shares(&other.Prose))
	}

	return first.Words >= spoken && first.Prose.Shares(&second.Prose) > most+slack
}

// settle draws the conclusions from the second answers.
func (s *Survey) settle(all groups) {
	for _, same := range all {
		if !same.byHead {
			continue
		}

		for index := range same.some {
			one := &same.some[index]
			if second, asked := s.again[one.at.Key()]; asked {
				same.asked = append(same.asked, weigh(one, second, s.namesOf(one, same)))
			}
		}

		same.moving = map[string]*address.Address{}

		for index := range same.some {
			if one := &same.some[index]; same.changes(one.at.Key(), one.page) {
				same.moving[one.at.Key()] = one.at
			}
		}
	}
}

// weigh tells whether the second answer differs from the first as much as the others do.
func weigh(one *member, second *page.Page, others []*page.Page) verdict {
	said := verdict{key: one.at.Key(), page: one.page, self: 1, changes: true}

	if second == nil || !sameHead(one.page, second) {
		return said
	}

	// Of many others one is always a little nearer by chance.
	room := slack
	if len(others) >= several {
		room = 0
	}

	said.self = one.page.Sketch.Shares(&second.Sketch)
	said.stays = one.page.Shape == second.Shape || staysItself(one.page, second, others)
	said.changes = !said.stays && said.self <= nearest(one.page, others)+room

	return said
}

// changes tells whether a page is another one each time. One that was asked for only once is, when it is as much like a page
// that changes as that is like itself.
func (g groups) changes(at *address.Address, one *page.Page) bool {
	same := g[headOf(one)]
	if same == nil {
		return false
	}

	return same.changes(thing(at).Key(), one)
}

func (g *group) changes(own string, one *page.Page) bool {
	index := slices.IndexFunc(g.asked, func(other verdict) bool { return other.key == own })
	if index >= 0 && (g.asked[index].stays || g.asked[index].changes) {
		return g.asked[index].changes
	}

	return slices.ContainsFunc(g.asked, func(other verdict) bool {
		return other.changes && one.Sketch.Shares(&other.page.Sketch) >= other.self-slack
	})
}

// isStartAgain tells whether the start page is one that changes each time, and the page is as much like it as it is like itself.
func isStartAgain(first, second, one *page.Page) bool {
	if second == nil || second.Shape == first.Shape {
		return false
	}

	return nearest(one, []*page.Page{first, second}) >= first.Sketch.Shares(&second.Sketch)-slack
}
