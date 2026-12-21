// Package domain holds the andon rules: plant layout, call types with response
// targets, the life of a call for help, escalation and response reports.
package domain

import (
	"time"

	"zenvosoft.com/andon-alert-system/internal/platform/audit"
	"zenvosoft.com/andon-alert-system/internal/platform/store"
)

// Call states. A call moves waiting -> acknowledged -> resolved. It can be
// cancelled from either of the first two.
const (
	Waiting      = "waiting"
	Acknowledged = "acknowledged"
	Resolved     = "resolved"
	Cancelled    = "cancelled"
)

// An escalation level applies until somebody acknowledges, or until the call
// is resolved.
const (
	UntilAcknowledged = "acknowledged"
	UntilResolved     = "resolved"
)

// Tones are the button colours a call type can have.
var Tones = []string{"blue", "purple", "teal", "orange", "pink", "brown", "slate"}

// Area is a department or building section.
type Area struct {
	store.Meta
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// Line is a production line or cell inside an area.
type Line struct {
	store.Meta
	AreaID int64  `json:"area_id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// Station is a place that can call for help. Code is what buttons send.
type Station struct {
	store.Meta
	LineID int64  `json:"line_id"`
	Code   string `json:"code"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// CallType is a kind of help. Both targets count from the moment of raising.
type CallType struct {
	store.Meta
	Code           string `json:"code"`
	Name           string `json:"name"`
	Tone           string `json:"tone"`
	AckMinutes     int64  `json:"ack_minutes"`
	ResolveMinutes int64  `json:"resolve_minutes"`
	Active         bool   `json:"active"`
}

// Level is one escalation step of a call type.
type Level struct {
	store.Meta
	TypeID       int64  `json:"type_id"`
	AfterMinutes int64  `json:"after_minutes"`
	Until        string `json:"until"`
	Notify       string `json:"notify"`
	Active       bool   `json:"active"`
}

// Cause is a root cause offered when closing. TypeID 0 means every type.
type Cause struct {
	store.Meta
	TypeID int64  `json:"type_id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// Shift is a daily period in local wall-clock minutes after midnight. An end
// at or before the start means the shift runs past midnight.
type Shift struct {
	store.Meta
	Name   string `json:"name"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
	Active bool   `json:"active"`
}

// Contains reports whether a minute of the day falls in the shift.
func (s Shift) Contains(minute int) bool {
	if s.Start < s.End {
		return minute >= s.Start && minute < s.End
	}
	return minute >= s.Start || minute < s.End
}

// Hours shows the shift times, e.g. "22:00 to 06:00".
func (s Shift) Hours() string { return ClockText(s.Start) + " to " + ClockText(s.End) }

// ClockText formats minutes after midnight as HH:MM.
func ClockText(minute int) string {
	return time.Date(2000, 1, 1, minute/60, minute%60, 0, 0, time.UTC).Format("15:04")
}

// Call is one request for help. The targets are copied from the call type when
// it is raised, so later changes to targets do not rewrite history.
type Call struct {
	store.Meta
	StationID      int64     `json:"station_id"`
	TypeID         int64     `json:"type_id"`
	State          string    `json:"state"`
	Note           string    `json:"note"`
	RaisedAt       time.Time `json:"raised_at"`
	RaisedBy       string    `json:"raised_by"`
	AckMinutes     int64     `json:"ack_minutes"`
	ResolveMinutes int64     `json:"resolve_minutes"`
	AckAt          time.Time `json:"ack_at"`
	AckBy          string    `json:"ack_by"`
	ResolvedAt     time.Time `json:"resolved_at"`
	ResolvedBy     string    `json:"resolved_by"`
	CauseID        int64     `json:"cause_id"`
	RootCause      string    `json:"root_cause"`
	Action         string    `json:"action"`
	CancelledAt    time.Time `json:"cancelled_at"`
	CancelledBy    string    `json:"cancelled_by"`
	CancelReason   string    `json:"cancel_reason"`
	Escalated      int       `json:"escalated"` // highest level reached, 0 = none
}

// Open reports whether the call still needs somebody.
func (c Call) Open() bool { return c.State == Waiting || c.State == Acknowledged }

// AckDue is when somebody should have acknowledged.
func (c Call) AckDue() time.Time { return c.RaisedAt.Add(minutes(c.AckMinutes)) }

// ResolveDue is when the problem should have been solved.
func (c Call) ResolveDue() time.Time { return c.RaisedAt.Add(minutes(c.ResolveMinutes)) }

// AckTime is raise to acknowledge; zero when never acknowledged.
func (c Call) AckTime() time.Duration {
	if c.AckAt.IsZero() {
		return 0
	}
	return c.AckAt.Sub(c.RaisedAt)
}

// ResolveTime is raise to resolve; zero when not resolved.
func (c Call) ResolveTime() time.Duration {
	if c.ResolvedAt.IsZero() {
		return 0
	}
	return c.ResolvedAt.Sub(c.RaisedAt)
}

// Overdue reports whether an open call has passed the target of its state.
func (c Call) Overdue(now time.Time) bool {
	switch c.State {
	case Waiting:
		return now.After(c.AckDue())
	case Acknowledged:
		return now.After(c.ResolveDue())
	}
	return false
}

// Escalation records that one level was reached. There is at most one per call
// and level.
type Escalation struct {
	store.Meta           // CreatedAt is when the system recorded it
	CallID     int64     `json:"call_id"`
	LevelID    int64     `json:"level_id"`
	Number     int       `json:"number"`
	Notify     string    `json:"notify"`
	DueAt      time.Time `json:"due_at"`
}

// Service is the application's business layer.
type Service struct {
	db          *store.DB
	log         *audit.Log
	areas       *store.Table[Area, *Area]
	lines       *store.Table[Line, *Line]
	stations    *store.Table[Station, *Station]
	types       *store.Table[CallType, *CallType]
	levels      *store.Table[Level, *Level]
	causes      *store.Table[Cause, *Cause]
	shifts      *store.Table[Shift, *Shift]
	calls       *store.Table[Call, *Call]
	escalations *store.Table[Escalation, *Escalation]
}

// New registers the tables. Call it before the database is loaded.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db:          db,
		log:         log,
		areas:       store.NewTable[Area](db, "areas"),
		lines:       store.NewTable[Line](db, "lines"),
		stations:    store.NewTable[Station](db, "stations"),
		types:       store.NewTable[CallType](db, "call_types"),
		levels:      store.NewTable[Level](db, "levels"),
		causes:      store.NewTable[Cause](db, "causes"),
		shifts:      store.NewTable[Shift](db, "shifts"),
		calls:       store.NewTable[Call](db, "calls"),
		escalations: store.NewTable[Escalation](db, "escalations"),
	}
}

func minutes(n int64) time.Duration { return time.Duration(n) * time.Minute }

func find[T any, P store.Row[T]](db *store.DB, t *store.Table[T, P], id int64) (T, error) {
	var v T
	err := db.View(func(tx *store.Tx) error {
		var err error
		v, err = t.Get(tx, id)
		return err
	})
	return v, err
}

func list[T any, P store.Row[T]](db *store.DB, t *store.Table[T, P]) ([]T, error) {
	var out []T
	err := db.View(func(tx *store.Tx) error {
		out = t.List(tx, nil)
		return nil
	})
	return out, err
}
