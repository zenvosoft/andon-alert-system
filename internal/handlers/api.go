package handlers

import (
	"net/http"
	"slices"
	"time"
	"unicode/utf8"

	"zenvosoft.com/andon-alert-system/internal/domain"
	"zenvosoft.com/andon-alert-system/internal/platform/auth"
	"zenvosoft.com/andon-alert-system/internal/platform/fault"
	"zenvosoft.com/andon-alert-system/internal/platform/web"
)

func (s *server) apiRoutes() {
	s.app.API("POST /api/v1/buttons", auth.Operator, s.apiButton)
	s.app.API("GET /api/v1/lamps", auth.Viewer, s.apiLamps)
	s.app.API("GET /api/v1/calls", auth.Viewer, s.apiCalls)
	s.app.API("GET /api/v1/calls/{id}", auth.Viewer, s.apiCall)
	s.app.API("POST /api/v1/calls/{id}/acknowledge", auth.Operator, s.apiAcknowledge)
	s.app.API("POST /api/v1/calls/{id}/resolve", auth.Operator, s.apiResolve)
	s.app.API("POST /api/v1/calls/{id}/cancel", auth.Operator, s.apiCancel)
}

type callJSON struct {
	ID             int64      `json:"id"`
	Station        string     `json:"station"`
	Line           string     `json:"line"`
	Area           string     `json:"area"`
	Type           string     `json:"type"`
	State          string     `json:"state"`
	Overdue        bool       `json:"overdue"`
	Escalation     int        `json:"escalation_level"`
	Note           string     `json:"note"`
	RaisedAt       time.Time  `json:"raised_at"`
	RaisedBy       string     `json:"raised_by"`
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
	AcknowledgedBy string     `json:"acknowledged_by"`
	ResolvedAt     *time.Time `json:"resolved_at"`
	ResolvedBy     string     `json:"resolved_by"`
	CancelledAt    *time.Time `json:"cancelled_at"`
	Cause          string     `json:"cause"`
	RootCause      string     `json:"root_cause"`
	Action         string     `json:"action"`
	ElapsedSeconds int64      `json:"elapsed_seconds"`
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func toJSON(v domain.CallView) callJSON {
	k := v.Call
	return callJSON{
		ID: k.ID, Station: v.Place.Station.Code, Line: v.Place.Line.Name, Area: v.Place.Area.Name, Type: v.Type.Code,
		State: k.State, Overdue: v.Overdue(), Escalation: k.Escalated, Note: k.Note,
		RaisedAt: k.RaisedAt, RaisedBy: k.RaisedBy,
		AcknowledgedAt: optionalTime(k.AckAt), AcknowledgedBy: k.AckBy,
		ResolvedAt: optionalTime(k.ResolvedAt), ResolvedBy: k.ResolvedBy, CancelledAt: optionalTime(k.CancelledAt),
		Cause: v.Cause, RootCause: k.RootCause, Action: k.Action, ElapsedSeconds: int64(v.Elapsed().Seconds()),
	}
}

func (s *server) writeCall(c *web.Ctx, status int, id int64) error {
	d, err := s.svc.Call(id)
	if err != nil {
		return err
	}
	return c.JSON(status, toJSON(d.CallView))
}

// tooLong checks a text from an API request.
func tooLong(name, value string, limit int) error {
	if utf8.RuneCountInString(value) > limit {
		return fault.Invalid(name, "%s must be at most %d characters.", name, limit)
	}
	return nil
}

// apiButton serves physical buttons, which know their station and call type
// but not a call number. Repeating a raise is harmless.
func (s *server) apiButton(c *web.Ctx) error {
	var in struct {
		Station string `json:"station"`
		Type    string `json:"type"`
		Action  string `json:"action"` // raise (default), acknowledge or cancel
		By      string `json:"by"`
		Note    string `json:"note"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if err := tooLong("by", in.By, 60); err != nil {
		return err
	}
	if err := tooLong("note", in.Note, 500); err != nil {
		return err
	}
	st, t, err := s.svc.Lookup(in.Station, in.Type)
	if err != nil {
		return err
	}
	switch in.Action {
	case "", "raise":
		call, created, err := s.svc.Raise(c.Actor(), st.ID, t.ID, in.Note)
		if err != nil {
			return err
		}
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		return s.writeCall(c, status, call.ID)
	case "acknowledge", "cancel":
		call, err := s.svc.OpenCallAt(st.ID, t.ID)
		if err != nil {
			return err
		}
		if in.Action == "acknowledge" {
			err = s.svc.Acknowledge(c.Actor(), call.ID, in.By)
		} else {
			err = s.svc.Cancel(c.Actor(), call.ID, "Cancelled with the station button")
		}
		if err != nil {
			return err
		}
		return s.writeCall(c, http.StatusOK, call.ID)
	}
	return fault.Invalid("action", "action must be raise, acknowledge or cancel.")
}

type lampJSON struct {
	Station string   `json:"station"`
	Lamp    string   `json:"lamp"`
	Flash   bool     `json:"flash"`
	Types   []string `json:"types"`
}

// lampColours maps a station signal to a stack light.
var lampColours = map[string]string{"ok": "green", "working": "blue", domain.Waiting: "amber", "overdue": "red"}

func (s *server) apiLamps(c *web.Ctx) error {
	board, err := s.svc.Board(0)
	if err != nil {
		return err
	}
	only := domain.NormalCode(c.Query("station"))
	out := make([]lampJSON, 0, board.Stations)
	for _, line := range board.Lines {
		for _, st := range line.Stations {
			if only != "" && st.Place.Station.Code != only {
				continue
			}
			signal := st.Signal()
			lamp := lampJSON{Station: st.Place.Station.Code, Lamp: lampColours[signal],
				Flash: signal == domain.Waiting || signal == "overdue", Types: []string{}}
			for _, v := range st.Calls {
				lamp.Types = append(lamp.Types, v.Type.Code)
			}
			out = append(out, lamp)
		}
	}
	if only != "" && len(out) == 0 {
		return fault.Invalid("station", "Unknown station code %q.", c.Query("station"))
	}
	return c.JSON(http.StatusOK, map[string]any{"at": board.At, "lamps": out})
}

const apiCallLimit = 500

func (s *server) apiCalls(c *web.Ctx) error {
	state := c.Query("state")
	if state != "" && !slices.ContainsFunc(stateOptions, func(o web.Option) bool { return o.Value == state }) {
		return fault.Invalid("state", "state must be open, waiting, acknowledged, resolved or cancelled.")
	}
	filter := domain.CallFilter{State: state}
	if since := c.Query("since"); since != "" {
		t, err := time.Parse(time.RFC3339, since)
		if err != nil {
			return fault.Invalid("since", "since must look like 2025-01-31T06:00:00Z.")
		}
		filter.From = t
	}
	calls, err := s.svc.Calls(filter)
	if err != nil {
		return err
	}
	total := len(calls)
	calls = calls[:min(total, apiCallLimit)]
	out := make([]callJSON, 0, len(calls))
	for _, v := range calls {
		out = append(out, toJSON(v))
	}
	return c.JSON(http.StatusOK, map[string]any{"total": total, "calls": out})
}

func (s *server) apiCall(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.writeCall(c, http.StatusOK, id)
}

func (s *server) apiAcknowledge(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	var in struct {
		By string `json:"by"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if err := tooLong("by", in.By, 60); err != nil {
		return err
	}
	if err := s.svc.Acknowledge(c.Actor(), id, in.By); err != nil {
		return err
	}
	return s.writeCall(c, http.StatusOK, id)
}

func (s *server) apiResolve(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	var in struct {
		By        string `json:"by"`
		Cause     string `json:"cause"`
		RootCause string `json:"root_cause"`
		Action    string `json:"action"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if err := tooLong("by", in.By, 60); err != nil {
		return err
	}
	if err := tooLong("root_cause", in.RootCause, 500); err != nil {
		return err
	}
	if err := tooLong("action", in.Action, 500); err != nil {
		return err
	}
	closing := domain.Closing{By: in.By, RootCause: in.RootCause, Action: in.Action}
	if in.Cause != "" {
		d, err := s.svc.Call(id)
		if err != nil {
			return err
		}
		if closing.CauseID, err = s.svc.CauseByName(d.Call.TypeID, in.Cause); err != nil {
			return err
		}
	}
	if err := s.svc.Resolve(c.Actor(), id, closing); err != nil {
		return err
	}
	return s.writeCall(c, http.StatusOK, id)
}

func (s *server) apiCancel(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if err := tooLong("reason", in.Reason, 200); err != nil {
		return err
	}
	if err := s.svc.Cancel(c.Actor(), id, in.Reason); err != nil {
		return err
	}
	return s.writeCall(c, http.StatusOK, id)
}
