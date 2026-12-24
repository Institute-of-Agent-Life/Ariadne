package verify

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func (l *lab) fit(x Saved) Eligibility { l.t.Helper(); return l.show(x.ID, x.Version).Eligibility }

func kinds(e Eligibility) []string {
	out := []string{}
	for _, a := range e.Affected {
		out = append(out, a.Kind)
	}
	return out
}

// three protocols: b shares units with a, and c does not.
func three(t *testing.T) (l *lab, a, b, c Saved) {
	l = fresh(t)
	first, second, third := l.source("d1", "u1 u2 u3", 1), l.source("d2", "u3 u4", 1), l.source("d3", "u7 u8", 1)
	d := l.domain("units", first, second, third)
	an := l.analysis("an", "y", "fast")
	return l, l.locked("a", 0, l.plain(l.snap(first, &d), an)), l.locked("b", 0, l.plain(l.snap(second, &d), an)), l.locked("c", 0, l.plain(l.snap(third, &d), an))
}

func TestSeenUnitsAreFound(t *testing.T) {
	l, a, b, c := three(t)
	domain := l.stored("unit_domain", "units", 1)
	seen := Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{" u4 "}, Complete: true}
	for _, x := range []struct {
		name    string
		content Content
		kinds   []string // for b
		state   string
	}{
		{"the outcome", seen, []string{bySample}, Seen},
		{"other units", Content{Outcomes: seen.Outcomes, Domain: &domain, Keys: []string{"u9"}, Complete: true}, nil, New},
		{"another variable", Content{Outcomes: []string{"age"}, Domain: &domain, Keys: seen.Keys, Complete: true}, nil, New},
		{"nothing about results", Content{Domain: &domain, Keys: seen.Keys, Complete: true}, nil, New},
		{"the term", Content{Comparisons: []Named{{"z", "fast"}}, Domain: &domain, Keys: seen.Keys, Complete: true}, []string{bySample}, Seen},
		{"no domain", Content{Outcomes: seen.Outcomes, Keys: seen.Keys, Complete: true}, nil, Unverified},
		{"some units", Content{Outcomes: seen.Outcomes, Domain: &domain, Keys: []string{"u9"}}, nil, Unverified},
		{"nobody knows", Content{Unknown: true}, nil, Unverified},
	} {
		l.saw(x.content)
		e := l.fit(b)
		if e.Independence != x.state || !slices.Equal(kinds(e), append([]string{}, x.kinds...)) {
			t.Fatal(x.name, text(t, e))
		}
		if len(x.kinds) > 0 && (!slices.Equal(e.Affected[0].Keys, []string{"u4"}) || e.Affected[0].Count != 1 || len(e.Clear) != 0) {
			t.Fatal(text(t, e))
		}
		if x.state == Seen && (l.fit(a).Independence != New || l.fit(c).Independence != New) {
			t.Fatal(x.name, "reached units that were not seen")
		}
		l.logs["views"].lines = nil
	}
}

func TestNamesAndWindowsChangeNothing(t *testing.T) {
	l, _, b, _ := three(t)
	domain := l.stored("unit_domain", "units", 1)
	c := Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u4"}, Complete: true}
	for i, v := range []View{{IdentityOf(me), "table", "window 1", nil, c}, {IdentityOf(me), "chart", "window 2", nil, c}, {IdentityOf(me), "renamed.csv", "export", nil, c}, {SeatIdentity("seat-9"), "summary", "mail", nil, c}} {
		l.logs["views"].lines = []Record{{Seq: 1, SHA256: fmt.Sprint(i), At: l.time, Trusted: true, View: &v}}
		if e := l.fit(b); e.Independence != Seen || e.Affected[0].Identity != v.Identity {
			t.Fatal(text(t, e))
		}
	}
}

// What was seen of one protocol counts for another one on the same units, and
// for none on other units.
func TestPeekReachesOtherProtocols(t *testing.T) {
	l, a, b, c := three(t)
	grant := l.grant(b, "main")
	early := l.fit(b)
	snapshot := l.inside(a).Data.Snapshot.ID
	p, err := l.PreviewPeek(study, me, Item{Snapshot: snapshot}, ScopeContent)
	must(t, err)
	if len(p.Impacts) != 2 || p.Impacts[0].Protocol != "a" || p.Impacts[1].Protocol != "b" || !slices.Equal(p.Impacts[1].Kinds, []string{bySample}) {
		t.Fatal(text(t, p))
	}
	if l.fit(a).Independence != New {
		t.Fatal("the preview counted as a look")
	}
	_, err = l.peek(Item{Snapshot: snapshot}, ScopeContent)
	must(t, err)
	if l.fit(a).Independence != Seen || l.fit(b).Independence != Seen || l.fit(c).Independence != New {
		t.Fatal("wrong reach")
	}
	page := l.show("b", 1)
	if page.Arms[0].State != ready || !page.Changed {
		t.Fatal(text(t, page))
	}
	if _, err = l.run(b, grant, "job"); !errors.Is(err, ErrEligibility) {
		t.Fatal(err)
	}
	// The researcher has to agree to what is true now, not to what was.
	q := l.request(b, "main")
	q.EligibilitySHA256 = early.SHA256
	_, err = l.Authorize(study, me, q)
	is(t, err, ErrEligibility)
	_, err = l.run(b, l.grant(b, "main"), "job")
	must(t, err)
	list, err := l.Compare(study, []Target{{"a", 1}, {"b", 1}, {"c", 1}})
	must(t, err)
	if len(list.Sides[1].Risks) != 1 || len(list.Sides[2].Risks) != 0 || list.Sides[2].Independence != New {
		t.Fatal(text(t, list))
	}
}

func TestDoubtfulLogsVerifyNothing(t *testing.T) {
	l, _, b, _ := three(t)
	views, activity := l.logs["views"], l.logs["activity"]
	line := func(seq int, sha string) Record { return Record{Seq: seq, SHA256: sha, At: l.time, Trusted: true} }
	views.lines = []Record{line(0, "1"), line(0, "2")}
	_, err := l.Note(study, me, NoteRequest{RequestID: l.id(), What: "talk", Note: "about age", Content: Content{Outcomes: []string{"age"}}})
	must(t, err)
	if e := l.fit(b); e.Independence != New {
		t.Fatal(text(t, e))
	}
	good := views.lines
	for name, change := range map[string]func(){
		"changed":   func() { views.lines = []Record{line(0, "1"), line(0, "3")} },
		"cut":       func() { views.lines = good[:1] },
		"swapped":   func() { views.lines = []Record{good[1], good[0]} },
		"gap":       func() { activity.lines = []Record{line(1, "1"), line(3, "3")} },
		"half":      func() { activity.lines = []Record{line(1, "1"), line(0, "3")} },
		"fails":     func() { activity.fails = errors.New("no") },
		"no longer": func() { l.Logs = l.Logs[1:] },
		"clock":     func() { l.doubt = true },
	} {
		logs := l.Logs
		change()
		if e := l.fit(b); e.Independence != Unverified || len(e.Reasons) != 1 {
			t.Fatal(name, text(t, e))
		}
		views.lines, activity.lines, activity.fails, l.Logs, l.doubt = good, nil, nil, logs, false
	}
	if e := l.fit(b); e.Independence != New {
		t.Fatal(text(t, e))
	}
	l.Logs = nil
	if e := l.fit(b); e.Independence != Unverified {
		t.Fatal(text(t, e))
	}
}

func TestDoubtfulTimeOfAView(t *testing.T) {
	l, _, b, c := three(t)
	domain := l.stored("unit_domain", "units", 1)
	l.saw(Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u4"}, Complete: true})
	l.logs["views"].lines[0].Trusted = false
	if l.fit(b).Independence != Unverified || l.fit(c).Independence != New {
		t.Fatal(text(t, l.fit(b)), text(t, l.fit(c)))
	}
}

// A line without a number is known by its place and its digest, one with a
// number by that.
func TestEventsKeepTheirNames(t *testing.T) {
	l, _, _, _ := three(t)
	l.saw(Content{Outcomes: []string{"age"}})
	l.logs["activity"].lines = []Record{{Seq: 1, SHA256: "a", At: l.time, Trusted: true}, {Seq: 2, SHA256: "b", At: l.time, Trusted: true, View: &View{Identity: IdentityOf(me)}}}
	note := func() {
		_, err := l.Note(study, me, NoteRequest{RequestID: l.id(), What: "talk", Note: "about age", Content: Content{Outcomes: []string{"age"}}})
		must(t, err)
	}
	note()
	note()
	must(t, l.read(study, func(o *op) error {
		h, err := o.history()
		events := []string{}
		for _, e := range h.exposures {
			events = append(events, e.Event)
		}
		sha := l.logs["views"].lines[0].SHA256
		equal(t, events, []string{"views/" + study.Dir() + "#1@" + sha, "activity/" + study.Dir() + "#2", "exposures.jsonl#3", "exposures.jsonl#4"})
		return err
	}))
}

func TestNote(t *testing.T) {
	l, _, b, c := three(t)
	domain := l.stored("unit_domain", "units", 1)
	q := NoteRequest{RequestID: l.id(), What: "a talk", Note: "saw a slide", Content: Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u3"}, Complete: true}, SeenAt: &start}
	_, err := l.Note(study, bot, q)
	is(t, err, refs.ErrIdentity)
	for _, bad := range []func(*NoteRequest){func(q *NoteRequest) { q.What = "" }, func(q *NoteRequest) { q.Note = "" }, func(q *NoteRequest) { q.SeenAt = ptr(l.time.Add(time.Hour)) }} {
		x := q
		x.RequestID = l.id()
		bad(&x)
		_, err = l.Note(study, me, x)
		is(t, err, refs.ErrInvalid)
	}
	n, err := l.Note(study, me, q)
	must(t, err)
	if e := l.fit(b); n != 1 || e.Independence != Seen || l.fit(c).Independence != New {
		t.Fatal(n, text(t, e))
	}
	// A note that says nothing leaves everything open.
	_, err = l.Note(study, me, NoteRequest{RequestID: l.id(), What: "a talk", Note: "forgot what it was"})
	must(t, err)
	if e := l.fit(c); e.Independence != Unverified {
		t.Fatal(text(t, e))
	}
}

func TestJudgmentSeenTooEarly(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	round, other := l.give("round", "blind", "blind"), l.give("round", "other", "other")
	l.rounds["blind"], l.rounds["other"] = &Round{Seats: []string{"first"}}, &Round{Seats: []string{"first"}}
	d.Reveal = Rule{When: allJudged, Absent: wait, Required: []Required{{round, []string{"first"}}}}
	x := l.locked("p", 0, d)
	l.saw(Content{Judgments: []Judged{{other, "first"}}})
	if e := l.fit(x); e.Independence != New {
		t.Fatal(text(t, e))
	}
	l.saw(Content{Judgments: []Judged{{round, "first"}}})
	if e := l.fit(x); e.Independence != Seen || !slices.Equal(kinds(e), []string{byJudgment}) {
		t.Fatal(text(t, e))
	}
	// Once the round is open, reading it is what it is there for.
	l.logs["views"].lines = nil
	l.rounds["blind"].Opened = ptr(l.time)
	l.pass(time.Minute)
	l.saw(Content{Judgments: []Judged{{round, "first"}}})
	if e := l.fit(x); e.Independence != New {
		t.Fatal(text(t, e))
	}
}

func TestSeenServesTheDesign(t *testing.T) {
	l, _, _, _ := three(t)
	domain, sample := l.stored("unit_domain", "units", 1), l.stored("dataset", "d2", 0)
	ask := func() design.Independence {
		x, err := l.Design.Independence(study, domain, sample, []string{"u3", "u4"})
		must(t, err)
		return x
	}
	if x := ask(); x.State != New || x.NotWired {
		t.Fatal(text(t, x))
	}
	l.saw(Content{Domain: &domain, Keys: []string{"u3"}, Complete: true})
	if x := ask(); x.State != New {
		t.Fatal(text(t, x))
	}
	l.saw(Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u3"}, Complete: true})
	if x := ask(); x.State != Seen || !x.Blocked || !slices.Equal(x.Batches[0].Keys, []string{"u3"}) {
		t.Fatal(text(t, x))
	}
	l.logs["views"].fails = errors.New("no")
	if x := ask(); x.State != Unverified {
		t.Fatal(text(t, x))
	}
}

// Units that were seen before keep a protocol from being locked until the
// researcher says so knowingly. It is not a protocol on new units all the same.
func TestSeenUnitsNeedADecision(t *testing.T) {
	l := fresh(t)
	s := l.source("data", "u1 u2", 1)
	d := l.domain("units", s)
	source := l.give("dataset", "explored", "explored")
	l.saw(Content{Outcomes: []string{"y"}, Source: &source, Domain: &d, Keys: []string{"u2"}, Complete: true})
	p := l.plain(l.snap(s, &d), l.analysis("an", "y", "fast"))
	x := l.put("p", 0, p)
	_, err := l.lockIt(x)
	refused(t, err, "overlap_undecided")
	o := l.show("p", 1).Protocol.PilotOverlap
	if len(o) != 1 || o[0].Count != 1 || o[0].Decision != nil {
		t.Fatal(text(t, o))
	}
	_, err = l.Design.AcceptOverlap(study, me, design.AcceptRequest{RequestID: l.id(), Source: source, Domain: d, Reason: "one of two"})
	must(t, err)
	r, err := l.lockIt(x)
	must(t, err)
	if r.Eligibility.Independence != Seen {
		t.Fatal(text(t, r))
	}
	// Units that turn up after saving are not in what the researcher read.
	y := l.put("q", 0, p)
	more := l.give("dataset", "more", "more")
	l.saw(Content{Outcomes: []string{"y"}, Source: &more, Domain: &d, Keys: []string{"u1"}, Complete: true})
	_, err = l.lockIt(y)
	refused(t, err, "overlap_undecided", "pilot_overlap_changed")
}

// order writes a view at a time before or after the lock, in every way in which
// the core can hear of it.
func TestWhatCameFirst(t *testing.T) {
	early, late := start.Add(-time.Hour), start.Add(time.Hour)
	for _, c := range []struct {
		name string
		want string
		view func(l *lab, seen Content)
		lock func(l *lab)
	}{
		{name: "nothing seen", want: Before, view: func(*lab, Content) {}},
		{name: "seen later", want: Before, view: func(l *lab, c Content) { l.time = late; l.saw(c) }},
		{name: "on record late", want: After, view: func(l *lab, c Content) { l.time = early; l.saw(c); l.time = late }},
		{name: "at the same time", want: After, view: func(l *lab, c Content) { l.time = start; l.saw(c); l.time = late }},
		{name: "a doubtful time", want: Unverified, view: func(l *lab, c Content) { l.time = late; l.saw(c); l.logs["views"].lines[0].Trusted = false }},
		{name: "a doubtful lock", want: Unverified, view: func(l *lab, c Content) { l.doubt = false; l.time = late; l.saw(c) }, lock: func(l *lab) { l.doubt = true }},
		{name: "a broken log", want: Unverified, view: func(l *lab, c Content) { l.logs["activity"].fails = errors.New("no") }},
		{name: "noted without a time", want: Unverified, view: func(l *lab, c Content) { l.time = late; l.told(c, nil) }},
		{name: "noted as seen later", want: Before, view: func(l *lab, c Content) { l.time = late; l.told(c, ptr(late.Add(-time.Minute))) }},
		{name: "noted as seen before", want: After, view: func(l *lab, c Content) { l.time = late; l.told(c, &early) }},
		{name: "about something else", want: Before, view: func(l *lab, c Content) { l.time = early; c.Outcomes = []string{"age"}; l.saw(c); l.time = late }},
		{name: "about nobody knows what", want: Unverified, view: func(l *lab, c Content) { l.time = early; l.saw(Content{Unknown: true}); l.time = late }},
	} {
		l := fresh(t)
		p := l.protocol("p")
		if c.lock != nil {
			c.lock(l)
		}
		x := l.locked("p", 0, p)
		domain := l.stored("unit_domain", "p-units", 1)
		c.view(l, Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u1"}, Complete: true})
		must(t, l.read(study, func(o *op) error {
			s, err := o.state(x.ID, 1)
			if err != nil {
				return err
			}
			got, err := o.stood(s, s.p.RevisionCriteria[0], s)
			if got != c.want {
				t.Errorf("%s: %s, want %s", c.name, got, c.want)
			}
			return err
		}))
	}
}

func (l *lab) told(c Content, at *time.Time) {
	l.t.Helper()
	_, err := l.Note(study, me, NoteRequest{RequestID: l.id(), What: "talk", Note: "told", Content: c, SeenAt: at})
	must(l.t, err)
}

// A standard is as old as the first locked version with the same content, along
// the versions that it amends.
func TestStandardsGetTheirAge(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	l.locked("p", 0, d)
	domain := l.stored("unit_domain", "p-units", 1)
	l.pass(time.Hour)
	source := l.give("dataset", "seen", "seen")
	l.saw(Content{Outcomes: []string{"y"}, Source: &source, Domain: &domain, Keys: []string{"u1"}, Complete: true})
	l.pass(time.Hour)
	_, err := l.Design.AcceptOverlap(study, me, design.AcceptRequest{RequestID: l.id(), Source: source, Domain: domain, Reason: "known"})
	must(t, err)
	changed := func(fn func(*Draft)) Draft {
		x := d
		x.RevisionCriteria = slices.Clone(d.RevisionCriteria)
		fn(&x)
		return x
	}
	l.locked("p", 1, d)
	l.locked("p", 2, changed(func(d *Draft) { d.RevisionCriteria[0].Test = &Test{"estimate", ">=", "0"} }))
	l.locked("p", 3, changed(func(x *Draft) {
		a := l.analysis("another", "y", "fast ")
		x.Arms = []Arm{{"main", &a, ptr(l.passed(a))}}
	}))
	l.locked("p", 4, d)
	l.locked("q", 0, d)
	want := map[string][]string{"p1": {Before, Before}, "p2": {Before, Before}, "p3": {After, Before}, "p4": {After, After}, "p5": {After, After}, "q1": {After, After}}
	for key, orders := range want {
		must(t, l.read(study, func(o *op) error {
			s, err := o.state(key[:1], int(key[1]-'0'))
			if err != nil {
				return err
			}
			for i, k := range s.p.RevisionCriteria {
				got, err := o.stood(s, k, s)
				if err != nil {
					return err
				}
				if got != orders[i] {
					t.Errorf("%s %s: %s", key, k.ID, got)
				}
			}
			return nil
		}))
	}
}

func TestIsolationList(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	round := l.give("round", "blind", "blind")
	l.rounds["blind"] = &Round{Seats: []string{"first", "second"}}
	d.Reveal = Rule{When: allJudged, Absent: wait, Required: []Required{{round, []string{"first", "second"}}}}
	l.locked("p", 0, d)
	l.shared = []Shared{{IdentityOf(me), "notes", "n.md", "1", "", false, true}, {SeatIdentity("first"), "guide", "a.md", "2", "topic", true, true}, {SeatIdentity("second"), "指南", "b.md", "3", "topic", false, true},
		{SeatIdentity("third"), "copy", "c.md", "1", "", false, false}}
	l.saw(Content{Outcomes: []string{"age"}})
	list, err := l.Isolation(study, "p", 1)
	must(t, err)
	got := map[string]Seat{}
	for _, s := range list {
		got[s.Identity.String()] = s
	}
	if len(got) != 4 || !slices.Equal(got["seat:first"].Shares, []Identity{SeatIdentity("second")}) || !slices.Equal(got["seat:third"].Shares, []Identity{IdentityOf(me)}) {
		t.Fatal(text(t, list))
	}
	if !got["seat:first"].Verified || got["seat:third"].Verified || got["seat:third"].Note.Text != "独立性未证实" || !slices.Equal(got["researcher"].Seen, []int{1}) {
		t.Fatal(text(t, list))
	}
	l.shared = l.shared[:2]
	list, err = l.Isolation(study, "p", 1)
	must(t, err)
	if i := slices.IndexFunc(list, func(s Seat) bool { return s.Identity == SeatIdentity("second") }); list[i].Verified {
		t.Fatal("nothing known was taken for nothing seen")
	}
	l.logs["views"].fails = errors.New("no")
	if list, err = l.Isolation(study, "p", 1); err != nil || strings.Contains(text(t, list), `"verified": true,`+"\n  \"note\": null") {
		t.Fatal(text(t, list), err)
	}
}
