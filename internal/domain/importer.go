package domain

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/chemical-inventory-system/internal/platform/fault"
	"zenvosoft.com/chemical-inventory-system/internal/platform/store"
)

// Kinds of import files.
const (
	ImportChemicals  = "chemicals"
	ImportContainers = "containers"
)

const maxLines = 10000

type table struct {
	col   map[string]int
	rows  [][]string
	lines []int
}

func (t table) get(row int, name string) string {
	if i, ok := t.col[name]; ok && i < len(t.rows[row]) {
		return strings.TrimSpace(t.rows[row][i])
	}
	return ""
}

func readTable(raw []byte, need ...string) (table, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	raw = bytes.ReplaceAll(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")), []byte("\r"), []byte("\n"))
	first, _, _ := bytes.Cut(raw, []byte("\n"))
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord, r.TrimLeadingSpace = -1, true
	switch {
	case bytes.Contains(first, []byte(";")):
		r.Comma = ';'
	case bytes.Contains(first, []byte("\t")):
		r.Comma = '\t'
	}
	t := table{col: map[string]int{}}
	head, err := r.Read()
	if err != nil {
		return t, fault.Invalid("data", "The file is empty or is not a CSV file.")
	}
	for i, h := range head {
		t.col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	for _, n := range need {
		if _, ok := t.col[n]; !ok {
			return t, fault.Invalid("data", "Column %s is missing. The first line must name the columns.", n)
		}
	}
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return t, fault.Invalid("data", "The file cannot be read: %v", err)
		}
		line, _ := r.FieldPos(0)
		t.rows, t.lines = append(t.rows, row), append(t.lines, line)
		if len(t.rows) > maxLines {
			return t, fault.Invalid("data", "One file may have at most %d lines.", maxLines)
		}
	}
	if len(t.rows) == 0 {
		return t, fault.Invalid("data", "The file has no lines below the header.")
	}
	return t, nil
}

func date(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		return t, fault.Invalid("", "%q is not a date such as 2026-01-31.", v)
	}
	return t, nil
}

func number(v string) (float64, error) {
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n != n || n < 0 || n > 1e9 {
		return 0, fault.Invalid("", "%q is not a number. Use a point for decimals.", v)
	}
	return n, nil
}

// Import stores a CSV file. With one wrong line nothing is stored.
func (s *Service) Import(actor, kind string, raw []byte, ex Exception) (int, error) {
	need := []string{"name", "state"}
	if kind == ImportContainers {
		need = []string{"chemical", "qty", "unit", "location"}
	}
	t, err := readTable(raw, need...)
	if err != nil {
		return 0, err
	}
	err = s.db.Update(func(tx *store.Tx) error {
		var problems []string
		b := s.book(tx)
		for i := range t.rows {
			var err error
			if kind == ImportContainers {
				err = s.importContainer(tx, b, actor, t, i, ex)
			} else {
				err = s.importChemical(tx, b, actor, t, i)
			}
			if err == nil {
				continue
			}
			f, ok := fault.As(err)
			if !ok {
				return err
			}
			if problems = append(problems, fmt.Sprintf("Line %d: %s", t.lines[i], f.Message)); len(problems) == 10 {
				break
			}
		}
		if len(problems) > 0 {
			return fault.Invalid("data", "Nothing was imported. %s", strings.Join(problems, " "))
		}
		return s.log.Add(tx, actor, "imported", "file", 0, fmt.Sprintf("%d %s", len(t.rows), kind))
	})
	return len(t.rows), err
}

// importChemical adds an approved chemical: the file is the list of what is
// already in use.
func (s *Service) importChemical(tx *store.Tx, b *book, actor string, t table, i int) error {
	v := Chemical{Name: t.get(i, "name"), CAS: t.get(i, "cas"), Supplier: t.get(i, "supplier"), State: strings.ToLower(t.get(i, "state")), Signal: strings.ToLower(t.get(i, "signal")),
		Statements: t.get(i, "statements"), UN: t.get(i, "un"), SheetLink: t.get(i, "sheet_link"), Purpose: "import", AskedBy: actor, DecidedBy: actor, DecidedAt: time.Now().UTC(), Status: Approved}
	if v.Name == "" || len(v.Name) > 150 {
		return fault.Invalid("", "The name is missing or too long.")
	}
	if v.State != Solid && v.State != Liquid && v.State != Gas {
		return fault.Invalid("", "state must be solid, liquid or gas.")
	}
	if v.Signal != "" && v.Signal != "danger" && v.Signal != "warning" {
		return fault.Invalid("", "signal must be danger, warning or empty.")
	}
	if v.SheetLink != "" && !WebLink(v.SheetLink) {
		return fault.Invalid("", "sheet_link must start with http:// or https://.")
	}
	var err error
	if v.Density, err = number(t.get(i, "density")); err != nil {
		return err
	}
	if v.SheetDate, err = date(t.get(i, "sheet_date")); err != nil {
		return err
	}
	for id, g := range b.groups {
		if same(g.Code, t.get(i, "group")) {
			v.GroupID = id
		}
	}
	for _, code := range strings.Fields(t.get(i, "hazards")) {
		found := false
		for id, h := range b.hazards {
			if same(h.Code, code) {
				v.HazardIDs, found = append(v.HazardIDs, id), true
			}
		}
		if !found {
			return fault.Invalid("", "Hazard class %s is not known.", code)
		}
	}
	if err := s.cleanChemical(tx, &v); err != nil {
		return err
	}
	if err := complete(v); err != nil {
		return err
	}
	return s.chemicals.Insert(tx, &v)
}

func (s *Service) importContainer(tx *store.Tx, b *book, actor string, t table, i int, ex Exception) error {
	d := Delivery{Number: 1, Code: t.get(i, "code"), Unit: t.get(i, "unit"), Lot: t.get(i, "lot"), Owner: t.get(i, "owner"), Exception: ex, Existing: true}
	if len(d.Code) > 30 || len(d.Lot) > 60 || len(d.Owner) > 80 {
		return fault.Invalid("", "Code, lot or owner is too long.")
	}
	name, place := t.get(i, "chemical"), t.get(i, "location")
	n := 0
	for id, c := range b.chems {
		if same(c.Name, name) || same(c.CAS, name) {
			d.ChemicalID = id
			n++
		}
	}
	if n == 0 {
		return fault.Invalid("", "No chemical has the name or CAS number %q.", name)
	}
	if n > 1 {
		return fault.Invalid("", "%d chemicals are called %q. Use a name or CAS number that fits one.", n, name)
	}
	for id, l := range b.locs {
		if same(l.Code, place) {
			d.LocationID = id
		}
	}
	if d.LocationID == 0 {
		return fault.Invalid("", "There is no location with the code %q.", place)
	}
	var err error
	if d.Qty, err = number(t.get(i, "qty")); err != nil {
		return err
	}
	if d.ReceivedOn, err = date(t.get(i, "received_on")); err != nil {
		return err
	}
	if d.ExpiresOn, err = date(t.get(i, "expires_on")); err != nil {
		return err
	}
	_, err = s.receive(tx, b, actor, d)
	return err
}

// WebLink reports whether a link can be shown safely.
func WebLink(v string) bool {
	return strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "http://")
}
