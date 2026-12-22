package domain

import (
	"fmt"
	"strings"
	"time"

	"zenvosoft.com/chemical-inventory-system/internal/platform/fault"
	"zenvosoft.com/chemical-inventory-system/internal/platform/store"
)

// Exception lets a chemical manager set aside a storage rule with a reason.
// The reason stays in the history of the container.
type Exception struct {
	Allowed bool // the user is a chemical manager
	Reason  string
}

// allow checks the storage rules for a place.
func (b *book) allow(c Chemical, qty float64, unit string, at int64, moved *Container, ex Exception) (used string, err error) {
	l, ok := b.locs[at]
	if !ok || !l.Active || !l.Storage {
		return "", fault.Invalid("location_id", "Choose an active storage place.")
	}
	problems := b.check(c, qty, unit, at, moved)
	switch {
	case len(problems) == 0:
		return "", nil
	case ex.Reason != "" && ex.Allowed:
		return ex.Reason, nil
	case ex.Reason != "":
		return "", fault.Invalid("exception", "Only a chemical manager can allow an exception. %s", strings.Join(problems, " "))
	}
	return "", fault.Invalid("location_id", "%s", strings.Join(problems, " "))
}

// nextCode gives the number after the highest one in use.
func (s *Service) nextCode(tx *store.Tx, b *book) string {
	if b.top == 0 {
		for _, c := range s.containers.List(tx, nil) {
			n := 0
			if _, err := fmt.Sscanf(c.Code, "C%d", &n); err == nil {
				b.top = max(b.top, n)
			}
		}
	}
	b.top++
	return fmt.Sprintf("C%06d", b.top)
}

// Delivery is one or more equal containers that arrive.
type Delivery struct {
	ChemicalID int64
	LocationID int64
	Number     int
	Code       string // own code for a single container, or empty
	Qty        float64
	Unit       string
	Lot        string
	Owner      string
	ReceivedOn time.Time
	ExpiresOn  time.Time
	Exception  Exception
	Existing   bool // import of stock on site: it can have expired already
}

// Receive adds containers to the stock and returns their IDs.
func (s *Service) Receive(actor string, d Delivery) ([]int64, error) {
	var ids []int64
	err := s.db.Update(func(tx *store.Tx) error {
		ids = nil
		var err error
		ids, err = s.receive(tx, s.book(tx), actor, d)
		return err
	})
	return ids, err
}

func (s *Service) receive(tx *store.Tx, b *book, actor string, d Delivery) ([]int64, error) {
	chem, ok := b.chems[d.ChemicalID]
	if !ok {
		return nil, fault.Invalid("chemical_id", "Choose a chemical.")
	}
	if chem.Status != Approved {
		return nil, fault.Invalid("chemical_id", "%s is %s. Only approved chemicals can be received.", chem.Name, chem.Status)
	}
	if d.Number < 1 || d.Number > 100 {
		return nil, fault.Invalid("number", "Receive 1 to 100 containers at a time.")
	}
	if d.Qty <= 0 {
		return nil, fault.Invalid("qty", "The content must be above zero.")
	}
	kg, ok := convert(d.Qty, d.Unit, "kg", chem.Density)
	if !ok {
		return nil, fault.Invalid("unit", "The density of %s is not known. Use kg or g, or add the density.", chem.Name)
	}
	now := time.Now()
	if d.ReceivedOn.IsZero() {
		d.ReceivedOn = now
	}
	at := now
	if day := dayOf(d.ReceivedOn); day.After(now) {
		return nil, fault.Invalid("received_on", "The date is in the future.")
	} else if day.Before(dayOf(now)) {
		at = day
	}
	if !d.Existing && ended(d.ExpiresOn, now) {
		return nil, fault.Invalid("expires_on", "This container has expired already. Send it back or dispose of it.")
	}
	used, err := b.allow(chem, d.Qty*float64(d.Number), d.Unit, d.LocationID, nil, d.Exception)
	if err != nil {
		return nil, err
	}
	if d.Code != "" {
		if d.Number != 1 {
			return nil, fault.Invalid("code", "An own code works for one container only.")
		}
		if _, dup := s.containers.First(tx, func(x Container) bool { return same(x.Code, d.Code) }); dup {
			return nil, fault.Invalid("code", "Container %s already exists.", d.Code)
		}
		b.top = 0 // look again, the own code can look like a number of the program
	}
	var ids []int64
	for i := 0; i < d.Number; i++ {
		c := Container{Code: strings.ToUpper(d.Code), ChemicalID: chem.ID, Lot: d.Lot, Unit: d.Unit, Full: d.Qty, Qty: d.Qty, LocationID: d.LocationID, ReceivedOn: dayOf(d.ReceivedOn), ExpiresOn: d.ExpiresOn, Owner: d.Owner, Status: InStock}
		if c.Code == "" {
			c.Code = s.nextCode(tx, b)
		}
		if err := s.containers.Insert(tx, &c); err != nil {
			return nil, err
		}
		b.put(c, 1)
		b.stock = append(b.stock, c)
		if err := s.move(tx, actor, c, Movement{Kind: Received, At: at, Qty: d.Qty, Kg: kg, ToID: d.LocationID, Exception: used}); err != nil {
			return nil, err
		}
		ids = append(ids, c.ID)
	}
	return ids, nil
}

// move writes a line of the history and the audit trail.
func (s *Service) move(tx *store.Tx, actor string, c Container, m Movement) error {
	m.ContainerID, m.ChemicalID, m.Unit, m.By = c.ID, c.ChemicalID, c.Unit, actor
	if m.At.IsZero() {
		m.At = time.Now()
	}
	m.At = m.At.UTC()
	if err := s.movements.Insert(tx, &m); err != nil {
		return err
	}
	text := c.Code
	if m.Qty != 0 {
		text += fmt.Sprintf(", %s %s", num(m.Qty), c.Unit)
	}
	if m.Note != "" {
		text += ": " + m.Note
	}
	if m.Exception != "" {
		text += ". Exception: " + m.Exception
	}
	return s.log.Add(tx, actor, m.Kind, "container", c.ID, text)
}

// change loads a container in stock, applies fn and stores it. The movement
// from fn is recorded when its kind is set.
func (s *Service) change(actor string, id int64, fn func(tx *store.Tx, c *Container, chem Chemical) (Movement, error)) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.containers.Get(tx, id)
		if err != nil {
			return err
		}
		if c.Status != InStock && c.Status != Empty {
			return fault.Invalid("", "Container %s is %s.", c.Code, c.Status)
		}
		chem, err := s.chemicals.Get(tx, c.ChemicalID)
		if err != nil {
			return err
		}
		before := c.kg(chem.Density)
		if c.Status != InStock {
			before = 0
		}
		m, err := fn(tx, &c, chem)
		if err != nil {
			return err
		}
		after := c.kg(chem.Density)
		if c.Status != InStock {
			after = 0
		}
		m.Kg = round(after - before)
		if err := s.containers.Update(tx, &c); err != nil {
			return err
		}
		return s.move(tx, actor, c, m)
	})
}

func inStock(c *Container) error {
	if c.Status != InStock {
		return fault.Invalid("", "Container %s is %s.", c.Code, c.Status)
	}
	return nil
}

// Use takes a quantity out of a container. The first use opens it.
func (s *Service) Use(actor string, id int64, qty float64, unit, note string) error {
	return s.change(actor, id, func(_ *store.Tx, c *Container, chem Chemical) (Movement, error) {
		var m Movement
		if err := inStock(c); err != nil {
			return m, err
		}
		if chem.Status == Banned {
			return m, fault.Invalid("", "%s is banned: %s", chem.Name, chem.Decision)
		}
		if end := c.EndOfUse(chem); ended(end, time.Now()) {
			return m, fault.Invalid("", "The use of %s ended on %s. A chemical manager can set a new date after a test.", c.Code, end.Local().Format("2 Jan 2006"))
		}
		v, ok := convert(qty, unit, c.Unit, chem.Density)
		if !ok {
			return m, fault.Invalid("", "Use the unit %s, because the density is not known.", c.Unit)
		}
		if v <= 0 {
			return m, fault.Invalid("", "The quantity is too small or not above zero.")
		}
		if v > c.Qty+eps {
			return m, fault.Invalid("", "Only %s %s are left in %s. Correct the content first if this is wrong.", num(c.Qty), c.Unit, c.Code)
		}
		c.Qty = round(c.Qty - v)
		if c.OpenedOn.IsZero() {
			c.OpenedOn = dayOf(time.Now())
		}
		if c.Qty <= eps {
			c.Qty, c.Status = 0, Empty
		}
		c.MissingAt = time.Time{}
		return Movement{Kind: Used, Qty: -v, FromID: c.LocationID, Note: note}, nil
	})
}

// MoveTo puts a container in another place.
func (s *Service) MoveTo(actor string, id, to int64, note string, ex Exception) error {
	return s.change(actor, id, func(tx *store.Tx, c *Container, chem Chemical) (Movement, error) {
		var m Movement
		if err := inStock(c); err != nil {
			return m, err
		}
		if c.LocationID == to {
			return m, fault.Invalid("location_id", "%s is already there.", c.Code)
		}
		used, err := s.book(tx).allow(chem, c.Qty, c.Unit, to, c, ex)
		if err != nil {
			return m, err
		}
		m = Movement{Kind: Moved, FromID: c.LocationID, ToID: to, Note: note, Exception: used}
		c.LocationID, c.MissingAt = to, time.Time{}
		return m, nil
	})
}

// Correct sets the measured content.
func (s *Service) Correct(actor string, id int64, qty float64, reason string) error {
	return s.change(actor, id, func(_ *store.Tx, c *Container, _ Chemical) (Movement, error) {
		var m Movement
		if err := inStock(c); err != nil {
			return m, err
		}
		if qty > c.Full+eps {
			return m, fault.Invalid("", "The container holds at most %s %s.", num(c.Full), c.Unit)
		}
		if qty <= 0 {
			return m, fault.Invalid("", "Use the button for empty containers.")
		}
		m = Movement{Kind: Corrected, Qty: round(qty - c.Qty), FromID: c.LocationID, Note: reason}
		if m.Qty == 0 {
			return m, fault.Invalid("", "The content is the same as before.")
		}
		c.Qty = round(qty)
		return m, nil
	})
}

// MarkEmpty records that a container is empty.
func (s *Service) MarkEmpty(actor string, id int64) error {
	return s.change(actor, id, func(_ *store.Tx, c *Container, _ Chemical) (Movement, error) {
		if err := inStock(c); err != nil {
			return Movement{}, err
		}
		m := Movement{Kind: Emptied, Qty: -c.Qty, FromID: c.LocationID}
		c.Qty, c.Status = 0, Empty
		return m, nil
	})
}

// Dispose closes a container with the reference of the waste record.
func (s *Service) Dispose(actor string, id int64, reference string) error {
	return s.change(actor, id, func(_ *store.Tx, c *Container, _ Chemical) (Movement, error) {
		m := Movement{Kind: DisposedOf, Qty: -c.Qty, FromID: c.LocationID, Note: reference}
		c.Qty, c.Status = 0, Disposed
		return m, nil
	})
}

// WriteOff closes a container that a stock count did not find.
func (s *Service) WriteOff(actor string, id int64, reason string) error {
	return s.change(actor, id, func(_ *store.Tx, c *Container, _ Chemical) (Movement, error) {
		if c.MissingAt.IsZero() {
			return Movement{}, fault.Invalid("", "Only a container that a stock count did not find can be written off.")
		}
		m := Movement{Kind: WrittenOff, Qty: -c.Qty, FromID: c.LocationID, Note: reason}
		c.Qty, c.Status = 0, Lost
		return m, nil
	})
}

// SetExpiry gives a new last day of use after a test.
func (s *Service) SetExpiry(actor string, id int64, date time.Time, reason string) error {
	return s.change(actor, id, func(_ *store.Tx, c *Container, chem Chemical) (Movement, error) {
		if err := inStock(c); err != nil {
			return Movement{}, err
		}
		if ended(date, time.Now()) {
			return Movement{}, fault.Invalid("", "The new date is in the past.")
		}
		c.ExpiresOn = date
		if chem.OpenDays > 0 && !c.OpenedOn.IsZero() {
			// The time after opening starts again so that it ends on the new date.
			c.OpenedOn = dayOf(date).AddDate(0, 0, -chem.OpenDays)
		}
		return Movement{Kind: NewExpiry, FromID: c.LocationID, Note: date.Local().Format("2 Jan 2006") + ", " + reason}, nil
	})
}

// Stock counts

// StartCount opens a count of a location with everything inside.
func (s *Service) StartCount(actor string, locationID int64) (int64, error) {
	var id int64
	err := s.db.Update(func(tx *store.Tx) error {
		b := s.book(tx)
		l, ok := b.locs[locationID]
		if !ok || !l.Active {
			return fault.Invalid("", "Choose an active location.")
		}
		for _, x := range s.counts.List(tx, func(x Count) bool { return x.Status == CountOpen }) {
			if b.within(locationID, x.LocationID) || b.within(x.LocationID, locationID) {
				return fault.Invalid("", "A count of %s is still open.", b.path(x.LocationID))
			}
		}
		v := Count{LocationID: locationID, Status: CountOpen, StartedBy: actor}
		if err := s.counts.Insert(tx, &v); err != nil {
			return err
		}
		id = v.ID
		return s.log.Add(tx, actor, "started", "stock count", id, b.path(locationID))
	})
	return id, err
}

func (s *Service) openCount(tx *store.Tx, id int64) (Count, error) {
	v, err := s.counts.Get(tx, id)
	if err == nil && v.Status != CountOpen {
		err = fault.Invalid("", "This count is %s.", v.Status)
	}
	return v, err
}

// Scan records a container in a count. A container from another place is moved
// to the place where it was found: the count shows what is really there. The
// answer lists the storage rules that this breaks.
func (s *Service) Scan(actor string, countID, placeID int64, code string) (string, []string, error) {
	var text string
	var problems []string
	err := s.db.Update(func(tx *store.Tx) error {
		problems = nil
		v, err := s.openCount(tx, countID)
		if err != nil {
			return err
		}
		b := s.book(tx)
		place, ok := b.locs[placeID]
		if !ok || !place.Storage || !b.within(placeID, v.LocationID) {
			return fault.Invalid("", "Choose a storage place inside %s.", b.path(v.LocationID))
		}
		c, ok := s.containers.First(tx, func(x Container) bool { return same(x.Code, code) })
		if !ok {
			return fault.Invalid("", "Container %s is not known. Receive it or remove it.", code)
		}
		if c.Status != InStock {
			return fault.Invalid("", "Container %s is recorded as %s. Take it out of the store.", c.Code, c.Status)
		}
		if _, dup := s.seen.First(tx, func(x Seen) bool { return x.CountID == countID && x.ContainerID == c.ID }); dup {
			return fault.Invalid("", "%s is already counted.", c.Code)
		}
		chem := b.chems[c.ChemicalID]
		x := Seen{CountID: countID, ContainerID: c.ID, PlaceID: placeID, WasAt: c.LocationID, By: actor}
		if err := s.seen.Insert(tx, &x); err != nil {
			return err
		}
		text = fmt.Sprintf("%s counted: %s, %s %s.", c.Code, chem.Name, num(c.Qty), c.Unit)
		if c.LocationID == placeID && c.MissingAt.IsZero() {
			return nil
		}
		m := Movement{Kind: FoundAgain, FromID: c.LocationID, ToID: placeID, Note: "stock count"}
		if c.LocationID != placeID {
			problems = b.check(chem, c.Qty, c.Unit, placeID, &c)
			m.Kind = Moved
			text += " It was recorded in " + b.path(c.LocationID) + " and is now corrected."
		}
		c.LocationID, c.MissingAt = placeID, time.Time{}
		if err := s.containers.Update(tx, &c); err != nil {
			return err
		}
		return s.move(tx, actor, c, m)
	})
	return text, problems, err
}

// FinishCount marks every container that was not seen as missing.
func (s *Service) FinishCount(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.openCount(tx, id)
		if err != nil {
			return err
		}
		b := s.book(tx)
		seen := map[int64]bool{}
		for _, x := range s.seen.List(tx, func(x Seen) bool { return x.CountID == id }) {
			seen[x.ContainerID] = true
			v.Found++
			if x.WasAt != x.PlaceID {
				v.Misplaced++
			}
		}
		if v.Found == 0 {
			return fault.Invalid("", "Nothing was counted yet. Cancel the count if you do not need it.")
		}
		now := time.Now().UTC()
		for _, c := range b.stock {
			// Containers that arrived after the start are not part of the count.
			if !b.within(c.LocationID, v.LocationID) || (!seen[c.ID] && c.CreatedAt.After(v.CreatedAt)) {
				continue
			}
			v.Expected++
			if seen[c.ID] {
				continue
			}
			v.Missing++
			if c.MissingAt.IsZero() {
				c.MissingAt = now
				if err := s.containers.Update(tx, &c); err != nil {
					return err
				}
				if err := s.move(tx, actor, c, Movement{Kind: NotFound, FromID: c.LocationID, Note: "stock count"}); err != nil {
					return err
				}
			}
		}
		v.Status, v.DoneBy, v.DoneAt = CountDone, actor, now
		if err := s.counts.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "finished", "stock count", id, fmt.Sprintf("found %d, missing %d, wrong place %d", v.Found, v.Missing, v.Misplaced))
	})
}

// CancelCount ends a count without marking anything as missing.
func (s *Service) CancelCount(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.openCount(tx, id)
		if err != nil {
			return err
		}
		v.Status, v.DoneBy, v.DoneAt = CountCancel, actor, time.Now().UTC()
		if err := s.counts.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "cancelled", "stock count", id, "")
	})
}
