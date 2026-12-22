package domain

import (
	"math"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/chemical-inventory-system/internal/platform/audit"
	"zenvosoft.com/chemical-inventory-system/internal/platform/fault"
	"zenvosoft.com/chemical-inventory-system/internal/platform/store"
)

// ContainerRow is a container with its names.
type ContainerRow struct {
	Numbers
	Container Container
	Chemical  Chemical
	Path      string
	End       time.Time // last day of use
	Ended     bool
	Soon      bool
	Kg        float64
}

// Percent is the filling level.
func (r ContainerRow) Percent() float64 {
	if r.Container.Full <= 0 {
		return 0
	}
	return r.Container.Qty / r.Container.Full * 100
}

func (b *book) row(c Container) ContainerRow {
	chem := b.chems[c.ChemicalID]
	now := time.Now()
	r := ContainerRow{Container: c, Chemical: chem, Path: b.path(c.LocationID), End: c.EndOfUse(chem), Kg: c.kg(chem.Density)}
	r.Ended = ended(r.End, now)
	r.Soon = !r.Ended && ended(r.End, now.AddDate(0, 0, b.set.ExpiryDays))
	return r
}

// Filter selects containers.
type Filter struct {
	Search   string
	Location int64  // with everything inside
	State    string // empty: in stock
}

// ContainerStates are the filters of the list.
var ContainerStates = []string{"expired", "ending soon", "missing", "empty", "closed"}

// Containers lists containers by code.
func (s *Service) Containers(f Filter) ([]ContainerRow, error) {
	q := strings.ToLower(strings.TrimSpace(f.Search))
	return view(s, func(tx *store.Tx) ([]ContainerRow, error) {
		b := s.book(tx)
		var out []ContainerRow
		for _, c := range s.containers.List(tx, nil) {
			r := b.row(c)
			ok := c.Status == InStock
			switch f.State {
			case "expired":
				ok = ok && r.Ended
			case "ending soon":
				ok = ok && r.Soon
			case "missing":
				ok = ok && !c.MissingAt.IsZero()
			case "empty":
				ok = c.Status == Empty
			case "closed":
				ok = c.Status == Disposed || c.Status == Lost
			}
			if !ok || (f.Location != 0 && !b.within(c.LocationID, f.Location)) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(c.Code+" "+r.Chemical.Name+" "+r.Chemical.CAS+" "+c.Lot+" "+c.Owner), q) {
				continue
			}
			out = append(out, r)
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Container.Code < out[j].Container.Code })
		return out, nil
	})
}

// MovementRow is a line of the history with names.
type MovementRow struct {
	Numbers
	Movement Movement
	From, To string
}

// ContainerView is everything shown on a container page.
type ContainerView struct {
	ContainerRow
	Group     Group
	Hazards   []Hazard
	Movements []MovementRow
}

func (b *book) hazardsOf(c Chemical) []Hazard {
	var out []Hazard
	for _, id := range c.HazardIDs {
		out = append(out, b.hazards[id])
	}
	return out
}

// Container loads a container page.
func (s *Service) Container(id int64) (ContainerView, error) {
	return view(s, func(tx *store.Tx) (ContainerView, error) {
		c, err := s.containers.Get(tx, id)
		if err != nil {
			return ContainerView{}, err
		}
		b := s.book(tx)
		v := ContainerView{ContainerRow: b.row(c)}
		v.Group, v.Hazards = b.groups[v.Chemical.GroupID], b.hazardsOf(v.Chemical)
		for _, m := range s.movements.List(tx, func(m Movement) bool { return m.ContainerID == id }) {
			v.Movements = append(v.Movements, MovementRow{Movement: m, From: b.path(m.FromID), To: b.path(m.ToID)})
		}
		sort.SliceStable(v.Movements, func(i, j int) bool { return v.Movements[i].Movement.ID > v.Movements[j].Movement.ID })
		return v, nil
	})
}

// FindContainer returns the ID of a container from its code.
func (s *Service) FindContainer(code string) (int64, error) {
	return view(s, func(tx *store.Tx) (int64, error) {
		c, ok := s.containers.First(tx, func(x Container) bool { return same(x.Code, code) })
		if !ok {
			return 0, store.ErrNotFound
		}
		return c.ID, nil
	})
}

// FindLocation returns the ID of a location from its code.
func (s *Service) FindLocation(code string) (int64, error) {
	return view(s, func(tx *store.Tx) (int64, error) {
		l, ok := s.locations.First(tx, func(x Location) bool { return same(x.Code, code) })
		if !ok {
			return 0, store.ErrNotFound
		}
		return l.ID, nil
	})
}

// FindChemical returns the ID of a chemical from its CAS number or name.
func (s *Service) FindChemical(text string) (int64, error) {
	return view(s, func(tx *store.Tx) (int64, error) {
		list := s.chemicals.List(tx, func(x Chemical) bool { return same(x.CAS, text) || same(x.Name, text) })
		if len(list) == 0 {
			return 0, store.ErrNotFound
		}
		for _, x := range list {
			if x.Status == Approved {
				return x.ID, nil
			}
		}
		return list[0].ID, nil
	})
}

// ChemicalRow is a chemical with its stock.
type ChemicalRow struct {
	Numbers
	Chemical   Chemical
	Group      Group
	Hazards    []Hazard
	Containers int
	Kg         float64
	SheetOld   bool
	Low        bool // below the reorder level
}

func (b *book) chemicalRows() []ChemicalRow {
	count, kg := map[int64]int{}, map[int64]float64{}
	for _, c := range b.stock {
		count[c.ChemicalID]++
		kg[c.ChemicalID] += c.kg(b.chems[c.ChemicalID].Density)
	}
	old := time.Now().AddDate(0, -b.set.SheetMonths, 0)
	var out []ChemicalRow
	for id, c := range b.chems {
		r := ChemicalRow{Chemical: c, Group: b.groups[c.GroupID], Hazards: b.hazardsOf(c), Containers: count[id], Kg: round(kg[id])}
		r.SheetOld = c.Status == Approved && c.SheetDate.Before(old)
		r.Low = c.Status == Approved && c.Reorder > 0 && r.Kg < c.Reorder
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Chemical, out[j].Chemical
		if !strings.EqualFold(a.Name, b.Name) {
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		return a.ID < b.ID
	})
	return out
}

// Chemicals lists chemicals by name.
func (s *Service) Chemicals(search, status string, hazard int64) ([]ChemicalRow, error) {
	q := strings.ToLower(strings.TrimSpace(search))
	return view(s, func(tx *store.Tx) ([]ChemicalRow, error) {
		var out []ChemicalRow
		for _, r := range s.book(tx).chemicalRows() {
			c := r.Chemical
			if (status == "" || c.Status == status) && (hazard == 0 || c.has(hazard)) && strings.Contains(strings.ToLower(c.Name+" "+c.CAS+" "+c.Supplier+" "+c.UN+" "+c.Statements), q) {
				out = append(out, r)
			}
		}
		return out, nil
	})
}

// ChemicalView is everything shown on a chemical page.
type ChemicalView struct {
	ChemicalRow
	Stock   []ContainerRow
	History []audit.Entry
}

// Chemical loads a chemical page.
func (s *Service) Chemical(id int64) (ChemicalView, error) {
	return view(s, func(tx *store.Tx) (ChemicalView, error) {
		var v ChemicalView
		if _, err := s.chemicals.Get(tx, id); err != nil {
			return v, err
		}
		b := s.book(tx)
		for _, r := range b.chemicalRows() {
			if r.Chemical.ID == id {
				v.ChemicalRow = r
			}
		}
		for _, c := range b.stock {
			if c.ChemicalID == id {
				v.Stock = append(v.Stock, b.row(c))
			}
		}
		// Use the container that ends first.
		sort.SliceStable(v.Stock, func(i, j int) bool {
			a, b := v.Stock[i].End, v.Stock[j].End
			if a.IsZero() != b.IsZero() {
				return b.IsZero()
			}
			return a.Before(b)
		})
		v.History = s.log.For(tx, "chemical", id)
		return v, nil
	})
}

// Place is the answer for one storage place.
type Place struct {
	Location Location
	Path     string
	Problems []string
	Has      bool // the chemical is already there
}

// Fit answers where a quantity of a chemical may be stored.
type Fit struct {
	Chemical Chemical
	Good     []Place
	Bad      []Place
}

// WhereToStore checks every storage place. With a location, only this one.
func (s *Service) WhereToStore(chemicalID int64, qty float64, unit string, location int64) (Fit, error) {
	return view(s, func(tx *store.Tx) (Fit, error) {
		b := s.book(tx)
		var v Fit
		var ok bool
		if v.Chemical, ok = b.chems[chemicalID]; !ok {
			return v, fault.Invalid("chemical_id", "Choose a chemical.")
		}
		if v.Chemical.GroupID == 0 {
			return v, fault.Invalid("chemical_id", "%s has no storage group yet.", v.Chemical.Name)
		}
		if _, ok := convert(qty, unit, "kg", v.Chemical.Density); !ok {
			return v, fault.Invalid("unit", "The density of %s is not known. Use kg or g.", v.Chemical.Name)
		}
		has := map[int64]bool{}
		for _, c := range b.stock {
			if c.ChemicalID == chemicalID {
				has[c.LocationID] = true
			}
		}
		for _, r := range b.tree() {
			if !r.Location.Active || !r.Location.Storage || (location != 0 && r.Location.ID != location) {
				continue
			}
			p := Place{Location: r.Location, Path: r.Path, Has: has[r.Location.ID], Problems: b.check(v.Chemical, qty, unit, r.Location.ID, nil)}
			if len(p.Problems) == 0 {
				v.Good = append(v.Good, p)
			} else {
				v.Bad = append(v.Bad, p)
			}
		}
		sort.SliceStable(v.Good, func(i, j int) bool { return v.Good[i].Has && !v.Good[j].Has })
		return v, nil
	})
}

// LimitView is the page of all limits.
type LimitView struct {
	Rows    []LimitRow
	Sums    []Sum
	Clashes []Clash
}

// Limits compares the stock with every limit.
func (s *Service) Limits() (LimitView, error) {
	return view(s, func(tx *store.Tx) (LimitView, error) {
		b := s.book(tx)
		return LimitView{b.limitRows(), b.sums(), b.clashes()}, nil
	})
}

// LocationView is everything shown on a location page.
type LocationView struct {
	Location Location
	Path     string
	Room     string
	Inside   []LocationRow
	Stock    []ContainerRow
	Limits   []LimitRow
	History  []audit.Entry
}

// Location loads a location page.
func (s *Service) Location(id int64) (LocationView, error) {
	return view(s, func(tx *store.Tx) (LocationView, error) {
		b := s.book(tx)
		l, ok := b.locs[id]
		if !ok {
			return LocationView{}, store.ErrNotFound
		}
		v := LocationView{Location: l, Path: b.path(id), History: s.log.For(tx, "location", id)}
		if r := b.room(id); r != 0 {
			v.Room = b.path(r)
		}
		for _, r := range b.tree() {
			if r.Location.ID != id && b.within(r.Location.ID, id) {
				v.Inside = append(v.Inside, r)
			}
		}
		for _, c := range b.stock {
			if b.within(c.LocationID, id) {
				v.Stock = append(v.Stock, b.row(c))
			}
		}
		sort.SliceStable(v.Stock, func(i, j int) bool {
			return v.Stock[i].Path+v.Stock[i].Chemical.Name < v.Stock[j].Path+v.Stock[j].Chemical.Name
		})
		for _, r := range b.limitRows() {
			if b.covers(r.Limit, id) {
				v.Limits = append(v.Limits, r)
			}
		}
		return v, nil
	})
}

// Danger is one chemical in one place on the emergency list.
type Danger struct {
	Numbers
	Chemical   Chemical
	Hazards    []Hazard
	Containers int
	Largest    string // largest container
	Kg         float64
	Litres     float64
	Missing    int // containers a stock count did not find
}

// Area is a storage place on the emergency list.
type Area struct {
	Numbers
	Location Location
	Path     string
	Name     string
	Items    []Danger
	Kg       float64
	Symbols  []string
}

// Emergency is the list for the fire brigade.
type Emergency struct {
	Numbers
	Settings Settings
	Where    string
	Areas    []Area
	Kg       float64
	At       time.Time
}

// Emergency lists what is stored where, largest amounts first. Missing
// containers are kept on the list, because they may still be there.
func (s *Service) Emergency(location int64) (Emergency, error) {
	return view(s, func(tx *store.Tx) (Emergency, error) {
		b := s.book(tx)
		v := Emergency{Settings: b.set, At: time.Now(), Where: "Whole site"}
		if location != 0 {
			if _, ok := b.locs[location]; !ok {
				return v, store.ErrNotFound
			}
			v.Where = b.path(location) + ", " + b.locs[location].Name
		}
		stock := map[int64]map[int64][]Container{}
		for _, c := range b.stock {
			if location != 0 && !b.within(c.LocationID, location) {
				continue
			}
			if stock[c.LocationID] == nil {
				stock[c.LocationID] = map[int64][]Container{}
			}
			stock[c.LocationID][c.ChemicalID] = append(stock[c.LocationID][c.ChemicalID], c)
		}
		for _, r := range b.tree() {
			if len(stock[r.Location.ID]) == 0 {
				continue
			}
			a := Area{Location: r.Location, Path: r.Path, Name: r.Location.Name}
			symbols := map[string]bool{}
			for id, list := range stock[r.Location.ID] {
				chem := b.chems[id]
				d := Danger{Chemical: chem, Hazards: b.hazardsOf(chem), Containers: len(list)}
				top := 0.0
				for _, c := range list {
					kg := c.kg(chem.Density)
					d.Kg += kg
					if full, _ := convert(c.Full, c.Unit, "kg", chem.Density); full > top {
						top, d.Largest = full, num(c.Full)+" "+c.Unit
					}
					if !c.MissingAt.IsZero() {
						d.Missing++
					}
				}
				d.Kg = round(d.Kg)
				if chem.State == Liquid {
					d.Litres, _ = convert(d.Kg, "kg", "L", chem.Density)
				}
				for _, h := range d.Hazards {
					if h.Symbol != "" {
						symbols[h.Symbol] = true
					}
				}
				a.Kg += d.Kg
				a.Items = append(a.Items, d)
			}
			for x := range symbols {
				a.Symbols = append(a.Symbols, x)
			}
			sort.Strings(a.Symbols)
			sort.SliceStable(a.Items, func(i, j int) bool {
				if a.Items[i].Kg != a.Items[j].Kg {
					return a.Items[i].Kg > a.Items[j].Kg
				}
				return a.Items[i].Chemical.Name < a.Items[j].Chemical.Name
			})
			a.Kg = round(a.Kg)
			v.Kg = round(v.Kg + a.Kg)
			v.Areas = append(v.Areas, a)
		}
		return v, nil
	})
}

// Dashboard is the overview of open work.
type Dashboard struct {
	Numbers
	Ready      bool
	Containers int
	Kg         float64
	Limits     []LimitRow // at or above the warning level
	Sums       []Sum
	Clashes    []Clash
	Expired    []ContainerRow
	Soon       []ContainerRow
	Missing    []ContainerRow
	Requests   []ChemicalRow
	Banned     []ChemicalRow // still in stock
	OldSheets  []ChemicalRow
	Low        []ChemicalRow
	Empties    int
}

// Dashboard loads the overview.
func (s *Service) Dashboard() (Dashboard, error) {
	return view(s, func(tx *store.Tx) (Dashboard, error) {
		b := s.book(tx)
		d := Dashboard{Ready: len(b.locs) > 0 && len(b.chems) > 0, Containers: len(b.stock), Clashes: b.clashes()}
		for _, r := range b.limitRows() {
			if r.Warn || r.Over {
				d.Limits = append(d.Limits, r)
			}
		}
		for _, x := range b.sums() {
			if x.Warn || x.Over {
				d.Sums = append(d.Sums, x)
			}
		}
		for _, c := range b.stock {
			r := b.row(c)
			d.Kg += r.Kg
			if r.Ended {
				d.Expired = append(d.Expired, r)
			}
			if r.Soon {
				d.Soon = append(d.Soon, r)
			}
			if !c.MissingAt.IsZero() {
				d.Missing = append(d.Missing, r)
			}
		}
		d.Kg = round(d.Kg)
		for _, r := range b.chemicalRows() {
			switch {
			case r.Chemical.Status == Requested:
				d.Requests = append(d.Requests, r)
			case r.Chemical.Status == Banned && r.Containers > 0:
				d.Banned = append(d.Banned, r)
			}
			if r.SheetOld {
				d.OldSheets = append(d.OldSheets, r)
			}
			if r.Low {
				d.Low = append(d.Low, r)
			}
		}
		d.Empties = s.containers.Count(tx, func(c Container) bool { return c.Status == Empty })
		return d, nil
	})
}

// Amount is the stock of a chemical over a period, in kg.
type Amount struct {
	Numbers
	Chemical Chemical
	Hazards  []Hazard
	Largest  float64
	LargeOn  time.Time
	Average  float64 // weighted by time
	Received float64
	Used     float64
	Waste    float64
	Lost     float64
	Now      float64 // at the end of the period
}

// Amounts calculates the largest and the average amount of each chemical. The
// average is the sum of (amount x time) divided by the time of the period.
func (s *Service) Amounts(from, to time.Time) ([]Amount, error) {
	return view(s, func(tx *store.Tx) ([]Amount, error) {
		b := s.book(tx)
		if now := time.Now(); to.After(now) {
			to = now
		}
		if !to.After(from) {
			return nil, nil
		}
		moves := map[int64][]Movement{}
		for _, m := range s.movements.List(tx, func(m Movement) bool { return m.At.Before(to) }) {
			moves[m.ChemicalID] = append(moves[m.ChemicalID], m)
		}
		var out []Amount
		for id, list := range moves {
			sort.SliceStable(list, func(i, j int) bool { return list[i].At.Before(list[j].At) })
			a := Amount{Chemical: b.chems[id], Hazards: b.hazardsOf(b.chems[id]), LargeOn: from}
			level, last, area := 0.0, from, 0.0
			active := false
			for _, m := range list {
				if m.At.Before(from) {
					level = round(level + m.Kg)
					a.Largest = level
					continue
				}
				area += level * m.At.Sub(last).Hours()
				last, level = m.At, round(level+m.Kg)
				if level > a.Largest {
					a.Largest, a.LargeOn = level, m.At
				}
				active = true
				switch m.Kind {
				case Received:
					a.Received += m.Kg
				case Used, Emptied, Corrected:
					a.Used -= m.Kg
				case DisposedOf:
					a.Waste -= m.Kg
				case WrittenOff:
					a.Lost -= m.Kg
				}
			}
			area += level * to.Sub(last).Hours()
			a.Average, a.Now = area/to.Sub(from).Hours(), level
			if a.Average >= 0.001 {
				a.Average = math.Round(a.Average*1000) / 1000 // whole grams
			}
			if active || level > 0 {
				out = append(out, a)
			}
		}
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Largest != out[j].Largest {
				return out[i].Largest > out[j].Largest
			}
			return out[i].Chemical.Name < out[j].Chemical.Name
		})
		return out, nil
	})
}

// CountRow is a stock count in a list.
type CountRow struct {
	Count Count
	Path  string
}

// Accuracy = containers found in the recorded place / containers expected or
// found in the wrong place x 100.
func (r CountRow) Accuracy() float64 {
	if r.Count.Expected == 0 {
		return 0
	}
	return float64(r.Count.Expected-r.Count.Missing-r.Count.Misplaced) / float64(r.Count.Expected) * 100
}

// Counts lists stock counts, newest first.
func (s *Service) Counts() ([]CountRow, error) {
	return view(s, func(tx *store.Tx) ([]CountRow, error) {
		b := s.book(tx)
		var out []CountRow
		for _, c := range s.counts.List(tx, nil) {
			out = append(out, CountRow{c, b.path(c.LocationID)})
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Count.ID > out[j].Count.ID })
		return out, nil
	})
}

// CountView is a stock count with what is seen and what is still to find.
type CountView struct {
	CountRow
	Places []LocationRow
	Seen   []ContainerRow
	Open   []ContainerRow
}

// StockCount loads a count page.
func (s *Service) StockCount(id int64) (CountView, error) {
	return view(s, func(tx *store.Tx) (CountView, error) {
		c, err := s.counts.Get(tx, id)
		if err != nil {
			return CountView{}, err
		}
		b := s.book(tx)
		v := CountView{CountRow: CountRow{c, b.path(c.LocationID)}}
		for _, r := range b.tree() {
			if r.Location.Storage && r.Location.Active && b.within(r.Location.ID, c.LocationID) {
				v.Places = append(v.Places, r)
			}
		}
		seen := map[int64]bool{}
		for _, x := range s.seen.List(tx, func(x Seen) bool { return x.CountID == id }) {
			seen[x.ContainerID] = true
			k, err := s.containers.Get(tx, x.ContainerID)
			if err != nil {
				return v, err
			}
			v.Seen = append(v.Seen, b.row(k))
		}
		if c.Status == CountOpen {
			for _, k := range b.stock {
				if !seen[k.ID] && b.within(k.LocationID, c.LocationID) {
					v.Open = append(v.Open, b.row(k))
				}
			}
		}
		return v, nil
	})
}
