package handlers

import (
	"fmt"
	"strings"
	"time"

	"zenvosoft.com/andon-alert-system/internal/domain"
	"zenvosoft.com/andon-alert-system/internal/platform/auth"
	"zenvosoft.com/andon-alert-system/internal/platform/store"
	"zenvosoft.com/andon-alert-system/internal/platform/web"
)

func (s *server) setupRoutes() {
	page := func(pattern string, h web.Handler) { s.app.Page(pattern, auth.Supervisor, h) }

	page("GET /config/layout", s.layout)
	page("GET /config/areas/new", s.areaForm)
	page("POST /config/areas/new", s.areaSave)
	page("GET /config/areas/{id}", s.areaForm)
	page("POST /config/areas/{id}", s.areaSave)
	page("GET /config/lines/new", s.lineForm)
	page("POST /config/lines/new", s.lineSave)
	page("GET /config/lines/{id}", s.lineForm)
	page("POST /config/lines/{id}", s.lineSave)
	page("GET /config/stations/new", s.stationForm)
	page("POST /config/stations/new", s.stationSave)
	page("GET /config/stations/{id}", s.stationForm)
	page("POST /config/stations/{id}", s.stationSave)

	page("GET /config/types", s.types)
	page("GET /config/types/new", s.typeForm)
	page("POST /config/types/new", s.typeSave)
	page("GET /config/types/{id}", s.typeForm)
	page("POST /config/types/{id}", s.typeSave)
	page("POST /config/types/{id}/levels", s.levelAdd)
	page("POST /config/levels/{id}/retire", s.levelRetire)

	page("GET /config/causes", s.causes)
	page("GET /config/causes/new", s.causeForm)
	page("POST /config/causes/new", s.causeSave)
	page("GET /config/causes/{id}", s.causeForm)
	page("POST /config/causes/{id}", s.causeSave)

	page("GET /config/shifts", s.shifts)
	page("GET /config/shifts/new", s.shiftForm)
	page("POST /config/shifts/new", s.shiftSave)
	page("GET /config/shifts/{id}", s.shiftForm)
	page("POST /config/shifts/{id}", s.shiftSave)
}

// optionalID is the path ID on an edit page and 0 on an add page.
func optionalID(c *web.Ctx) (int64, error) {
	if c.R.PathValue("id") == "" {
		return 0, nil
	}
	return c.PathID()
}

// editMeta identifies the record version a form was opened with.
func editMeta(f *web.Form, id int64) store.Meta {
	if id == 0 {
		return store.Meta{}
	}
	return store.Meta{ID: id, Version: f.Int("version", "Version", 1, 1<<53, true)}
}

// formPage is the data of every simple add or edit page.
type formPage struct {
	F       *web.Form
	New     bool
	Options []web.Option
	Tones   []web.Option
	Levels  []domain.Level
	Until   []web.Option
	ID      int64
}

func verb(isNew bool, noun string) string {
	if isNew {
		return "Add " + noun
	}
	return "Edit " + noun
}

// finish redirects after a successful save, shows the form again after a
// validation fault, and passes on any other error.
func finish(c *web.Ctx, err error, d formPage, page, title, next string) error {
	if d.F.OK() {
		if err == nil {
			return c.Redirect(next, "ok", "Saved.")
		}
		if !d.F.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid(page, title, d)
}

// --- plant layout ---

type layoutData struct {
	Areas    []domain.Area
	Lines    []domain.LineRow
	Stations []domain.Place
}

func (s *server) layout(c *web.Ctx) error {
	var d layoutData
	var err error
	if d.Areas, err = s.svc.Areas(); err != nil {
		return err
	}
	if d.Lines, err = s.svc.Lines(); err != nil {
		return err
	}
	if d.Stations, err = s.svc.Places(true); err != nil {
		return err
	}
	return c.Render("layout_list", "Plant layout", d)
}

func (s *server) areaForm(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"active": "on"})
	if id != 0 {
		a, err := s.svc.Area(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"name": a.Name, "active": web.Checked(a.Active), "version": web.IDString(a.Version)})
	}
	return c.Render("area_form", verb(id == 0, "area"), formPage{F: f, New: id == 0})
}

func (s *server) areaSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	a := domain.Area{Meta: editMeta(f, id), Name: f.Text("name", "Name", 60, true), Active: f.Bool("active")}
	if f.OK() {
		err = s.svc.SaveArea(c.Actor(), a)
	}
	return finish(c, err, formPage{F: f, New: id == 0}, "area_form", verb(id == 0, "area"), "/config/layout")
}

func (s *server) lineForm(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"active": "on"})
	if id != 0 {
		l, err := s.svc.Line(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"name": l.Name, "area": web.IDString(l.AreaID),
			"active": web.Checked(l.Active), "version": web.IDString(l.Version)})
	}
	areas, err := s.areaOptions()
	if err != nil {
		return err
	}
	return c.Render("line_form", verb(id == 0, "line"), formPage{F: f, New: id == 0, Options: areas})
}

func (s *server) lineSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	areas, err := s.areaOptions()
	if err != nil {
		return err
	}
	f := c.Form()
	l := domain.Line{Meta: editMeta(f, id), AreaID: f.ID("area", "Area", true), Name: f.Text("name", "Name", 60, true), Active: f.Bool("active")}
	if f.OK() {
		err = s.svc.SaveLine(c.Actor(), l)
	}
	return finish(c, err, formPage{F: f, New: id == 0, Options: areas}, "line_form", verb(id == 0, "line"), "/config/layout")
}

func (s *server) lineOptions() ([]web.Option, error) {
	lines, err := s.svc.Lines()
	var out []web.Option
	for _, l := range lines {
		if l.Line.Active {
			out = append(out, web.Option{Value: web.IDString(l.Line.ID), Label: l.Area.Name + " / " + l.Line.Name})
		}
	}
	return out, err
}

func (s *server) stationForm(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"active": "on"})
	if id != 0 {
		st, err := s.svc.Station(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"code": st.Code, "name": st.Name, "line": web.IDString(st.LineID),
			"active": web.Checked(st.Active), "version": web.IDString(st.Version)})
	}
	lines, err := s.lineOptions()
	if err != nil {
		return err
	}
	return c.Render("station_form", verb(id == 0, "station"), formPage{F: f, New: id == 0, Options: lines})
}

func (s *server) stationSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	lines, err := s.lineOptions()
	if err != nil {
		return err
	}
	f := c.Form()
	st := domain.Station{Meta: editMeta(f, id), LineID: f.ID("line", "Line", true), Code: f.Text("code", "Code", 20, true),
		Name: f.Text("name", "Name", 80, true), Active: f.Bool("active")}
	if f.OK() {
		err = s.svc.SaveStation(c.Actor(), st)
	}
	return finish(c, err, formPage{F: f, New: id == 0, Options: lines}, "station_form", verb(id == 0, "station"), "/config/layout")
}

// --- call types and escalation levels ---

type typeRow struct {
	Type   domain.CallType
	Levels []domain.Level
}

func (s *server) types(c *web.Ctx) error {
	types, err := s.svc.CallTypes()
	if err != nil {
		return err
	}
	rows := make([]typeRow, 0, len(types))
	for _, t := range types {
		levels, err := s.svc.Levels(t.ID)
		if err != nil {
			return err
		}
		rows = append(rows, typeRow{Type: t, Levels: levels})
	}
	return c.Render("types", "Call types", rows)
}

var untilOptions = []web.Option{
	{Value: domain.UntilAcknowledged, Label: "nobody has acknowledged"},
	{Value: domain.UntilResolved, Label: "the call is not resolved"},
}

func (s *server) typePage(f *web.Form, id int64) (formPage, error) {
	d := formPage{F: f, New: id == 0, ID: id, Until: untilOptions}
	for _, tone := range domain.Tones {
		d.Tones = append(d.Tones, web.Option{Value: tone, Label: strings.ToUpper(tone[:1]) + tone[1:]})
	}
	if id == 0 {
		return d, nil
	}
	var err error
	d.Levels, err = s.svc.Levels(id)
	return d, err
}

func (s *server) typeForm(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"active": "on"})
	if id != 0 {
		t, err := s.svc.CallType(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"code": t.Code, "name": t.Name, "tone": t.Tone,
			"ack": web.IDString(t.AckMinutes), "resolve": web.IDString(t.ResolveMinutes),
			"active": web.Checked(t.Active), "version": web.IDString(t.Version)})
	}
	d, err := s.typePage(f, id)
	if err != nil {
		return err
	}
	return c.Render("type_form", verb(id == 0, "call type"), d)
}

func (s *server) typeSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	d, err := s.typePage(f, id)
	if err != nil {
		return err
	}
	t := domain.CallType{
		Meta: editMeta(f, id), Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 40, true),
		Tone:           f.Choice("tone", "Button colour", d.Tones, true),
		AckMinutes:     f.Int("ack", "Acknowledge target", 1, 1440, true),
		ResolveMinutes: f.Int("resolve", "Resolve target", 1, 10080, true),
		Active:         f.Bool("active"),
	}
	next := "/config/types"
	if f.OK() {
		var saved int64
		if saved, err = s.svc.SaveCallType(c.Actor(), t); err == nil && id == 0 {
			next = fmt.Sprintf("/config/types/%d", saved) // continue with the escalation levels
		}
	}
	return finish(c, err, d, "type_form", verb(id == 0, "call type"), next)
}

func (s *server) levelAdd(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	l := domain.Level{
		TypeID:       id,
		AfterMinutes: f.Int("after", "Minutes", 1, 10080, true),
		Until:        f.Choice("until", "Condition", untilOptions, true),
		Notify:       f.Text("notify", "Who to notify", 100, true),
	}
	if !f.OK() {
		return invalid(f)
	}
	if err := s.svc.AddLevel(c.Actor(), l); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/config/types/%d", id), "ok", "Escalation level added.")
}

func (s *server) levelRetire(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	l, err := s.svc.Level(id)
	if err != nil {
		return err
	}
	if err := s.svc.RetireLevel(c.Actor(), id); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/config/types/%d", l.TypeID), "ok", "Escalation level removed.")
}

// --- root causes ---

type causeRow struct {
	Cause domain.Cause
	Type  string
}

func (s *server) causes(c *web.Ctx) error {
	causes, err := s.svc.Causes()
	if err != nil {
		return err
	}
	types, err := s.svc.CallTypes()
	if err != nil {
		return err
	}
	names := map[int64]string{0: "Every type"}
	for _, t := range types {
		names[t.ID] = t.Name
	}
	rows := make([]causeRow, 0, len(causes))
	for _, x := range causes {
		rows = append(rows, causeRow{Cause: x, Type: names[x.TypeID]})
	}
	return c.Render("causes", "Root causes", rows)
}

func (s *server) typeOptions() ([]web.Option, error) {
	types, err := s.svc.CallTypes()
	var out []web.Option
	for _, t := range types {
		out = append(out, web.Option{Value: web.IDString(t.ID), Label: t.Name})
	}
	return out, err
}

func (s *server) causeForm(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"active": "on"})
	if id != 0 {
		x, err := s.svc.Cause(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"name": x.Name, "type": web.IDString(x.TypeID),
			"active": web.Checked(x.Active), "version": web.IDString(x.Version)})
	}
	types, err := s.typeOptions()
	if err != nil {
		return err
	}
	return c.Render("cause_form", verb(id == 0, "root cause"), formPage{F: f, New: id == 0, Options: types})
}

func (s *server) causeSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	types, err := s.typeOptions()
	if err != nil {
		return err
	}
	f := c.Form()
	x := domain.Cause{Meta: editMeta(f, id), TypeID: f.ID("type", "Call type", false), Name: f.Text("name", "Name", 80, true), Active: f.Bool("active")}
	if f.OK() {
		err = s.svc.SaveCause(c.Actor(), x)
	}
	return finish(c, err, formPage{F: f, New: id == 0, Options: types}, "cause_form", verb(id == 0, "root cause"), "/config/causes")
}

// --- shifts ---

func (s *server) shifts(c *web.Ctx) error {
	shifts, err := s.svc.Shifts()
	if err != nil {
		return err
	}
	return c.Render("shifts", "Shifts", shifts)
}

func (s *server) shiftForm(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"active": "on"})
	if id != 0 {
		x, err := s.svc.Shift(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"name": x.Name, "start": domain.ClockText(x.Start), "end": domain.ClockText(x.End),
			"active": web.Checked(x.Active), "version": web.IDString(x.Version)})
	}
	return c.Render("shift_form", verb(id == 0, "shift"), formPage{F: f, New: id == 0})
}

// clockMinutes reads an HH:MM field as minutes after midnight.
func clockMinutes(f *web.Form, name, label string) int {
	v := f.Text(name, label, 8, true)
	if v == "" {
		return 0
	}
	t, err := time.Parse("15:04", v)
	if err != nil {
		f.Fail(name, label+" must be a time such as 06:00.")
		return 0
	}
	return t.Hour()*60 + t.Minute()
}

func (s *server) shiftSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	x := domain.Shift{Meta: editMeta(f, id), Name: f.Text("name", "Name", 40, true),
		Start: clockMinutes(f, "start", "Start"), End: clockMinutes(f, "end", "End"), Active: f.Bool("active")}
	if f.OK() {
		err = s.svc.SaveShift(c.Actor(), x)
	}
	return finish(c, err, formPage{F: f, New: id == 0}, "shift_form", verb(id == 0, "shift"), "/config/shifts")
}
