package domain

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"zenvosoft.com/andon-alert-system/internal/platform/fault"
	"zenvosoft.com/andon-alert-system/internal/platform/store"
)

// The Save methods add a record when its ID is 0 and otherwise replace it. The
// caller supplies the Version it edited, so two people cannot silently
// overwrite each other.

var codeRE = regexp.MustCompile(`^[A-Z0-9][A-Z0-9._-]*$`)

// NormalCode is the stored form of a station or call type code.
func NormalCode(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

// save inserts or updates v and writes the audit entry.
func save[T any, P store.Row[T]](s *Service, tx *store.Tx, t *store.Table[T, P], v *T, actor, entity, detail string) (int64, error) {
	action := "updated"
	var err error
	if P(v).GetMeta().ID == 0 {
		action = "created"
		err = t.Insert(tx, v)
	} else {
		err = t.Update(tx, v)
	}
	if err != nil {
		return 0, err
	}
	id := P(v).GetMeta().ID
	return id, s.log.Add(tx, actor, action, entity, id, detail)
}

func activeText(active bool) string {
	if active {
		return "active"
	}
	return "retired"
}

// SaveArea adds or changes an area.
func (s *Service) SaveArea(actor string, a Area) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.areas.First(tx, func(x Area) bool { return x.ID != a.ID && strings.EqualFold(x.Name, a.Name) }); dup {
			return fault.Invalid("name", "Another area has this name.")
		}
		if !a.Active && s.lines.Count(tx, func(l Line) bool { return l.AreaID == a.ID && l.Active }) > 0 {
			return fault.Invalid("active", "Retire or move this area's lines first.")
		}
		_, err := save(s, tx, s.areas, &a, actor, "area", a.Name+", "+activeText(a.Active))
		return err
	})
}

// SaveLine adds or changes a line.
func (s *Service) SaveLine(actor string, l Line) error {
	return s.db.Update(func(tx *store.Tx) error {
		area, err := s.areas.Get(tx, l.AreaID)
		if err != nil {
			return fault.Invalid("area", "Choose an area.")
		}
		if l.Active && !area.Active {
			return fault.Invalid("area", "That area is retired.")
		}
		if _, dup := s.lines.First(tx, func(x Line) bool {
			return x.ID != l.ID && x.AreaID == l.AreaID && strings.EqualFold(x.Name, l.Name)
		}); dup {
			return fault.Invalid("name", "This area already has a line with that name.")
		}
		if !l.Active && s.stations.Count(tx, func(x Station) bool { return x.LineID == l.ID && x.Active }) > 0 {
			return fault.Invalid("active", "Retire or move this line's stations first.")
		}
		_, err = save(s, tx, s.lines, &l, actor, "line", l.Name+", "+activeText(l.Active))
		return err
	})
}

// SaveStation adds or changes a station.
func (s *Service) SaveStation(actor string, st Station) error {
	st.Code = NormalCode(st.Code)
	if !codeRE.MatchString(st.Code) {
		return fault.Invalid("code", "Use letters, digits, dots, dashes and underscores only.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		line, err := s.lines.Get(tx, st.LineID)
		if err != nil {
			return fault.Invalid("line", "Choose a line.")
		}
		if st.Active && !line.Active {
			return fault.Invalid("line", "That line is retired.")
		}
		if _, dup := s.stations.First(tx, func(x Station) bool { return x.ID != st.ID && x.Code == st.Code }); dup {
			return fault.Invalid("code", "Another station has this code.")
		}
		if !st.Active && s.calls.Count(tx, func(c Call) bool { return c.StationID == st.ID && c.Open() }) > 0 {
			return fault.Invalid("active", "This station has an open call. Close it first.")
		}
		_, err = save(s, tx, s.stations, &st, actor, "station", st.Code+", "+activeText(st.Active))
		return err
	})
}

// SaveCallType adds or changes a call type and returns its ID.
func (s *Service) SaveCallType(actor string, t CallType) (int64, error) {
	t.Code = NormalCode(t.Code)
	if !codeRE.MatchString(t.Code) {
		return 0, fault.Invalid("code", "Use letters, digits, dots, dashes and underscores only.")
	}
	if !slices.Contains(Tones, t.Tone) {
		return 0, fault.Invalid("tone", "Choose a button colour.")
	}
	if t.AckMinutes < 1 {
		return 0, fault.Invalid("ack", "The acknowledge target must be at least 1 minute.")
	}
	if t.ResolveMinutes < t.AckMinutes {
		return 0, fault.Invalid("resolve", "The resolve target counts from raising, so it cannot be shorter than the acknowledge target.")
	}
	var id int64
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.types.First(tx, func(x CallType) bool {
			return x.ID != t.ID && (x.Code == t.Code || strings.EqualFold(x.Name, t.Name))
		}); dup {
			return fault.Invalid("code", "Another call type has this code or name.")
		}
		if !t.Active && s.calls.Count(tx, func(c Call) bool { return c.TypeID == t.ID && c.Open() }) > 0 {
			return fault.Invalid("active", "There are open calls of this type. Close them first.")
		}
		var err error
		id, err = save(s, tx, s.types, &t, actor, "call type",
			fmt.Sprintf("%s, acknowledge %d min, resolve %d min, %s", t.Name, t.AckMinutes, t.ResolveMinutes, activeText(t.Active)))
		return err
	})
	return id, err
}

// AddLevel adds an escalation step to a call type.
func (s *Service) AddLevel(actor string, l Level) error {
	if l.Until != UntilAcknowledged && l.Until != UntilResolved {
		return fault.Invalid("until", "Choose when this level stops applying.")
	}
	if l.AfterMinutes < 1 {
		return fault.Invalid("after", "Escalate after at least 1 minute.")
	}
	l.Active = true
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.types.Get(tx, l.TypeID)
		if err != nil {
			return err
		}
		if _, dup := s.levels.First(tx, func(x Level) bool {
			return x.Active && x.TypeID == l.TypeID && x.AfterMinutes == l.AfterMinutes && x.Until == l.Until
		}); dup {
			return fault.Invalid("after", "There is already a level at that time.")
		}
		_, err = save(s, tx, s.levels, &l, actor, "escalation level",
			fmt.Sprintf("%s: after %d min notify %s", t.Name, l.AfterMinutes, l.Notify))
		return err
	})
}

// RetireLevel stops a level. Escalations it already recorded stay.
func (s *Service) RetireLevel(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		l, err := s.levels.Get(tx, id)
		if err != nil {
			return err
		}
		if !l.Active {
			return fault.Invalid("", "This level is already removed.")
		}
		l.Active = false
		if err := s.levels.Update(tx, &l); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "retired", "escalation level", id, fmt.Sprintf("after %d min notify %s", l.AfterMinutes, l.Notify))
	})
}

// SaveCause adds or changes a root cause.
func (s *Service) SaveCause(actor string, c Cause) error {
	return s.db.Update(func(tx *store.Tx) error {
		if c.TypeID != 0 {
			if _, err := s.types.Get(tx, c.TypeID); err != nil {
				return fault.Invalid("type", "Choose a call type.")
			}
		}
		if _, dup := s.causes.First(tx, func(x Cause) bool {
			return x.ID != c.ID && x.TypeID == c.TypeID && strings.EqualFold(x.Name, c.Name)
		}); dup {
			return fault.Invalid("name", "This cause already exists.")
		}
		_, err := save(s, tx, s.causes, &c, actor, "cause", c.Name+", "+activeText(c.Active))
		return err
	})
}

// SaveShift adds or changes a shift. Active shifts may not overlap, because a
// call must count in one shift only.
func (s *Service) SaveShift(actor string, sh Shift) error {
	if sh.Start < 0 || sh.Start >= 24*60 || sh.End < 0 || sh.End >= 24*60 {
		return fault.Invalid("start", "Enter times between 00:00 and 23:59.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.shifts.First(tx, func(x Shift) bool { return x.ID != sh.ID && strings.EqualFold(x.Name, sh.Name) }); dup {
			return fault.Invalid("name", "Another shift has this name.")
		}
		if sh.Active {
			for _, other := range s.shifts.List(tx, func(x Shift) bool { return x.Active && x.ID != sh.ID }) {
				for m := 0; m < 24*60; m++ {
					if sh.Contains(m) && other.Contains(m) {
						return fault.Invalid("start", "This overlaps with %s (%s).", other.Name, other.Hours())
					}
				}
			}
		}
		_, err := save(s, tx, s.shifts, &sh, actor, "shift", sh.Name+" "+sh.Hours()+", "+activeText(sh.Active))
		return err
	})
}

// Area returns one area.
func (s *Service) Area(id int64) (Area, error) { return find(s.db, s.areas, id) }

// Line returns one line.
func (s *Service) Line(id int64) (Line, error) { return find(s.db, s.lines, id) }

// Station returns one station.
func (s *Service) Station(id int64) (Station, error) { return find(s.db, s.stations, id) }

// CallType returns one call type.
func (s *Service) CallType(id int64) (CallType, error) { return find(s.db, s.types, id) }

// Level returns one escalation level.
func (s *Service) Level(id int64) (Level, error) { return find(s.db, s.levels, id) }

// Cause returns one cause.
func (s *Service) Cause(id int64) (Cause, error) { return find(s.db, s.causes, id) }

// Shift returns one shift.
func (s *Service) Shift(id int64) (Shift, error) { return find(s.db, s.shifts, id) }

// Areas lists areas by name.
func (s *Service) Areas() ([]Area, error) {
	out, err := list(s.db, s.areas)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// CallTypes lists call types in the order they were added, which is also the
// button order.
func (s *Service) CallTypes() ([]CallType, error) { return list(s.db, s.types) }

// Causes lists causes by name.
func (s *Service) Causes() ([]Cause, error) {
	out, err := list(s.db, s.causes)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// Shifts lists shifts by start time.
func (s *Service) Shifts() ([]Shift, error) {
	out, err := list(s.db, s.shifts)
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out, err
}

// Levels lists the active escalation levels of a type in time order.
func (s *Service) Levels(typeID int64) ([]Level, error) {
	var out []Level
	err := s.db.View(func(tx *store.Tx) error {
		out = s.activeLevels(tx, typeID)
		return nil
	})
	return out, err
}

func (s *Service) activeLevels(tx *store.Tx, typeID int64) []Level {
	out := s.levels.List(tx, func(l Level) bool { return l.Active && l.TypeID == typeID })
	sort.SliceStable(out, func(i, j int) bool { return out[i].AfterMinutes < out[j].AfterMinutes })
	return out
}

// Place is a station with the line and area it stands in.
type Place struct {
	Station Station
	Line    Line
	Area    Area
}

// Places lists stations ordered by area, line and code.
func (s *Service) Places(includeRetired bool) ([]Place, error) {
	var out []Place
	err := s.db.View(func(tx *store.Tx) error {
		out = s.places(tx, includeRetired)
		return nil
	})
	return out, err
}

func (s *Service) places(tx *store.Tx, includeRetired bool) []Place {
	r := s.loadRefs(tx)
	out := make([]Place, 0, len(r.stations))
	for _, st := range r.stations {
		if st.Active || includeRetired {
			out = append(out, r.place(st.ID))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Area.Name != b.Area.Name {
			return a.Area.Name < b.Area.Name
		}
		if a.Line.Name != b.Line.Name {
			return a.Line.Name < b.Line.Name
		}
		return a.Station.Code < b.Station.Code
	})
	return out
}

// LineRow is a line with its area name.
type LineRow struct {
	Line Line
	Area Area
}

// Lines lists lines by area and name.
func (s *Service) Lines() ([]LineRow, error) {
	var out []LineRow
	err := s.db.View(func(tx *store.Tx) error {
		r := s.loadRefs(tx)
		for _, l := range r.lines {
			out = append(out, LineRow{Line: l, Area: r.areas[l.AreaID]})
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Area.Name != out[j].Area.Name {
			return out[i].Area.Name < out[j].Area.Name
		}
		return out[i].Line.Name < out[j].Line.Name
	})
	return out, err
}

// refs holds the reference records needed to describe calls.
type refs struct {
	areas    map[int64]Area
	lines    map[int64]Line
	stations map[int64]Station
	types    map[int64]CallType
	causes   map[int64]Cause
}

func (s *Service) loadRefs(tx *store.Tx) refs {
	return refs{
		areas:    index(tx, s.areas),
		lines:    index(tx, s.lines),
		stations: index(tx, s.stations),
		types:    index(tx, s.types),
		causes:   index(tx, s.causes),
	}
}

func index[T any, P store.Row[T]](tx *store.Tx, t *store.Table[T, P]) map[int64]T {
	rows := t.List(tx, nil)
	out := make(map[int64]T, len(rows))
	for i := range rows {
		out[P(&rows[i]).GetMeta().ID] = rows[i]
	}
	return out
}

func (r refs) place(stationID int64) Place {
	st := r.stations[stationID]
	line := r.lines[st.LineID]
	return Place{Station: st, Line: line, Area: r.areas[line.AreaID]}
}
