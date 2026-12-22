package domain

import (
	"math"
	"testing"
	"time"
)

func TestCAS(t *testing.T) {
	for v, want := range map[string]bool{"64-17-5": true, "7697-37-2": true, "1310-73-2": true, "64-17-6": false, "64175": false, "a4-17-5": false, "": false} {
		if ValidCAS(v) != want {
			t.Errorf("ValidCAS(%q) = %v", v, !want)
		}
	}
}

func TestConvert(t *testing.T) {
	for _, c := range []struct {
		v        float64
		from, to string
		density  float64
		want     float64
		ok       bool
	}{
		{2.5, "L", "kg", 0.79, 1.975, true},
		{500, "mL", "L", 0, 0.5, true},
		{1, "kg", "mL", 0.8, 1250, true},
		{1, "L", "kg", 0, 0, false},
		{1, "pt", "L", 1, 0, false},
	} {
		got, ok := convert(c.v, c.from, c.to, c.density)
		if ok != c.ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("convert(%v %s to %s) = %v %v, want %v %v", c.v, c.from, c.to, got, ok, c.want, c.ok)
		}
	}
}

func TestEndOfUse(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.Local) }
	c := Container{ExpiresOn: day(31), OpenedOn: day(5)}
	if end := c.EndOfUse(Chemical{OpenDays: 10}); !end.Equal(day(15)) {
		t.Errorf("end after opening = %v", end)
	}
	if end := c.EndOfUse(Chemical{}); !end.Equal(day(31)) {
		t.Errorf("end by expiry = %v", end)
	}
	if ended(day(15), day(15).Add(20*time.Hour)) || !ended(day(15), day(16)) {
		t.Error("the last day of use must still count")
	}
}

func testBook() *book {
	b := &book{set: DefaultSettings(),
		chems:   map[int64]Chemical{1: {Name: "Acid", GroupID: 1, HazardIDs: []int64{1}, Density: 1.2}, 2: {Name: "Base", GroupID: 2, HazardIDs: []int64{1, 2}, Density: 1}},
		groups:  map[int64]Group{1: {Code: "A"}, 2: {Code: "B"}},
		hazards: map[int64]Hazard{1: {Name: "Corrosive"}, 2: {Name: "Toxic"}},
		// Room 1 holds the cabinets 2 and 3. Cabinet 4 is in no room.
		locs: map[int64]Location{1: {Code: "R", Room: true}, 2: {Code: "C2", ParentID: 1}, 3: {Code: "C3", ParentID: 1}, 4: {Code: "C4"}},
		sum:  map[int64]float64{}, share: map[string]float64{}, guessed: map[int64]bool{}, inPlace: map[int64]map[int64]int{}, inRoom: map[int64]map[int64]int{}}
	for id, c := range b.chems {
		c.ID = id
		b.chems[id] = c
	}
	return b
}

func limit(id int64, l Limit) Limit { l.ID = id; return l }

func TestLimits(t *testing.T) {
	b := testBook()
	b.limits = []Limit{limit(1, Limit{LocationID: 1, HazardID: 1, Max: 10, Unit: "L"}), limit(2, Limit{HazardID: 2, Max: 100, Unit: "kg", Together: "site"}), limit(3, Limit{HazardID: 1, Max: 50, Unit: "kg", Together: "site"})}
	c := Container{ChemicalID: 1, Qty: 8, Unit: "L", LocationID: 2}
	b.put(c, 1)
	if b.sum[1] != 8 || b.sum[3] != 9.6 {
		t.Fatalf("sums = %v", b.sum)
	}
	if n := len(b.check(b.chems[1], 2, "L", 3, nil)); n != 0 {
		t.Errorf("exactly at the limit: %d problems", n)
	}
	if n := len(b.check(b.chems[1], 2.1, "L", 3, nil)); n != 1 {
		t.Errorf("above the limit: %d problems", n)
	}
	if n := len(b.check(b.chems[1], 8, "L", 3, &c)); n != 0 {
		t.Errorf("move inside the room: %d problems", n)
	}
	// Shares: 9.6/50 + 41/50 (the larger share of the second chemical) > 1.
	if got := b.check(b.chems[2], 41, "kg", 4, nil); len(got) != 2 {
		t.Errorf("shares and single limit: %v", got)
	}
	if n := len(b.check(b.chems[2], 40, "kg", 4, nil)); n != 0 {
		t.Errorf("shares below one: %d problems", n)
	}
}

func TestSeparation(t *testing.T) {
	b := testBook()
	b.pairs = []Pair{{A: 1, B: 2, Scope: SamePlace}}
	b.put(Container{ChemicalID: 1, Qty: 1, Unit: "L", LocationID: 2}, 1)
	if len(b.check(b.chems[2], 1, "L", 2, nil)) != 1 || len(b.check(b.chems[2], 1, "L", 3, nil)) != 0 {
		t.Error("the rule for one place must not reach the next cabinet")
	}
	b.pairs[0].Scope = SameRoom
	if len(b.check(b.chems[2], 1, "L", 3, nil)) != 1 || len(b.check(b.chems[2], 1, "L", 4, nil)) != 0 {
		t.Error("the rule for a room must reach the next cabinet and stop at the wall")
	}
	b.put(Container{ChemicalID: 2, Qty: 1, Unit: "L", LocationID: 3}, 1)
	if n := len(b.clashes()); n != 1 {
		t.Errorf("clashes = %d", n)
	}
}
