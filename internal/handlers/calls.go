package handlers

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"zenvosoft.com/andon-alert-system/internal/domain"
	"zenvosoft.com/andon-alert-system/internal/platform/web"
)

var stateOptions = []web.Option{
	{Value: "open", Label: "Open (waiting or being worked on)"},
	{Value: domain.Waiting, Label: "Waiting"},
	{Value: domain.Acknowledged, Label: "Acknowledged"},
	{Value: domain.Resolved, Label: "Resolved"},
	{Value: domain.Cancelled, Label: "Cancelled"},
}

func panelPath(stationID int64) string { return fmt.Sprintf("/stations/%d/panel", stationID) }
func callPath(id int64) string         { return fmt.Sprintf("/calls/%d", id) }

func (s *server) raise(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	typeID := f.ID("type", "Call type", true)
	if !f.OK() {
		return invalid(f)
	}
	_, created, err := s.svc.Raise(c.Actor(), id, typeID, "")
	if err != nil {
		return err
	}
	if !created {
		return c.Redirect(panelPath(id), "ok", "Help has already been called. The first call is still open.")
	}
	return c.Redirect(panelPath(id), "ok", "Help has been called.")
}

// filterData is shared by the call list and the report.
type filterData struct {
	F        *web.Form
	Areas    []web.Option
	Lines    []web.Option
	Stations []web.Option
	Types    []web.Option
	States   []web.Option
}

func (s *server) callFilter(c *web.Ctx) (domain.CallFilter, filterData, error) {
	f := queryForm(c, "from", "to", "area", "line", "station", "type", "state", "q")
	d := filterData{F: f, States: stateOptions}
	var filter domain.CallFilter
	places, err := s.svc.Places(true)
	if err != nil {
		return filter, d, err
	}
	for _, p := range places {
		d.Stations = append(d.Stations, web.Option{Value: web.IDString(p.Station.ID), Label: p.Station.Code + " " + p.Station.Name})
	}
	lines, err := s.svc.Lines()
	if err != nil {
		return filter, d, err
	}
	for _, l := range lines {
		d.Lines = append(d.Lines, web.Option{Value: web.IDString(l.Line.ID), Label: l.Area.Name + " / " + l.Line.Name})
	}
	areas, err := s.svc.Areas()
	if err != nil {
		return filter, d, err
	}
	for _, a := range areas {
		d.Areas = append(d.Areas, web.Option{Value: web.IDString(a.ID), Label: a.Name})
	}
	types, err := s.svc.CallTypes()
	if err != nil {
		return filter, d, err
	}
	for _, t := range types {
		d.Types = append(d.Types, web.Option{Value: web.IDString(t.ID), Label: t.Name})
	}
	filter.From, filter.To = period(f, 7)
	filter.AreaID = f.ID("area", "Area", false)
	filter.LineID = f.ID("line", "Line", false)
	filter.StationID = f.ID("station", "Station", false)
	filter.TypeID = f.ID("type", "Type", false)
	filter.State = f.Choice("state", "State", stateOptions, false)
	filter.Text = f.Text("q", "Search", 100, false)
	return filter, d, nil
}

type callsData struct {
	filterData
	Calls []domain.CallView
	Pager web.Pager
}

func (s *server) calls(c *web.Ctx) error {
	filter, fd, err := s.callFilter(c)
	if err != nil {
		return err
	}
	all, err := s.svc.Calls(filter)
	if err != nil {
		return err
	}
	d := callsData{filterData: fd}
	d.Calls, d.Pager = web.Paginate(c, all, 30)
	return c.Render("calls", "Calls", d)
}

// csvTime prints a moment in server local time with its UTC offset.
func csvTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04:05 -07:00")
}

func csvMinutes(d time.Duration, known bool) string {
	if !known {
		return ""
	}
	return web.FormatFloat(math.Round(d.Minutes()*100) / 100)
}

func (s *server) callsCSV(c *web.Ctx) error {
	filter, _, err := s.callFilter(c)
	if err != nil {
		return err
	}
	all, err := s.svc.Calls(filter)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(all))
	for _, v := range all {
		k := v.Call
		rows = append(rows, []string{
			web.IDString(k.ID), v.Place.Area.Name, v.Place.Line.Name, v.Place.Station.Code, v.Type.Name, k.State,
			csvTime(k.RaisedAt), k.RaisedBy, csvTime(k.AckAt), k.AckBy, csvTime(k.ResolvedAt), k.ResolvedBy,
			csvMinutes(k.AckTime(), !k.AckAt.IsZero()), strconv.FormatInt(k.AckMinutes, 10),
			csvMinutes(k.ResolveTime(), !k.ResolvedAt.IsZero()), strconv.FormatInt(k.ResolveMinutes, 10),
			strconv.Itoa(k.Escalated), k.Note, v.Cause, k.RootCause, k.Action, k.CancelReason,
		})
	}
	return c.CSV("andon-calls.csv", []string{
		"Call", "Area", "Line", "Station", "Type", "State", "Raised", "Raised by", "Acknowledged", "Acknowledged by",
		"Resolved", "Resolved by", "Response min", "Response target min", "Resolve min", "Resolve target min",
		"Highest escalation level", "Note", "Cause", "Root cause detail", "Action taken", "Cancel reason",
	}, rows)
}

type callData struct {
	Call domain.CallDetail
	F    *web.Form
}

func (s *server) call(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	d, err := s.svc.Call(id)
	if err != nil {
		return err
	}
	return c.Render("call", fmt.Sprintf("Call %d", id), callData{
		Call: d, F: web.NewForm(map[string]string{"note": d.Call.Note}),
	})
}

func (s *server) acknowledge(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	by := f.Text("by", "Your name", 60, false)
	if !f.OK() {
		return invalid(f)
	}
	if err := s.svc.Acknowledge(c.Actor(), id, by); err != nil {
		return err
	}
	if f.Get("from") == "panel" {
		d, err := s.svc.Call(id)
		if err != nil {
			return err
		}
		return c.Redirect(panelPath(d.Call.StationID), "ok", "Acknowledged. The response time has been recorded.")
	}
	return c.Redirect(callPath(id), "ok", "Acknowledged. The response time has been recorded.")
}

func (s *server) cancel(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	reason := f.Text("reason", "Reason", 200, true)
	if !f.OK() {
		return invalid(f)
	}
	if err := s.svc.Cancel(c.Actor(), id, reason); err != nil {
		return err
	}
	return c.Redirect(callPath(id), "ok", "Call cancelled.")
}

func (s *server) note(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	text := f.Text("note", "Note", 500, false)
	if !f.OK() {
		return invalid(f)
	}
	if err := s.svc.SetNote(c.Actor(), id, text); err != nil {
		return err
	}
	return c.Redirect(callPath(id), "ok", "Note saved.")
}

type closeData struct {
	Call    domain.CallDetail
	F       *web.Form
	Causes  []web.Option
	Correct bool // correcting a closed call instead of resolving an open one
}

// closeData builds the resolve and correct-cause page. Without a form it is
// prefilled from the call.
func (s *server) closeData(c *web.Ctx, correct bool) (closeData, error) {
	id, err := c.PathID()
	if err != nil {
		return closeData{}, err
	}
	call, err := s.svc.Call(id)
	if err != nil {
		return closeData{}, err
	}
	causes, err := s.svc.CausesFor(call.Call.TypeID, call.Call.CauseID)
	if err != nil {
		return closeData{}, err
	}
	d := closeData{Call: call, Correct: correct, F: web.NewForm(map[string]string{
		"cause": web.IDString(call.Call.CauseID), "root_cause": call.Call.RootCause, "action": call.Call.Action,
	})}
	for _, x := range causes {
		d.Causes = append(d.Causes, web.Option{Value: web.IDString(x.ID), Label: x.Name})
	}
	return d, nil
}

func readClosing(f *web.Form) domain.Closing {
	return domain.Closing{
		By:        f.Text("by", "Your name", 60, false),
		CauseID:   f.ID("cause", "Root cause", false),
		RootCause: f.Text("root_cause", "Details", 500, false),
		Action:    f.Text("action", "Action taken", 500, false),
	}
}

func (s *server) resolveForm(c *web.Ctx) error {
	d, err := s.closeData(c, false)
	if err != nil {
		return err
	}
	if d.Call.Call.State != domain.Acknowledged {
		return c.Redirect(callPath(d.Call.Call.ID), "error", "Only an acknowledged call can be resolved.")
	}
	return c.Render("close", "Resolve call", d)
}

func (s *server) resolve(c *web.Ctx) error {
	d, err := s.closeData(c, false)
	if err != nil {
		return err
	}
	d.F = c.Form()
	in := readClosing(d.F)
	if d.F.OK() {
		err := s.svc.Resolve(c.Actor(), d.Call.Call.ID, in)
		if err == nil {
			return c.Redirect(panelPath(d.Call.Call.StationID), "ok", "Call resolved.")
		}
		if !d.F.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("close", "Resolve call", d)
}

func (s *server) causeCorrectionForm(c *web.Ctx) error {
	d, err := s.closeData(c, true)
	if err != nil {
		return err
	}
	if d.Call.Call.State != domain.Resolved {
		return c.Redirect(callPath(d.Call.Call.ID), "error", "Only a resolved call has a root cause to correct.")
	}
	return c.Render("close", "Correct root cause", d)
}

func (s *server) causeCorrection(c *web.Ctx) error {
	d, err := s.closeData(c, true)
	if err != nil {
		return err
	}
	d.F = c.Form()
	in := readClosing(d.F)
	if d.F.OK() {
		err := s.svc.CorrectCause(c.Actor(), d.Call.Call.ID, in)
		if err == nil {
			return c.Redirect(callPath(d.Call.Call.ID), "ok", "Root cause corrected.")
		}
		if !d.F.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("close", "Correct root cause", d)
}

type reportData struct {
	filterData
	Report domain.Report
	Hours  []web.Point
	Causes []web.Point
}

func (s *server) report(c *web.Ctx) error {
	filter, fd, err := s.callFilter(c)
	if err != nil {
		return err
	}
	rep, err := s.svc.Report(filter)
	if err != nil {
		return err
	}
	d := reportData{filterData: fd, Report: rep}
	for hour, n := range rep.ByHour {
		if n > 0 {
			d.Hours = append(d.Hours, web.Point{Label: domain.ClockText(hour * 60), Value: float64(n)})
		}
	}
	for _, g := range rep.ByCause {
		d.Causes = append(d.Causes, web.Point{Label: g.Label, Value: float64(g.Calls)})
	}
	return c.Render("reports", "Response report", d)
}

func (s *server) reportCSV(c *web.Ctx) error {
	filter, _, err := s.callFilter(c)
	if err != nil {
		return err
	}
	rep, err := s.svc.Report(filter)
	if err != nil {
		return err
	}
	var rows [][]string
	add := func(kind string, groups []domain.Group) {
		for _, g := range groups {
			ackPct, resolvePct := "", ""
			if g.AckJudged() {
				ackPct = web.FormatFloat(math.Round(g.AckOnTimePct()*10) / 10)
			}
			if g.ResolveJudged() {
				resolvePct = web.FormatFloat(math.Round(g.ResolveOnTimePct()*10) / 10)
			}
			rows = append(rows, []string{kind, g.Label, strconv.Itoa(g.Calls), strconv.Itoa(g.Cancelled), strconv.Itoa(g.Escalated),
				csvMinutes(g.AvgAck(), g.Acked > 0), csvMinutes(g.MaxAck, g.Acked > 0), ackPct,
				csvMinutes(g.AvgResolve(), g.Resolved > 0), resolvePct})
		}
	}
	add("Total", []domain.Group{rep.Total})
	add("Type", rep.ByType)
	add("Station", rep.ByStation)
	add("Shift", rep.ByShift)
	add("Cause", rep.ByCause)
	return c.CSV("andon-response.csv", []string{"Group", "Name", "Calls", "Cancelled", "Escalated", "Average response min",
		"Longest response min", "Response on time %", "Average resolve min", "Resolve on time %"}, rows)
}
