package domain

import (
	"fmt"
	"sort"
	"strings"

	"zenvosoft.com/chemical-inventory-system/internal/platform/store"
)

// book is the present stock with sums by limit, built once per request.
type book struct {
	set     Settings
	chems   map[int64]Chemical
	locs    map[int64]Location
	groups  map[int64]Group
	hazards map[int64]Hazard
	limits  []Limit
	pairs   []Pair
	stock   []Container
	top     int                     // highest container number in use
	sum     map[int64]float64       // amount by limit
	share   map[string]float64      // sum of shares by location and name
	guessed map[int64]bool          // limits in L with stock of unknown density
	inPlace map[int64]map[int64]int // containers by place and storage group
	inRoom  map[int64]map[int64]int // containers by room and storage group
}

func byID[T any, P row[T]](tx *store.Tx, t *store.Table[T, P]) map[int64]T {
	out := map[int64]T{}
	for _, v := range t.List(tx, nil) {
		out[P(&v).GetMeta().ID] = v
	}
	return out
}

func (s *Service) book(tx *store.Tx) *book {
	b := &book{set: s.config(tx), chems: byID(tx, s.chemicals), locs: byID(tx, s.locations), groups: byID(tx, s.groups), hazards: byID(tx, s.hazards),
		limits: s.limits.List(tx, nil), pairs: s.pairs.List(tx, nil),
		stock: s.containers.List(tx, func(c Container) bool { return c.Status == InStock }),
		sum:   map[int64]float64{}, share: map[string]float64{}, guessed: map[int64]bool{}, inPlace: map[int64]map[int64]int{}, inRoom: map[int64]map[int64]int{}}
	for _, c := range b.stock {
		b.put(c, 1)
	}
	return b
}

// put adds a container to the sums, or takes it out with sign -1.
func (b *book) put(c Container, sign int) {
	chem := b.chems[c.ChemicalID]
	for _, l := range b.limits {
		if b.covers(l, c.LocationID) && b.matches(l, chem) {
			v, sure := b.amount(l, chem, c.Qty, c.Unit)
			b.sum[l.ID] = round(b.sum[l.ID] + float64(sign)*v)
			if !sure {
				b.guessed[l.ID] = true
			}
		}
	}
	for key, v := range b.shares(chem, c.Qty, c.Unit, c.LocationID) {
		b.share[key] += float64(sign) * v
	}
	add := func(m map[int64]map[int64]int, at int64) {
		if m[at] == nil {
			m[at] = map[int64]int{}
		}
		m[at][chem.GroupID] += sign
	}
	add(b.inPlace, c.LocationID)
	if room := b.room(c.LocationID); room != 0 {
		add(b.inRoom, room)
	}
}

// chain lists a location and everything it is in.
func (b *book) chain(id int64) []int64 {
	var out []int64
	for id != 0 && len(out) < 20 {
		out = append(out, id)
		id = b.locs[id].ParentID
	}
	return out
}

func (b *book) within(id, area int64) bool {
	for _, x := range b.chain(id) {
		if x == area {
			return true
		}
	}
	return false
}

func (b *book) room(id int64) int64 {
	for _, x := range b.chain(id) {
		if b.locs[x].Room {
			return x
		}
	}
	return 0
}

// path names a location from the outside to the inside.
func (b *book) path(id int64) string {
	var out []string
	for _, x := range b.chain(id) {
		out = append([]string{b.locs[x].Code}, out...)
	}
	return strings.Join(out, " / ")
}

func (b *book) covers(l Limit, at int64) bool { return l.LocationID == 0 || b.within(at, l.LocationID) }

func (b *book) matches(l Limit, c Chemical) bool {
	switch {
	case l.ChemicalID != 0:
		return l.ChemicalID == c.ID
	case l.GroupID != 0:
		return l.GroupID == c.GroupID
	}
	return c.has(l.HazardID)
}

// amount converts to the unit of the limit. A solid without a density counts
// as 1 L per kg in a limit in litres; sure is false then.
func (b *book) amount(l Limit, c Chemical, qty float64, unit string) (v float64, sure bool) {
	if v, ok := convert(qty, unit, l.Unit, c.Density); ok {
		return v, true
	}
	v, _ = convert(qty, unit, l.Unit, 1)
	return v, false
}

func shareKey(l Limit) string { return fmt.Sprint(l.LocationID, " ", strings.ToLower(l.Together)) }

// shares returns the share of a quantity in every group of limits that are
// counted together: quantity / limit. If a chemical falls under several limits
// of a group, the largest share counts.
func (b *book) shares(c Chemical, qty float64, unit string, at int64) map[string]float64 {
	out := map[string]float64{}
	for _, l := range b.limits {
		if l.Together != "" && b.covers(l, at) && b.matches(l, c) {
			v, _ := b.amount(l, c, qty, unit)
			out[shareKey(l)] = max(out[shareKey(l)], v/l.Max)
		}
	}
	return out
}

func (b *book) limitName(l Limit) string {
	what := ""
	switch {
	case l.ChemicalID != 0:
		what = b.chems[l.ChemicalID].Name
	case l.GroupID != 0:
		what = "storage group " + b.groups[l.GroupID].Code
	default:
		what = b.hazards[l.HazardID].Name
	}
	where := "whole site"
	if l.LocationID != 0 {
		where = b.path(l.LocationID)
	}
	return what + ", " + where
}

// check lists the rules that would be broken by putting a quantity in a place.
// moved is the container when it is already in stock elsewhere.
func (b *book) check(c Chemical, qty float64, unit string, at int64, moved *Container) []string {
	if moved != nil {
		b.put(*moved, -1)
		defer b.put(*moved, 1)
	}
	var out []string
	inside := func(l Limit) bool { return moved != nil && b.covers(l, moved.LocationID) }
	done := map[string]bool{}
	for _, l := range b.limits {
		if !b.covers(l, at) || !b.matches(l, c) || inside(l) {
			continue // a move inside the same area changes nothing there
		}
		v, _ := b.amount(l, c, qty, unit)
		if after := b.sum[l.ID] + v; after > l.Max+eps {
			out = append(out, fmt.Sprintf("Limit for %s: %s %s would be there, allowed are %s %s.", b.limitName(l), num(after), l.Unit, num(l.Max), l.Unit))
		}
		if key := shareKey(l); l.Together != "" && !done[key] {
			done[key] = true
			if after := b.share[key] + b.shares(c, qty, unit, at)[key]; after > 1+eps {
				out = append(out, fmt.Sprintf("Limits counted together (%s): %s%% of the allowed amount would be used.", l.Together, num(after*100)))
			}
		}
	}
	for _, p := range b.pairs {
		other := int64(0)
		switch c.GroupID {
		case p.A:
			other = p.B
		case p.B:
			other = p.A
		default:
			continue
		}
		where, there := "place", b.inPlace[at][other]
		if room := b.room(at); there == 0 && p.Scope == SameRoom && room != 0 {
			where, there = "room", b.inRoom[room][other]
		}
		if there > 0 {
			out = append(out, fmt.Sprintf("Storage group %s must not be in the same %s as group %s (%s). Containers of that group there: %d.", b.groups[c.GroupID].Code, where, b.groups[other].Code, b.groups[other].Name, there))
		}
	}
	return out
}

// LimitRow is a limit with its present use.
type LimitRow struct {
	Numbers
	Limit   Limit
	Name    string
	Used    float64
	Share   float64 // percent
	Warn    bool
	Over    bool
	Guessed bool
}

func (b *book) limitRows() []LimitRow {
	var out []LimitRow
	for _, l := range b.limits {
		r := LimitRow{Limit: l, Name: b.limitName(l), Used: b.sum[l.ID], Guessed: b.guessed[l.ID]}
		r.Share = r.Used / l.Max * 100
		r.Over = r.Used > l.Max+eps
		r.Warn = !r.Over && r.Share >= b.set.WarnPercent
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Share > out[j].Share })
	return out
}

// Sum is a group of limits that are counted together.
type Sum struct {
	Name, Where string
	Share       float64 // percent
	Over, Warn  bool
}

func (b *book) sums() []Sum {
	var out []Sum
	seen := map[string]bool{}
	for _, l := range b.limits {
		key := shareKey(l)
		if l.Together == "" || seen[key] {
			continue
		}
		seen[key] = true
		s := Sum{Name: l.Together, Where: "whole site", Share: b.share[key] * 100}
		if l.LocationID != 0 {
			s.Where = b.path(l.LocationID)
		}
		s.Over = b.share[key] > 1+eps
		s.Warn = !s.Over && s.Share >= b.set.WarnPercent
		out = append(out, s)
	}
	return out
}

// Clash is a pair of storage groups that are together now although they must
// be kept apart.
type Clash struct {
	Where, A, B string
	Place       Location
	Basis       string
}

func (b *book) clashes() []Clash {
	var out []Clash
	find := func(m map[int64]map[int64]int, scopes ...string) {
		for at, groups := range m {
			for _, p := range b.pairs {
				ok := false
				for _, x := range scopes {
					ok = ok || p.Scope == x
				}
				if ok && groups[p.A] > 0 && groups[p.B] > 0 && (p.A != p.B || groups[p.A] > 1) {
					out = append(out, Clash{Where: b.path(at), A: b.groups[p.A].Code + " " + b.groups[p.A].Name, B: b.groups[p.B].Code + " " + b.groups[p.B].Name, Place: b.locs[at], Basis: p.Basis})
				}
			}
		}
	}
	find(b.inPlace, SamePlace)
	find(b.inRoom, SameRoom)
	// Places outside any room still follow the room rules for the place itself.
	for at := range b.inPlace {
		if b.room(at) == 0 {
			find(map[int64]map[int64]int{at: b.inPlace[at]}, SameRoom)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Where+out[i].A < out[j].Where+out[j].A })
	return out
}
