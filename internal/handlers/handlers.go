// Package handlers connects HTTP routes to the inventory service.
package handlers

import (
	"fmt"
	"html/template"
	"net/url"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/chemical-inventory-system/internal/domain"
	"zenvosoft.com/chemical-inventory-system/internal/platform/auth"
	"zenvosoft.com/chemical-inventory-system/internal/platform/fault"
	"zenvosoft.com/chemical-inventory-system/internal/platform/web"
)

type handler struct{ svc *domain.Service }

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	h := &handler{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, h.dashboard)
	app.Page("GET /scan", auth.Viewer, h.scan)
	app.Page("GET /containers", auth.Viewer, h.containerList)
	app.Page("GET /containers.csv", auth.Viewer, h.containerCSV)
	app.Page("GET /containers/new", auth.Operator, h.receiveForm)
	app.Page("POST /containers/new", auth.Operator, h.receive)
	app.Page("GET /containers/labels", auth.Operator, h.labels)
	app.Page("GET /containers/{id}", auth.Viewer, h.containerShow)
	app.Page("POST /containers/{id}/use", auth.Operator, h.use)
	app.Page("POST /containers/{id}/move", auth.Operator, h.move)
	app.Page("POST /containers/{id}/correct", auth.Operator, h.correct)
	app.Page("POST /containers/{id}/empty", auth.Operator, h.empty)
	app.Page("POST /containers/{id}/dispose", auth.Operator, h.dispose)
	app.Page("POST /containers/{id}/write-off", auth.Supervisor, h.writeOff)
	app.Page("POST /containers/{id}/expiry", auth.Supervisor, h.expiry)

	app.Page("GET /check", auth.Viewer, h.check)
	app.Page("GET /limits", auth.Viewer, h.limits)
	app.Page("GET /emergency", auth.Viewer, h.emergency)
	app.Page("GET /emergency.csv", auth.Viewer, h.emergencyCSV)
	app.Page("GET /reports", auth.Viewer, h.reports)
	app.Page("GET /reports.csv", auth.Viewer, h.reportsCSV)

	app.Page("GET /counts", auth.Operator, h.countList)
	app.Page("POST /counts", auth.Operator, h.countStart)
	app.Page("GET /counts/{id}", auth.Operator, h.countShow)
	app.Page("POST /counts/{id}/scan", auth.Operator, h.countScan)
	app.Page("POST /counts/{id}/finish", auth.Operator, h.countFinish)
	app.Page("POST /counts/{id}/cancel", auth.Operator, h.countCancel)

	h.registerMaster(app)
	h.registerAPI(app)
}

// formFault turns the errors of a small form into one message, for buttons
// that have no page of their own to redisplay.
func formFault(f *web.Form) error {
	msgs := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	return fault.Invalid("", "%s", strings.Join(msgs, " "))
}

func options(values ...string) []web.Option {
	out := make([]web.Option, 0, len(values))
	for _, v := range values {
		out = append(out, web.Option{Value: v, Label: strings.ToUpper(v[:1]) + v[1:]})
	}
	return out
}

func units() []web.Option {
	var out []web.Option
	for _, u := range domain.Units {
		out = append(out, web.Option{Value: u, Label: u})
	}
	return out
}

// locationOptions lists active locations with their full path. With storage it
// lists only places where containers may stand.
func (h *handler) locationOptions(storage bool) ([]web.Option, error) {
	rows, err := h.svc.Locations()
	var out []web.Option
	for _, r := range rows {
		if r.Location.Active && (r.Location.Storage || !storage) {
			out = append(out, web.Option{Value: web.IDString(r.Location.ID), Label: r.Path + ", " + r.Location.Name})
		}
	}
	return out, err
}

func (h *handler) chemicalOptions(status string) ([]web.Option, error) {
	rows, err := h.svc.Chemicals("", status, 0)
	var out []web.Option
	for _, r := range rows {
		label := r.Chemical.Name
		if r.Chemical.Supplier != "" {
			label += ", " + r.Chemical.Supplier
		}
		out = append(out, web.Option{Value: web.IDString(r.Chemical.ID), Label: label})
	}
	return out, err
}

func exception(c *web.Ctx, f *web.Form) domain.Exception {
	return domain.Exception{Allowed: c.User.Can(auth.Supervisor), Reason: f.Text("exception", "Reason for the exception", 300, false)}
}

func (h *handler) dashboard(c *web.Ctx) error {
	d, err := h.svc.Dashboard()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", d)
}

// scan opens the page of a container from its barcode.
func (h *handler) scan(c *web.Ctx) error {
	code := c.Query("code")
	if code == "" {
		return c.Redirect("/containers", "", "")
	}
	id, err := h.svc.FindContainer(code)
	if err != nil {
		return c.Redirect("/containers?"+url.Values{"q": {code}}.Encode(), "", "")
	}
	return c.Redirect(containerPath(id), "", "")
}

func containerPath(id int64) string { return fmt.Sprintf("/containers/%d", id) }

func filter(c *web.Ctx) (domain.Filter, url.Values, error) {
	f := web.NewForm(map[string]string{"location": c.Query("location"), "state": c.Query("state")})
	v := domain.Filter{Search: c.Query("q"), Location: f.ID("location", "Location", false), State: f.Choice("state", "State", options(domain.ContainerStates...), false)}
	if !f.OK() {
		return v, nil, formFault(f)
	}
	return v, url.Values{"q": {v.Search}, "location": {f.Get("location")}, "state": {v.State}}, nil
}

func (h *handler) containerList(c *web.Ctx) error {
	f, q, err := filter(c)
	if err != nil {
		return err
	}
	rows, err := h.svc.Containers(f)
	if err != nil {
		return err
	}
	places, err := h.locationOptions(false)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, rows, 50)
	return c.Render("containers", "Containers", struct {
		Q, State, Location string
		States, Places     []web.Option
		Rows               []domain.ContainerRow
		Pager              web.Pager
		Export             string
	}{f.Search, f.State, q.Get("location"), options(domain.ContainerStates...), places, items, pager, "/containers.csv?" + q.Encode()})
}

func (h *handler) containerCSV(c *web.Ctx) error {
	f, _, err := filter(c)
	if err != nil {
		return err
	}
	list, err := h.svc.Containers(f)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, r := range list {
		k := r.Container
		rows = append(rows, []string{k.Code, r.Chemical.Name, r.Chemical.CAS, k.Lot, web.FormatFloat(k.Qty), k.Unit, web.FormatFloat(k.Full), web.FormatFloat(r.Kg), r.Path, web.FormatDate(k.ReceivedOn), web.FormatDate(k.OpenedOn), web.FormatDate(r.End), k.Owner, k.Status})
	}
	return c.CSV("containers.csv", []string{"Code", "Chemical", "CAS", "Lot", "Content", "Unit", "Full", "kg", "Location", "Received", "Opened", "Use until", "Owner", "State"}, rows)
}

func (h *handler) receivePage(c *web.Ctx, f *web.Form) error {
	d := editForm{F: f, New: true, Back: "/containers", Options: map[string][]web.Option{"units": units()}}
	var err error
	if d.Options["chemicals"], err = h.chemicalOptions(domain.Approved); err != nil {
		return err
	}
	if d.Options["places"], err = h.locationOptions(true); err != nil {
		return err
	}
	if !f.OK() {
		return c.RenderInvalid("container_form", "Receive containers", d)
	}
	return c.Render("container_form", "Receive containers", d)
}

func (h *handler) receiveForm(c *web.Ctx) error {
	return h.receivePage(c, web.NewForm(map[string]string{"number": "1", "received_on": web.FormatDate(time.Now()), "chemical_id": c.Query("chemical"), "qty": c.Query("qty"), "unit": c.Query("unit"), "location_id": c.Query("location")}))
}

func (h *handler) receive(c *web.Ctx) error {
	f := c.Form()
	d := domain.Delivery{ChemicalID: f.ID("chemical_id", "Chemical", true), LocationID: f.ID("location_id", "Storage place", true), Number: int(f.Int("number", "Number of containers", 1, 100, true)),
		Code: f.Text("code", "Own code", 30, false), Qty: f.Float("qty", "Content", 0, 1e6, true), Unit: f.Choice("unit", "Unit", units(), true), Lot: f.Text("lot", "Lot", 60, false),
		Owner: f.Text("owner", "Owner", 80, false), ReceivedOn: f.Date("received_on", "Received on", true), ExpiresOn: f.Date("expires_on", "Expires on", false), Exception: exception(c, f)}
	if f.OK() {
		ids, err := h.svc.Receive(c.Actor(), d)
		if err == nil {
			list := make([]string, len(ids))
			for i, id := range ids {
				list[i] = web.IDString(id)
			}
			return c.Redirect("/containers/labels?ids="+strings.Join(list, ","), "ok", fmt.Sprintf("Containers received: %d. Print the labels and put them on.", len(ids)))
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.receivePage(c, f)
}

type label struct {
	domain.ContainerView
	Bars template.HTML
}

func (h *handler) labels(c *web.Ctx) error {
	var out []label
	for _, x := range strings.Split(c.Query("ids"), ",") {
		f := web.NewForm(map[string]string{"id": x})
		id := f.ID("id", "Container", true)
		if !f.OK() || len(out) >= 100 {
			return fault.Invalid("", "Choose 1 to 100 containers.")
		}
		v, err := h.svc.Container(id)
		if err != nil {
			return err
		}
		out = append(out, label{v, code39(v.Container.Code)})
	}
	return c.Render("labels", "Labels", out)
}

type containerData struct {
	domain.ContainerView
	F      *web.Form
	Places []web.Option
	Units  []web.Option
}

func (h *handler) containerShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Container(id)
	if err != nil {
		return err
	}
	places, err := h.locationOptions(true)
	if err != nil {
		return err
	}
	return c.Render("container", v.Container.Code, containerData{v, web.NewForm(map[string]string{"unit": v.Container.Unit}), places, units()})
}

// act runs an action on a container and returns to its page.
func act(c *web.Ctx, done string, read func(f *web.Form) func(id int64) error) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	run := read(f)
	if !f.OK() {
		return formFault(f)
	}
	if err := run(id); err != nil {
		return err
	}
	return c.Redirect(containerPath(id), "ok", done)
}

func (h *handler) use(c *web.Ctx) error {
	return act(c, "Use recorded.", func(f *web.Form) func(int64) error {
		qty, unit, note := f.Float("qty", "Quantity", 0, 1e6, true), f.Choice("unit", "Unit", units(), true), f.Text("note", "Note", 200, false)
		return func(id int64) error { return h.svc.Use(c.Actor(), id, qty, unit, note) }
	})
}

func (h *handler) move(c *web.Ctx) error {
	return act(c, "Container moved.", func(f *web.Form) func(int64) error {
		to, note, ex := f.ID("location_id", "New place", true), f.Text("note", "Note", 200, false), exception(c, f)
		return func(id int64) error { return h.svc.MoveTo(c.Actor(), id, to, note, ex) }
	})
}

func (h *handler) correct(c *web.Ctx) error {
	return act(c, "Content corrected.", func(f *web.Form) func(int64) error {
		qty, reason := f.Float("qty", "Content", 0, 1e6, true), f.Text("reason", "Reason", 200, true)
		return func(id int64) error { return h.svc.Correct(c.Actor(), id, qty, reason) }
	})
}

func (h *handler) empty(c *web.Ctx) error {
	return act(c, "Container is empty. Dispose of it with a waste reference.", func(*web.Form) func(int64) error {
		return func(id int64) error { return h.svc.MarkEmpty(c.Actor(), id) }
	})
}

func (h *handler) dispose(c *web.Ctx) error {
	return act(c, "Container disposed of.", func(f *web.Form) func(int64) error {
		ref := f.Text("reference", "Waste reference", 200, true)
		return func(id int64) error { return h.svc.Dispose(c.Actor(), id, ref) }
	})
}

func (h *handler) writeOff(c *web.Ctx) error {
	return act(c, "Container written off.", func(f *web.Form) func(int64) error {
		reason := f.Text("reason", "Reason", 300, true)
		return func(id int64) error { return h.svc.WriteOff(c.Actor(), id, reason) }
	})
}

func (h *handler) expiry(c *web.Ctx) error {
	return act(c, "New date saved.", func(f *web.Form) func(int64) error {
		date, reason := f.Date("expires_on", "New date", true), f.Text("reason", "Reason", 300, true)
		return func(id int64) error { return h.svc.SetExpiry(c.Actor(), id, date, reason) }
	})
}

// Checks and lists

func (h *handler) check(c *web.Ctx) error {
	f := web.NewForm(map[string]string{"chemical": c.Query("chemical"), "qty": c.Query("qty"), "unit": c.Query("unit")})
	d := struct {
		F                *web.Form
		Chemicals, Units []web.Option
		Asked            bool
		Fit              domain.Fit
	}{F: f, Units: units()}
	var err error
	if d.Chemicals, err = h.chemicalOptions(""); err != nil {
		return err
	}
	if f.Get("chemical") == "" {
		return c.Render("check", "Where to store", d)
	}
	id, qty, unit := f.ID("chemical", "Chemical", true), f.Float("qty", "Quantity", 0, 1e6, true), f.Choice("unit", "Unit", d.Units, true)
	if f.OK() {
		d.Fit, err = h.svc.WhereToStore(id, qty, unit, 0)
		if err != nil && !f.Absorb(err) {
			return err
		}
	}
	if !f.OK() {
		return c.RenderInvalid("check", "Where to store", d)
	}
	d.Asked = true
	return c.Render("check", "Where to store", d)
}

func (h *handler) limits(c *web.Ctx) error {
	v, err := h.svc.Limits()
	if err != nil {
		return err
	}
	return c.Render("limits", "Limits", v)
}

func (h *handler) emergencyList(c *web.Ctx) (domain.Emergency, string, error) {
	f := web.NewForm(map[string]string{"location": c.Query("location")})
	id := f.ID("location", "Location", false)
	if !f.OK() {
		return domain.Emergency{}, "", formFault(f)
	}
	v, err := h.svc.Emergency(id)
	return v, f.Get("location"), err
}

func (h *handler) emergency(c *web.Ctx) error {
	v, location, err := h.emergencyList(c)
	if err != nil {
		return err
	}
	places, err := h.locationOptions(false)
	if err != nil {
		return err
	}
	return c.Render("emergency", "Emergency list", struct {
		domain.Emergency
		Location string
		Places   []web.Option
	}{v, location, places})
}

func (h *handler) emergencyCSV(c *web.Ctx) error {
	v, _, err := h.emergencyList(c)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, a := range v.Areas {
		for _, x := range a.Items {
			rows = append(rows, []string{a.Path, a.Name, x.Chemical.Name, x.Chemical.CAS, x.Chemical.UN, x.Chemical.State, hazardText(x.Hazards), x.Chemical.Statements, fmt.Sprint(x.Containers), x.Largest, web.FormatFloat(x.Kg)})
		}
	}
	return c.CSV("emergency-list.csv", []string{"Location", "Name", "Chemical", "CAS", "UN", "State", "Hazards", "Statements", "Containers", "Largest", "kg"}, rows)
}

func hazardText(list []domain.Hazard) string {
	out := make([]string, len(list))
	for i, x := range list {
		out[i] = x.Name
	}
	return strings.Join(out, "; ")
}

func period(c *web.Ctx) (from, to time.Time, f *web.Form) {
	now := time.Now()
	f = web.NewForm(map[string]string{"from": c.Query("from"), "to": c.Query("to")})
	if f.Get("from") == "" {
		f.Values.Set("from", web.FormatDate(time.Date(now.Year(), 1, 1, 0, 0, 0, 0, time.Local)))
	}
	if f.Get("to") == "" {
		f.Values.Set("to", web.FormatDate(now))
	}
	from, to = f.Date("from", "From", true), f.Date("to", "To", true)
	if f.OK() && to.Before(from) {
		f.Fail("to", "The end date is before the start date.")
	}
	return from, to.AddDate(0, 0, 1), f
}

func (h *handler) reports(c *web.Ctx) error {
	from, to, f := period(c)
	d := struct {
		F      *web.Form
		Rows   []domain.Amount
		Export string
	}{F: f, Export: "/reports.csv?" + url.Values{"from": {f.Get("from")}, "to": {f.Get("to")}}.Encode()}
	if !f.OK() {
		return c.RenderInvalid("reports", "Amounts report", d)
	}
	var err error
	if d.Rows, err = h.svc.Amounts(from, to); err != nil {
		return err
	}
	return c.Render("reports", "Amounts report", d)
}

func (h *handler) reportsCSV(c *web.Ctx) error {
	from, to, f := period(c)
	if !f.OK() {
		return formFault(f)
	}
	list, err := h.svc.Amounts(from, to)
	if err != nil {
		return err
	}
	kg := func(v float64) string { return fmt.Sprintf("%.3f", v) }
	var rows [][]string
	for _, a := range list {
		rows = append(rows, []string{a.Chemical.Name, a.Chemical.CAS, a.Chemical.State, hazardText(a.Hazards), kg(a.Largest), web.FormatDate(a.LargeOn), kg(a.Average), kg(a.Received), kg(a.Used), kg(a.Waste), kg(a.Lost), kg(a.Now)})
	}
	return c.CSV("amounts.csv", []string{"Chemical", "CAS", "State", "Hazards", "Largest kg", "On", "Average kg", "Received kg", "Used and corrected kg", "Waste kg", "Lost kg", "At the end kg"}, rows)
}

// Stock counts

func countPath(id int64) string { return fmt.Sprintf("/counts/%d", id) }

func (h *handler) countList(c *web.Ctx) error {
	rows, err := h.svc.Counts()
	if err != nil {
		return err
	}
	places, err := h.locationOptions(false)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, rows, 30)
	return c.Render("counts", "Stock counts", struct {
		F      *web.Form
		Rows   []domain.CountRow
		Pager  web.Pager
		Places []web.Option
	}{web.NewForm(nil), items, pager, places})
}

func (h *handler) countStart(c *web.Ctx) error {
	f := c.Form()
	id := f.ID("location_id", "Location", true)
	if !f.OK() {
		return formFault(f)
	}
	n, err := h.svc.StartCount(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(countPath(n), "ok", "Count started. Choose the place where you stand and scan every container.")
}

func (h *handler) countShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.StockCount(id)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"place_id": c.Query("place")})
	var places []web.Option
	for _, p := range v.Places {
		places = append(places, web.Option{Value: web.IDString(p.Location.ID), Label: p.Path + ", " + p.Location.Name})
	}
	if len(places) == 1 {
		f.Values.Set("place_id", places[0].Value)
	}
	return c.Render("count", "Stock count", struct {
		domain.CountView
		F       *web.Form
		Options []web.Option
	}{v, f, places})
}

func (h *handler) countScan(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	place, code := f.ID("place_id", "Place", true), f.Text("code", "Container", 30, true)
	if !f.OK() {
		return formFault(f)
	}
	text, problems, err := h.svc.Scan(c.Actor(), id, place, code)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		text += " It must not stay here: " + strings.Join(problems, " ")
	}
	return c.Redirect(fmt.Sprintf("%s?place=%d", countPath(id), place), "ok", text)
}

func (h *handler) countFinish(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := h.svc.FinishCount(c.Actor(), id); err != nil {
		return err
	}
	return c.Redirect(countPath(id), "ok", "Count finished.")
}

func (h *handler) countCancel(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := h.svc.CancelCount(c.Actor(), id); err != nil {
		return err
	}
	return c.Redirect("/counts", "ok", "Count cancelled. Containers that were scanned stay where they were found.")
}
