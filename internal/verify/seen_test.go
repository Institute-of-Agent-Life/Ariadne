package verify

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// An answer shows what was on record when the researcher agreed to it. What came
// of the run afterwards needs a request of its own.
func TestPeekShowsWhatWasThenKnown(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	l.begin(x, l.grant(x, "main"), "job")
	l.pass(time.Hour)
	item := slot(x, "main-1")
	p, err := l.PreviewPeek(study, me, item, ScopeContent)
	must(t, err)
	q := PeekRequest{l.id(), item, ScopeContent, p.SHA256}
	first, err := l.Peek(study, me, q)
	must(t, err)
	if first.Status.State != consumed || first.Report != nil {
		t.Fatal(text(t, first))
	}
	late, err := l.PreviewPeek(study, me, item, ScopeContent)
	must(t, err)
	l.end("job", "2")
	again, err := l.Peek(study, me, q)
	must(t, err)
	equal(t, again, first)
	if e := l.fit(x); e.Independence != New {
		t.Fatal(text(t, e))
	}
	// Nor does an agreement to look at a run that had not ended cover its result.
	_, err = l.Peek(study, me, PeekRequest{l.id(), item, ScopeContent, late.SHA256})
	is(t, err, ErrChanged)
	second, err := l.peek(item, ScopeContent)
	must(t, err)
	if second.Report == nil || second.Exposure == first.Exposure || l.fit(x).Independence != Seen {
		t.Fatal(text(t, second))
	}
}

// twoVersions of one protocol are about units that they do not share.
func (l *lab) twoVersions() (a, b Saved) {
	one, two := l.source("d1", "u1 u2", 1), l.source("d2", "u3 u4", 1)
	d := l.domain("units", one, two)
	an := l.analysis("an", "y", "fast")
	return l.locked("p", 0, l.plain(l.snap(one, &d), an)), l.locked("p", 1, l.plain(l.snap(two, &d), an))
}

func TestPreviewNamesEveryVersion(t *testing.T) {
	l := fresh(t)
	a, b := l.twoVersions()
	l.begin(a, l.grant(a, "main"), "job")
	l.end("job", "2")
	l.pass(time.Hour)
	p, err := l.PreviewPeek(study, me, slot(a, "main-1"), ScopeContent)
	must(t, err)
	if len(p.Impacts) != 2 || p.Impacts[0].Version != 1 || p.Impacts[1].Version != 2 {
		t.Fatal(text(t, p.Impacts))
	}
	_, err = l.peek(slot(a, "main-1"), ScopeContent)
	must(t, err)
	if l.fit(b).Independence == New {
		t.Fatal("version 2 is still new")
	}
}

// The researcher agrees to a look at how things stood. A change in between, also
// of a protocol that loses nothing by the look, needs another agreement.
func TestAgreementEndsWithAChange(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.locked("p", 0, d)
	g := l.grant(x, "main")
	l.begin(x, g, "job")
	l.end("job", "2")
	l.pass(time.Hour)
	item := slot(x, "main-1")
	p, err := l.PreviewPeek(study, me, item, ScopeStatus)
	must(t, err)
	if len(p.Impacts) != 1 || !slices.Equal(p.Impacts[0].Kinds, []string{byStatus}) {
		t.Fatal(text(t, p))
	}
	must(t, l.Revoke(study, me, RevokeRequest{l.id(), "p", 1, g, "no"}))
	_, err = l.Peek(study, me, PeekRequest{l.id(), item, ScopeStatus, p.SHA256})
	is(t, err, ErrChanged)

	data := Item{Snapshot: d.Data.Snapshot.ID}
	p, err = l.PreviewPeek(study, me, data, ScopeContent)
	must(t, err)
	must(t, l.root().Chtimes(sealedDir(study, data.Snapshot)+"/files/input.csv", start, start))
	_, err = l.Peek(study, me, PeekRequest{l.id(), data, ScopeContent, p.SHA256})
	refused(t, err, "snapshot_changed")
	_, err = l.PreviewPeek(study, me, data, ScopeContent)
	refused(t, err, "snapshot_changed")
}

// A run shows the data that it was given. Those may be of another protocol.
func TestWrongDataAreSeen(t *testing.T) {
	for _, how := range []string{"peek", "reveal"} {
		l, a, _, c := three(t)
		p := l.inside(c)
		l.wrong = ptr(p.inputs(p.Arms[0]))
		l.begin(a, l.grant(a, "main"), "job")
		l.end("job", "2")
		l.pass(time.Hour)
		if e := l.fit(a); !slices.Equal(e.Reasons, []Reason{{"inputs.main-1", "main"}}) {
			t.Fatal(text(t, e))
		}
		l.acknowledge(a)
		var shown *PublicReport
		if how == "peek" {
			p, err := l.PreviewPeek(study, me, slot(a, "main-1"), ScopeContent)
			must(t, err)
			if !slices.ContainsFunc(p.Impacts, func(i Impact) bool { return i.Protocol == "c" }) {
				t.Fatal(text(t, p.Impacts))
			}
			x, err := l.peek(slot(a, "main-1"), ScopeContent)
			must(t, err)
			shown = x.Report
		} else {
			r, err := l.uncover(a)
			must(t, err)
			shown = r.Outcomes[0].Report
			equal(t, r.Outcomes[0].Deviations, []Deviation{{"settings", p.Data.Snapshot.ID}})
		}
		if e := l.fit(c); e.Independence != Seen {
			t.Error(how, text(t, e))
		}
		if shown.Snapshot.ID != p.Data.Snapshot.ID || shown.Snapshot.SHA256 != "" {
			t.Error(how, "gives the digest of data that are sealed for c")
		}
	}
}

// A report has to come from what its job was given, and stays as it was.
func TestReportIsHeldToItsRun(t *testing.T) {
	l, a, _, c := three(t)
	l.begin(a, l.grant(a, "main"), "job")
	in := *l.jobs["job"].Inputs
	good := Report{Run: "run-job", Analysis: in.Analysis, Snapshot: in.Snapshot, Results: map[string]Estimate{primary: {"2", "1", "0", "3", "4"}}}
	other, another := good, good
	other.Snapshot, another.Run = *l.inside(c).Data.Snapshot, "run-elsewhere"
	l.jobs["job"].Process, l.jobs["job"].Receipt = Absent, &Receipt{"run-job", true, 7}
	for _, bad := range []Report{{}, other, another} {
		l.reports["run-job"] = bad
		_, err := l.Reconcile(study, "job")
		is(t, err, refs.ErrDamaged)
		if l.use("job").State != consumed {
			t.Fatal("settled by the report of another run")
		}
	}
	l.reports["run-job"] = good
	_, err := l.Reconcile(study, "job")
	must(t, err)
	l.pass(time.Hour)
	changed := good
	changed.Results = map[string]Estimate{primary: {"9", "1", "8", "10", "4"}}
	l.reports["run-job"] = changed
	_, err = l.peek(slot(a, "main-1"), ScopeContent)
	is(t, err, refs.ErrDamaged)
	_, err = l.uncover(a)
	is(t, err, refs.ErrDamaged)
	if e := l.fit(a); e.Independence != New {
		t.Fatal("nothing was shown", text(t, e))
	}
}

// An estimate of something else meets no standard. The analysis that was locked
// is the right one to go back to.
func TestWrongAnalysis(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.locked("p", 0, d)
	l.wrong = &Inputs{l.analysis("wrong", "z", "fast"), *d.Data.Snapshot}
	l.begin(x, l.grant(x, "main"), "job")
	l.end("job", "2")
	l.pass(time.Hour)
	l.acknowledge(x)
	r, err := l.uncover(x)
	must(t, err)
	if c := r.Outcomes[0].Criteria[0]; c.Met != nil {
		t.Error("a standard about y was met by an estimate of z")
	}
	if y := l.revise(x, l.cites(x, 1, "k1"), false).Cites[0]; y.Met != nil {
		t.Error("cited, it was met")
	}
	correct := func(a refs.Ref) error {
		_, err := l.Correct(study, me, CorrectRequest{l.id(), "p", 1, "main-1", "wrong analysis", "correction", a, ptr(l.passed(a))})
		return err
	}
	refused(t, correct(l.wrong.Analysis), "same_analysis")
	must(t, correct(*d.Arms[0].Analysis))
}

// What somebody noted counts against a protocol. It gives nobody a right to see.
func TestNoteOpensNothing(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.finishedAs("p", d, "2")
	run := refs.Ref{Study: study, Kind: "run", ID: "run-job-p"}
	for _, who := range []Identity{SeatIdentity("seat-1"), IdentityOf(me)} {
		_, err := l.Note(study, me, NoteRequest{RequestID: l.id(), Identity: who, What: "copy", Note: "it was there", SeenAt: &start,
			Content: Content{Everything: true, Snapshot: d.Data.Snapshot, Runs: []string{"run-job-p"}, Status: slot(x, "main-1").Slot}})
		must(t, err)
	}
	for _, r := range []refs.Ref{run, l.inside(x).source(l)} {
		for by, want := range map[refs.Actor]string{me: Neutral, bot: Sealed} {
			v, err := l.Visibility(study, by, r)
			must(t, err)
			if v.Mode != want {
				t.Error(r.Kind, v.Mode, "want", want)
			}
		}
	}
	if a := l.show("p", 1).Arms[0]; a.Status != nil || a.State != ended {
		t.Error("a note showed how the run ended", text(t, a))
	}
	if l.fit(x).Independence != Seen {
		t.Error("the note counts for nothing")
	}
	// The digest of a run that confirms would give its result away, and one that is
	// left out only there would tell which runs those are.
	must(t, l.read(study, func(o *op) error {
		for id, sha := range map[string]string{run.ID: "", "explored": ""} {
			if p, err := o.public(refs.Ref{Study: study, Kind: "run", ID: id, SHA256: "sha"}); err != nil || p.SHA256 != sha || p.Token != "" {
				t.Error(text(t, p), err)
			}
		}
		return nil
	}))
}

// finishedAs is finished for a protocol of one's own.
func (l *lab) finishedAs(id string, d Draft, estimate string) Saved {
	l.t.Helper()
	x := l.locked(id, 0, d)
	l.begin(x, l.grant(x, "main"), "job-"+id)
	l.end("job-"+id, estimate)
	l.pass(time.Hour)
	return x
}

// Who names a run that nobody knows has seen something that nobody knows.
func TestNamedRunCounts(t *testing.T) {
	l := fresh(t)
	d := l.protocol("a")
	x := l.finishedAs("a", d, "2")
	b := l.put("b", 0, d)
	l.told(Content{Runs: []string{"elsewhere"}}, &start)
	l.acknowledge(x)
	_, err := l.uncover(x)
	must(t, err)
	if e := l.fit(b); e.Independence != Unverified || !slices.Contains(e.Reasons, Reason{"exposure.1", "main"}) {
		t.Error(text(t, e))
	}
}

// Only units that somebody was shown have names in an answer. The others count.
func TestOnlyShownUnitsAreNamed(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	_, err := l.peek(slot(x, "main-1"), ScopeContent)
	must(t, err)
	all := func() string {
		c, err := l.Compare(study, []Target{{"p", 1}, {"p", 1}})
		must(t, err)
		s, err := l.Design.Independence(study, l.stored("unit_domain", "p-units", 1), l.inside(x).source(l), []string{"u1"})
		must(t, err)
		if len(s.Batches) != 1 || s.Batches[0].Count != 1 {
			t.Fatal(text(t, s))
		}
		return text(t, []any{l.show("p", 1), c, s.Batches})
	}
	if strings.Contains(all(), `"u1"`) {
		t.Error("an estimate named the units")
	}
	if a := l.fit(x).Affected; len(a) != 2 || a[1].Kind != bySample || a[1].Count != 4 {
		t.Fatal(text(t, a))
	}
	_, err = l.peek(Item{Snapshot: l.inside(x).Data.Snapshot.ID}, ScopeContent)
	must(t, err)
	if !strings.Contains(all(), `"u1"`) {
		t.Error("units that were shown have no names")
	}
	// Of two views of one source, one without names, only the number is given.
	l = fresh(t)
	x = l.finished("p", "2")
	_, err = l.peek(Item{Snapshot: l.inside(x).Data.Snapshot.ID}, ScopeContent)
	must(t, err)
	_, err = l.peek(slot(x, "main-1"), ScopeContent)
	must(t, err)
	s, err := l.Design.Independence(study, l.stored("unit_domain", "p-units", 1), l.inside(x).source(l), []string{"u1"})
	must(t, err)
	if len(s.Batches) != 1 || s.Batches[0].Count != 1 || len(s.Batches[0].Keys) != 0 {
		t.Error(text(t, s.Batches))
	}
}

// A view goes by when it was seen, also where it came on record later.
func TestNotedJudgmentGoesByItsTime(t *testing.T) {
	for _, c := range []struct {
		at   *time.Time
		want string
	}{{ptr(start.Add(time.Minute)), Seen}, {nil, Unverified}, {ptr(start.Add(6 * time.Minute)), New}} {
		l := fresh(t)
		d := l.protocol("p")
		round := l.give("round", "blind", "blind")
		l.rounds["blind"] = &Round{Seats: []string{"first"}}
		d.Reveal = Rule{When: allJudged, Absent: wait, Required: []Required{{round, []string{"first"}}}}
		x := l.locked("p", 0, d)
		l.pass(5 * time.Minute)
		l.rounds["blind"].Opened = ptr(l.time)
		l.pass(5 * time.Minute)
		l.told(Content{Judgments: []Judged{{round, "first"}}}, c.at)
		if e := l.fit(x); e.Independence != c.want {
			t.Error(c.at, text(t, e))
		}
	}
}

// Of what came on record during a run, some was seen before, and of some nobody
// can say when.
func TestWhenItWasSeen(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	domain := l.stored("unit_domain", "p-units", 1)
	l.pass(time.Minute)
	l.begin(x, l.grant(x, "main"), "job")
	l.pass(time.Minute)
	for _, at := range []*time.Time{&start, nil, ptr(l.time)} {
		l.told(Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u1"}, Complete: true}, at)
	}
	if e := l.fit(x); !slices.Equal(e.Reasons, []Reason{{"time.2", "main"}}) {
		t.Fatal(text(t, e))
	}
	l.end("job", "2")
	l.pass(time.Hour)
	l.acknowledge(x)
	r, err := l.uncover(x)
	must(t, err)
	equal(t, r.Outcomes[0].Deviations, []Deviation{{"seen_before_run", "1"}, {"seen_unverified", "2"}, {"seen_during_run", "3"}})
}

// twoArms are about different outcomes of the same units.
func (l *lab) twoArms() Saved {
	d := l.protocol("p")
	z := l.analysis("alt", "z", "slow")
	d.Arms = append(d.Arms, Arm{"alt", &z, ptr(l.passed(z))})
	return l.locked("p", 0, d)
}

// To authorize one arm says nothing about what was seen of the other one.
func TestAuthorizingIsNoAcknowledgement(t *testing.T) {
	l := fresh(t)
	x := l.twoArms()
	l.begin(x, l.grant(x, "main"), "job")
	l.end("job", "2")
	l.pass(time.Hour)
	_, err := l.peek(slot(x, "main-1"), ScopeContent)
	must(t, err)
	l.grant(x, "alt")
	must(t, l.Abandon(study, me, AbandonRequest{l.id(), "p", 1, "alt", "no"}))
	if !l.show("p", 1).Changed {
		t.Error("the page says that nothing changed")
	}
	_, err = l.uncover(x)
	is(t, err, ErrEligibility)
	l.acknowledge(x)
	_, err = l.uncover(x)
	must(t, err)
}

func TestOtherArmGoesOn(t *testing.T) {
	l := fresh(t)
	x := l.twoArms()
	g, main := l.grant(x, "alt"), l.grant(x, "main")
	domain := l.stored("unit_domain", "p-units", 1)
	l.saw(Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u1"}})
	if p := l.show("p", 1); !slices.Equal(p.Eligibility.Clear, []string{"alt"}) || p.Arms[0].State != ready || p.Arms[1].State != authorized {
		t.Fatal(text(t, p))
	}
	_, err := l.run(x, main, "main")
	is(t, err, ErrEligibility)
	r, err := l.Readiness(study, "p", 1, "alt", nil)
	must(t, err)
	if r.Changed {
		t.Error("what was seen of main changed alt")
	}
	_, err = l.run(x, g, "job")
	must(t, err)
	must(t, l.Consume(study, "job"))
}
