package domain

import (
	"sort"
	"strings"
	"time"

	"zenvosoft.com/chemical-inventory-system/internal/platform/audit"
	"zenvosoft.com/chemical-inventory-system/internal/platform/fault"
	"zenvosoft.com/chemical-inventory-system/internal/platform/store"
)

// Service is the entry point to all inventory operations.
type Service struct {
	db         *store.DB
	log        *audit.Log
	settings   *store.Table[Settings, *Settings]
	hazards    *store.Table[Hazard, *Hazard]
	groups     *store.Table[Group, *Group]
	pairs      *store.Table[Pair, *Pair]
	locations  *store.Table[Location, *Location]
	limits     *store.Table[Limit, *Limit]
	chemicals  *store.Table[Chemical, *Chemical]
	containers *store.Table[Container, *Container]
	movements  *store.Table[Movement, *Movement]
	counts     *store.Table[Count, *Count]
	seen       *store.Table[Seen, *Seen]
}

// New registers the tables.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, log: log,
		settings:   store.NewTable[Settings](db, "settings"),
		hazards:    store.NewTable[Hazard](db, "hazards"),
		groups:     store.NewTable[Group](db, "groups"),
		pairs:      store.NewTable[Pair](db, "pairs"),
		locations:  store.NewTable[Location](db, "locations"),
		limits:     store.NewTable[Limit](db, "limits"),
		chemicals:  store.NewTable[Chemical](db, "chemicals"),
		containers: store.NewTable[Container](db, "containers"),
		movements:  store.NewTable[Movement](db, "movements"),
		counts:     store.NewTable[Count](db, "counts"),
		seen:       store.NewTable[Seen](db, "seen"),
	}
}

func (s *Service) config(tx *store.Tx) Settings {
	if v, ok := s.settings.First(tx, nil); ok {
		return v
	}
	return DefaultSettings()
}

// view reads one value in its own transaction.
func view[T any](s *Service, fn func(tx *store.Tx) (T, error)) (T, error) {
	var out T
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		out, err = fn(tx)
		return err
	})
	return out, err
}

type row[T any] interface {
	*T
	GetMeta() *store.Meta
}

// save inserts or updates a record and writes the audit entry.
func save[T any, P row[T]](s *Service, tx *store.Tx, t *store.Table[T, P], v P, actor, entity, text string) error {
	m := v.GetMeta()
	action := "changed"
	if m.ID == 0 {
		action = "created"
		if err := t.Insert(tx, v); err != nil {
			return err
		}
	} else {
		old, err := t.Get(tx, m.ID)
		if err != nil {
			return err
		}
		*m = *P(&old).GetMeta()
		if err := t.Update(tx, v); err != nil {
			return err
		}
	}
	return s.log.Add(tx, actor, action, entity, m.ID, text)
}

// Settings returns the site rules.
func (s *Service) Settings() (Settings, error) {
	return view(s, func(tx *store.Tx) (Settings, error) { return s.config(tx), nil })
}

// SaveSettings stores the site rules.
func (s *Service) SaveSettings(actor string, v Settings) error {
	return s.db.Update(func(tx *store.Tx) error {
		if old, ok := s.settings.First(tx, nil); ok {
			v.ID = old.ID
		}
		return save(s, tx, s.settings, &v, actor, "settings", "Site data")
	})
}

// PairRow is a separation rule with its groups.
type PairRow struct {
	Pair Pair
	A, B Group
}

// Rules is everything on the page of storage rules.
type Rules struct {
	Settings Settings
	Hazards  []Hazard
	Groups   []Group
	Pairs    []PairRow
}

// Rules loads hazard classes, storage groups and separation rules.
func (s *Service) Rules() (Rules, error) {
	return view(s, func(tx *store.Tx) (Rules, error) {
		v := Rules{Settings: s.config(tx), Hazards: s.hazards.List(tx, nil), Groups: s.groups.List(tx, nil)}
		groups := byID(tx, s.groups)
		for _, p := range s.pairs.List(tx, nil) {
			v.Pairs = append(v.Pairs, PairRow{p, groups[p.A], groups[p.B]})
		}
		sort.SliceStable(v.Hazards, func(i, j int) bool { return v.Hazards[i].Code < v.Hazards[j].Code })
		sort.SliceStable(v.Groups, func(i, j int) bool { return v.Groups[i].Code < v.Groups[j].Code })
		return v, nil
	})
}

// SaveHazard adds or changes a hazard class.
func (s *Service) SaveHazard(actor string, v Hazard) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.hazards.First(tx, func(x Hazard) bool { return x.ID != v.ID && same(x.Code, v.Code) }); dup {
			return fault.Invalid("code", "Hazard class %s already exists.", v.Code)
		}
		return save(s, tx, s.hazards, &v, actor, "hazard class", v.Code+" "+v.Name)
	})
}

// SaveGroup adds or changes a storage group.
func (s *Service) SaveGroup(actor string, v Group) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.groups.First(tx, func(x Group) bool { return x.ID != v.ID && same(x.Code, v.Code) }); dup {
			return fault.Invalid("code", "Storage group %s already exists.", v.Code)
		}
		return save(s, tx, s.groups, &v, actor, "storage group", v.Code+" "+v.Name)
	})
}

// AddPair adds a separation rule, or changes the scope of the same pair.
func (s *Service) AddPair(actor string, v Pair) error {
	return s.db.Update(func(tx *store.Tx) error {
		a, errA := s.groups.Get(tx, v.A)
		b, errB := s.groups.Get(tx, v.B)
		if errA != nil || errB != nil {
			return fault.Invalid("", "Choose two storage groups.")
		}
		if v.A == v.B {
			return fault.Invalid("", "Choose two different storage groups.")
		}
		if old, ok := s.pairs.First(tx, func(x Pair) bool { return x.joins(v.A, v.B) }); ok {
			v.ID = old.ID
		}
		return save(s, tx, s.pairs, &v, actor, "separation rule", a.Code+" and "+b.Code+": not in the same "+v.Scope)
	})
}

// DeletePair removes a separation rule.
func (s *Service) DeletePair(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.pairs.Get(tx, id)
		if err != nil {
			return err
		}
		if err := s.pairs.Delete(tx, id); err != nil {
			return err
		}
		a, _ := s.groups.Get(tx, v.A)
		b, _ := s.groups.Get(tx, v.B)
		return s.log.Add(tx, actor, "deleted", "separation rule", id, a.Code+" and "+b.Code)
	})
}

// Limit loads one limit.
func (s *Service) Limit(id int64) (Limit, error) {
	return view(s, func(tx *store.Tx) (Limit, error) { return s.limits.Get(tx, id) })
}

// SaveLimit adds or changes a limit.
func (s *Service) SaveLimit(actor string, v Limit) error {
	n := 0
	for _, id := range []int64{v.HazardID, v.GroupID, v.ChemicalID} {
		if id != 0 {
			n++
		}
	}
	if n != 1 {
		return fault.Invalid("hazard_id", "Choose one of hazard class, storage group or chemical.")
	}
	if v.Max <= 0 {
		return fault.Invalid("max", "The limit must be above zero.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		if v.LocationID != 0 {
			if _, err := s.locations.Get(tx, v.LocationID); err != nil {
				return fault.Invalid("location_id", "Choose a location.")
			}
		}
		if _, dup := s.limits.First(tx, func(x Limit) bool {
			return x.ID != v.ID && x.LocationID == v.LocationID && x.HazardID == v.HazardID && x.GroupID == v.GroupID && x.ChemicalID == v.ChemicalID && x.Unit == v.Unit && same(x.Together, v.Together)
		}); dup {
			return fault.Invalid("max", "This limit already exists. Change it instead.")
		}
		return save(s, tx, s.limits, &v, actor, "limit", s.book(tx).limitName(v)+": "+num(v.Max)+" "+v.Unit)
	})
}

// DeleteLimit removes a limit.
func (s *Service) DeleteLimit(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.limits.Get(tx, id)
		if err != nil {
			return err
		}
		if err := s.limits.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "deleted", "limit", id, s.book(tx).limitName(v)+": "+num(v.Max)+" "+v.Unit)
	})
}

// SaveLocation adds or changes a location.
func (s *Service) SaveLocation(actor string, v Location) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.locations.First(tx, func(x Location) bool { return x.ID != v.ID && same(x.Code, v.Code) }); dup {
			return fault.Invalid("code", "Location %s already exists.", v.Code)
		}
		b := s.book(tx)
		if v.ParentID != 0 {
			if _, ok := b.locs[v.ParentID]; !ok {
				return fault.Invalid("parent_id", "Choose a location.")
			}
			if v.ID != 0 && b.within(v.ParentID, v.ID) {
				return fault.Invalid("parent_id", "A location cannot be inside itself.")
			}
			if len(b.chain(v.ParentID)) >= 8 {
				return fault.Invalid("parent_id", "Locations can be at most 8 levels deep.")
			}
		}
		if v.ID != 0 {
			for _, c := range b.stock {
				if c.LocationID == v.ID && (!v.Storage || !v.Active) {
					return fault.Invalid("storage", "Containers are still here. Move them first.")
				}
			}
			if !v.Active && s.locations.Count(tx, func(x Location) bool { return x.ParentID == v.ID && x.Active }) > 0 {
				return fault.Invalid("active", "Locations inside this one are still active.")
			}
			// A new parent or room mark must not create a hidden problem.
			old := b.locs[v.ID]
			if old.ParentID != v.ParentID || old.Room != v.Room {
				if err := save(s, tx, s.locations, &v, actor, "location", v.Label()); err != nil {
					return err
				}
				before, after := len(b.clashes()), len(s.book(tx).clashes())
				if after > before {
					return fault.Invalid("parent_id", "Storage groups that must be kept apart would then be in the same room.")
				}
				return nil
			}
		}
		return save(s, tx, s.locations, &v, actor, "location", v.Label())
	})
	return v.ID, err
}

// LocationRow is a location in the tree with its stock.
type LocationRow struct {
	Numbers
	Location   Location
	Depth      int
	Path       string
	Containers int     // directly here
	Total      int     // with everything inside
	Kg         float64 // with everything inside
}

// Indent is used by the page to draw the tree.
func (r LocationRow) Indent() string { return strings.Repeat("\u2003", r.Depth) }

func (b *book) tree() []LocationRow {
	children := map[int64][]int64{}
	for id, l := range b.locs {
		children[l.ParentID] = append(children[l.ParentID], id)
	}
	direct, kg := map[int64]int{}, map[int64]float64{}
	total := map[int64]int{}
	for _, c := range b.stock {
		direct[c.LocationID]++
		for _, x := range b.chain(c.LocationID) {
			total[x]++
			kg[x] += c.kg(b.chems[c.ChemicalID].Density)
		}
	}
	var out []LocationRow
	var walk func(parent int64, depth int)
	walk = func(parent int64, depth int) {
		list := children[parent]
		sort.Slice(list, func(i, j int) bool { return b.locs[list[i]].Code < b.locs[list[j]].Code })
		for _, id := range list {
			out = append(out, LocationRow{Location: b.locs[id], Depth: depth, Path: b.path(id), Containers: direct[id], Total: total[id], Kg: round(kg[id])})
			walk(id, depth+1)
		}
	}
	walk(0, 0)
	return out
}

// Locations lists the tree of locations.
func (s *Service) Locations() ([]LocationRow, error) {
	return view(s, func(tx *store.Tx) ([]LocationRow, error) { return s.book(tx).tree(), nil })
}

// Chemicals

func (s *Service) cleanChemical(tx *store.Tx, v *Chemical) error {
	if v.CAS != "" && !ValidCAS(v.CAS) {
		return fault.Invalid("cas", "%s is not a valid CAS number. Compare it with the safety data sheet.", v.CAS)
	}
	if v.State == Liquid && v.Density <= 0 {
		return fault.Invalid("density", "Enter the density of the liquid. It is in section 9 of the safety data sheet.")
	}
	if v.GroupID != 0 {
		if _, err := s.groups.Get(tx, v.GroupID); err != nil {
			return fault.Invalid("group_id", "Choose a storage group.")
		}
	}
	for _, id := range v.HazardIDs {
		if _, err := s.hazards.Get(tx, id); err != nil {
			return fault.Invalid("hazard_id", "Choose hazard classes from the list.")
		}
	}
	if _, dup := s.chemicals.First(tx, func(x Chemical) bool { return x.ID != v.ID && same(x.Name, v.Name) && same(x.Supplier, v.Supplier) }); dup {
		return fault.Invalid("name", "%s from this supplier is already in the list.", v.Name)
	}
	return nil
}

// complete says what an approved chemical still needs.
func complete(v Chemical) error {
	if v.GroupID == 0 {
		return fault.Invalid("group_id", "Choose the storage group first.")
	}
	if v.SheetDate.IsZero() {
		return fault.Invalid("sheet_date", "Enter the date of the safety data sheet first.")
	}
	return nil
}

// SaveChemical requests a new chemical or changes the data of a known one. When
// new data break a storage rule for stock on site, the dashboard shows it.
func (s *Service) SaveChemical(actor string, v Chemical) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if err := s.cleanChemical(tx, &v); err != nil {
			return err
		}
		if v.ID == 0 {
			v.Status, v.AskedBy = Requested, actor
			return save(s, tx, s.chemicals, &v, actor, "chemical", v.Name+" requested: "+v.Purpose)
		}
		old, err := s.chemicals.Get(tx, v.ID)
		if err != nil {
			return err
		}
		v.Status, v.AskedBy, v.DecidedBy, v.DecidedAt, v.Decision = old.Status, old.AskedBy, old.DecidedBy, old.DecidedAt, old.Decision
		if v.Status == Approved {
			if err := complete(v); err != nil {
				return err
			}
		}
		if v.Density <= 0 && s.containers.Count(tx, func(c Container) bool {
			return c.ChemicalID == v.ID && c.Status == InStock && (c.Unit == "L" || c.Unit == "mL")
		}) > 0 {
			return fault.Invalid("density", "Containers in litres are in stock, so the density is needed.")
		}
		return save(s, tx, s.chemicals, &v, actor, "chemical", v.Name)
	})
	return v.ID, err
}

// DecideChemical approves, refuses or bans a chemical.
func (s *Service) DecideChemical(actor string, id int64, status, text string) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.chemicals.Get(tx, id)
		if err != nil {
			return err
		}
		if v.Status == status {
			return fault.Invalid("", "%s is already %s.", v.Name, status)
		}
		switch status {
		case Approved:
			if err := complete(v); err != nil {
				return err
			}
		case Refused:
			if v.Status != Requested {
				return fault.Invalid("", "Only a request can be refused. Ban the chemical instead.")
			}
		case Banned:
		default:
			return fault.Invalid("", "Choose a decision.")
		}
		if status != Approved && text == "" {
			return fault.Invalid("", "Give a reason.")
		}
		v.Status, v.DecidedBy, v.DecidedAt, v.Decision = status, actor, time.Now().UTC(), text
		if err := s.chemicals.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, status, "chemical", id, text)
	})
}

// ConfirmSheet records that the safety data sheet is still the current one, or
// gives the date of a newer one.
func (s *Service) ConfirmSheet(actor string, id int64, date time.Time, link string) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.chemicals.Get(tx, id)
		if err != nil {
			return err
		}
		if date.After(time.Now()) {
			return fault.Invalid("", "The date is in the future.")
		}
		v.SheetDate = date
		if link != "" {
			v.SheetLink = link
		}
		if err := s.chemicals.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "safety data sheet", "chemical", id, "checked "+date.Local().Format("2 Jan 2006"))
	})
}
