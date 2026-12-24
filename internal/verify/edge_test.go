package verify

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// designed is a design with an analysis of it and the people of its two teams.
// It gives a protocol on them.
func (l *lab) designed(id string) (Draft, refs.Ref) {
	d := l.protocol(id)
	plan := l.keep("design", "design", 0, design.Design{})
	o, err := l.journal().Resolve(*d.Arms[0].Analysis)
	must(l.t, err)
	a, err := refs.Read[design.Analysis](o)
	must(l.t, err)
	a.Design = &plan
	bound := l.keep("analysis", "bound", 0, a)
	d.Arms, d.Design, d.Assignment = []Arm{{"main", &bound, ptr(l.passed(bound))}}, &plan, &Assignment{Method: BySeed, Unit: "team", Seed: [2]uint64{1, 2}}
	table := func(content string) string {
		sha := fs.Hash([]byte(content))
		must(l.t, l.journal().Keep(study, "files/"+sha, []byte(content)))
		return sha
	}
	launch := l.keep("launch", "launch", 0, design.Launch{Design: plan, Analysis: &bound, Review: design.SignedEthics{By: me},
		Assignment: design.Assignment{Unit: "team", Seed: [2]uint64{1, 2}},
		Hashes:     map[string]string{"units.csv": table("observe_unit,assign_unit\nu1,t1\nu2,t2\n"), "assignment.csv": table("assign_unit,group\nt1,slow\nt2,fast\n")}})
	d.Launch = &launch
	return d, l.keep("received", "received", 0, design.Received{Launch: launch, ProtocolVersion: 1, Hashes: map[string]string{
		"received.csv":  table("assign_unit,received,at,reason\nt1,slow,2026-01-02,\nt2,slow,2026-01-02,mixed up\n"),
		"attrition.csv": table("observe_unit,stage,reason\nu1,none,\nu2,outcome,left\n")}})
}

func TestRevealOfAnExperiment(t *testing.T) {
	l := fresh(t)
	d, received := l.designed("p")
	x := l.locked("p", 0, d)
	_, err := l.Authorize(study, me, l.request(x, "main"))
	refused(t, err, "received")
	must(t, l.Bind(study, me, BindRequest{l.id(), "p", 1, nil, &received}))
	l.begin(x, l.grant(x, "main"), "job")
	l.end("job", "2")
	l.pass(time.Hour)
	r, err := l.uncover(x)
	must(t, err)
	equal(t, r.Outcomes[0].Deviations, []Deviation{{"received", "t2"}, {"lost", "u2"}})
}

func TestMoreThatALockNeeds(t *testing.T) {
	l := fresh(t)
	d, _ := l.designed("p")
	good := d
	d.Design = nil
	d.Launch = nil
	_, err := l.lockIt(l.put("", 0, d))
	refused(t, err, "analysis_of_another_design.main")
	d = good
	d.Arms = []Arm{{"main", nil, nil}}
	_, err = l.lockIt(l.put("", 0, d))
	refused(t, err, "analysis.main", "revision_criteria.k1", "revision_criteria.k2", "launch")
	d = good
	d.Origin.Exploration = []refs.Ref{{Study: study, Kind: "run", ID: "none"}}
	_, err = l.Save(study, me, SaveRequest{design.Head{RequestID: l.id()}, d})
	is(t, err, refs.ErrNotFound)

	rule := l.give("ruleset", "rules", "rules")
	loose := l.analysis("loose", "y", "fast", rule)
	d = l.protocol("q")
	d.Arms = []Arm{{"main", &loose, ptr(l.passed(loose))}}
	x := l.put("q", 0, d)
	l.Rules = nil
	_, err = l.lockIt(x)
	is(t, err, design.ErrNotWired)
	l.Rules, l.Design.Simulated = l, nil
	_, err = l.lockIt(x)
	is(t, err, design.ErrNotWired)
}

// A second comparison has a standard of its own, and its own estimate.
func TestSecondComparison(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	d.RevisionCriteria = append(slices.Clone(d.RevisionCriteria), Criterion{ID: "k3", Arm: "main", Comparison: "second", Kind: Mechanical,
		Test: &Test{"estimate", ">=", "1"}, Evidence: "difference", WouldChange: "narrow it"})
	x := l.locked("p", 0, d)
	if c := l.show("p", 1).Criteria; c[0].Ref.SHA256 == c[2].Ref.SHA256 {
		t.Fatal("another comparison is another standard")
	}
	l.begin(x, l.grant(x, "main"), "job")
	in := l.jobs["job"].Inputs
	l.jobs["job"].Process, l.jobs["job"].Receipt = Absent, &Receipt{"run-job", true, 7}
	l.reports["run-job"] = Report{Run: "run-job", Analysis: in.Analysis, Snapshot: in.Snapshot, Results: map[string]Estimate{primary: {"2", "0.5", "0", "9", "4"}, "second": {"0", "1", "0", "1", "4"}}}
	_, err := l.Reconcile(study, "job")
	must(t, err)
	l.pass(time.Hour)
	out, err := l.uncover(x)
	must(t, err)
	if c := out.Outcomes[0].Criteria; !*c[0].Met || *c[2].Met {
		t.Fatal(text(t, c))
	}
	if c, err := l.Compare(study, []Target{{"p", 1}, {"p", 1}}); err != nil || !slices.Equal(c.Sides[0].Shown, []string{"main"}) {
		t.Fatal(text(t, c), err)
	}
	_, err = l.PreviewPeek(study, me, Item{Snapshot: d.Data.Snapshot.ID}, ScopeContent)
	is(t, err, refs.ErrNotFound)
}

func TestPilotsCount(t *testing.T) {
	l := fresh(t)
	s, pilot := l.source("data", "u1 u2", 1), l.keep("pilot", "first", 0, design.Pilot{Trial: design.Trial{Keys: []string{"u2", "u9"}}})
	d := l.domain("units", s, pilot)
	x := l.put("p", 0, l.plain(l.snap(s, &d), l.analysis("an", "y", "fast")))
	e := l.fit(x)
	if e.Independence != Seen || !slices.Equal(kinds(e), []string{byPilot}) || !slices.Equal(e.Affected[0].Keys, []string{"u2"}) || e.Affected[0].Source.ID != "first" {
		t.Fatal(text(t, e))
	}
	_, err := l.lockIt(x)
	refused(t, err, "overlap_undecided")
	_, err = l.Design.AcceptOverlap(study, me, design.AcceptRequest{RequestID: l.id(), Source: pilot, Domain: d, Reason: "one of two"})
	must(t, err)
	_, err = l.lockIt(x)
	must(t, err)
}

func TestNothingToReveal(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	_, err := l.run(x, l.grant(x, "main"), "job")
	must(t, err)
	l.jobs["job"].Process = Absent
	_, err = l.Reconcile(study, "job")
	must(t, err)
	var u *Unmet
	if _, err = l.uncover(x); !errors.As(err, &u) || !slices.Equal(u.Reasons, []string{"not_dispatched.main", "nothing_to_reveal"}) {
		t.Fatal(err)
	}
	must(t, l.Abandon(study, me, AbandonRequest{l.id(), "p", 1, "main", "no"}))
	if _, err = l.uncover(x); !errors.As(err, &u) || !slices.Equal(u.Reasons, []string{"nothing_to_reveal"}) {
		t.Fatal(err)
	}
}

// Judgments that are not in yet are part of what an early look may spoil.
func TestPeekNamesPendingJudgments(t *testing.T) {
	l := fresh(t)
	round := l.give("round", "blind", "blind")
	l.rounds["blind"] = &Round{Seats: []string{"first", "second"}, Submitted: []string{"first"}}
	d := l.protocol("p")
	d.Reveal = Rule{When: allJudged, Absent: wait, Required: []Required{{round, []string{"first", "second"}}}}
	l.locked("p", 0, d)
	p, err := l.PreviewPeek(study, me, Item{Snapshot: d.Data.Snapshot.ID}, ScopeContent)
	must(t, err)
	equal(t, p.Impacts[0].Pending, []Awaited{{round, []Waiting{{Seat: "second"}}}})
	// Whatever happens to the protocol in between needs another look at the list.
	must(t, l.Abandon(study, me, AbandonRequest{l.id(), "p", 1, "main", "no"}))
	_, err = l.Peek(study, me, PeekRequest{l.id(), Item{Snapshot: d.Data.Snapshot.ID}, ScopeContent, p.SHA256})
	is(t, err, ErrChanged)
	l.Rounds = nil
	_, err = l.PreviewPeek(study, me, Item{Snapshot: d.Data.Snapshot.ID}, ScopeContent)
	is(t, err, design.ErrNotWired)
}

// A job of which nobody can tell anything keeps its place.
func TestNobodyKnowsTheJob(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	g := l.grant(x, "main")
	l.begin(x, g, "job")
	l.Work = silent{}
	if v, err := l.Reconcile(study, "job"); err != nil || v != Unknown || l.use("job").State != consumed {
		t.Fatal(v, err)
	}
	l.Work = l
	l.pass(time.Hour)
	_, err := l.peek(slot(x, "main-1"), ScopeStatus)
	must(t, err)
	_, err = l.run(x, g, "next")
	is(t, err, ErrReconciling)
	refused(t, l.Check(study, "job"), "expired")
	l.end("job", "2")
	is(t, l.Check(study, "job"), ErrPhase)
	is(t, l.Consume(study, "job"), ErrPhase)
	_, err = l.run(x, g, "next")
	is(t, err, ErrPhase)
	l.Work = nil
	_, err = l.run(x, g, "next")
	is(t, err, design.ErrNotWired)
}

type silent struct{}

func (silent) Facts(string) (Facts, error) { return Facts{}, errors.New("no") }

// What was authorized is compared with what is there, also where the digest that
// a client sees could not tell.
func TestSwappedReference(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	g := l.grant(x, "main")
	name := "protocols/" + study.Dir() + "/p/authorizations/" + g + ".json"
	b, err := l.root().ReadFile(name)
	must(t, err)
	var a Authorization
	must(t, json.Unmarshal(b, &a))
	a.Snapshot.SHA256 = strings.Repeat("0", 64)
	b, err = refs.Canonical(a)
	must(t, err)
	must(t, l.root().WriteFile(name, b, 0600))
	if _, err = l.run(x, g, "job"); err == nil {
		t.Fatal("a run on other data")
	}
}

// Lines and uses that are missing or changed are damage and no history.
func TestDamage(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.locked("p", 0, d)
	g := l.grant(x, "main")
	for _, job := range []string{"one", "two"} {
		l.begin(x, g, job)
		l.jobs[job].Process = Absent
		_, err := l.Reconcile(study, job)
		must(t, err)
		l.pass(time.Hour)
		_, err = l.peek(slot(x, l.use(job).Slot), ScopeStatus)
		must(t, err)
	}
	dir := usesDir(study, "p") + "/" + g
	must(t, l.root().Rename(dir+"/1.json", dir+"/.1.json"))
	_, err := l.Page(study, "p", 1)
	is(t, err, refs.ErrDamaged)
	must(t, l.root().Rename(dir+"/.1.json", dir+"/1.json"))
	b, err := l.root().ReadFile(dir + "/2.json")
	must(t, err)
	must(t, l.root().WriteFile(dir+"/2.json", []byte(strings.Replace(string(b), `"n":2`, `"n":1`, 1)), 0600))
	_, err = l.Page(study, "p", 1)
	is(t, err, refs.ErrDamaged)
	must(t, l.root().WriteFile(dir+"/2.json", b, 0600))
	l.show("p", 1)

	// A line that was changed no longer fits the next one.
	for name, content := range l.files("protocols/" + study.Dir() + "/p/events") {
		must(t, l.root().WriteFile(name, []byte(strings.Replace(content, `"op":"lock"`, `"op":"note"`, 1)), 0600))
	}
	_, err = l.Page(study, "p", 1)
	is(t, err, refs.ErrDamaged)
}

type lost struct{}

func (lost) Effective() (clock.Reading, error) { return clock.Reading{Lost: true}, nil }

func TestNoTimeNoAnswer(t *testing.T) {
	l := fresh(t)
	x := l.put("p", 0, l.protocol("p"))
	l.Clock = lost{}
	_, err := l.lockIt(x)
	is(t, err, ErrClock)
	_, err = l.Page(study, "p", 1)
	is(t, err, ErrClock)
}

func TestAcknowledge(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	sha := l.fit(x).SHA256
	is(t, l.Acknowledge(study, bot, AcknowledgeRequest{l.id(), "p", 1, sha, "ok"}), refs.ErrIdentity)
	is(t, l.Acknowledge(study, me, AcknowledgeRequest{l.id(), "p", 1, sha, " "}), refs.ErrInvalid)
	is(t, l.Acknowledge(study, me, AcknowledgeRequest{l.id(), "p", 1, "", "ok"}), ErrEligibility)
	// It gives no right to run, not even one that was there before.
	g := l.grant(x, "main")
	domain := l.stored("unit_domain", "p-units", 1)
	l.saw(Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u1"}, Complete: true})
	l.acknowledge(x)
	if p := l.show("p", 1); p.Changed || p.Arms[0].State != ready {
		t.Fatal(text(t, p))
	}
	_, err := l.run(x, g, "job")
	is(t, err, ErrEligibility)
}

func TestTokensAreRandom(t *testing.T) {
	l := fresh(t)
	l.Rand = nil
	d := l.protocol("p")
	l.put("p", 0, d)
	l.put("q", 0, d)
	a, b := l.show("p", 1), l.show("q", 1)
	if len(a.Ref.Token) != 32 || a.Ref.Token == b.Ref.Token || *a.Protocol.Data.Snapshot != *b.Protocol.Data.Snapshot {
		t.Fatal(text(t, a.Ref), text(t, b.Ref))
	}
}

// How a run is shown goes by the time that was fixed at its start.
func TestRunBeforeItIsPublished(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	d := l.begin(x, l.grant(x, "main"), "job")
	phase := func(want string) {
		t.Helper()
		p := l.show("p", 1)
		equal(t, p.Arms[0].Runs, []Run{{"main-1", "confirm_run", want, "protected", d.PublishAt}})
		if p.Phase != want || p.Arms[0].State != want || p.Arms[0].Status != nil {
			t.Fatal(text(t, p))
		}
	}
	phase(Running)
	l.end("job", "2")
	phase(Running)
	for _, scope := range []string{ScopeContent, ScopeStatus} {
		_, err := l.PreviewPeek(study, me, slot(x, "main-1"), scope)
		is(t, err, ErrNotYet)
	}
	l.time = d.PublishAt
	phase(ended)
}

// Every change puts on record what was seen before it, so a log that loses its
// lines afterwards is noticed.
func TestViewsAreKeptWithEveryChange(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	views := l.logs["views"]
	kept := func(change func()) {
		t.Helper()
		l.saw(Content{Outcomes: []string{"age"}})
		change()
		all := views.lines
		views.lines = all[:len(all)-1]
		if e := l.fit(x); e.Independence != Unverified {
			t.Fatal(text(t, e))
		}
		views.lines = all
	}
	g := ""
	kept(func() { g = l.grant(x, "main") })
	kept(func() {
		_, err := l.run(x, g, "job")
		must(t, err)
	})
	kept(func() { must(t, l.Consume(study, "job")) })
}

// What is on record when a standard is locked came first, whatever time its log
// gives it.
func TestRecordedViewsComeFirst(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	domain, source := l.stored("unit_domain", "p-units", 1), l.give("dataset", "seen", "seen")
	l.pass(time.Hour)
	l.saw(Content{Outcomes: []string{"y"}, Source: &source, Domain: &domain, Keys: []string{"u1"}, Complete: true})
	l.time = start
	_, err := l.Design.AcceptOverlap(study, me, design.AcceptRequest{RequestID: l.id(), Source: source, Domain: domain, Reason: "known"})
	must(t, err)
	l.locked("p", 0, d)
	must(t, l.read(study, func(o *op) error {
		x, err := o.state("p", 1)
		if err != nil {
			return err
		}
		got, err := o.stood(x, x.p.RevisionCriteria[0], x)
		if got != After {
			t.Error(got)
		}
		return err
	}))
}
