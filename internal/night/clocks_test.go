package night

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLongChainsKeepTheirOrder(t *testing.T) {
	year := func(id string, change ...func(*Item)) Item { return item(id, append(change, takes(mostMinutes, 1))...) }
	items := []Item{year("c000", due("late"))}
	for n := 1; n < 400; n++ {
		items = append(items, year(fmt.Sprintf("c%03d", n), follows(fmt.Sprintf("c%03d", n-1))))
	}
	items[0].DeliverBy = nil
	last := "late"
	items[399].DeliverBy = &last
	items = append(items, item("near", due("near")))
	p := night(t, func(p *Plan) {
		p.Deadlines = []Deadline{{"late", "submission", true, after(500)}, {"near", "submission", true, after(400)}}
	}, items...)
	f := forecast(t, p)
	if f.Order[0] != "c000" || f.Latest["c000"].Hard.Year() > 1700 {
		t.Errorf("%s goes first, and c000 had to start by %s", f.Order[0], f.Latest["c000"].Hard)
	}
}

// What was seen while no time could be told is a note, and closes nothing.
func TestLostClockClosesNothing(t *testing.T) {
	lost := func(minute int, change func(*Observation)) Observation {
		o := look(minute, change)
		o.Tick.Reading.At, o.Tick.Reading.Lost, o.Tick.Reading.Trusted = time.Time{}, true, false
		return o
	}
	cut := func(o *Observation) { o.Workspace = nil }
	events := Observe(nil, nil, look(1, cut), nil)
	for _, o := range []Observation{lost(5, nil), look(9, nil), look(12, nil)} {
		events = append(events, Observe(events, nil, o, nil)...)
	}
	open := Interruptions(events)
	if len(open) != 1 || !open[0].From.Equal(after(1)) || !open[0].To.Equal(after(9)) {
		t.Fatalf("%s: %+v", kinds(events), open)
	}
	r := one(t, item("a", takes(60, 10)), Activity{Start: after(10), Calls: []Call{flight("t", 10)}}, facts(nil), Scene{Now: after(12), Interruptions: open})
	if r.Status != "running" || r.Suspended != 0 {
		t.Errorf("work that began later: %s %v, %s", r.Status, r.Reasons, r.Suspended)
	}
	// It went away while the clock was lost, and is still away.
	events = Observe(nil, nil, lost(5, cut), nil)
	events = append(events, Observe(events, nil, look(9, cut), nil)...)
	if open = Interruptions(events); len(open) != 1 || !open[0].From.Equal(after(9)) || !open[0].To.IsZero() {
		t.Errorf("%s: %+v", kinds(events), open)
	}
	// Nor does a lost clock bring a silent job back to life.
	silent := func(o *Observation) { o.Progress["job"] = after(1) }
	events = Observe(nil, nil, look(9, silent), nil)
	if x := Observe(events, nil, lost(10, silent), nil); strings.Contains(kinds(x), "heartbeat") {
		t.Errorf("without a sign of life: %s", kinds(x))
	}
}

var places = []string{"America/Santiago", "America/New_York", "Europe/London", "Australia/Lord_Howe"}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	z, e := time.LoadLocation(name)
	if e != nil {
		t.Fatal(e)
	}
	return z
}

// Every date of a year has one moment for every time, and they come in order.
func TestEachDateHasOneMoment(t *testing.T) {
	for _, name := range places {
		z := zone(t, name)
		for _, hm := range []string{"00:00", "00:30", "01:30", "02:15", "12:00"} {
			before := time.Time{}
			for date := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC); date.Year() == 2026; date = next(date, 1) {
				at := clockAt(date, hm, z)
				// Nothing on that date shows this time or a later one before.
				if got := at.Format("2006-01-02 15:04"); got < date.Format(time.DateOnly)+" "+hm || !at.After(before) {
					t.Errorf("%s %s %s is %s", name, date.Format(time.DateOnly), hm, at)
				}
				for _, back := range []time.Duration{time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour} {
					if x := at.Add(-back).Format("2006-01-02 15:04"); x >= date.Format(time.DateOnly)+" "+hm {
						t.Errorf("%s %s %s was already at %s", name, date.Format(time.DateOnly), hm, at.Add(-back))
					}
				}
				before = at
			}
		}
	}
}

func TestPeriodsNeverGoBack(t *testing.T) {
	ny := Period{"daily", "01:30", "America/New_York"}
	for _, x := range [][2]string{{"2026-11-01T05:29:00Z", "2026-10-31"}, {"2026-11-01T05:45:00Z", "2026-11-01"}, {"2026-11-01T06:15:00Z", "2026-11-01"}, {"2026-11-01T06:45:00Z", "2026-11-01"}} {
		if got, e := ny.Of(at(x[0])); e != nil || got != x[1] {
			t.Errorf("%s belongs to %s, want %s: %v", x[0], got, x[1], e)
		}
	}
	for _, name := range places {
		for _, hm := range []string{"00:00", "00:30", "01:30", "01:45", "02:15"} {
			p, last, count := Period{"daily", hm, name}, "", 0
			for now := at("2026-01-01T12:00:00Z"); now.Before(at("2027-01-01T12:00:00Z")); now = now.Add(15 * time.Minute) {
				got, e := p.Of(now)
				if e != nil || got < last {
					t.Fatalf("%s %s: %s after %s at %s, %v", name, hm, got, last, stamp(now), e)
				}
				if got != last {
					count++
				}
				last = got
			}
			if count != 366 {
				t.Errorf("%s %s: %d periods in a year", name, hm, count)
			}
		}
	}
}

// busyAt marks which quarters of an hour of a range are taken.
func busyAt(t *testing.T, e event, z *time.Location, from, to time.Time) map[string]bool {
	t.Helper()
	list, _, err := e.busy(z, from, to)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for now := from; now.Before(to); now = now.Add(15 * time.Minute) {
		for _, s := range list {
			if !now.Before(s.Start) && now.Before(s.End) {
				out[now.In(z).Format("2006-01-02")] = true
				out[now.In(z).Format("2006-01-02 15:04 -07")] = true
			}
		}
	}
	return out
}

func TestWholeDaysAreWhole(t *testing.T) {
	done := make(chan bool, 1)
	go func() {
		defer func() { done <- true }()
		for _, name := range places {
			z := zone(t, name)
			from, to := time.Date(2026, 1, 1, 12, 0, 0, 0, z), time.Date(2026, 12, 31, 12, 0, 0, 0, z)
			for how, e := range map[string]event{
				"each day":        {"DTSTART": {map[string]string{"VALUE": "DATE"}, "20260104"}, "RRULE": {nil, "FREQ=DAILY"}},
				"with an end":     {"DTSTART": {map[string]string{"VALUE": "DATE"}, "20260104"}, "DTEND": {map[string]string{"VALUE": "DATE"}, "20260105"}, "RRULE": {nil, "FREQ=DAILY"}},
				"for one day":     {"DTSTART": {map[string]string{"VALUE": "DATE"}, "20260104"}, "DURATION": {nil, "P1D"}, "RRULE": {nil, "FREQ=DAILY"}},
				"an unknown rule": {"DTSTART": {map[string]string{"VALUE": "DATE"}, "20260104"}, "RRULE": {nil, "FREQ=MONTHLY"}},
				"Sundays":         {"DTSTART": {map[string]string{"VALUE": "DATE"}, "20260104"}, "RRULE": {nil, "FREQ=WEEKLY"}},
			} {
				busy := busyAt(t, e, z, from, to)
				for now := time.Date(2026, 1, 5, 12, 0, 0, 0, z); now.Before(to); now = now.Add(15 * time.Minute) {
					want := how != "Sundays" || now.Weekday() == time.Sunday
					if busy[now.Format("2006-01-02 15:04 -07")] != want {
						t.Errorf("%s, %s: %s is taken: %v", name, how, now, !want)
						return
					}
				}
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the days do not go on")
	}
}

// The dates of an event in an unknown zone are those of the researcher.
func TestDatesAreTheLocalOnes(t *testing.T) {
	p, g := days(t)
	p.Hours = Hours{"09:00", "18:00", "Asia/Tokyo"}
	z := zone(t, "Asia/Tokyo")
	p.Deadlines = []Deadline{{"d", "submission", true, time.Date(2026, 12, 24, 18, 0, 0, 0, z)}}
	x, e := Discussion(p, &g, &g.File, ics("DTSTART;TZID=Nowhere/Else:20261222T100000|DTEND:20261222T233000Z"), Forecast{}, time.Date(2026, 12, 22, 8, 0, 0, 0, z))
	if e != nil || len(x.Slots) != 1 || !x.Slots[0].Start.Equal(time.Date(2026, 12, 24, 9, 0, 0, 0, z)) {
		t.Errorf("%+v %v", x, e)
	}
}

func TestLateHoursOfALongDay(t *testing.T) {
	z := zone(t, "America/New_York")
	p, g := days(t)
	p.Hours = Hours{"09:00", "23:59", "America/New_York"}
	p.Deadlines = []Deadline{{"d", "submission", true, time.Date(2026, 11, 2, 9, 0, 0, 0, z)}}
	now := time.Date(2026, 11, 1, 8, 0, 0, 0, z)
	for _, rule := range []string{"FREQ=WEEKLY", "FREQ=YEARLY"} {
		x, e := Discussion(p, &g, &g.File, ics("DTSTART;VALUE=DATE:20261025|RRULE:"+rule), Forecast{}, now)
		if e != nil || x.Status != "ok" || len(x.Slots) != 0 {
			t.Errorf("%s: %+v %v", rule, x.Slots, e)
		}
	}
	// The days go on also where midnight is skipped.
	p.Hours = Hours{"09:00", "18:00", "America/Santiago"}
	z = zone(t, "America/Santiago")
	p.Deadlines[0].At = time.Date(2026, 9, 8, 12, 0, 0, 0, z)
	done := make(chan int, 1)
	go func() {
		x, _ := Discussion(p, &g, &g.File, ics(), Forecast{}, time.Date(2026, 9, 5, 8, 0, 0, 0, z))
		done <- len(x.Slots)
	}()
	select {
	case n := <-done:
		if n != 4 {
			t.Errorf("%d days have free hours", n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the days do not go on")
	}
}

func TestEarliestSlotIsSuggested(t *testing.T) {
	p, g := days(t)
	h := func(hour, minute int) time.Time { return time.Date(2026, 12, 22, hour, minute, 0, 0, time.UTC) }
	p.Slots = []Span{{h(11, 0), h(12, 0)}, {h(9, 30), h(10, 30)}, {h(9, 45), h(11, 30)}}
	f, now := forecast(t, p), h(9, 0)
	f.Finish["a"] = h(10, 40)
	written := fmt.Sprint(p.Slots)
	revoked := g
	revoked.Revoked = true
	for name, x := range map[string]struct {
		grant *CalendarGrant
		text  string
	}{"revoked": {&revoked, ics()}, "unreadable": {&g, "hello"}, "no calendar": {nil, ""}} {
		q := p
		if x.grant == nil {
			q.Calendar = nil
		}
		got, e := Discussion(q, x.grant, &g.File, x.text, f, now)
		if e != nil || got.Now == nil || !got.Now.Equal(h(9, 30)) || got.Waiting["b"] == nil || !got.Waiting["b"].Equal(h(10, 40)) {
			t.Errorf("%s: %+v %v", name, got, e)
		}
		if fmt.Sprint(p.Slots) != written || fmt.Sprint(got.Slots) != written {
			t.Errorf("%s: the plan was changed", name)
		}
	}
}

func TestRepeatedEventsKeepWhatWasWritten(t *testing.T) {
	free := func(tz, event string, from, to time.Time) []Span {
		p, g := days(t)
		p.Hours = Hours{"00:00", "23:59", tz}
		p.Deadlines = []Deadline{{"d", "submission", true, to}}
		x, e := Discussion(p, &g, &g.File, ics(event), Forecast{}, from)
		if e != nil || x.Status != "ok" {
			t.Fatal(x.Status, e)
		}
		return x.Slots
	}
	santiago := zone(t, "America/Santiago")
	for name, x := range map[string]struct {
		tz, event string
		from, to  time.Time
		at        time.Time
		taken     bool
	}{
		"a skipped midnight, the next day": {"America/Santiago", "DTSTART;VALUE=DATE:20260906|RRULE:FREQ=DAILY;COUNT=2", at("2026-09-06T10:00:00-03:00"), at("2026-09-08T12:00:00-03:00"), time.Date(2026, 9, 7, 0, 30, 0, 0, santiago), true},
		"and not the day after":            {"America/Santiago", "DTSTART;VALUE=DATE:20260906|RRULE:FREQ=DAILY;COUNT=2", at("2026-09-06T10:00:00-03:00"), at("2026-09-08T12:00:00-03:00"), time.Date(2026, 9, 8, 0, 30, 0, 0, santiago), false},
		"no end, in summer time":           {"UTC", "DTSTART;TZID=America/New_York:20260307T100000|RRULE:FREQ=DAILY", at("2026-03-07T00:00:00Z"), at("2026-03-09T12:00:00Z"), at("2026-03-08T14:30:00Z"), true},
		"no end, before it begins":         {"UTC", "DTSTART;TZID=America/New_York:20260307T100000|RRULE:FREQ=DAILY", at("2026-03-07T00:00:00Z"), at("2026-03-09T12:00:00Z"), at("2026-03-08T13:30:00Z"), false},
		"a skipped time, the next day":     {"UTC", "DTSTART;TZID=America/New_York:20260308T021500|DURATION:PT30M|RRULE:FREQ=DAILY", at("2026-03-08T00:00:00Z"), at("2026-03-10T00:00:00Z"), at("2026-03-09T06:20:00Z"), true},
		"with an end that is skipped too":  {"UTC", "DTSTART;TZID=America/New_York:20260308T021500|DTEND;TZID=America/New_York:20260308T024500|RRULE:FREQ=DAILY", at("2026-03-08T00:00:00Z"), at("2026-03-10T00:00:00Z"), at("2026-03-09T06:20:00Z"), true},
		"left out as it was written":       {"UTC", "DTSTART;TZID=America/New_York:20260307T021500|DURATION:PT30M|RRULE:FREQ=DAILY|EXDATE;TZID=America/New_York:20260308T021500", at("2026-03-07T00:00:00Z"), at("2026-03-10T00:00:00Z"), at("2026-03-08T07:05:00Z"), false},
		"left out at another time":         {"UTC", "DTSTART;TZID=America/New_York:20260307T021500|DURATION:PT30M|RRULE:FREQ=DAILY|EXDATE;TZID=America/New_York:20260308T030000", at("2026-03-07T00:00:00Z"), at("2026-03-10T00:00:00Z"), at("2026-03-08T07:05:00Z"), true},
		"after the last one":               {"UTC", "DTSTART;TZID=America/New_York:20260307T021500|DURATION:PT30M|RRULE:FREQ=DAILY;UNTIL=20260308T021000", at("2026-03-07T00:00:00Z"), at("2026-03-10T00:00:00Z"), at("2026-03-08T07:05:00Z"), false},
		"on the weekday of its own zone":   {"UTC", "DTSTART;TZID=America/New_York:20260306T200000|DURATION:PT1H|RRULE:FREQ=WEEKLY", at("2026-03-07T00:00:00Z"), at("2026-03-16T00:00:00Z"), at("2026-03-14T00:30:00Z"), true},
		"the last one as it was written":   {"UTC", "DTSTART;TZID=America/New_York:20260307T021500|DURATION:PT30M|RRULE:FREQ=DAILY;UNTIL=20260308T021500", at("2026-03-07T00:00:00Z"), at("2026-03-10T00:00:00Z"), at("2026-03-08T07:05:00Z"), true},
		"an end in another zone":           {"UTC", "DTSTART;TZID=America/New_York:20261031T100000|DTEND:20261031T150000Z|RRULE:FREQ=DAILY", at("2026-10-31T00:00:00Z"), at("2026-11-03T00:00:00Z"), at("2026-11-02T15:30:00Z"), true},
		"a night in which the clocks go":   {"UTC", "DTSTART;TZID=America/New_York:20260306T230000|DTEND;TZID=America/New_York:20260307T070000|RRULE:FREQ=DAILY", at("2026-03-07T00:00:00Z"), at("2026-03-10T00:00:00Z"), at("2026-03-08T10:59:00Z"), true},
	} {
		inside := slices.ContainsFunc(free(x.tz, x.event, x.from, x.to), Span{x.at, x.at.Add(time.Minute)}.meets)
		if inside == x.taken {
			t.Errorf("%s: %s is free: %v", name, x.at, inside)
		}
	}
}

func (s Span) meets(o Span) bool { return s.Start.Before(o.End) && o.Start.Before(s.End) }

// On every day of a year an event takes the hours that were written, in the zone in
// which it was written, wherever the first one fell.
func TestWrittenHoursOfAYear(t *testing.T) {
	for _, name := range places {
		z := zone(t, name)
		for _, first := range []string{"20260104", "20260308", "20260329", "20260405", "20260906", "20261004"} {
			day, _ := time.Parse("20060102", first)
			from, to := time.Date(2026, day.Month(), day.Day(), 12, 0, 0, 0, z), time.Date(2026, 12, 30, 12, 0, 0, 0, z)
			for how, e := range map[string]event{
				"length":  {"DTSTART": {map[string]string{"TZID": name}, first + "T001500"}, "DURATION": {nil, "PT4H"}, "RRULE": {nil, "FREQ=DAILY"}},
				"end":     {"DTSTART": {map[string]string{"TZID": name}, first + "T001500"}, "DTEND": {map[string]string{"TZID": name}, first + "T041500"}, "RRULE": {nil, "FREQ=DAILY"}},
				"unknown": {"DTSTART": {map[string]string{"TZID": name}, first + "T001500"}, "DURATION": {nil, "PT4H"}, "RRULE": {nil, "FREQ=YEARLY"}},
			} {
				busy := busyAt(t, e, z, from, to)
				for now := time.Date(2026, day.Month(), day.Day()+1, 12, 0, 0, 0, z); now.Before(to); now = now.Add(15 * time.Minute) {
					shown := now.Format("15:04")
					want, got := shown >= "00:15" && shown < "04:15", busy[now.Format("2006-01-02 15:04 -07")]
					// Where the clocks change in between, it may take longer than written.
					y, m, d := now.Date()
					changes := time.Date(y, m, d, 12, 0, 0, 0, z).Sub(time.Date(y, m, d-1, 12, 0, 0, 0, z)) != 24*time.Hour
					if got != want && !(changes && got && shown < "06:00") && !(changes && shown < "06:00" && how != "end") {
						t.Errorf("%s from %s, %s: %s is taken: %v", name, first, how, now, got)
						return
					}
				}
			}
		}
	}
}
