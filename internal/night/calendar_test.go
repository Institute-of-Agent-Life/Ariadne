package night

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type calendarScript struct {
	Grant  CalendarGrant
	File   File
	Now    time.Time
	Revoke time.Time
}

func TestRecordedCalendar(t *testing.T) {
	p, s := planOf(t, "calendar"), script[calendarScript](t, "calendar")
	f := forecast(t, p)
	x, e := Discussion(p, &s.Grant, &s.File, string(load(t, "calendar.ics")), f, s.Now)
	if e != nil || x.Status != "ok" {
		t.Fatalf("%+v %v", x, e)
	}
	slots, waiting := [][]string{}, object{}
	for _, v := range x.Slots {
		slots = append(slots, []string{stamp(v.Start), stamp(v.End)})
	}
	for id, v := range x.Waiting {
		waiting[id] = stamp(*v)
	}
	revoked := s.Grant
	revoked.Revoked = true
	after, e := Discussion(p, &revoked, &s.File, string(load(t, "calendar.ics")), f, s.Revoke)
	if e != nil {
		t.Fatal(e)
	}
	compare(t, object{
		"slots": slots, "unparsed": x.Unparsed, "think_now": stamp(*x.Now), "wait": waiting["wait"], "waiting": waiting,
		"after_revoke": after.Status, "fallback": after.Slots,
	}, "calendar")
}

func ics(events ...string) string {
	out := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n"
	for _, e := range events {
		out += "BEGIN:VEVENT\r\nUID:e\r\n" + strings.ReplaceAll(e, "|", "\r\n") + "\r\nEND:VEVENT\r\n"
	}
	return out + "END:VCALENDAR\r\n"
}

// days is a plan whose next deadline ends the third of three working days, the
// 22nd to the 24th of December, from 09:00 to 18:00 in Tokyo.
func days(t *testing.T) (Plan, CalendarGrant) {
	t.Helper()
	id := "cal"
	p := night(t, func(p *Plan) {
		p.Calendar, p.Hours = &id, Hours{"09:00", "18:00", "Asia/Tokyo"}
		p.Deadlines = []Deadline{{"past", "meeting", false, at("2026-12-21T22:30:00Z")}, {"d", "meeting", false, at("2026-12-24T18:00:00+09:00")}, {"later", "submission", true, at("2027-01-01T00:00:00Z")}}
		p.Slots = []Span{{at("2026-12-22T01:00:00Z"), at("2026-12-22T02:00:00Z")}}
	}, item("a", func(i *Item) { i.ThinkNow = true }), item("b", follows("a")))
	file := File{"cal.ics", "disk", at("2026-12-01T00:00:00Z")}
	return p, CalendarGrant{ID: id, Study: study, File: file, Plans: Plans{IDs: []string{p.ID}}}
}

func TestCalendarBlocksWhatItCannotRead(t *testing.T) {
	const allFree = "22 09:00-18:00, 23 09:00-18:00, 24 09:00-18:00"
	const evening = "BEGIN:VALARM|TRIGGER:-PT5M|DTSTART:19990101T000000Z|END:VALARM"
	for name, x := range map[string]struct{ event, want, status string }{
		"none":                    {"", allFree, "ok"},
		"floating time":           {"DTSTART:20261222T100000|DTEND:20261222T110000", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-18:00, 24 09:00-18:00", "ok"},
		"utc":                     {"DTSTART:20261222T010000Z|DURATION:PT1H", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-18:00, 24 09:00-18:00", "ok"},
		"an alarm inside":         {evening + "|DTSTART:20261222T100000|DTEND:20261222T110000", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-18:00, 24 09:00-18:00", "ok"},
		"over midnight":           {"DTSTART:20261222T170000|DTEND:20261223T100000", "22 09:00-17:00, 23 10:00-18:00, 24 09:00-18:00", "ok"},
		"two whole days":          {"DTSTART;VALUE=DATE:20261222|DTEND;VALUE=DATE:20261224", "24 09:00-18:00", "ok"},
		"one whole day":           {"DTSTART;VALUE=DATE:20261223", "22 09:00-18:00, 24 09:00-18:00", "ok"},
		"transparent":             {"TRANSP:TRANSPARENT|DTSTART;TZID=Nowhere:20261222T100000", allFree, "ok"},
		"both free and busy":      {"TRANSP:TRANSPARENT|TRANSP:OPAQUE|DTSTART;VALUE=DATE:20261223", "", "ok e"},
		"no end":                  {"DTSTART:20261222T100000", "22 09:00-10:00, 23 09:00-18:00, 24 09:00-18:00", "ok e"},
		"end before start":        {"DTSTART:20261222T100000|DTEND:20261222T090000", "22 09:00-10:00, 23 09:00-18:00, 24 09:00-18:00", "ok e"},
		"end with a bad hour":     {"DTSTART:20261222T100000|DTEND:20261223T990000", "22 09:00-10:00, 24 09:00-18:00", "ok e"},
		"end and duration":        {"DTSTART:20261222T100000|DTEND:20261222T110000|DURATION:PT1H", "22 09:00-10:00, 23 09:00-18:00, 24 09:00-18:00", "ok e"},
		"duration of nothing":     {"DTSTART:20261222T100000|DURATION:P", "22 09:00-10:00, 23 09:00-18:00, 24 09:00-18:00", "ok e"},
		"unknown zone":            {"DTSTART;TZID=Nowhere:20261223T100000|DTEND;TZID=Nowhere:20261223T110000", "22 09:00-18:00, 24 09:00-18:00", "ok e"},
		"end in an unknown zone":  {"DTSTART:20261223T100000|DTEND;TZID=Nowhere:20261223T110000", "22 09:00-18:00, 24 09:00-18:00", "ok e"},
		"zone of this computer":   {"DTSTART;TZID=Local:20261223T100000|DTEND:20261223T110000", "22 09:00-18:00, 24 09:00-18:00", "ok e"},
		"start with a bad hour":   {"DTSTART:20261223T990000|DTEND:20261223T110000", "22 09:00-18:00, 24 09:00-18:00", "ok e"},
		"start without a date":    {"DTSTART:soon|DTEND:20261223T110000", "22 09:00-18:00, 24 09:00-18:00", "ok e"},
		"no date at all":          {"DTSTART:soon", "manual", "unavailable e"},
		"nothing at all":          {"SUMMARY:x", "manual", "unavailable e"},
		"two starts":              {"DTSTART:20261222T100000|DTSTART:20261223T100000|DTEND:20261222T110000", "22 09:00-10:00, 23 09:00-10:00, 24 09:00-10:00", "ok e"},
		"daily":                   {"DTSTART:20261221T100000|DURATION:PT1H|RRULE:FREQ=DAILY;COUNT=3", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-10:00, 23 11:00-18:00, 24 09:00-18:00", "ok"},
		"until a day":             {"DTSTART:20261221T100000|DURATION:PT1H|RRULE:FREQ=DAILY;UNTIL=20261222", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-18:00, 24 09:00-18:00", "ok"},
		"until its beginning":     {"DTSTART:20261221T100000|DURATION:PT1H|RRULE:FREQ=DAILY;UNTIL=20261222T010000Z", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-18:00, 24 09:00-18:00", "ok"},
		"first day not listed":    {"DTSTART:20261221T100000|DURATION:PT1H|RRULE:FREQ=WEEKLY;BYDAY=TU", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-10:00, 23 11:00-18:00, 24 09:00-10:00, 24 11:00-18:00", "ok e"},
		"left out, but counted":   {"DTSTART:20261221T100000|DURATION:PT1H|RRULE:FREQ=DAILY;COUNT=3|EXDATE:20261222T100000", "22 09:00-18:00, 23 09:00-10:00, 23 11:00-18:00, 24 09:00-18:00", "ok"},
		"until a moment":          {"DTSTART:20261221T100000|DURATION:PT1H|RRULE:FREQ=DAILY;UNTIL=20261222T005959Z", allFree, "ok"},
		"weekly":                  {"DTSTART:20261216T100000|DURATION:PT1H|RRULE:FREQ=WEEKLY", "22 09:00-18:00, 23 09:00-10:00, 23 11:00-18:00, 24 09:00-18:00", "ok"},
		"one day left out":        {"DTSTART:20261221T100000|DURATION:PT1H|RRULE:FREQ=DAILY|EXDATE:20261222T100000,20261224T100000", "22 09:00-18:00, 23 09:00-10:00, 23 11:00-18:00, 24 09:00-18:00", "ok"},
		"left out line by line":   {"DTSTART:20261221T100000|DURATION:PT1H|RRULE:FREQ=DAILY|EXDATE:20261222T100000|EXDATE:20261224T100000", "22 09:00-18:00, 23 09:00-10:00, 23 11:00-18:00, 24 09:00-18:00", "ok"},
		"left out unreadably":     {"DTSTART:20261221T100000|DURATION:PT1H|RRULE:FREQ=DAILY|EXDATE:20261222", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-10:00, 23 11:00-18:00, 24 09:00-10:00, 24 11:00-18:00", "ok e"},
		"monthly":                 {"DTSTART:20261201T100000|DURATION:PT1H|RRULE:FREQ=MONTHLY", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-10:00, 23 11:00-18:00, 24 09:00-10:00, 24 11:00-18:00", "ok e"},
		"every other week":        {"DTSTART:20261215T100000|DURATION:PT1H|RRULE:FREQ=WEEKLY;INTERVAL=2", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-10:00, 23 11:00-18:00, 24 09:00-10:00, 24 11:00-18:00", "ok e"},
		"extra dates":             {"DTSTART:20261201T100000|DURATION:PT1H|RDATE:20261222T100000", "22 09:00-10:00, 22 11:00-18:00, 23 09:00-10:00, 23 11:00-18:00, 24 09:00-10:00, 24 11:00-18:00", "ok e"},
		"unknown rule, two days":  {"DTSTART:20261201T170000|DTEND:20261202T100000|RRULE:FREQ=YEARLY", "22 10:00-17:00, 23 10:00-17:00, 24 10:00-17:00", "ok e"},
		"repeats without an end":  {"DTSTART:20261201T170000|RRULE:FREQ=DAILY", "22 09:00-17:00, 23 09:00-17:00, 24 09:00-17:00", "ok e"},
		"repeats somewhere":       {"DTSTART;TZID=Nowhere:20261201T170000|DURATION:PT1H|RRULE:FREQ=DAILY", "manual", "unavailable e"},
		"a line that says little": {"DTSTART:20261221T170000|DTEND:20261221T173000|FREQ=DAILY", "22 09:00-17:00, 23 09:00-17:00, 24 09:00-17:00", "ok e"},
	} {
		text := ics()
		if x.event != "" {
			text = ics(x.event)
		}
		check(t, name, text, x.want, x.status)
	}
	check(t, "folded and quoted", ics("DTSTART;TZID=\"Asia/Tok\r\n\tyo\":20261222T10\r\n 0000|DTEND:20261222T110000"), "22 09:00-10:00, 22 11:00-18:00, 23 09:00-18:00, 24 09:00-18:00", "ok")
	// One event that cannot be read leaves the others as they are.
	check(t, "two events", ics("DTSTART:20261222T100000", "DTSTART;VALUE=DATE:20261224"), "22 09:00-10:00, 23 09:00-18:00", "ok e")
}

func TestDatesLeftOutInTheirOwnZones(t *testing.T) {
	const night = "DTSTART;TZID=Asia/Tokyo:20261222T170000|DTEND;TZID=Asia/Tokyo:20261223T100000|RRULE:FREQ=DAILY;COUNT=5"
	const lines = "|EXDATE;TZID=Asia/Tokyo:20261224T170000|EXDATE:20261225T080000Z"
	const daily = "22 10:00-17:00, 23 10:00-17:00, 24 10:00-17:00"
	check(t, "two zones", ics(night+lines), "22 09:00-17:00, 23 10:00-17:00, 24 10:00-18:00", "ok")
	check(t, "the other way round", ics(night+"|EXDATE:20261223T080000Z|EXDATE;TZID=Asia/Tokyo:20261224T170000"), "22 09:00-17:00, 23 10:00-18:00, 24 09:00-18:00", "ok")
	check(t, "one that says nothing", ics(night+lines+"|EXDATE;TZID=Nowhere:20261223T170000"), daily, "ok e")
	check(t, "a broken line", ics(night+"|EXDATE"), "22 10:00-17:00, 23 10:00-17:00, 24 10:00-17:00", "ok e")
}

func TestSingleEventEndsWhenItSays(t *testing.T) {
	for name, x := range map[string]struct{ event, start, end string }{
		"over the change":     {"DTSTART;TZID=America/New_York:20260308T013000|DTEND;TZID=America/New_York:20260308T033000", "2026-03-08T06:30:00Z", "2026-03-08T07:30:00Z"},
		"ends in the gap":     {"DTSTART;TZID=America/New_York:20260308T013000|DTEND;TZID=America/New_York:20260308T021500", "2026-03-08T06:30:00Z", "2026-03-08T07:00:00Z"},
		"inside the gap":      {"DTSTART;TZID=America/New_York:20260308T021500|DTEND;TZID=America/New_York:20260308T024500", "2026-03-08T07:00:00Z", "2026-03-08T07:30:00Z"},
		"on an ordinary day":  {"DTSTART;TZID=America/New_York:20260309T013000|DTEND;TZID=America/New_York:20260309T033000", "2026-03-09T05:30:00Z", "2026-03-09T07:30:00Z"},
		"repeated, as before": {"DTSTART;TZID=America/New_York:20260308T013000|DTEND;TZID=America/New_York:20260308T033000|RRULE:FREQ=DAILY;COUNT=1", "2026-03-08T06:30:00Z", "2026-03-08T08:30:00Z"},
	} {
		list, ok := readEvents(ics(x.event))
		if !ok {
			t.Fatal(name)
		}
		taken, clear, e := list[0].busy(time.UTC, at("2026-03-08T00:00:00Z"), at("2026-03-10T00:00:00Z"))
		if e != nil || !clear || len(taken) != 1 || !taken[0].Start.Equal(at(x.start)) || !taken[0].End.Equal(at(x.end)) {
			t.Errorf("%s: %v %v %v", name, taken, clear, e)
		}
	}
}

func check(t *testing.T, name, text, want, status string) {
	t.Helper()
	p, g := days(t)
	x, e := Discussion(p, &g, &g.File, text, forecast(t, p), at("2026-12-21T23:00:00Z"))
	if e != nil {
		t.Fatal(e)
	}
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	var out []string
	for _, s := range x.Slots {
		out = append(out, s.Start.In(tokyo).Format("02 15:04")+"-"+s.End.In(tokyo).Format("15:04"))
	}
	got := strings.Join(out, ", ")
	if x.Status != "ok" && len(x.Slots) == 1 && x.Slots[0] == p.Slots[0] {
		got = "manual"
	}
	if got != want || strings.TrimSpace(x.Status+" "+strings.Join(x.Unparsed, " ")) != status {
		t.Errorf("%s: %s %v: %s, want %s: %s", name, x.Status, x.Unparsed, got, status, want)
	}
}

func TestCalendarCutOffIsUnavailable(t *testing.T) {
	text := ics("DTSTART:20261222T100000|DTEND:20261222T110000", "DTSTART;VALUE=DATE:20261224")
	lines := strings.SplitAfter(text, "\r\n")
	for n := range len(lines) - 1 {
		check(t, "cut off", strings.Join(lines[:n], ""), "manual", "unavailable")
	}
	for _, bad := range []string{"hello", text + "SUMMARY:x\r\n", strings.Replace(text, "END:VEVENT", "END:VTODO", 1), strings.Replace(text, "VERSION:2.0", "VERSION", 1), strings.Replace(text, "VERSION:2.0", "BEGIN:VCALENDAR\r\nEND:VCALENDAR", 1), text + "BEGIN:VEVENT\r\nEND:VEVENT\r\n"} {
		check(t, bad, bad, "manual", "unavailable")
	}
	check(t, "whole", text, "22 09:00-10:00, 22 11:00-18:00, 23 09:00-18:00", "ok")
}

// The clock moves in New York on the 8th of March 2026. A local time stays the
// same local time.
func TestDaylightSaving(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	e := event{"DTSTART": {map[string]string{}, "20260306T100000"}, "DURATION": {nil, "PT1H"}, "RRULE": {nil, "FREQ=DAILY"}}
	for _, unknown := range []bool{false, true} {
		if unknown {
			e["RRULE"] = property{nil, "FREQ=MONTHLY"}
		}
		list, clear, err := e.busy(ny, at("2026-03-07T00:00:00Z"), at("2026-03-10T00:00:00Z"))
		if err != nil || clear == unknown {
			t.Fatal(clear, err)
		}
		for _, s := range list {
			if s.Start.In(ny).Format("15:04") != "10:00" || s.End.Sub(s.Start) != time.Hour {
				t.Errorf("busy from %s", s.Start.In(ny))
			}
		}
	}
}

func TestCalendarNeedsItsGrant(t *testing.T) {
	p, g := days(t)
	f, now, text := forecast(t, p), at("2026-12-21T23:00:00Z"), ics()
	other := "other"
	for name, change := range map[string]func(*Plan, *CalendarGrant){
		"another study":  func(p *Plan, g *CalendarGrant) { g.Study.ID = "x" },
		"the real study": func(p *Plan, g *CalendarGrant) { g.Study.Synthetic = false },
		"another plan":   func(p *Plan, g *CalendarGrant) { g.Plans.IDs = []string{"np-ffffffffffffffff"} },
		"another grant":  func(p *Plan, g *CalendarGrant) { p.Calendar = &other },
	} {
		q, h := p, g
		change(&q, &h)
		if x, e := Discussion(q, &h, &h.File, text, f, now); !errors.Is(e, ErrPlan) {
			t.Errorf("%s: %+v %v", name, x, e)
		}
	}
	for name, change := range map[string]func(*CalendarGrant, *File){
		"revoked":           func(g *CalendarGrant, _ *File) { g.Revoked = true },
		"another volume":    func(_ *CalendarGrant, f *File) { f.VolumeUUID = "x" },
		"an exchanged file": func(_ *CalendarGrant, f *File) { f.Birthtime = f.Birthtime.Add(time.Second) },
		"another path":      func(_ *CalendarGrant, f *File) { f.Path = "x" },
	} {
		h, file := g, g.File
		change(&h, &file)
		x, e := Discussion(p, &h, &file, text, f, now)
		if e != nil || x.Status != "invalidated" || len(x.Slots) != 1 || !x.Now.Equal(p.Slots[0].Start) {
			t.Errorf("%s: %+v %v", name, x, e)
		}
	}
	all := g
	all.Plans = Plans{All: true}
	if !all.Readable(p, g.File) {
		t.Error("a grant for all plans does not cover this one")
	}
	q := p
	q.Calendar = nil
	if x, e := Discussion(q, nil, nil, "", f, now); e != nil || x.Status != "manual" || x.Waiting["b"] == nil {
		t.Errorf("without a calendar: %+v %v", x, e)
	}
	// Nothing is suggested in a slot that is over.
	if x, e := Discussion(q, nil, nil, "", f, p.Slots[0].End); e != nil || x.Now != nil || x.Waiting["b"] != nil {
		t.Errorf("after the last slot: %+v %v", x, e)
	}
}

func TestCalendarGrantIsStrict(t *testing.T) {
	raw := []byte(`{"grant_id":"g","study":{"id":"s","synthetic":true},"file":{"path":"c.ics","volume_uuid":"u","birthtime":"2026-12-01T00:00:00Z"},"plans":["np-0123456789abcdef"],"revoked":false}`)
	if _, e := DecodeCalendarGrant(raw); e != nil {
		t.Fatal(e)
	}
	if g, e := DecodeCalendarGrant([]byte(strings.Replace(string(raw), `["np-0123456789abcdef"]`, `"all"`, 1))); e != nil || !g.Plans.All {
		t.Fatal(g, e)
	}
	var v any
	if e := json.Unmarshal(raw, &v); e != nil {
		t.Fatal(e)
	}
	for _, path := range paths(v) {
		for name, change := range map[string]func(map[string]any, string){
			"without": func(m map[string]any, k string) { delete(m, k) }, "null in": func(m map[string]any, k string) { m[k] = nil },
		} {
			if g, e := DecodeCalendarGrant(edit(t, raw, path, change)); !errors.Is(e, ErrPlan) {
				t.Errorf("%s %v: %+v %v", name, path, g, e)
			}
		}
	}
	for _, plans := range []string{`[]`, `"some"`, `["x"]`} {
		if g, e := DecodeCalendarGrant([]byte(strings.Replace(string(raw), `["np-0123456789abcdef"]`, plans, 1))); !errors.Is(e, ErrPlan) {
			t.Errorf("plans %s: %+v %v", plans, g, e)
		}
	}
}
