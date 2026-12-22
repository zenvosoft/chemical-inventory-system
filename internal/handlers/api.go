package handlers

import (
	"net/http"
	"strconv"
	"time"

	"zenvosoft.com/chemical-inventory-system/internal/domain"
	"zenvosoft.com/chemical-inventory-system/internal/platform/auth"
	"zenvosoft.com/chemical-inventory-system/internal/platform/fault"
	"zenvosoft.com/chemical-inventory-system/internal/platform/web"
)

func (h *handler) registerAPI(app *web.App) {
	app.API("GET /api/v1/container", auth.Viewer, h.apiContainer)
	app.API("POST /api/v1/use", auth.Operator, h.apiUse)
	app.API("POST /api/v1/move", auth.Operator, h.apiMove)
	app.API("GET /api/v1/check", auth.Viewer, h.apiCheck)
	app.API("GET /api/v1/stock", auth.Viewer, h.apiStock)
	app.API("GET /api/v1/limits", auth.Viewer, h.apiLimits)
}

type obj = map[string]any

func (h *handler) containerJSON(c *web.Ctx, id int64) error {
	v, err := h.svc.Container(id)
	if err != nil {
		return err
	}
	k := v.Container
	hazards := []string{}
	for _, x := range v.Hazards {
		hazards = append(hazards, x.Code)
	}
	return c.JSON(http.StatusOK, obj{"code": k.Code, "chemical": v.Chemical.Name, "cas": v.Chemical.CAS, "hazards": hazards, "qty": k.Qty, "unit": k.Unit, "full": k.Full, "location": v.Path,
		"use_until": web.FormatDate(v.End), "ended": v.Ended, "status": k.Status, "missing": !k.MissingAt.IsZero()})
}

func (h *handler) apiContainer(c *web.Ctx) error {
	id, err := h.svc.FindContainer(c.Query("code"))
	if err != nil {
		return err
	}
	return h.containerJSON(c, id)
}

// apiUse lets a balance or a laboratory system record a withdrawal.
func (h *handler) apiUse(c *web.Ctx) error {
	var in struct {
		Code string  `json:"code"`
		Qty  float64 `json:"qty"`
		Unit string  `json:"unit"`
		Note string  `json:"note"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if len(in.Note) > 200 {
		return fault.Invalid("", "The note is too long.")
	}
	id, err := h.svc.FindContainer(in.Code)
	if err != nil {
		return err
	}
	if err := h.svc.Use(c.Actor(), id, in.Qty, in.Unit, in.Note); err != nil {
		return err
	}
	return h.containerJSON(c, id)
}

// apiMove lets a handheld scanner move a container. Rules cannot be set aside
// through the API.
func (h *handler) apiMove(c *web.Ctx) error {
	var in struct {
		Code     string `json:"code"`
		Location string `json:"location"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	id, err := h.svc.FindContainer(in.Code)
	if err != nil {
		return err
	}
	to, err := h.svc.FindLocation(in.Location)
	if err != nil {
		return err
	}
	if err := h.svc.MoveTo(c.Actor(), id, to, "", domain.Exception{}); err != nil {
		return err
	}
	return h.containerJSON(c, id)
}

// apiCheck tells a purchasing system where a delivery would fit.
func (h *handler) apiCheck(c *web.Ctx) error {
	id, err := h.svc.FindChemical(c.Query("chemical"))
	if err != nil {
		return err
	}
	qty, err := strconv.ParseFloat(c.Query("qty"), 64)
	if err != nil || !(qty > 0) || qty > 1e6 {
		return fault.Invalid("", "Give a quantity above zero in ?qty=.")
	}
	place := int64(0)
	if code := c.Query("location"); code != "" {
		if place, err = h.svc.FindLocation(code); err != nil {
			return err
		}
	}
	v, err := h.svc.WhereToStore(id, qty, c.Query("unit"), place)
	if err != nil {
		return err
	}
	good, bad := []string{}, []obj{}
	for _, p := range v.Good {
		good = append(good, p.Location.Code)
	}
	for _, p := range v.Bad {
		bad = append(bad, obj{"location": p.Location.Code, "problems": p.Problems})
	}
	return c.JSON(http.StatusOK, obj{"chemical": v.Chemical.Name, "approved": v.Chemical.Status == domain.Approved, "fits": good, "refused": bad})
}

func (h *handler) apiStock(c *web.Ctx) error {
	place := int64(0)
	if code := c.Query("location"); code != "" {
		var err error
		if place, err = h.svc.FindLocation(code); err != nil {
			return err
		}
	}
	v, err := h.svc.Emergency(place)
	if err != nil {
		return err
	}
	out := []obj{}
	for _, a := range v.Areas {
		for _, x := range a.Items {
			hazards := []string{}
			for _, k := range x.Hazards {
				hazards = append(hazards, k.Code)
			}
			out = append(out, obj{"location": a.Path, "chemical": x.Chemical.Name, "cas": x.Chemical.CAS, "un": x.Chemical.UN, "hazards": hazards, "containers": x.Containers, "kg": x.Kg})
		}
	}
	return c.JSON(http.StatusOK, obj{"at": v.At.UTC().Format(time.RFC3339), "total_kg": v.Kg, "stock": out})
}

func (h *handler) apiLimits(c *web.Ctx) error {
	v, err := h.svc.Limits()
	if err != nil {
		return err
	}
	limits, sums := []obj{}, []obj{}
	for _, r := range v.Rows {
		limits = append(limits, obj{"id": r.Limit.ID, "name": r.Name, "used": r.Used, "max": r.Limit.Max, "unit": r.Limit.Unit, "percent": r.Share, "over": r.Over})
	}
	for _, r := range v.Sums {
		sums = append(sums, obj{"name": r.Name, "where": r.Where, "percent": r.Share, "over": r.Over})
	}
	return c.JSON(http.StatusOK, obj{"limits": limits, "together": sums, "separation_problems": len(v.Clashes)})
}
