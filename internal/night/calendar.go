package night

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// File identifies the calendar file that the researcher chose. Another file at
// the same path is not covered by the grant.
type File struct {
	Path       string    `json:"path"`
	VolumeUUID string    `json:"volume_uuid"`
	Birthtime  time.Time `json:"birthtime"`
}

func (f File) same(g File) bool {
	return f.Path == g.Path && f.VolumeUUID == g.VolumeUUID && f.Birthtime.Equal(g.Birthtime) && f.VolumeUUID != ""
}

// CalendarGrant lets the plans of one study read one calendar. Plans is empty
// when All is set.
type CalendarGrant struct {
	ID      string     `json:"grant_id"`
	Study   refs.Study `json:"study"`
	File    File       `json:"file"`
	Plans   Plans      `json:"plans"`
	Revoked bool       `json:"revoked"`
}

// Plans is a list of plan ids, or all of them. In JSON it is a list or "all".
type Plans struct {
	All bool
	IDs []string
}

func (x Plans) MarshalJSON() ([]byte, error) {
	if x.All {
		return []byte(`"all"`), nil
	}
	return []byte(`["` + strings.Join(x.IDs, `","`) + `"]`), nil
}

func (x *Plans) UnmarshalJSON(raw []byte) error {
	if string(raw) == `"all"` {
		*x = Plans{All: true}
		return nil
	}
	ids, e := exact[[]string](raw)
	if e != nil || !all(ids, planID.MatchString) || !distinct(ids) || len(ids) == 0 {
		return refuse("日历授权的计划列表不对")
	}
	*x = Plans{IDs: ids}
	return nil
}

// DecodeCalendarGrant accepts only a complete grant.
func DecodeCalendarGrant(raw []byte) (CalendarGrant, error) {
	g, e := exact[CalendarGrant](raw)
	if e != nil || g.ID == "" || g.File.Path == "" || g.File.VolumeUUID == "" || !g.Plans.All && len(g.Plans.IDs) == 0 {
		return CalendarGrant{}, refuse("日历授权不完整")
	}
	return g, nil
}

// Covers reports whether p may use the grant at all.
func (g CalendarGrant) Covers(p Plan) bool {
	return p.Calendar != nil && *p.Calendar == g.ID && p.Study == g.Study && (g.Plans.All || slices.Contains(g.Plans.IDs, p.ID))
}

// Readable reports whether the file may be read now. Ask before every read, and
// again before a result from an earlier read is shown.
func (g CalendarGrant) Readable(p Plan, now File) bool {
	return g.Covers(p) && !g.Revoked && g.File.same(now)
}

// Times are the slots in which the researcher could discuss something. Status is
// ok, manual, invalidated or unavailable. With all but ok, Slots are the ones
// written in the plan. Unparsed names the events that were blocked more widely
// than they were written.
type Times struct {
	Status   string                `json:"status"`
	Slots    []Span                `json:"slots"`
	Unparsed []string              `json:"unparsed"`
	Now      *time.Time            `json:"now"`     // for questions to think about at once
	Waiting  map[string]*time.Time `json:"waiting"` // for questions that need a result first
}

// Discussion finds the free times between now and the next deadline. grant and
// file are nil for a plan without a calendar.
func Discussion(p Plan, grant *CalendarGrant, file *File, text string, f Forecast, now time.Time) (Times, error) {
	t := Times{Status: "manual", Slots: p.Slots, Unparsed: []string{}}
	switch {
	case p.Calendar == nil:
	case grant == nil || !grant.Covers(p):
		return Times{}, refuse("日历授权不属于这个计划")
	case file == nil || !grant.Readable(p, *file):
		t.Status = "invalidated"
	default:
		free, unparsed, ok := freeTime(p, text, now)
		t.Unparsed = unparsed
		if t.Status = "ok"; ok {
			t.Slots = free
		} else {
			t.Status = "unavailable"
		}
	}
	t.suggest(p, f, now)
	return t, nil
}

// suggest puts questions that need no result into the first slot, and each
// other one into the first slot after what it depends on is expected to end.
func (t *Times) suggest(p Plan, f Forecast, now time.Time) {
	// The researcher may have written the slots in any order.
	slots := slices.SortedFunc(slices.Values(t.Slots), func(a, b Span) int { return a.Start.Compare(b.Start) })
	first := func(at time.Time) *time.Time {
		for _, s := range slots {
			if at.Before(s.End) {
				at = later(at, s.Start)
				return &at
			}
		}
		return nil
	}
	t.Waiting = map[string]*time.Time{}
	for _, i := range p.Items {
		if i.ThinkNow {
			t.Now = first(now)
			continue
		}
		ready, known := later(now, p.Window.Start), true
		for _, d := range i.DependsOn {
			at, ok := f.Finish[d]
			known, ready = known && (ok || f.ended(d)), later(ready, at)
		}
		if t.Waiting[i.ID] = nil; known {
			t.Waiting[i.ID] = first(ready)
		}
	}
}

// ended reports whether an item was done before the forecast began.
func (f Forecast) ended(id string) bool {
	_, open := f.Latest[id]
	_, planned := f.Dependents[id]
	return planned && !open
}

// freeTime subtracts the busy times from the working hours. It reports false
// when the calendar cannot say which times are busy.
func freeTime(p Plan, text string, now time.Time) (free []Span, unparsed []string, ok bool) {
	unparsed = []string{}
	zone, e := p.Hours.zone()
	var end time.Time
	for _, d := range p.Deadlines {
		if d.At.After(now) && (end.IsZero() || d.At.Before(end)) {
			end = d.At
		}
	}
	events, whole := readEvents(text)
	if e != nil || end.IsZero() || !whole {
		return nil, unparsed, false
	}
	ok = true
	var taken []Span
	for n, x := range events {
		if strings.EqualFold(x["TRANSP"].value, "TRANSPARENT") && !x.unreadable() {
			continue
		}
		busy, clear, e := x.busy(zone, now, end)
		ok = ok && e == nil
		if !clear {
			name := x["UID"].value
			if name == "" {
				name = fmt.Sprintf("第 %d 个事件", n+1)
			}
			unparsed = append(unparsed, name)
		}
		taken = append(taken, busy...)
	}
	slices.Sort(unparsed)
	unparsed = slices.Compact(unparsed)
	if !ok {
		return nil, unparsed, false
	}
	slices.SortFunc(taken, func(a, b Span) int { return a.Start.Compare(b.Start) })
	free = []Span{}
	for day := dateOf(now.In(zone)); moment(day, 0, 0, 0, zone).Before(end); day = next(day, 1) {
		left, right := later(now, clockAt(day, p.Hours.Start, zone)), earlier(end, clockAt(day, p.Hours.End, zone))
		for _, b := range taken {
			if !b.Start.Before(right) || !b.End.After(left) {
				continue
			}
			if b.Start.After(left) {
				free = append(free, Span{left, b.Start})
			}
			left = later(left, b.End)
		}
		if left.Before(right) {
			free = append(free, Span{left, right})
		}
	}
	return free, unparsed, true
}

// A date is kept as midnight UTC, so that it can be counted on whatever the clocks
// of a place do. next goes on by days.
func dateOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func next(date time.Time, days int) time.Time { return date.AddDate(0, 0, days) }

// moment is when the clocks in z first show a time on a date. One that they skip
// becomes the first moment after the gap.
func moment(date time.Time, h, m, s int, z *time.Location) time.Time {
	want := time.Date(date.Year(), date.Month(), date.Day(), h, m, s, 0, time.UTC)
	offset := func(t time.Time) time.Duration {
		_, seconds := t.In(z).Zone()
		return time.Duration(seconds) * time.Second
	}
	shows := func(t time.Time) bool { return t.Add(offset(t)).Equal(want) }
	// No zone is a day away from UTC, so these lie before and after it.
	a, b := want.Add(-offset(next(want, -1))), want.Add(-offset(next(want, 1)))
	if b.Before(a) {
		a, b = b, a
	}
	switch {
	case shows(a):
		return a.In(z)
	case shows(b):
		return b.In(z)
	}
	after, _ := b.In(z).ZoneBounds()
	return after
}

// clockAt is a time written as HH:MM on a date.
func clockAt(date time.Time, at string, z *time.Location) time.Time {
	t, _ := time.Parse("15:04", at)
	return moment(date, t.Hour(), t.Minute(), 0, z)
}
