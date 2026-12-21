package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/andon-alert-system/internal/platform/audit"
	"zenvosoft.com/andon-alert-system/internal/platform/fault"
	"zenvosoft.com/andon-alert-system/internal/platform/store"
)

// CallView is a call with everything needed to show it, as of Now.
type CallView struct {
	Call  Call
	Place Place
	Type  CallType
	Cause string
	Now   time.Time
}

// Elapsed is the time since raising, stopping when the call was closed.
func (v CallView) Elapsed() time.Duration {
	switch v.Call.State {
	case Resolved:
		return v.Call.ResolveTime()
	case Cancelled:
		return v.Call.CancelledAt.Sub(v.Call.RaisedAt)
	}
	return v.Now.Sub(v.Call.RaisedAt)
}

// Overdue reports whether the open call is past its current target.
func (v CallView) Overdue() bool { return v.Call.Overdue(v.Now) }

// Signal is the display state: overdue, waiting, working, resolved, cancelled.
func (v CallView) Signal() string {
	switch {
	case v.Overdue():
		return "overdue"
	case v.Call.State == Acknowledged:
		return "working"
	}
	return v.Call.State
}

// SignalText is the label for Signal.
func (v CallView) SignalText() string {
	switch {
	case v.Overdue() && v.Call.State == Waiting:
		return "No response, overdue"
	case v.Overdue():
		return "Not solved, overdue"
	case v.Call.State == Waiting:
		return "Waiting for help"
	case v.Call.State == Acknowledged:
		return "Being worked on"
	case v.Call.State == Resolved:
		return "Resolved"
	}
	return "Cancelled"
}

// BadgeKind maps Signal to a badge colour.
func (v CallView) BadgeKind() string {
	switch v.Signal() {
	case "overdue":
		return "bad"
	case Waiting:
		return "warn"
	case "working":
		return "info"
	case Resolved:
		return "good"
	}
	return "muted"
}

// AckLate reports whether an acknowledged call was answered after its target.
func (v CallView) AckLate() bool {
	return !v.Call.AckAt.IsZero() && v.Call.AckAt.After(v.Call.AckDue())
}

// ResolveLate reports whether a resolved call took longer than its target.
func (v CallView) ResolveLate() bool {
	return !v.Call.ResolvedAt.IsZero() && v.Call.ResolvedAt.After(v.Call.ResolveDue())
}

func (r refs) view(c Call, now time.Time) CallView {
	return CallView{Call: c, Place: r.place(c.StationID), Type: r.types[c.TypeID], Cause: r.causes[c.CauseID].Name, Now: now}
}

// Raise opens a call. When the station already has an open call of this type,
// that call is returned with created false: pressing a button twice is normal.
func (s *Service) Raise(actor string, stationID, typeID int64, note string) (call Call, created bool, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		st, err := s.stations.Get(tx, stationID)
		if err != nil {
			return err
		}
		if !st.Active {
			return fault.Invalid("", "Station %s is retired.", st.Code)
		}
		t, err := s.types.Get(tx, typeID)
		if err != nil {
			return err
		}
		if !t.Active {
			return fault.Invalid("", "%s calls are no longer used.", t.Name)
		}
		if open, found := s.openCall(tx, stationID, typeID); found {
			call = open
			return nil
		}
		call = Call{
			StationID: stationID, TypeID: typeID, State: Waiting, Note: note,
			RaisedAt: time.Now().UTC(), RaisedBy: actor,
			AckMinutes: t.AckMinutes, ResolveMinutes: t.ResolveMinutes,
		}
		if err := s.calls.Insert(tx, &call); err != nil {
			return err
		}
		created = true
		return s.log.Add(tx, actor, "raised", "call", call.ID, t.Name+" at "+st.Code)
	})
	return call, created, err
}

func (s *Service) openCall(tx *store.Tx, stationID, typeID int64) (Call, bool) {
	return s.calls.First(tx, func(c Call) bool {
		return c.StationID == stationID && c.TypeID == typeID && c.Open()
	})
}

// change loads a call, brings its escalations up to date, applies fn and
// stores the result. Escalating first means a level that came due just before
// the button press is still recorded.
func (s *Service) change(id int64, fn func(tx *store.Tx, c *Call, now time.Time) error) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.calls.Get(tx, id)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if _, err := s.escalate(tx, &c, now); err != nil {
			return err
		}
		if err := fn(tx, &c, now); err != nil {
			return err
		}
		return s.calls.Update(tx, &c)
	})
}

// Acknowledge records that somebody is on the way. by is the person who
// answered; empty means the signed-in user.
func (s *Service) Acknowledge(actor string, id int64, by string) error {
	if by == "" {
		by = actor
	}
	return s.change(id, func(tx *store.Tx, c *Call, now time.Time) error {
		switch c.State {
		case Acknowledged:
			return fault.Invalid("", "%s has already acknowledged this call.", c.AckBy)
		case Resolved, Cancelled:
			return fault.Invalid("", "This call is already closed.")
		}
		c.State, c.AckAt, c.AckBy = Acknowledged, now, by
		return s.log.Add(tx, actor, "acknowledged", "call", c.ID, "by "+by)
	})
}

// Closing is what is recorded when a call is resolved.
type Closing struct {
	By        string
	CauseID   int64
	RootCause string
	Action    string
}

// checkCause makes sure a root cause is given: from the list when the list has
// entries for this call type, otherwise in words.
func (s *Service) checkCause(tx *store.Tx, typeID int64, in Closing) error {
	if in.CauseID != 0 {
		cause, err := s.causes.Get(tx, in.CauseID)
		if err != nil || !cause.Active || (cause.TypeID != 0 && cause.TypeID != typeID) {
			return fault.Invalid("cause", "Choose a cause from the list.")
		}
		return nil
	}
	if s.causes.Count(tx, func(c Cause) bool { return c.Active && (c.TypeID == 0 || c.TypeID == typeID) }) > 0 {
		return fault.Invalid("cause", "Root cause is required.")
	}
	if in.RootCause == "" {
		return fault.Invalid("root_cause", "Describe the root cause.")
	}
	return nil
}

// Resolve closes an acknowledged call with its root cause.
func (s *Service) Resolve(actor string, id int64, in Closing) error {
	if in.By == "" {
		in.By = actor
	}
	return s.change(id, func(tx *store.Tx, c *Call, now time.Time) error {
		switch c.State {
		case Waiting:
			return fault.Invalid("", "Acknowledge the call first, so the response time is known.")
		case Resolved, Cancelled:
			return fault.Invalid("", "This call is already closed.")
		}
		if err := s.checkCause(tx, c.TypeID, in); err != nil {
			return err
		}
		c.State, c.ResolvedAt, c.ResolvedBy = Resolved, now, in.By
		c.CauseID, c.RootCause, c.Action = in.CauseID, in.RootCause, in.Action
		return s.log.Add(tx, actor, "resolved", "call", c.ID, "by "+in.By)
	})
}

// CorrectCause changes the root cause of a resolved call. Times never change.
func (s *Service) CorrectCause(actor string, id int64, in Closing) error {
	return s.change(id, func(tx *store.Tx, c *Call, _ time.Time) error {
		if c.State != Resolved {
			return fault.Invalid("", "Only a resolved call has a root cause to correct.")
		}
		// A cause that was retired since closing may stay as it is.
		if in.CauseID == 0 || in.CauseID != c.CauseID {
			if err := s.checkCause(tx, c.TypeID, in); err != nil {
				return err
			}
		}
		old := s.causeName(tx, c.CauseID)
		c.CauseID, c.RootCause, c.Action = in.CauseID, in.RootCause, in.Action
		return s.log.Add(tx, actor, "corrected cause", "call", c.ID,
			fmt.Sprintf("from %q to %q", old, s.causeName(tx, c.CauseID)))
	})
}

func (s *Service) causeName(tx *store.Tx, id int64) string {
	if id == 0 {
		return "not listed"
	}
	c, err := s.causes.Get(tx, id)
	if err != nil {
		return "unknown"
	}
	return c.Name
}

// Cancel closes a call raised by mistake. It is left out of response times.
func (s *Service) Cancel(actor string, id int64, reason string) error {
	if reason == "" {
		return fault.Invalid("reason", "Say why the call is cancelled.")
	}
	return s.change(id, func(tx *store.Tx, c *Call, now time.Time) error {
		if !c.Open() {
			return fault.Invalid("", "This call is already closed.")
		}
		c.State, c.CancelledAt, c.CancelledBy, c.CancelReason = Cancelled, now, actor, reason
		return s.log.Add(tx, actor, "cancelled", "call", c.ID, reason)
	})
}

// SetNote changes the description of an open call.
func (s *Service) SetNote(actor string, id int64, note string) error {
	return s.change(id, func(tx *store.Tx, c *Call, _ time.Time) error {
		if !c.Open() {
			return fault.Invalid("", "This call is already closed.")
		}
		c.Note = note
		return s.log.Add(tx, actor, "changed note", "call", c.ID, note)
	})
}

// escalate records every level that has come due and has not been recorded
// for this call. It changes c but does not store it.
func (s *Service) escalate(tx *store.Tx, c *Call, now time.Time) (bool, error) {
	if !c.Open() {
		return false, nil
	}
	changed := false
	for i, l := range s.activeLevels(tx, c.TypeID) {
		due := c.RaisedAt.Add(minutes(l.AfterMinutes))
		if now.Before(due) || (l.Until == UntilAcknowledged && c.State != Waiting) {
			continue
		}
		if _, done := s.escalations.First(tx, func(e Escalation) bool { return e.CallID == c.ID && e.LevelID == l.ID }); done {
			continue
		}
		e := Escalation{CallID: c.ID, LevelID: l.ID, Number: i + 1, Notify: l.Notify, DueAt: due}
		if err := s.escalations.Insert(tx, &e); err != nil {
			return false, err
		}
		if err := s.log.Add(tx, "system", "escalated", "call", c.ID, fmt.Sprintf("level %d after %d min: %s", e.Number, l.AfterMinutes, l.Notify)); err != nil {
			return false, err
		}
		c.Escalated = max(c.Escalated, e.Number)
		changed = true
	}
	return changed, nil
}

// EscalateDue records the levels that have come due on all open calls and
// returns how many calls changed. The background loop calls it.
func (s *Service) EscalateDue() (int, error) {
	n := 0
	err := s.db.Update(func(tx *store.Tx) error {
		n = 0
		now := time.Now().UTC()
		for _, c := range s.calls.List(tx, Call.Open) {
			changed, err := s.escalate(tx, &c, now)
			if err != nil {
				return err
			}
			if !changed {
				continue
			}
			if err := s.calls.Update(tx, &c); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// CallDetail is a call with its history.
type CallDetail struct {
	CallView
	Escalations []Escalation
	History     []audit.Entry
}

// Call returns one call with its escalations and history.
func (s *Service) Call(id int64) (CallDetail, error) {
	var d CallDetail
	err := s.db.View(func(tx *store.Tx) error {
		c, err := s.calls.Get(tx, id)
		if err != nil {
			return err
		}
		d.CallView = s.loadRefs(tx).view(c, time.Now().UTC())
		d.Escalations = s.escalations.List(tx, func(e Escalation) bool { return e.CallID == id })
		d.History = s.log.For(tx, "call", id)
		return nil
	})
	return d, err
}

// CausesFor lists the active causes that fit a call type. keep is included
// even when retired, so an existing choice can be shown.
func (s *Service) CausesFor(typeID, keep int64) ([]Cause, error) {
	var out []Cause
	err := s.db.View(func(tx *store.Tx) error {
		out = s.causes.List(tx, func(c Cause) bool {
			return (keep != 0 && c.ID == keep) || (c.Active && (c.TypeID == 0 || c.TypeID == typeID))
		})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// CallFilter selects calls. Zero values mean "any". From is inclusive and To
// exclusive, both compared with the time the call was raised.
type CallFilter struct {
	From, To  time.Time
	AreaID    int64
	LineID    int64
	StationID int64
	TypeID    int64
	State     string // a call state, or "open"
	Text      string
}

func (f CallFilter) match(v CallView) bool {
	c := v.Call
	switch {
	case !f.From.IsZero() && c.RaisedAt.Before(f.From),
		!f.To.IsZero() && !c.RaisedAt.Before(f.To),
		f.AreaID != 0 && v.Place.Area.ID != f.AreaID,
		f.LineID != 0 && v.Place.Line.ID != f.LineID,
		f.StationID != 0 && c.StationID != f.StationID,
		f.TypeID != 0 && c.TypeID != f.TypeID,
		f.State == "open" && !c.Open(),
		f.State != "" && f.State != "open" && c.State != f.State:
		return false
	}
	if f.Text == "" {
		return true
	}
	hay := strings.ToLower(strings.Join([]string{v.Place.Station.Code, v.Place.Station.Name, v.Place.Line.Name,
		c.Note, v.Cause, c.RootCause, c.Action, c.RaisedBy, c.AckBy, c.ResolvedBy}, " "))
	return strings.Contains(hay, strings.ToLower(f.Text))
}

// Calls lists matching calls, newest first.
func (s *Service) Calls(f CallFilter) ([]CallView, error) {
	var out []CallView
	err := s.db.View(func(tx *store.Tx) error {
		out = s.callViews(tx, f)
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Call.RaisedAt.After(out[j].Call.RaisedAt) })
	return out, err
}

func (s *Service) callViews(tx *store.Tx, f CallFilter) []CallView {
	r, now := s.loadRefs(tx), time.Now().UTC()
	out := make([]CallView, 0)
	for _, c := range s.calls.List(tx, nil) {
		if v := r.view(c, now); f.match(v) {
			out = append(out, v)
		}
	}
	return out
}

// BoardStation is one tile on the wall board.
type BoardStation struct {
	Place Place
	Calls []CallView
}

// Signal is the most urgent signal at the station; "ok" when it needs nothing.
func (b BoardStation) Signal() string {
	worst, rank := "ok", 0
	order := map[string]int{"working": 1, Waiting: 2, "overdue": 3}
	for _, v := range b.Calls {
		if n := order[v.Signal()]; n > rank {
			worst, rank = v.Signal(), n
		}
	}
	return worst
}

// BoardLine is one row of the wall board.
type BoardLine struct {
	Area     Area
	Line     Line
	Stations []BoardStation
}

// Board is the live state of the floor.
type Board struct {
	Lines                               []BoardLine
	Waiting, Working, Overdue, Stations int
	At                                  time.Time
}

// Board returns the live board, optionally for one area.
func (s *Service) Board(areaID int64) (Board, error) {
	b := Board{At: time.Now().UTC()}
	err := s.db.View(func(tx *store.Tx) error {
		open := make(map[int64][]CallView)
		for _, v := range s.callViews(tx, CallFilter{State: "open", AreaID: areaID}) {
			open[v.Call.StationID] = append(open[v.Call.StationID], v)
			switch v.Signal() {
			case "overdue":
				b.Overdue++
			case "working":
				b.Working++
			default:
				b.Waiting++
			}
		}
		for _, p := range s.places(tx, false) {
			if areaID != 0 && p.Area.ID != areaID {
				continue
			}
			b.Stations++
			if n := len(b.Lines); n == 0 || b.Lines[n-1].Line.ID != p.Line.ID {
				b.Lines = append(b.Lines, BoardLine{Area: p.Area, Line: p.Line})
			}
			row := &b.Lines[len(b.Lines)-1]
			row.Stations = append(row.Stations, BoardStation{Place: p, Calls: open[p.Station.ID]})
		}
		return nil
	})
	return b, err
}

// Button is one call type on a station panel with its open call, if any.
type Button struct {
	Type CallType
	Open bool
	View CallView
}

// Panel is the station page.
type Panel struct {
	Place   Place
	Buttons []Button
}

// Panel returns the buttons of a station.
func (s *Service) Panel(stationID int64) (Panel, error) {
	var p Panel
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.stations.Get(tx, stationID); err != nil {
			return err
		}
		r, now := s.loadRefs(tx), time.Now().UTC()
		p.Place = r.place(stationID)
		for _, t := range s.types.List(tx, func(t CallType) bool { return t.Active }) {
			b := Button{Type: t}
			if c, found := s.openCall(tx, stationID, t.ID); found {
				b.Open, b.View = true, r.view(c, now)
			}
			p.Buttons = append(p.Buttons, b)
		}
		return nil
	})
	return p, err
}

// RecentEscalation is an escalation with its call.
type RecentEscalation struct {
	Escalation Escalation
	View       CallView
}

// Escalations lists the newest escalations, at most limit.
func (s *Service) Escalations(limit int) ([]RecentEscalation, error) {
	var out []RecentEscalation
	err := s.db.View(func(tx *store.Tx) error {
		r, now := s.loadRefs(tx), time.Now().UTC()
		all := s.escalations.List(tx, nil)
		for i := len(all) - 1; i >= 0 && len(out) < limit; i-- {
			c, err := s.calls.Get(tx, all[i].CallID)
			if err != nil {
				return err
			}
			out = append(out, RecentEscalation{Escalation: all[i], View: r.view(c, now)})
		}
		return nil
	})
	return out, err
}

// Lookup finds a station and call type by the codes a button sends.
func (s *Service) Lookup(stationCode, typeCode string) (Station, CallType, error) {
	var st Station
	var t CallType
	err := s.db.View(func(tx *store.Tx) error {
		var ok bool
		if st, ok = s.stations.First(tx, func(x Station) bool { return x.Code == NormalCode(stationCode) }); !ok {
			return fault.Invalid("station", "Unknown station code %q.", stationCode)
		}
		if t, ok = s.types.First(tx, func(x CallType) bool { return x.Code == NormalCode(typeCode) }); !ok {
			return fault.Invalid("type", "Unknown call type code %q.", typeCode)
		}
		return nil
	})
	return st, t, err
}

// OpenCallAt returns the open call of a type at a station.
func (s *Service) OpenCallAt(stationID, typeID int64) (Call, error) {
	var c Call
	err := s.db.View(func(tx *store.Tx) error {
		var ok bool
		if c, ok = s.openCall(tx, stationID, typeID); !ok {
			return fault.Invalid("", "There is no open call of this type at this station.")
		}
		return nil
	})
	return c, err
}

// CauseByName finds an active cause that fits a call type.
func (s *Service) CauseByName(typeID int64, name string) (int64, error) {
	causes, err := s.CausesFor(typeID, 0)
	if err != nil {
		return 0, err
	}
	for _, c := range causes {
		if strings.EqualFold(c.Name, name) {
			return c.ID, nil
		}
	}
	return 0, fault.Invalid("cause", "Unknown cause %q for this call type.", name)
}
