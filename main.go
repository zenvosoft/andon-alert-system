// Command andon-alert-system lets a station call for help and times the response.
package main

import (
	"log"
	"os"

	"zenvosoft.com/andon-alert-system/internal/domain"
	"zenvosoft.com/andon-alert-system/internal/handlers"
	"zenvosoft.com/andon-alert-system/internal/platform/auth"
	"zenvosoft.com/andon-alert-system/internal/platform/web"
	"zenvosoft.com/andon-alert-system/ui"
)

func main() {
	app, err := web.New(web.Config{
		Name:      "Andon Alert System",
		Tagline:   "Call for help from a station and time the response",
		Accent:    "#b45309",
		Port:      8001,
		RoleNames: map[string]string{auth.Operator: "Team member", auth.Supervisor: "Team leader"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Wall board", Path: "/board", Role: auth.Viewer},
			{Label: "Station panels", Path: "/panels", Role: auth.Operator},
			{Label: "Calls", Path: "/calls", Role: auth.Viewer},
			{Label: "Response report", Path: "/reports", Role: auth.Viewer},
			{Label: "Plant layout", Path: "/config/layout", Role: auth.Supervisor},
			{Label: "Call types", Path: "/config/types", Role: auth.Supervisor},
			{Label: "Root causes", Path: "/config/causes", Role: auth.Supervisor},
			{Label: "Shifts", Path: "/config/shifts", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		log.Fatal(err)
	}
	svc := domain.New(app.DB, app.Audit)
	handlers.Register(app, svc, os.Getenv("PUBLIC_BOARD") == "true")
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
