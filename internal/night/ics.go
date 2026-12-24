package night

import (
	"errors"
	"maps"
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

// set keeps a property. Only EXDATE may appear more than once.
func (e event) set(name string, p property) {
	first, twice := e[name]
	switch {
	case !twice:
	case name == "EXDATE" && maps.Equal(first.params, p.params):
		p.value = first.value + "," + p.value
	case slices.Contains([]string{"DTSTART", "DTEND", "DURATION", "RRULE", "EXDATE", "TRANSP"}, name):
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

// when reads a date or a time. A time without a zone is meant in local.
func (p property) when(local *time.Location) (time.Time, error) {
	z := local
	if name, named := p.params["TZID"]; named {
		var e error
		if z, e = location(name); e != nil {
			return time.Time{}, e
		}
	}
	layout, value := "20060102T150405", p.value
	if p.date() {
		layout = "20060102"
	} else if v, utc := strings.CutSuffix(value, "Z"); utc {
		value, z = v, time.UTC
	}
	t, e := time.Parse(layout, value)
	if e != nil || !plausible(t) {
		return time.Time{}, errCalendar
	}
	return moment(dateOf(t), t.Hour(), t.Minute(), t.Second(), z), nil
}

// day finds at least the date that an entry was written with.
func (e event) day(name string, local *time.Location) (time.Time, bool) {
	p, ok := e[name]
	if !ok {
		return time.Time{}, false
	}
	t, err := p.when(local)
	if err == nil {
		return dateOf(t.In(local)), true
	}
	if len(p.value) >= 8 {
		t, err = time.Parse("20060102", p.value[:8])
	}
	return t, err == nil && plausible(t)
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

var lengths = regexp.MustCompile(`^\+?P(?:([0-9]{1,3})W|(?:([0-9]{1,3})D)?(?:T(?:([0-9]{1,4})H)?(?:([0-9]{1,5})M)?(?:([0-9]{1,6})S)?)?)$`)

// end finds when an event that starts at a is over.
func (e event) end(a time.Time, local *time.Location) (time.Time, error) {
	if e.unreadable() {
		return time.Time{}, errCalendar
	}
	to, both := e["DTEND"]
	long, timed := e["DURATION"]
	b := time.Time{}
	switch {
	case both && timed:
		return b, errCalendar
	case both:
		t, err := to.when(local)
		if err != nil || to.date() != e["DTSTART"].date() {
			return b, errCalendar
		}
		b = t
	case timed:
		m := lengths.FindStringSubmatch(long.value)
		if m == nil {
			return b, errCalendar
		}
		n := func(k int) int { v, _ := strconv.Atoi(m[k]); return v }
		h, min, s := a.Clock()
		b = moment(next(dateOf(a), 7*n(1)+n(2)), h, min, s, a.Location()).Add(time.Duration(n(3)*3600+n(4)*60+n(5)) * time.Second)
	case e["DTSTART"].date():
		b = moment(next(dateOf(a), 1), 0, 0, 0, a.Location())
	}
	if !b.After(a) {
		return time.Time{}, errCalendar
	}
	return b, nil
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
	start, err := e["DTSTART"].when(local)
	if err != nil {
		return e.wholeDays(local)
	}
	end, err := e.end(start, local)
	if err == nil {
		if !e.recurs() {
			return []Span{{start, end}}, true, nil
		}
		on := e.on(start, end, local)
		if taken, ok := e.occurrences(start, on, local, to); ok {
			return taken, true, nil
		}
		return daily(start, end, on, from, to), false, nil
	}
	if p := e["DTEND"]; p.params["TZID"] != "" {
		if _, e2 := location(p.params["TZID"]); e2 != nil {
			return e.wholeDays(local)
		}
	}
	here := start.In(local)
	last := dateOf(here)
	if e.recurs() {
		h, m, s := here.Clock()
		rest := func(date time.Time) Span {
			return Span{moment(date, h, m, s, local), moment(next(date, 1), 0, 0, 0, local)}
		}
		return daily(here, rest(last).End, rest, from, to), false, nil
	}
	if d, ok := e.day("DTEND", local); ok {
		last = later(last, d)
	}
	return []Span{{start, moment(next(last, 1), 0, 0, 0, local)}}, false, nil
}

// on places the event on another date. A length that was written in days is counted
// in days there too.
func (e event) on(start, end time.Time, local *time.Location) func(date time.Time) Span {
	h, m, s := start.Clock()
	return func(date time.Time) Span {
		t := moment(date, h, m, s, start.Location())
		if e["DTEND"].date() {
			days := int(date.Sub(dateOf(start)) / (24 * time.Hour))
			return Span{t, moment(next(dateOf(end), days), 0, 0, 0, end.Location())}
		}
		if _, timed := e["DTEND"]; !timed {
			if b, err := e.end(t, local); err == nil {
				return Span{t, b}
			}
		}
		return Span{t, t.Add(end.Sub(start))}
	}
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
func daily(a, b time.Time, on func(time.Time) Span, from, to time.Time) []Span {
	var out []Span
	back := int(b.Sub(a)/(24*time.Hour)) + 2
	for d, last := next(dateOf(from.In(a.Location())), -back), next(dateOf(to.In(a.Location())), 1); !d.After(last); d = next(d, 1) {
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
	until time.Time
}

// readRule accepts FREQ=DAILY or WEEKLY with COUNT, UNTIL and BYDAY only.
func readRule(text string, start time.Time) (rule, bool) {
	r, seen := rule{days: weekdays, until: farthest}, map[string]string{}
	for part := range strings.SplitSeq(strings.ToUpper(text), ";") {
		k, v, _ := strings.Cut(part, "=")
		if _, twice := seen[k]; twice || v == "" || !slices.Contains([]string{"FREQ", "COUNT", "UNTIL", "BYDAY"}, k) {
			return r, false
		}
		seen[k] = v
	}
	first := weekdays[start.Weekday()]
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
		t, e := p.when(start.Location())
		if e != nil {
			return r, false
		}
		if r.until = t; len(v) == 8 {
			r.until = moment(next(dateOf(t), 1), 0, 0, 0, t.Location()).Add(-time.Second)
		}
	}
	return r, true
}

// occurrences expands a rule up to the end of the range.
func (e event) occurrences(start time.Time, on func(time.Time) Span, local *time.Location, to time.Time) ([]Span, bool) {
	if _, dates := e["RDATE"]; dates {
		return nil, false
	}
	r, ok := readRule(e["RRULE"].value, start)
	if !ok {
		return nil, false
	}
	var except []time.Time
	if p, listed := e["EXDATE"]; listed {
		for v := range strings.SplitSeq(p.value, ",") {
			t, err := property{p.params, v}.when(local)
			if err != nil {
				return nil, false
			}
			except = append(except, t)
		}
	}
	var out []Span
	for date, count := dateOf(start), 0; r.left == 0 || count < r.left; date = next(date, 1) {
		x := on(date)
		if !x.Start.Before(to) || x.Start.After(r.until) {
			break
		}
		if !slices.Contains(r.days, weekdays[date.Weekday()]) {
			continue
		}
		count++
		if !slices.ContainsFunc(except, x.Start.Equal) {
			out = append(out, x)
		}
	}
	return out, true
}
