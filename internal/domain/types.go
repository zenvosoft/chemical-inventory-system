// Package domain holds the chemical inventory: containers, storage rules,
// limits and the amounts reports.
package domain

import (
	"math"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/chemical-inventory-system/internal/platform/store"
)

// Physical states.
const (
	Solid  = "solid"
	Liquid = "liquid"
	Gas    = "gas"
)

// States lists the physical states.
var States = []string{Solid, Liquid, Gas}

// Units a container can be measured in.
var Units = []string{"kg", "g", "L", "mL"}

// Chemical states: requested -> approved or refused; approved -> banned.
const (
	Requested = "requested"
	Approved  = "approved"
	Refused   = "refused"
	Banned    = "banned"
)

// Container states: stock -> empty -> disposed; stock -> disposed or lost.
const (
	InStock  = "stock"
	Empty    = "empty"
	Disposed = "disposed"
	Lost     = "lost"
)

// Movement kinds.
const (
	Received    = "received"
	Used        = "used"
	Moved       = "moved"
	Corrected   = "corrected"
	Emptied     = "emptied"
	DisposedOf  = "disposed"
	WrittenOff  = "written off"
	FoundAgain  = "found"
	NewExpiry   = "new expiry"
	NotFound    = "not found"
	SamePlace   = "place" // rule for one storage place
	SameRoom    = "room"  // rule for a whole room
	CountOpen   = "open"
	CountDone   = "done"
	CountCancel = "cancelled"
)

// Settings are the site rules. There is one record.
type Settings struct {
	store.Meta
	Site        string  `json:"site"`
	Contact     string  `json:"contact"`      // emergency telephone on the list
	WarnPercent float64 `json:"warn_percent"` // limits are yellow from here
	ExpiryDays  int     `json:"expiry_days"`  // warn this many days before the end of use
	SheetMonths int     `json:"sheet_months"` // safety data sheets older than this need a check
}

// DefaultSettings apply until a chemical manager saves other values.
func DefaultSettings() Settings { return Settings{WarnPercent: 80, ExpiryDays: 30, SheetMonths: 24} }

// Hazard is a hazard class, for example flammable liquid category 2.
type Hazard struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Symbol string `json:"symbol"` // pictogram code and name
	Active bool   `json:"active"`
}

// Symbols are the GHS pictograms.
var Symbols = []string{"GHS01 Exploding bomb", "GHS02 Flame", "GHS03 Flame over circle", "GHS04 Gas cylinder", "GHS05 Corrosion", "GHS06 Skull and crossbones", "GHS07 Exclamation mark", "GHS08 Health hazard", "GHS09 Environment"}

// Group is a storage group. Rules say which groups must be kept apart.
type Group struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// Pair says that two storage groups must not be together.
type Pair struct {
	store.Meta
	A     int64  `json:"a"`
	B     int64  `json:"b"`
	Scope string `json:"scope"` // same place or same room
	Basis string `json:"basis"` // where the rule comes from
}

func (p Pair) joins(a, b int64) bool { return (p.A == a && p.B == b) || (p.A == b && p.B == a) }

// Location is a site area, room, cabinet or shelf. Locations form a tree.
type Location struct {
	store.Meta
	Code     string `json:"code"`
	Name     string `json:"name"`
	ParentID int64  `json:"parent_id"`
	Room     bool   `json:"room"`    // rules for rooms apply here
	Storage  bool   `json:"storage"` // containers may stand here
	Active   bool   `json:"active"`
}

// Label is the code and name together.
func (l Location) Label() string { return l.Code + " " + l.Name }

// Limit is a largest amount for a location with everything in it, or for the
// whole site when LocationID is zero. One of the three targets is set.
type Limit struct {
	store.Meta
	LocationID int64   `json:"location_id"`
	HazardID   int64   `json:"hazard_id"`
	GroupID    int64   `json:"group_id"`
	ChemicalID int64   `json:"chemical_id"`
	Max        float64 `json:"max"`
	Unit       string  `json:"unit"`     // kg or L
	Together   string  `json:"together"` // limits with the same name are added as shares
	Basis      string  `json:"basis"`    // law, permit or own rule
}

// Chemical is a product as it is bought.
type Chemical struct {
	store.Meta
	Name       string    `json:"name"`
	CAS        string    `json:"cas"`
	Supplier   string    `json:"supplier"`
	State      string    `json:"state"`
	Density    float64   `json:"density"` // kg/L, zero when not known
	GroupID    int64     `json:"group_id"`
	HazardIDs  []int64   `json:"hazard_ids"` // replaced whole
	Signal     string    `json:"signal"`
	Statements string    `json:"statements"`
	UN         string    `json:"un"`
	SheetLink  string    `json:"sheet_link"`
	SheetDate  time.Time `json:"sheet_date"`
	OpenDays   int       `json:"open_days"` // usable time after opening, zero is unlimited
	Reorder    float64   `json:"reorder"`   // kg, zero is off
	Status     string    `json:"status"`
	Purpose    string    `json:"purpose"`
	AskedBy    string    `json:"asked_by"`
	DecidedBy  string    `json:"decided_by"`
	DecidedAt  time.Time `json:"decided_at"`
	Decision   string    `json:"decision"`
}

func (c Chemical) has(hazard int64) bool {
	for _, id := range c.HazardIDs {
		if id == hazard {
			return true
		}
	}
	return false
}

// Container is one bottle, drum, bag or cylinder.
type Container struct {
	store.Meta
	Code       string    `json:"code"`
	ChemicalID int64     `json:"chemical_id"`
	Lot        string    `json:"lot"`
	Unit       string    `json:"unit"`
	Full       float64   `json:"full"`
	Qty        float64   `json:"qty"`
	LocationID int64     `json:"location_id"`
	ReceivedOn time.Time `json:"received_on"`
	ExpiresOn  time.Time `json:"expires_on"` // zero when it does not expire
	OpenedOn   time.Time `json:"opened_on"`
	Owner      string    `json:"owner"`
	Status     string    `json:"status"`
	MissingAt  time.Time `json:"missing_at"` // not found in a stock count
}

// Movement is one line of the history of a container.
type Movement struct {
	store.Meta
	ContainerID int64     `json:"container_id"`
	ChemicalID  int64     `json:"chemical_id"`
	Kind        string    `json:"kind"`
	At          time.Time `json:"at"`
	Qty         float64   `json:"qty"` // change in the unit of the container
	Kg          float64   `json:"kg"`  // the same change in kg
	Unit        string    `json:"unit"`
	FromID      int64     `json:"from_id"`
	ToID        int64     `json:"to_id"`
	By          string    `json:"by"`
	Note        string    `json:"note"`
	Exception   string    `json:"exception"` // reason why a storage rule was set aside
}

// Count is a stock count of a location with everything in it.
type Count struct {
	store.Meta
	LocationID int64     `json:"location_id"`
	Status     string    `json:"status"`
	StartedBy  string    `json:"started_by"`
	DoneBy     string    `json:"done_by"`
	DoneAt     time.Time `json:"done_at"`
	Expected   int       `json:"expected"`
	Found      int       `json:"found"`
	Missing    int       `json:"missing"`
	Misplaced  int       `json:"misplaced"`
}

// Seen is a container that was scanned in a count.
type Seen struct {
	store.Meta
	CountID     int64  `json:"count_id"`
	ContainerID int64  `json:"container_id"`
	PlaceID     int64  `json:"place_id"`
	WasAt       int64  `json:"was_at"` // recorded place before the scan
	By          string `json:"by"`
}

const eps = 1e-9

func round(v float64) float64 { return math.Round(v*1e6) / 1e6 }

// num writes a quantity with three decimals, or six below 1, so that a few
// milligrams do not look like nothing.
func num(v float64) string {
	p := 1e3
	if math.Abs(v) < 1 {
		p = 1e6
	}
	return strconv.FormatFloat(math.Round(v*p)/p, 'f', -1, 64)
}

// Numbers gives the pages the same number format as the messages.
type Numbers struct{}

// N formats a quantity.
func (Numbers) N(v float64) string { return num(v) }

func same(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

func dayOf(t time.Time) time.Time {
	l := t.Local()
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.Local)
}

// convert changes a quantity to another unit. Between mass and volume it needs
// the density: kg = L x density.
func convert(v float64, from, to string, density float64) (float64, bool) {
	mass := func(u string) (float64, bool) {
		switch u {
		case "kg", "L":
			return 1, u == "kg"
		case "g", "mL":
			return 0.001, u == "g"
		}
		return 0, false
	}
	a, aMass := mass(from)
	b, bMass := mass(to)
	if a == 0 || b == 0 {
		return 0, false
	}
	v *= a
	if aMass != bMass {
		if density <= 0 {
			return 0, false
		}
		if aMass {
			v /= density
		} else {
			v *= density
		}
	}
	return round(v / b), true
}

// kg is the amount in kg. Containers with volume units always have a density,
// because it is asked for when they are received.
func (c Container) kg(density float64) float64 {
	v, _ := convert(c.Qty, c.Unit, "kg", density)
	return v
}

// EndOfUse is the earlier of the expiry date and the end of the time after
// opening. It is zero when the container has no end.
func (c Container) EndOfUse(chem Chemical) time.Time {
	end := c.ExpiresOn
	if chem.OpenDays > 0 && !c.OpenedOn.IsZero() {
		if o := dayOf(c.OpenedOn).AddDate(0, 0, chem.OpenDays); end.IsZero() || o.Before(end) {
			end = o
		}
	}
	return end
}

// ended reports whether the last day of use is over.
func ended(end, now time.Time) bool { return !end.IsZero() && !now.Before(dayOf(end).AddDate(0, 0, 1)) }

// ValidCAS checks form and check digit: the digits before the last one, counted
// from the right, are multiplied by 1, 2, 3 and so on. The sum modulo 10 is the
// last digit.
func ValidCAS(v string) bool {
	parts := strings.Split(v, "-")
	if len(parts) != 3 || len(parts[0]) < 2 || len(parts[0]) > 7 || len(parts[1]) != 2 || len(parts[2]) != 1 {
		return false
	}
	digits := parts[0] + parts[1]
	sum := 0
	for i := range digits {
		d := digits[len(digits)-1-i]
		if d < '0' || d > '9' {
			return false
		}
		sum += int(d-'0') * (i + 1)
	}
	return strconv.Itoa(sum%10) == parts[2]
}
