// Package handlers connects the web pages and the JSON API to the domain.
package handlers

import (
	"context"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/andon-alert-system/internal/domain"
	"zenvosoft.com/andon-alert-system/internal/platform/auth"
	"zenvosoft.com/andon-alert-system/internal/platform/fault"
	"zenvosoft.com/andon-alert-system/internal/platform/web"
)

const escalationInterval = 5 * time.Second

type server struct {
	app         *web.App
	svc         *domain.Service
	publicBoard bool
}

// Register adds every route and the escalation loop.
func Register(app *web.App, svc *domain.Service, publicBoard bool) {
	s := &server{app: app, svc: svc, publicBoard: publicBoard}
	app.OnStart(s.startEscalation)

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)
	app.Page("GET /board", auth.Viewer, s.board)
	app.Public("GET /wall", s.wall)
	app.Page("GET /panels", auth.Operator, s.panels)
	app.Page("GET /stations/{id}/panel", auth.Operator, s.panel)
	app.Page("POST /stations/{id}/raise", auth.Operator, s.raise)

	app.Page("GET /calls", auth.Viewer, s.calls)
	app.Page("GET /calls.csv", auth.Viewer, s.callsCSV)
	app.Page("GET /calls/{id}", auth.Viewer, s.call)
	app.Page("POST /calls/{id}/acknowledge", auth.Operator, s.acknowledge)
	app.Page("GET /calls/{id}/resolve", auth.Operator, s.resolveForm)
	app.Page("POST /calls/{id}/resolve", auth.Operator, s.resolve)
	app.Page("POST /calls/{id}/cancel", auth.Operator, s.cancel)
	app.Page("POST /calls/{id}/note", auth.Operator, s.note)
	app.Page("GET /calls/{id}/cause", auth.Supervisor, s.causeCorrectionForm)
	app.Page("POST /calls/{id}/cause", auth.Supervisor, s.causeCorrection)

	app.Page("GET /reports", auth.Viewer, s.report)
	app.Page("GET /reports.csv", auth.Viewer, s.reportCSV)

	s.setupRoutes()
	s.apiRoutes()
}

// startEscalation runs the background loop until the server stops. Levels that
// came due while the server was off are recorded on the first pass.
func (s *server) startEscalation(ctx context.Context) error {
	go func() {
		tick := time.NewTicker(escalationInterval)
		defer tick.Stop()
		for {
			if n, err := s.svc.EscalateDue(); err != nil {
				s.app.Log.Error("escalation failed", "error", err)
			} else if n > 0 {
				s.app.Log.Info("calls escalated", "calls", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return nil
}

// invalid turns the errors of a small inline form into one message, shown on
// the page the user came from.
func invalid(f *web.Form) error {
	msgs := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	return fault.Invalid("", "%s", strings.Join(msgs, " "))
}

// queryForm copies query parameters into a form so filters keep their values.
func queryForm(c *web.Ctx, names ...string) *web.Form {
	values := make(map[string]string, len(names))
	for _, n := range names {
		values[n] = c.Query(n)
	}
	return web.NewForm(values)
}

// period reads the from and to dates of a filter form. The default is the
// last days days including today. The returned end is exclusive.
func period(f *web.Form, days int) (from, to time.Time) {
	from = f.Date("from", "From", false)
	to = f.Date("to", "To", false)
	if to.IsZero() {
		now := time.Now()
		to = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	}
	if from.IsZero() {
		from = to.AddDate(0, 0, 1-days)
	}
	if to.Before(from) {
		f.Fail("to", "The end date is before the start date.")
		to = from
	}
	f.Values.Set("from", web.FormatDate(from))
	f.Values.Set("to", web.FormatDate(to))
	return from, to.AddDate(0, 0, 1)
}

type dashboardData struct {
	Board       domain.Board
	Open        []domain.CallView
	Today       domain.Group
	Escalations []domain.RecentEscalation
	NeedsLayout bool
	NeedsTypes  bool
}

func (s *server) dashboard(c *web.Ctx) error {
	board, err := s.svc.Board(0)
	if err != nil {
		return err
	}
	open, err := s.svc.Calls(domain.CallFilter{State: "open"})
	if err != nil {
		return err
	}
	// Overdue first, then the longest waiting.
	sort.SliceStable(open, func(i, j int) bool {
		if open[i].Overdue() != open[j].Overdue() {
			return open[i].Overdue()
		}
		return open[i].Call.RaisedAt.Before(open[j].Call.RaisedAt)
	})
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	rep, err := s.svc.Report(domain.CallFilter{From: today})
	if err != nil {
		return err
	}
	esc, err := s.svc.Escalations(8)
	if err != nil {
		return err
	}
	types, err := s.svc.CallTypes()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", dashboardData{
		Board: board, Open: open, Today: rep.Total, Escalations: esc,
		NeedsLayout: board.Stations == 0, NeedsTypes: len(types) == 0,
	})
}

type boardData struct {
	Board  domain.Board
	F      *web.Form
	Areas  []web.Option
	Public bool
}

func (s *server) boardData(c *web.Ctx) (boardData, error) {
	f := queryForm(c, "area")
	areaID := f.ID("area", "Area", false)
	areas, err := s.areaOptions()
	if err != nil {
		return boardData{}, err
	}
	b, err := s.svc.Board(areaID)
	return boardData{Board: b, F: f, Areas: areas}, err
}

func (s *server) board(c *web.Ctx) error {
	d, err := s.boardData(c)
	if err != nil {
		return err
	}
	return c.Render("board", "Wall board", d)
}

// wall is the board without sign-in, for screens that run for weeks. It is off
// unless the server was started with PUBLIC_BOARD=true.
func (s *server) wall(c *web.Ctx) error {
	if !s.publicBoard {
		return fault.Denied("The public wall board is switched off. Start the server with PUBLIC_BOARD=true to use it.")
	}
	d, err := s.boardData(c)
	if err != nil {
		return err
	}
	d.Public = true
	return c.Render("board", "Wall board", d)
}

func (s *server) areaOptions() ([]web.Option, error) {
	areas, err := s.svc.Areas()
	var out []web.Option
	for _, a := range areas {
		if a.Active {
			out = append(out, web.Option{Value: web.IDString(a.ID), Label: a.Name})
		}
	}
	return out, err
}

func (s *server) panels(c *web.Ctx) error {
	places, err := s.svc.Places(false)
	if err != nil {
		return err
	}
	return c.Render("panels", "Station panels", places)
}

func (s *server) panel(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, err := s.svc.Panel(id)
	if err != nil {
		return err
	}
	return c.Render("panel", p.Place.Station.Code, p)
}
