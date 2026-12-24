package verify

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var drawnAnew = regexp.MustCompile(`"(ref_token|preview_sha256)": "[0-9a-f]+"`)

// A record of another package that names a run counts for no more than one with a
// name that nobody knows, until the core has shown what the run gave. Else it would
// tell when a run ended, and whether anything came of it.
func TestNamedRunTellsNothing(t *testing.T) {
	said := map[string]string{}
	for _, end := range []int{599, 601} {
		for _, estimate := range []string{"2", ""} {
			l := fresh(t)
			d := l.protocol("p")
			d.Caps.Minutes = 10
			x := l.locked("p", 0, d)
			drafts := []Saved{l.put("q", 0, d), l.put("r", 0, d)}
			l.begin(x, l.grant(x, "main"), "job")
			l.saw(Content{Runs: []string{"run-job"}})
			l.told(Content{Runs: []string{"run-job"}}, &start)
			l.told(Content{Runs: []string{"run-job"}, Outcomes: []string{"age"}}, &start)
			all := []any{}
			for _, at := range []int{599, 600, 601, 3600} {
				l.time = start.Add(time.Duration(at) * time.Second)
				if at == end && estimate == "" {
					l.jobs["job"].Process = Absent
					_, err := l.Reconcile(study, "job")
					must(t, err)
				} else if at == end {
					l.end("job", estimate)
				}
				if at%600 != 0 {
					continue
				}
				all = append(all, l.everything(x)...)
				if e := l.fit(x); e.Independence != Unverified || !slices.Contains(e.Reasons, Reason{"exposure.1", "main"}) {
					t.Error(end, estimate, at, text(t, e))
				}
				r, err := l.lockIt(drafts[0])
				all, drafts = append(all, r, err == nil), drafts[1:]
			}
			said[drawnAnew.ReplaceAllString(text(t, all), "")] = estimate
		}
	}
	if len(said) != 1 {
		t.Error(len(said), "different answers")
		list := []string{}
		for s := range said {
			list = append(list, s)
		}
		a, b := strings.Split(list[0], "\n"), strings.Split(list[1], "\n")
		for i := range min(len(a), len(b)) {
			if a[i] != b[i] {
				t.Fatalf("%s\n%s", strings.Join(a[max(0, i-8):i+1], "\n"), b[i])
			}
		}
	}
}

// Once the result was shown to anybody, the record counts for what the run was
// about.
func TestNamedRunCountsOnceItIsShown(t *testing.T) {
	for how, estimate := range map[string]string{"peek": "2", "status": "2", "reveal": "2", "reveal of nothing": ""} {
		l := fresh(t)
		d := l.protocol("a")
		x := l.finishedAs("a", d, estimate)
		b := l.put("b", 0, d)
		l.told(Content{Runs: []string{"run-job-a"}}, &start)
		if e := l.fit(b); e.Independence != Unverified {
			t.Error("not shown yet:", text(t, e))
		}
		want := Seen
		switch how {
		case "peek":
			_, err := l.peek(slot(x, "main-1"), ScopeContent)
			must(t, err)
		case "status":
			_, err := l.peek(slot(x, "main-1"), ScopeStatus)
			must(t, err)
			want = Unverified
		default:
			l.acknowledge(x)
			_, err := l.uncover(x)
			must(t, err)
		}
		e := l.fit(b)
		if of := slices.ContainsFunc(e.Affected, func(a Affected) bool { return a.Exposure == 1 }); e.Independence != want || of != (want == Seen) {
			t.Error(how, text(t, e))
		}
	}
}

// lose takes the token of a reference away until it is called.
func (l *lab) lose(r refs.Ref) (back func()) {
	l.t.Helper()
	id, err := tokenID(r)
	must(l.t, err)
	name := l.file("/_tokens/" + id)
	b, err := l.root().ReadFile(name)
	must(l.t, err)
	must(l.t, l.root().Remove(name))
	return func() { must(l.t, l.root().WriteFile(name, b, 0600)) }
}

// A look whose answer cannot name all that the run had to do with is refused before
// anything is on record, however the run went.
func TestLookThatCannotBeShown(t *testing.T) {
	said := map[string]bool{}
	for _, estimate := range []string{"2", ""} {
		l, a, _, c := three(t)
		l.wrong = ptr(l.inside(c).inputs(l.inside(c).Arms[0]))
		l.begin(a, l.grant(a, "main"), "job")
		l.end("job", estimate)
		l.pass(time.Hour)
		l.acknowledge(a)
		item, all := slot(a, "main-1"), []string{}
		content, err := l.PreviewPeek(study, me, item, ScopeContent)
		must(t, err)
		status, err := l.PreviewPeek(study, me, item, ScopeStatus)
		must(t, err)
		reveal := RevealRequest{l.id(), "a", 1, l.fit(a).SHA256}
		before := l.files("protocols")
		for _, x := range []Saved{c, a} {
			for _, r := range []refs.Ref{*l.inside(x).Data.Snapshot, l.inside(x).source(l)} {
				back := l.lose(r)
				_, err := l.Peek(study, me, PeekRequest{l.id(), item, ScopeContent, content.SHA256})
				_, other := l.Peek(study, me, PeekRequest{l.id(), item, ScopeStatus, status.SHA256})
				_, preview := l.PreviewPeek(study, me, item, ScopeStatus)
				_, shown := l.Reveal(study, me, reveal)
				back()
				for i, err := range []error{err, other, preview, shown} {
					if !errors.Is(err, refs.ErrDamaged) {
						t.Errorf("%q, %s %s, %d: %v", estimate, x.ID, r.Kind, i, err)
					}
				}
			}
		}
		after := l.files("protocols")
		for name, was := range before {
			if after[name] != was {
				t.Errorf("%q: on record in %s", estimate, name)
			}
		}
		if e := l.fit(a); len(e.Status) != 0 {
			all = append(all, "status is known")
		}
		_, err = l.peek(item, ScopeContent)
		must(t, err)
		said[strings.Join(all, " ")] = true
	}
	if len(said) != 1 || !said[""] {
		t.Error(said)
	}
	// Nor is it for data that belong to no protocol.
	l := fresh(t)
	s := l.source("data", "u1 u2", 1)
	snapshot := l.snap(s, nil)
	p, err := l.PreviewPeek(study, me, Item{Snapshot: snapshot.ID}, ScopeContent)
	must(t, err)
	for _, r := range []refs.Ref{snapshot, s} {
		back := l.lose(r)
		_, err = l.Peek(study, me, PeekRequest{l.id(), Item{Snapshot: snapshot.ID}, ScopeContent, p.SHA256})
		back()
		if !errors.Is(err, refs.ErrDamaged) {
			t.Error(r.Kind, err)
		}
	}
	if v, err := l.Visibility(study, me, s); err != nil || v.Mode != Neutral {
		t.Error("a refused look opened the data", v, err)
	}
}

// That a report cannot be read says that there is one, so the status is on record
// before anybody hears of it.
func TestUnreadableReportTellsTheStatus(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	item, good := slot(x, "main-1"), l.reports["run-job-p"]
	p, err := l.PreviewPeek(study, me, item, ScopeContent)
	must(t, err)
	l.reports["run-job-p"] = Report{}
	q := PeekRequest{l.id(), item, ScopeContent, p.SHA256}
	for range 2 {
		_, err = l.Peek(study, me, q)
		is(t, err, refs.ErrDamaged)
		if e := l.fit(x); !slices.Equal(e.Status, []string{"main-1"}) || e.Independence != New {
			t.Fatal(text(t, e))
		}
		l.reports["run-job-p"] = good
	}
	y, err := l.peek(item, ScopeContent)
	must(t, err)
	if y.Report == nil || y.Exposure != 2 {
		t.Error(text(t, y))
	}
}

// Two workspaces that differ only in what a run of another protocol gave say the
// same about revisions and decisions.
func TestRevisionsHaveNoDigest(t *testing.T) {
	said := []string{}
	for _, content := range []string{"one", "two"} {
		l := fresh(t)
		x := l.finished("p", "2")
		_, err := l.uncover(x)
		must(t, err)
		run := l.give("run", "other", content)
		all := []any{}
		revise := func(evidence refs.Ref) {
			t.Helper()
			ref, r, err := l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id()}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1", "k2"), Evidence: []refs.Ref{evidence}, Reason: "why"})
			must(t, err)
			all = append(all, ref, r)
		}
		revise(run)
		first := strings.TrimSuffix(strings.Split(l.file("/revisions/"), "/revisions/")[1], "/v1.json")
		revise(l.stored("revision", "p/"+first, 1))
		q := DecideRequest{RequestID: l.id(), Kind: "criterion_confirmed", Protocol: "p", Version: 1, Criterion: &l.cites(x, 1, "k2")[0], Value: true, Basis: []refs.Ref{run}, Reason: "yes"}
		d, err := l.Decide(study, me, q)
		must(t, err)
		again, err := l.Decide(study, me, q)
		must(t, err)
		equal(t, again, d)
		revise(run)
		_, _, err = l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id(), ID: first, BaseVersion: 5}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1"), Reason: "why"})
		var stale *refs.Stale
		if is(t, err, ErrVersion); errors.As(err, &stale) {
			t.Error("the refusal shows what is stored")
		}
		all = append(all, d, l.decide("p/"+first, 1, true, nil))
		s := text(t, all)
		if said = append(said, s); strings.Contains(s, run.SHA256) || !strings.Contains(s, `"id": "other"`) || !strings.Contains(s, `"id": "`+d.ID) {
			t.Error(s)
		}
	}
	if said[0] != said[1] {
		t.Error(said[0], said[1])
	}
}

// Who is still to judge is part of what a look is agreed to, also when somebody
// took the place of another one.
func TestPendingNamesWhoIsAwaited(t *testing.T) {
	l := fresh(t)
	round := l.give("round", "blind", "blind")
	l.rounds["blind"] = &Round{Seats: []string{"first", "second"}, Submitted: []string{"first"}}
	d := l.protocol("p")
	d.Reveal = Rule{When: allJudged, Absent: wait, Required: []Required{{round, []string{"first", "second"}}}}
	l.locked("p", 0, d)
	item := Item{Snapshot: d.Data.Snapshot.ID}
	for _, c := range []struct {
		replaced map[string]string
		want     []string
	}{{map[string]string{"second": "third"}, []string{"third", "second"}}, {map[string]string{"second": "third", "third": "fourth"}, []string{"fourth", "second"}}} {
		p, err := l.PreviewPeek(study, me, item, ScopeContent)
		must(t, err)
		l.rounds["blind"].Replaced = c.replaced
		_, err = l.Peek(study, me, PeekRequest{l.id(), item, ScopeContent, p.SHA256})
		is(t, err, ErrChanged)
		p, err = l.PreviewPeek(study, me, item, ScopeContent)
		must(t, err)
		b, err := json.Marshal(p.Impacts[0].Pending)
		must(t, err)
		if s := string(b); !strings.Contains(s, `"seats":[{"seat":"`+c.want[0]+`","replaces":"`+c.want[1]+`"}]`) {
			t.Error(s)
		}
	}
	l.rounds["blind"].Submitted = append(l.rounds["blind"].Submitted, "fourth")
	p, err := l.PreviewPeek(study, me, item, ScopeContent)
	must(t, err)
	if len(p.Impacts[0].Pending) != 0 {
		t.Error(text(t, p))
	}
}

// The digest of data that another protocol keeps sealed stays inside after a reveal.
func TestDigestOfHeldData(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.locked("p", 0, d)
	l.locked("q", 0, d)
	l.revealed(x, "job", "2")
	if list := l.show("p", 1).Refs; len(list) != 1 || list[0].Kind != "protocol" {
		t.Error(text(t, list))
	}
}

// A run that nobody knows the origin of may be one that is still running.
func TestUnknownRunStaysClosed(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	l.begin(x, l.grant(x, "main"), "job")
	run, said := refs.Ref{Study: study, Kind: "run", ID: "run-job"}, map[string]bool{}
	ask := func() {
		t.Helper()
		for _, by := range []refs.Actor{me, bot} {
			v, err := l.Visibility(study, by, run)
			must(t, err)
			said[IdentityOf(by).String()+text(t, v)] = true
		}
	}
	ask()
	l.end("job", "2")
	ask()
	l.origins["run-job"] = []refs.Ref{{Study: study, Kind: "job", ID: "job"}, *l.inside(x).Data.Snapshot}
	ask()
	l.pass(time.Hour)
	ask()
	if len(said) != 2 {
		t.Error(said)
	}
	// One that was made from other things as well does not tell when the run ended.
	l = fresh(t)
	x = l.locked("p", 0, l.protocol("p"))
	l.begin(x, l.grant(x, "main"), "job")
	table := refs.Ref{Study: study, Kind: "dataset", ID: "table"}
	l.origins["table"] = []refs.Ref{run, {Study: study, Kind: "dataset", ID: "other"}}
	before, err := l.Visibility(study, bot, table)
	must(t, err)
	l.end("job", "2")
	after, err := l.Visibility(study, bot, table)
	must(t, err)
	equal(t, after, before)
	explored := refs.Ref{Study: study, Kind: "run", ID: "explored"}
	l.origins["explored"] = []refs.Ref{{Study: study, Kind: "dataset", ID: "other"}}
	if v, err := l.Visibility(study, bot, explored); err != nil || v.Mode != Full {
		t.Error(v, err)
	}
}
