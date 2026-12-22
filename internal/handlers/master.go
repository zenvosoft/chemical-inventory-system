package handlers

import (
	"fmt"

	"zenvosoft.com/chemical-inventory-system/internal/domain"
	"zenvosoft.com/chemical-inventory-system/internal/platform/auth"
	"zenvosoft.com/chemical-inventory-system/internal/platform/store"
	"zenvosoft.com/chemical-inventory-system/internal/platform/web"
)

func (h *handler) registerMaster(app *web.App) {
	app.Page("GET /chemicals", auth.Viewer, h.chemicalList)
	app.Page("GET /chemicals.csv", auth.Viewer, h.chemicalCSV)
	app.Page("GET /chemicals/new", auth.Operator, h.chemicalForm)
	app.Page("POST /chemicals/new", auth.Operator, h.chemicalSave)
	app.Page("GET /chemicals/{id}", auth.Viewer, h.chemicalShow)
	app.Page("GET /chemicals/{id}/edit", auth.Supervisor, h.chemicalForm)
	app.Page("POST /chemicals/{id}/edit", auth.Supervisor, h.chemicalSave)
	app.Page("POST /chemicals/{id}/decide", auth.Supervisor, h.chemicalDecide)
	app.Page("POST /chemicals/{id}/sheet", auth.Supervisor, h.sheet)

	app.Page("GET /locations", auth.Viewer, h.locationList)
	app.Page("GET /locations/new", auth.Supervisor, h.locationForm)
	app.Page("POST /locations/new", auth.Supervisor, h.locationSave)
	app.Page("GET /locations/{id}", auth.Viewer, h.locationShow)
	app.Page("GET /locations/{id}/edit", auth.Supervisor, h.locationForm)
	app.Page("POST /locations/{id}/edit", auth.Supervisor, h.locationSave)

	app.Page("GET /limits/new", auth.Supervisor, h.limitForm)
	app.Page("POST /limits/new", auth.Supervisor, h.limitSave)
	app.Page("GET /limits/{id}/edit", auth.Supervisor, h.limitForm)
	app.Page("POST /limits/{id}/edit", auth.Supervisor, h.limitSave)
	app.Page("POST /limits/{id}/delete", auth.Supervisor, h.limitDelete)

	app.Page("GET /storage-rules", auth.Supervisor, h.rules)
	app.Page("POST /storage-rules", auth.Supervisor, h.settingsSave)
	app.Page("GET /hazards/new", auth.Supervisor, h.hazardForm)
	app.Page("POST /hazards/new", auth.Supervisor, h.hazardSave)
	app.Page("GET /hazards/{id}/edit", auth.Supervisor, h.hazardForm)
	app.Page("POST /hazards/{id}/edit", auth.Supervisor, h.hazardSave)
	app.Page("GET /groups/new", auth.Supervisor, h.groupForm)
	app.Page("POST /groups/new", auth.Supervisor, h.groupSave)
	app.Page("GET /groups/{id}/edit", auth.Supervisor, h.groupForm)
	app.Page("POST /groups/{id}/edit", auth.Supervisor, h.groupSave)
	app.Page("POST /pairs", auth.Supervisor, h.pairAdd)
	app.Page("POST /pairs/{id}/delete", auth.Supervisor, h.pairDelete)

	app.Page("GET /import", auth.Supervisor, h.importForm)
	app.Page("POST /import", auth.Supervisor, h.importRun)
}

// editForm is the data of the simple add and edit pages.
type editForm struct {
	F       *web.Form
	New     bool
	Back    string
	Options map[string][]web.Option
	Hazards []domain.Hazard
}

// editID returns the record ID of an edit page, or 0 on an add page.
func editID(c *web.Ctx) (int64, error) {
	if c.R.PathValue("id") == "" {
		return 0, nil
	}
	return c.PathID()
}

// finish saves a simple form: it redirects on success and shows the page again
// with the message when the input was refused.
func finish(c *web.Ctx, d editForm, page, title string, save func() (string, error)) error {
	if d.F.OK() {
		path, err := save()
		if err == nil {
			return c.Redirect(path, "ok", title+" saved.")
		}
		if !d.F.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid(page, title, d)
}

// pick finds a record for an edit page.
func pick[T any](list []T, id int64, get func(T) int64) (T, error) {
	for _, x := range list {
		if get(x) == id {
			return x, nil
		}
	}
	var none T
	return none, store.ErrNotFound
}

// Chemicals

var chemicalStates = options(domain.Requested, domain.Approved, domain.Refused, domain.Banned)

func (h *handler) chemicalRows(c *web.Ctx) ([]domain.ChemicalRow, error) {
	f := web.NewForm(map[string]string{"hazard": c.Query("hazard")})
	hazard := f.ID("hazard", "Hazard class", false)
	if !f.OK() {
		return nil, formFault(f)
	}
	return h.svc.Chemicals(c.Query("q"), c.Query("status"), hazard)
}

func (h *handler) chemicalList(c *web.Ctx) error {
	rows, err := h.chemicalRows(c)
	if err != nil {
		return err
	}
	rules, err := h.svc.Rules()
	if err != nil {
		return err
	}
	var hazards []web.Option
	for _, x := range rules.Hazards {
		hazards = append(hazards, web.Option{Value: web.IDString(x.ID), Label: x.Name})
	}
	items, pager := web.Paginate(c, rows, 50)
	return c.Render("chemicals", "Chemicals", struct {
		Q, Status, Hazard string
		States, Hazards   []web.Option
		Rows              []domain.ChemicalRow
		Pager             web.Pager
	}{c.Query("q"), c.Query("status"), c.Query("hazard"), chemicalStates, hazards, items, pager})
}

func (h *handler) chemicalCSV(c *web.Ctx) error {
	list, err := h.chemicalRows(c)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, r := range list {
		x := r.Chemical
		codes := ""
		for i, k := range r.Hazards {
			if i > 0 {
				codes += " "
			}
			codes += k.Code
		}
		density := ""
		if x.Density > 0 {
			density = web.FormatFloat(x.Density)
		}
		rows = append(rows, []string{x.Name, x.CAS, x.Supplier, x.State, density, r.Group.Code, codes, x.Signal, x.Statements, x.UN, web.FormatDate(x.SheetDate), x.SheetLink, x.Status, web.FormatFloat(r.Kg)})
	}
	return c.CSV("chemicals.csv", []string{"name", "cas", "supplier", "state", "density", "group", "hazards", "signal", "statements", "un", "sheet_date", "sheet_link", "status", "stock_kg"}, rows)
}

func (h *handler) chemicalOptionsForm(f *web.Form, id int64) (editForm, error) {
	d := editForm{F: f, New: id == 0, Back: "/chemicals", Options: map[string][]web.Option{"states": options(domain.States...), "signals": options("danger", "warning")}}
	if id != 0 {
		d.Back = fmt.Sprintf("/chemicals/%d", id)
	}
	rules, err := h.svc.Rules()
	for _, g := range rules.Groups {
		if g.Active {
			d.Options["groups"] = append(d.Options["groups"], web.Option{Value: web.IDString(g.ID), Label: g.Code + " " + g.Name})
		}
	}
	for _, x := range rules.Hazards {
		if x.Active || f.Bool("h_"+web.IDString(x.ID)) {
			d.Hazards = append(d.Hazards, x)
		}
	}
	return d, err
}

func (h *handler) chemicalForm(c *web.Ctx) error {
	id, err := editID(c)
	if err != nil {
		return err
	}
	f := web.NewForm(nil)
	if id != 0 {
		v, err := h.svc.Chemical(id)
		if err != nil {
			return err
		}
		x := v.Chemical
		f = web.NewForm(map[string]string{"name": x.Name, "cas": x.CAS, "supplier": x.Supplier, "state": x.State, "group_id": web.IDString(x.GroupID), "signal": x.Signal, "statements": x.Statements,
			"un": x.UN, "sheet_link": x.SheetLink, "sheet_date": web.FormatDate(x.SheetDate), "purpose": x.Purpose, "density": positive(x.Density), "open_days": positive(float64(x.OpenDays)), "reorder": positive(x.Reorder)})
		for _, k := range x.HazardIDs {
			f.Values.Set("h_"+web.IDString(k), "on")
		}
	}
	d, err := h.chemicalOptionsForm(f, id)
	if err != nil {
		return err
	}
	title := "Request chemical"
	if id != 0 {
		title = "Edit chemical"
	}
	return c.Render("chemical_form", title, d)
}

func positive(v float64) string {
	if v <= 0 {
		return ""
	}
	return web.FormatFloat(v)
}

func (h *handler) chemicalSave(c *web.Ctx) error {
	id, err := editID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	d, err := h.chemicalOptionsForm(f, id)
	if err != nil {
		return err
	}
	v := domain.Chemical{Name: f.Text("name", "Name", 150, true), CAS: f.Text("cas", "CAS number", 12, false), Supplier: f.Text("supplier", "Supplier", 100, false), State: f.Choice("state", "State", d.Options["states"], true),
		Density: f.Float("density", "Density", 0, 25, false), GroupID: f.ID("group_id", "Storage group", false), Signal: f.Choice("signal", "Signal word", d.Options["signals"], false), Statements: f.Text("statements", "Hazard statements", 300, false),
		UN: f.Text("un", "UN number", 10, false), SheetLink: f.Text("sheet_link", "Link to the safety data sheet", 500, false), SheetDate: f.Date("sheet_date", "Date of the safety data sheet", false),
		OpenDays: int(f.Int("open_days", "Usable days after opening", 0, 3650, false)), Reorder: f.Float("reorder", "Reorder level", 0, 1e6, false), Purpose: f.Text("purpose", "Purpose", 500, true)}
	v.ID = id
	if v.SheetLink != "" && !domain.WebLink(v.SheetLink) {
		f.Fail("sheet_link", "The link must start with http:// or https://.")
	}
	for _, x := range d.Hazards {
		if f.Bool("h_" + web.IDString(x.ID)) {
			v.HazardIDs = append(v.HazardIDs, x.ID)
		}
	}
	return finish(c, d, "chemical_form", "Chemical", func() (string, error) {
		saved, err := h.svc.SaveChemical(c.Actor(), v)
		return fmt.Sprintf("/chemicals/%d", saved), err
	})
}

func (h *handler) chemicalShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Chemical(id)
	if err != nil {
		return err
	}
	return c.Render("chemical", v.Chemical.Name, struct {
		domain.ChemicalView
		F *web.Form
	}{v, web.NewForm(map[string]string{"sheet_date": web.FormatDate(v.Chemical.SheetDate)})})
}

func (h *handler) chemicalDecide(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	status, text := f.Choice("status", "Decision", options(domain.Approved, domain.Refused, domain.Banned), true), f.Text("text", "Reason", 500, false)
	if !f.OK() {
		return formFault(f)
	}
	if err := h.svc.DecideChemical(c.Actor(), id, status, text); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/chemicals/%d", id), "ok", "Decision saved.")
}

func (h *handler) sheet(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	date, link := f.Date("sheet_date", "Date", true), f.Text("sheet_link", "Link", 500, false)
	if link != "" && !domain.WebLink(link) {
		f.Fail("sheet_link", "The link must start with http:// or https://.")
	}
	if !f.OK() {
		return formFault(f)
	}
	if err := h.svc.ConfirmSheet(c.Actor(), id, date, link); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/chemicals/%d", id), "ok", "Safety data sheet saved.")
}

// Locations

func (h *handler) locationList(c *web.Ctx) error {
	rows, err := h.svc.Locations()
	if err != nil {
		return err
	}
	return c.Render("locations", "Locations", rows)
}

func (h *handler) locationShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Location(id)
	if err != nil {
		return err
	}
	return c.Render("location", v.Location.Label(), v)
}

func (h *handler) locationForm(c *web.Ctx) error {
	id, err := editID(c)
	if err != nil {
		return err
	}
	d := editForm{F: web.NewForm(map[string]string{"active": "on", "storage": "on", "parent_id": c.Query("parent")}), New: id == 0, Back: "/locations"}
	if id != 0 {
		v, err := h.svc.Location(id)
		if err != nil {
			return err
		}
		l := v.Location
		d.F = web.NewForm(map[string]string{"code": l.Code, "name": l.Name, "parent_id": web.IDString(l.ParentID), "room": web.Checked(l.Room), "storage": web.Checked(l.Storage), "active": web.Checked(l.Active)})
		d.Back = fmt.Sprintf("/locations/%d", id)
	}
	return h.locationPage(c, d)
}

func (h *handler) locationPage(c *web.Ctx, d editForm) error {
	places, err := h.locationOptions(false)
	if err != nil {
		return err
	}
	d.Options = map[string][]web.Option{"places": places}
	return c.Render("location_form", "Location", d)
}

func (h *handler) locationSave(c *web.Ctx) error {
	id, err := editID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	v := domain.Location{Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 100, true), ParentID: f.ID("parent_id", "Inside", false), Room: f.Bool("room"), Storage: f.Bool("storage"), Active: f.Bool("active")}
	v.ID = id
	places, err := h.locationOptions(false)
	if err != nil {
		return err
	}
	return finish(c, editForm{F: f, New: id == 0, Back: "/locations", Options: map[string][]web.Option{"places": places}}, "location_form", "Location", func() (string, error) {
		saved, err := h.svc.SaveLocation(c.Actor(), v)
		return fmt.Sprintf("/locations/%d", saved), err
	})
}

// Limits

func (h *handler) limitOptions(f *web.Form, id int64) (editForm, error) {
	d := editForm{F: f, New: id == 0, Back: "/limits", Options: map[string][]web.Option{"units": {{Value: "kg", Label: "kg"}, {Value: "L", Label: "L"}}}}
	rules, err := h.svc.Rules()
	if err != nil {
		return d, err
	}
	for _, x := range rules.Hazards {
		d.Options["hazards"] = append(d.Options["hazards"], web.Option{Value: web.IDString(x.ID), Label: x.Code + " " + x.Name})
	}
	for _, x := range rules.Groups {
		d.Options["groups"] = append(d.Options["groups"], web.Option{Value: web.IDString(x.ID), Label: x.Code + " " + x.Name})
	}
	if d.Options["chemicals"], err = h.chemicalOptions(""); err != nil {
		return d, err
	}
	d.Options["places"], err = h.locationOptions(false)
	return d, err
}

func (h *handler) limitForm(c *web.Ctx) error {
	id, err := editID(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"unit": "L", "location_id": c.Query("location")})
	if id != 0 {
		l, err := h.svc.Limit(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"location_id": web.IDString(l.LocationID), "hazard_id": web.IDString(l.HazardID), "group_id": web.IDString(l.GroupID), "chemical_id": web.IDString(l.ChemicalID),
			"max": web.FormatFloat(l.Max), "unit": l.Unit, "together": l.Together, "basis": l.Basis})
	}
	d, err := h.limitOptions(f, id)
	if err != nil {
		return err
	}
	return c.Render("limit_form", "Limit", d)
}

func (h *handler) limitSave(c *web.Ctx) error {
	id, err := editID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	d, err := h.limitOptions(f, id)
	if err != nil {
		return err
	}
	v := domain.Limit{LocationID: f.ID("location_id", "Location", false), HazardID: f.ID("hazard_id", "Hazard class", false), GroupID: f.ID("group_id", "Storage group", false), ChemicalID: f.ID("chemical_id", "Chemical", false),
		Max: f.Float("max", "Largest amount", 0, 1e9, true), Unit: f.Choice("unit", "Unit", d.Options["units"], true), Together: f.Text("together", "Counted together as", 60, false), Basis: f.Text("basis", "Source", 200, true)}
	v.ID = id
	return finish(c, d, "limit_form", "Limit", func() (string, error) { return "/limits", h.svc.SaveLimit(c.Actor(), v) })
}

func (h *handler) limitDelete(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := h.svc.DeleteLimit(c.Actor(), id); err != nil {
		return err
	}
	return c.Redirect("/limits", "ok", "Limit deleted.")
}

// Storage rules

type rulesData struct {
	domain.Rules
	F      *web.Form
	Groups []web.Option
}

func (h *handler) rulesPage(c *web.Ctx, f *web.Form) error {
	v, err := h.svc.Rules()
	if err != nil {
		return err
	}
	d := rulesData{Rules: v, F: f}
	for _, g := range v.Groups {
		if g.Active {
			d.Groups = append(d.Groups, web.Option{Value: web.IDString(g.ID), Label: g.Code + " " + g.Name})
		}
	}
	if !f.OK() {
		return c.RenderInvalid("rules", "Storage rules", d)
	}
	if f.Get("warn_percent") == "" {
		x := v.Settings
		d.F = web.NewForm(map[string]string{"site": x.Site, "contact": x.Contact, "warn_percent": web.FormatFloat(x.WarnPercent), "expiry_days": fmt.Sprint(x.ExpiryDays), "sheet_months": fmt.Sprint(x.SheetMonths)})
	}
	return c.Render("rules", "Storage rules", d)
}

func (h *handler) rules(c *web.Ctx) error { return h.rulesPage(c, web.NewForm(nil)) }

func (h *handler) settingsSave(c *web.Ctx) error {
	f := c.Form()
	v := domain.Settings{Site: f.Text("site", "Site", 120, true), Contact: f.Text("contact", "Emergency contact", 200, true), WarnPercent: f.Float("warn_percent", "Warning level", 1, 100, true),
		ExpiryDays: int(f.Int("expiry_days", "Days before the end of use", 0, 730, true)), SheetMonths: int(f.Int("sheet_months", "Age of a safety data sheet", 1, 120, true))}
	if f.OK() {
		err := h.svc.SaveSettings(c.Actor(), v)
		if err == nil {
			return c.Redirect("/storage-rules", "ok", "Site data saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.rulesPage(c, f)
}

func (h *handler) hazardForm(c *web.Ctx) error {
	id, err := editID(c)
	if err != nil {
		return err
	}
	d := editForm{F: web.NewForm(map[string]string{"active": "on"}), New: id == 0, Back: "/storage-rules", Options: map[string][]web.Option{"symbols": options(domain.Symbols...)}}
	if id != 0 {
		v, err := h.svc.Rules()
		if err != nil {
			return err
		}
		x, err := pick(v.Hazards, id, func(x domain.Hazard) int64 { return x.ID })
		if err != nil {
			return err
		}
		d.F = web.NewForm(map[string]string{"code": x.Code, "name": x.Name, "symbol": x.Symbol, "active": web.Checked(x.Active)})
	}
	return c.Render("hazard_form", "Hazard class", d)
}

func (h *handler) hazardSave(c *web.Ctx) error {
	id, err := editID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	symbols := options(domain.Symbols...)
	v := domain.Hazard{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 100, true), Symbol: f.Choice("symbol", "Pictogram", symbols, false), Active: f.Bool("active")}
	v.ID = id
	return finish(c, editForm{F: f, New: id == 0, Back: "/storage-rules", Options: map[string][]web.Option{"symbols": symbols}}, "hazard_form", "Hazard class", func() (string, error) { return "/storage-rules", h.svc.SaveHazard(c.Actor(), v) })
}

func (h *handler) groupForm(c *web.Ctx) error {
	id, err := editID(c)
	if err != nil {
		return err
	}
	d := editForm{F: web.NewForm(map[string]string{"active": "on"}), New: id == 0, Back: "/storage-rules"}
	if id != 0 {
		v, err := h.svc.Rules()
		if err != nil {
			return err
		}
		x, err := pick(v.Groups, id, func(x domain.Group) int64 { return x.ID })
		if err != nil {
			return err
		}
		d.F = web.NewForm(map[string]string{"code": x.Code, "name": x.Name, "active": web.Checked(x.Active)})
	}
	return c.Render("group_form", "Storage group", d)
}

func (h *handler) groupSave(c *web.Ctx) error {
	id, err := editID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	v := domain.Group{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 100, true), Active: f.Bool("active")}
	v.ID = id
	return finish(c, editForm{F: f, New: id == 0, Back: "/storage-rules"}, "group_form", "Storage group", func() (string, error) { return "/storage-rules", h.svc.SaveGroup(c.Actor(), v) })
}

func (h *handler) pairAdd(c *web.Ctx) error {
	f := c.Form()
	v := domain.Pair{A: f.ID("a", "First group", true), B: f.ID("b", "Second group", true), Scope: f.Choice("scope", "Distance", options(domain.SamePlace, domain.SameRoom), true), Basis: f.Text("basis", "Source", 200, true)}
	if !f.OK() {
		return formFault(f)
	}
	if err := h.svc.AddPair(c.Actor(), v); err != nil {
		return err
	}
	return c.Redirect("/storage-rules", "ok", "Separation rule saved.")
}

func (h *handler) pairDelete(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := h.svc.DeletePair(c.Actor(), id); err != nil {
		return err
	}
	return c.Redirect("/storage-rules", "ok", "Separation rule deleted.")
}

// Import

var importOptions = []web.Option{{Value: domain.ImportChemicals, Label: "Chemicals in use"}, {Value: domain.ImportContainers, Label: "Containers in stock"}}

func (h *handler) importForm(c *web.Ctx) error {
	return c.Render("import", "Import", editForm{F: web.NewForm(map[string]string{"kind": domain.ImportContainers}), Options: map[string][]web.Option{"kinds": importOptions}})
}

func (h *handler) importRun(c *web.Ctx) error {
	f := c.Form()
	kind := f.Choice("kind", "What to import", importOptions, true)
	ex := exception(c, f)
	raw := []byte(f.Values.Get("data"))
	if up, err := c.Upload("file"); err == nil && len(up) > 0 {
		raw = up
	}
	if len(raw) == 0 {
		f.Fail("data", "Choose a file or paste the lines.")
	}
	if f.OK() {
		n, err := h.svc.Import(c.Actor(), kind, raw, ex)
		if err == nil {
			return c.Redirect("/import", "ok", fmt.Sprintf("Lines imported: %d.", n))
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("import", "Import", editForm{F: f, Options: map[string][]web.Option{"kinds": importOptions}})
}
