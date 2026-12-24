package night

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var errCalendar = errors.New("night: calendar entry cannot be read")

// property is one line of an event, by its name.
type property struct {
	params map[string]string
	value  string
}

type event map[string]property

// readEvents splits the text of an .ics file. It reports false for a file that
// is cut off or not a calendar, because events may be missing from it.
func readEvents(text string) ([]event, bool) {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	for _, fold := range []string{"\n ", "\n\t"} {
		text = strings.ReplaceAll(text, fold, "")
	}
	var open []string
	var out []event
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for n, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, p, ok := readLine(line)
		if !ok {
			// A line that cannot be read may have been the start of an event.
			if len(open) == 0 || open[len(open)-1] != "VEVENT" {
				return nil, false
			}
			out[len(out)-1]["UNREADABLE"] = property{}
			continue
		}
		value := strings.ToUpper(p.value)
		switch {
		case name == "BEGIN":
			if (value == "VCALENDAR") != (len(open) == 0) || value == "VEVENT" && len(open) != 1 {
				return nil, false
			}
			if open = append(open, value); value == "VEVENT" {
				out = append(out, event{})
			}
		case name == "END":
			if len(open) == 0 || open[len(open)-1] != value {
				return nil, false
			}
			if open = open[:len(open)-1]; len(open) == 0 && n != len(lines)-1 && !strings.EqualFold(lines[n+1], "BEGIN:VCALENDAR") {
				return nil, false
			}
		case len(open) == 0:
			return nil, false
		case open[len(open)-1] == "VEVENT":
			out[len(out)-1].set(name, p)
		}
	}
	return out, len(open) == 0 && len(lines) > 1
}

// set keeps a property. Only EXDATE may appear more than once, and each line of it
// has its own zone.
func (e event) set(name string, p property) {
	_, twice := e[name]
	switch {
	case !twice:
	case name == "EXDATE":
		name = fmt.Sprint(name, " ", len(e))
	case slices.Contains([]string{"DTSTART", "DTEND", "DURATION", "RRULE", "TRANSP"}, name):
		name = "UNREADABLE"
	}
	e[name] = p
}

// readLine parses NAME;PARAM=VALUE:text. A colon inside quotes belongs to the
// parameter.
func readLine(line string) (name string, p property, ok bool) {
	quoted, end := false, -1
	for n, c := range line {
		if c == '"' {
			quoted = !quoted
		} else if c == ':' && !quoted {
			end = n
			break
		}
	}
	if end < 1 {
		return "", p, false
	}
	parts := strings.Split(line[:end], ";")
	p = property{map[string]string{}, strings.TrimSpace(line[end+1:])}
	for _, x := range parts[1:] {
		k, v, _ := strings.Cut(x, "=")
		p.params[strings.ToUpper(k)] = strings.Trim(v, `"`)
	}
	return strings.ToUpper(parts[0]), p, true
}

func (p property) date() bool { return strings.EqualFold(p.params["VALUE"], "DATE") }

// written is a date and a time as an event has them, which some days may skip. Every
// occurrence starts from it, so what happened to the first one does not matter later.
type written struct {
	time.Time // what the clocks show, kept in UTC
	zone      *time.Location
	date      bool // a whole day
}

// on is when the clocks show that time some days later.
func (w written) on(days int) time.Time {
	h, m, s := w.Clock()
	return moment(next(dateOf(w.Time), days), h, m, s, w.zone)
}

// read takes a date or a time. A time without a zone is meant in local.
func (p property) read(local *time.Location) (written, error) {
	w := written{zone: local, date: p.date()}
	if name, named := p.params["TZID"]; named {
		var e error
		if w.zone, e = location(name); e != nil {
			return written{}, e
		}
	}
	layout, value := "20060102T150405", p.value
	if w.date {
		layout = "20060102"
	} else if v, utc := strings.CutSuffix(value, "Z"); utc {
		value, w.zone = v, time.UTC
	}
	var e error
	if w.Time, e = time.Parse(layout, value); e != nil || !plausible(w.Time) {
		return written{}, errCalendar
	}
	return w, nil
}

// day finds at least the date that an entry was written with.
func (e event) day(name string, local *time.Location) (time.Time, bool) {
	p, ok := e[name]
	if !ok {
		return time.Time{}, false
	}
	if w, err := p.read(local); err == nil {
		return dateOf(w.on(0).In(local)), true
	}
	if len(p.value) < 8 {
		return time.Time{}, false
	}
	t, err := time.Parse("20060102", p.value[:8])
	return t, err == nil && plausible(t)
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

var lengths = regexp.MustCompile(`^\+?P(?:([0-9]{1,3})W|(?:([0-9]{1,3})D)?(?:T(?:([0-9]{1,4})H)?(?:([0-9]{1,5})M)?(?:([0-9]{1,6})S)?)?)$`)

// span gives the event some days after its first date. Both ends are placed as they
// were written. Where the clocks change in between, the later end counts for an event
// that repeats. A single one ends when it says, unless the clocks skip that.
func (e event) span(w written, local *time.Location) (func(days int) Span, error) {
	to, both := e["DTEND"]
	long, timed := e["DURATION"]
	var on func(days int) Span
	switch {
	case both && timed:
		return nil, errCalendar
	case both:
		end, err := to.read(local)
		if err != nil || end.date != w.date {
			return nil, errCalendar
		}
		length := end.on(0).Sub(w.on(0))
		if w.zone.String() == end.zone.String() {
			length = end.Sub(w.Time) // also when the clocks skip one of the two
		}
		if length <= 0 {
			return nil, errCalendar
		}
		on = func(days int) Span {
			t, b := w.on(days), end.on(days)
			if !w.date && (e.recurs() || !b.After(t)) {
				b = later(b, t.Add(length))
			}
			return Span{t, b}
		}
	case timed:
		m := lengths.FindStringSubmatch(long.value)
		if m == nil {
			return nil, errCalendar
		}
		n := func(k int) int { v, _ := strconv.Atoi(m[k]); return v }
		whole, rest := 7*n(1)+n(2), time.Duration(n(3)*3600+n(4)*60+n(5))*time.Second
		on = func(days int) Span { return Span{w.on(days), w.on(days + whole).Add(rest)} }
	case w.date:
		on = func(days int) Span { return Span{w.on(days), w.on(days + 1)} }
	default:
		return nil, errCalendar
	}
	if first := on(0); !first.End.After(first.Start) {
		return nil, errCalendar
	}
	return on, nil
}

// recurs also holds when a line is unreadable, since that may have been a rule.
func (e event) recurs() bool {
	_, rule := e["RRULE"]
	_, dates := e["RDATE"]
	return rule || dates || e.unreadable()
}

func (e event) unreadable() bool {
	_, bad := e["UNREADABLE"]
	return bad
}

// busy finds when an event keeps the researcher busy between from and to. When
// clear is false the answer is wider than the event, because part of it could
// not be read. An error means that not even a day is known, so any time could
// be taken.
func (e event) busy(local *time.Location, from, to time.Time) (taken []Span, clear bool, err error) {
	w, err := e["DTSTART"].read(local)
	if err != nil {
		return e.wholeDays(local)
	}
	on, err := e.span(w, local)
	if err == nil && !e.unreadable() {
		if !e.recurs() {
			return []Span{on(0)}, true, nil
		}
		if taken, ok := e.occurrences(w, on, local, to); ok {
			return taken, true, nil
		}
		return daily(w, on, from, to), false, nil
	}
	if p := e["DTEND"]; p.params["TZID"] != "" {
		if _, e2 := location(p.params["TZID"]); e2 != nil {
			return e.wholeDays(local)
		}
	}
	if e.recurs() {
		// It takes the rest of each day of the researcher, and longer if it says so.
		return daily(w, func(days int) Span {
			t := w.on(days)
			x := Span{t, moment(next(dateOf(t.In(local)), 1), 0, 0, 0, local)}
			if err == nil {
				x.End = later(x.End, on(days).End)
			}
			return x
		}, from, to), false, nil
	}
	start := w.on(0)
	last := dateOf(start.In(local))
	if d, ok := e.day("DTEND", local); ok {
		last = later(last, d)
	}
	return []Span{{start, moment(next(last, 1), 0, 0, 0, local)}}, false, nil
}

// wholeDays blocks every day from the first to the last date in the event.
func (e event) wholeDays(local *time.Location) ([]Span, bool, error) {
	a, ok1 := e.day("DTSTART", local)
	b, ok2 := e.day("DTEND", local)
	if e.recurs() || !ok1 && !ok2 {
		return nil, false, errCalendar
	}
	if !ok1 {
		a = b
	}
	if !ok2 {
		b = a
	}
	return []Span{{moment(earlier(a, b), 0, 0, 0, local), moment(next(later(a, b), 1), 0, 0, 0, local)}}, false, nil
}

// daily blocks the same hours on every day, also those that began the day
// before the range.
func daily(w written, on func(days int) Span, from, to time.Time) []Span {
	var out []Span
	first := dateOf(w.Time)
	days := func(t time.Time) int { return int(dateOf(t.In(w.zone)).Sub(first) / (24 * time.Hour)) }
	back := int(on(0).End.Sub(on(0).Start)/(24*time.Hour)) + 2
	for d, last := days(from)-back, days(to)+1; d <= last; d++ {
		if x := on(d); x.End.After(from) && x.Start.Before(to) {
			out = append(out, x)
		}
	}
	return out
}

var weekdays = []string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

type rule struct {
	days  []string
	left  int // 0 when unlimited
	until func(shown, at time.Time) bool
}

// readRule accepts FREQ=DAILY or WEEKLY with COUNT, UNTIL and BYDAY only.
func readRule(text string, w written) (rule, bool) {
	r, seen := rule{days: weekdays, until: func(_, _ time.Time) bool { return true }}, map[string]string{}
	for part := range strings.SplitSeq(strings.ToUpper(text), ";") {
		k, v, _ := strings.Cut(part, "=")
		if _, twice := seen[k]; twice || v == "" || !slices.Contains([]string{"FREQ", "COUNT", "UNTIL", "BYDAY"}, k) {
			return r, false
		}
		seen[k] = v
	}
	first := weekdays[w.Weekday()]
	switch seen["FREQ"] {
	case "DAILY":
	case "WEEKLY":
		r.days = []string{first}
	default:
		return r, false
	}
	if v, ok := seen["BYDAY"]; ok {
		r.days = strings.Split(v, ",")
	}
	// A first day outside of the rule has no defined meaning.
	if !distinct(r.days) || !slices.Contains(r.days, first) || !all(r.days, func(d string) bool { return slices.Contains(weekdays, d) }) {
		return r, false
	}
	if v, ok := seen["COUNT"]; ok {
		n, e := strconv.Atoi(v)
		if e != nil || n < 1 || seen["UNTIL"] != "" {
			return r, false
		}
		r.left = n
	}
	if v, ok := seen["UNTIL"]; ok {
		p := property{value: v}
		if len(v) == 8 {
			p.params = map[string]string{"VALUE": "DATE"}
		}
		last, e := p.read(w.zone)
		if e != nil {
			return r, false
		}
		r.until = func(shown, at time.Time) bool {
			switch {
			case last.date:
				return !dateOf(shown).After(last.Time)
			case strings.HasSuffix(v, "Z"):
				return !at.After(last.Time)
			}
			return !shown.After(last.Time)
		}
	}
	return r, true
}

// occurrences expands a rule up to the end of the range. Dates are counted and
// left out as they were written.
func (e event) occurrences(w written, on func(days int) Span, local *time.Location, to time.Time) ([]Span, bool) {
	if _, dates := e["RDATE"]; dates {
		return nil, false
	}
	r, ok := readRule(e["RRULE"].value, w)
	if !ok {
		return nil, false
	}
	var except []written
	for name, p := range e {
		if first, _, _ := strings.Cut(name, " "); first != "EXDATE" {
			continue
		}
		for v := range strings.SplitSeq(p.value, ",") {
			x, err := property{p.params, v}.read(local)
			if err != nil {
				return nil, false
			}
			except = append(except, x)
		}
	}
	var out []Span
	for day, count := 0, 0; r.left == 0 || count < r.left; day++ {
		x, shown := on(day), w.AddDate(0, 0, day)
		if !x.Start.Before(to) || !r.until(shown, x.Start) {
			break
		}
		if !slices.Contains(r.days, weekdays[shown.Weekday()]) {
			continue
		}
		count++
		if !slices.ContainsFunc(except, func(y written) bool {
			if y.zone.String() == w.zone.String() {
				return y.Equal(shown)
			}
			return y.on(0).Equal(x.Start)
		}) {
			out = append(out, x)
		}
	}
	return out, true
}
