// Command chemical-inventory-system tracks every container of hazardous stock,
// checks limits and storage rules, and prints the list for the fire brigade.
package main

import (
	"log"

	"zenvosoft.com/chemical-inventory-system/internal/domain"
	"zenvosoft.com/chemical-inventory-system/internal/handlers"
	"zenvosoft.com/chemical-inventory-system/internal/platform/auth"
	"zenvosoft.com/chemical-inventory-system/internal/platform/web"
	"zenvosoft.com/chemical-inventory-system/ui"
)

func main() {
	app, err := web.New(web.Config{
		Name:    "Chemical Inventory System",
		Tagline: "Track hazardous stock, limits and locations",
		Accent:  "#4d7c0f",
		Port:    8066,
		RoleNames: map[string]string{
			auth.Viewer:     "Viewer",
			auth.Operator:   "Chemical user",
			auth.Supervisor: "Chemical manager",
		},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Containers", Path: "/containers", Role: auth.Viewer},
			{Label: "Chemicals", Path: "/chemicals", Role: auth.Viewer},
			{Label: "Where to store", Path: "/check", Role: auth.Viewer},
			{Label: "Limits", Path: "/limits", Role: auth.Viewer},
			{Label: "Locations", Path: "/locations", Role: auth.Viewer},
			{Label: "Emergency list", Path: "/emergency", Role: auth.Viewer},
			{Label: "Stock counts", Path: "/counts", Role: auth.Operator},
			{Label: "Reports", Path: "/reports", Role: auth.Viewer},
			{Label: "Import", Path: "/import", Role: auth.Supervisor},
			{Label: "Storage rules", Path: "/storage-rules", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		log.Fatal(err)
	}
	svc := domain.New(app.DB, app.Audit)
	handlers.Register(app, svc)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
