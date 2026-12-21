package domain

import (
	"sort"
	"time"

	"zenvosoft.com/andon-alert-system/internal/platform/store"
)

// Group totals the calls that share a type, station, shift or cause.
//
//	average response = sum(acknowledged - raised) / calls acknowledged
//	average resolve  = sum(resolved - raised) / calls resolved
//	response on time = acknowledged within target / (acknowledged + still waiting past target)
//	resolve on time  = resolved within target / (resolved + still open past target)
//
// Cancelled calls are counted separately and left out of everything else.
type Group struct {
	Label     string
	Calls     int
	Cancelled int
	Escalated int
	Acked     int
	Resolved  int
	MaxAck    time.Duration

	ackSum, resolveSum       time.Duration
	ackJudged, ackOnTime     int
	resJudged, resolveOnTime int
}

func (g *Group) add(v CallView) {
	c := v.Call
	if c.State == Cancelled {
		g.Cancelled++
		return
	}
	g.Calls++
	if c.Escalated > 0 {
		g.Escalated++
	}
	if !c.AckAt.IsZero() {
		g.Acked++
		g.ackSum += c.AckTime()
		g.MaxAck = max(g.MaxAck, c.AckTime())
		g.ackJudged++
		if !v.AckLate() {
			g.ackOnTime++
		}
	} else if v.Now.After(c.AckDue()) {
		g.ackJudged++
	}
	if !c.ResolvedAt.IsZero() {
		g.Resolved++
		g.resolveSum += c.ResolveTime()
		g.resJudged++
		if !v.ResolveLate() {
			g.resolveOnTime++
		}
	} else if v.Now.After(c.ResolveDue()) {
		g.resJudged++
	}
}

// AvgAck is the average response time.
func (g Group) AvgAck() time.Duration { return average(g.ackSum, g.Acked) }

// AvgResolve is the average time to resolve.
func (g Group) AvgResolve() time.Duration { return average(g.resolveSum, g.Resolved) }

// AckJudged reports whether a response percentage exists.
func (g Group) AckJudged() bool { return g.ackJudged > 0 }

// ResolveJudged reports whether a resolve percentage exists.
func (g Group) ResolveJudged() bool { return g.resJudged > 0 }

// AckOnTimePct is the share of responses within target.
func (g Group) AckOnTimePct() float64 { return percent(g.ackOnTime, g.ackJudged) }

// ResolveOnTimePct is the share of calls resolved within target.
func (g Group) ResolveOnTimePct() float64 { return percent(g.resolveOnTime, g.resJudged) }

func average(sum time.Duration, n int) time.Duration {
	if n == 0 {
		return 0
	}
	return sum / time.Duration(n)
}

func percent(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole) * 100
}

// Report is the response report for a period.
type Report struct {
	Total     Group
	ByType    []Group
	ByStation []Group
	ByShift   []Group
	ByCause   []Group // resolved calls only
	ByHour    [24]int // calls raised per local hour of the day, not cancelled
}

// Report totals the calls that match f.
func (s *Service) Report(f CallFilter) (Report, error) {
	rep := Report{Total: Group{Label: "All calls"}}
	byType, byStation, byShift, byCause := grouper{}, grouper{}, grouper{}, grouper{}
	err := s.db.View(func(tx *store.Tx) error {
		shifts := s.shifts.List(tx, func(x Shift) bool { return x.Active })
		for _, v := range s.callViews(tx, f) {
			rep.Total.add(v)
			byType.add(v.Type.Name, v)
			byStation.add(v.Place.Station.Code+" "+v.Place.Station.Name, v)
			byShift.add(shiftName(shifts, v.Call.RaisedAt), v)
			if v.Call.State == Resolved {
				cause := v.Cause
				if cause == "" {
					cause = "Described in words only"
				}
				byCause.add(cause, v)
			}
			if v.Call.State != Cancelled {
				rep.ByHour[v.Call.RaisedAt.Local().Hour()]++
			}
		}
		return nil
	})
	rep.ByType, rep.ByStation = byType.sorted(), byStation.sorted()
	rep.ByShift, rep.ByCause = byShift.sorted(), byCause.sorted()
	return rep, err
}

// shiftName finds the shift a moment falls in, by local wall clock.
func shiftName(shifts []Shift, t time.Time) string {
	local := t.Local()
	minute := local.Hour()*60 + local.Minute()
	for _, sh := range shifts {
		if sh.Contains(minute) {
			return sh.Name
		}
	}
	return "Outside shifts"
}

type grouper map[string]*Group

func (g grouper) add(label string, v CallView) {
	if g[label] == nil {
		g[label] = &Group{Label: label}
	}
	g[label].add(v)
}

// sorted lists the groups with the most calls first.
func (g grouper) sorted() []Group {
	out := make([]Group, 0, len(g))
	for _, x := range g {
		out = append(out, *x)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Calls != out[j].Calls {
			return out[i].Calls > out[j].Calls
		}
		return out[i].Label < out[j].Label
	})
	return out
}
