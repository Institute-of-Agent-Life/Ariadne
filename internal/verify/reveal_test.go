package verify

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// everything is all that the core says about a version with one arm, and about what
// belongs to it.
func (l *lab) everything(x Saved) (all []any) {
	add := func(v any, err error) {
		why := ""
		if err != nil {
			why = err.Error()
		}
		all = append(all, v, why)
	}
	for _, version := range []int{1, 2} {
		add(l.Page(study, x.ID, version))
	}
	add(l.Store.List(study))
	add(l.Readiness(study, x.ID, 1, "main", nil))
	add(l.Isolation(study, x.ID, 1))
	add(l.Compare(study, []Target{{x.ID, 1}, {x.ID, 1}}))
	add(l.Seen(study))
	for _, scope := range []string{ScopeContent, ScopeStatus} {
		add(l.PreviewPeek(study, me, slot(x, "main-1"), scope))
	}
	add(l.PreviewPeek(study, me, Item{Snapshot: "none"}, ScopeContent))
	add(nil, l.ask(x))
	add(nil, l.Abandon(study, me, AbandonRequest{l.id(), x.ID, 1, "main", "no"}))
	add(nil, l.Close(study, me, CloseRequest{l.id(), x.ID, 1, "no"}))
	_, err := l.run(x, "a-none", "other")
	add(nil, err)
	for _, by := range []refs.Actor{me, bot} {
		for _, r := range []refs.Ref{{Study: study, Kind: "run", ID: "run-job"}, {Study: study, Kind: "job", ID: "job"}, l.inside(x).source(l)} {
			add(l.Visibility(study, by, r))
		}
	}
	return all
}

// answers is everything that the core says, from the lock until a moment before
// the reveal, about data with one value and a run with one estimate.
func answers(t *testing.T, value int, estimate string) string {
	l := fresh(t)
	s := l.source("data", "u1 u2 u3", value)
	d := l.domain("units", s)
	x := l.locked("p", 0, l.plain(l.snap(s, &d), l.analysis("an", "y", "fast")))
	all := []any{}
	add := func(err error) { all = append(all, fmt.Sprint(err)) }
	g := l.grant(x, "main")
	l.begin(x, g, "job")
	l.pass(time.Minute)
	_, err := l.uncover(x)
	add(err)
	if estimate == "crash" {
		l.jobs["job"].Process = Absent
		_, err = l.Reconcile(study, "job")
		must(t, err)
	} else {
		l.end("job", estimate)
	}
	all = append(all, l.everything(x)...)
	_, err = l.run(x, g, "again")
	add(err)
	l.pass(time.Hour)
	all = append(all, l.everything(x)...)
	_, err = l.run(x, g, "again")
	add(err)
	add(l.Revoke(study, me, RevokeRequest{l.id(), "p", 1, g, "enough"}))
	return text(t, append(all, l.everything(x)...))
}

func TestTwins(t *testing.T) {
	want := answers(t, 1, "2")
	for name, got := range map[string]string{"opposite": answers(t, 9, "-2"), "failed": answers(t, 1, ""), "broken off": answers(t, 9, "crash")} {
		if got != want {
			a, b := strings.Split(got, "\n"), strings.Split(want, "\n")
			i := 0
			for i < min(len(a), len(b)) && a[i] == b[i] {
				i++
			}
			t.Errorf("%s: line %d\n%s\n%s", name, i, strings.Join(a[max(0, i-8):min(len(a), i+4)], "\n"), strings.Join(b[max(0, i-8):min(len(b), i+4)], "\n"))
		}
	}
	for _, leak := range []string{"keys_sha256", "\"size\"", "u1,1", "\"result\":", "cost_actual"} {
		if strings.Contains(want, leak) {
			t.Fatal("shows", leak)
		}
	}
	// No digest of the sealed objects is anywhere in the answers.
	l := fresh(t)
	s := l.source("data", "u1 u2 u3", 1)
	if strings.Contains(want, s.SHA256) {
		t.Fatal("shows the digest of the source")
	}
}

// sealedTwins gives the answers about data that some units are known of, from the
// seal on. What refers to such data refers to their digest as well.
func sealedTwins(t *testing.T, value int) (*lab, string) {
	l := fresh(t)
	s, seen := l.source("data", "u1 u2", value), l.give("dataset", "seen", "seen")
	d := l.domain("units", s)
	l.saw(Content{Outcomes: []string{"y"}, Source: &seen, Domain: &d, Keys: []string{"u1"}, Complete: true})
	sealed, err := l.Seal(study, me, SealRequest{RequestID: "seal", Source: s, Domain: &d})
	must(t, err)
	l.accept(seen, d)
	x := l.locked("p", 0, l.plain(l.stored("snapshot", sealed.Snapshot.ID, 0), l.analysis("an", "y", "fast")))
	r, err := l.Readiness(study, "p", 1, "main", nil)
	must(t, err)
	a, err := l.Authorize(study, me, l.request(x, "main"))
	must(t, err)
	p, err := l.PreviewPeek(study, me, Item{Snapshot: sealed.Snapshot.ID}, ScopeContent)
	must(t, err)
	c, err := l.Compare(study, []Target{{"p", 1}, {"p", 1}})
	must(t, err)
	return l, text(t, []any{sealed, x, l.show("p", 1), r, a, p, c})
}

func TestTwinsFromTheSeal(t *testing.T) {
	l, one := sealedTwins(t, 1)
	if _, other := sealedTwins(t, 9); one != other {
		a, b := strings.Split(one, "\n"), strings.Split(other, "\n")
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("%s\n%s", strings.Join(a[max(0, i-8):i+1], "\n"), b[i])
			}
		}
	}
	// What covers such data has no digest and nothing instead.
	must(t, l.read(study, func(o *op) error {
		for _, kind := range []string{"run", "exposure", "unit_domain", "research_decision", "revision"} {
			x, err := o.public(refs.Ref{Study: study, Kind: kind, ID: "x", SHA256: strings.Repeat("a", 64)})
			if must(t, err); x.SHA256 != "" || x.Token != "" {
				t.Error(text(t, x))
			}
		}
		return nil
	}))
	// A reference whose token is lost is not shown by its digest instead.
	for _, r := range []refs.Ref{l.stored("snapshot", l.inside(Saved{ID: "p", Version: 1}).Data.Snapshot.ID, 0), l.stored("dataset", "data", 0), l.stored("protocol", "p", 1)} {
		id, err := tokenID(r)
		must(t, err)
		name := l.file("/_tokens/" + id)
		b, err := l.root().ReadFile(name)
		must(t, err)
		must(t, l.root().Remove(name))
		must(t, l.read(study, func(o *op) error {
			_, err := o.public(r)
			is(t, err, refs.ErrDamaged)
			return nil
		}))
		if r.Kind != "dataset" {
			_, err = l.Page(study, "p", 1)
			is(t, err, refs.ErrDamaged)
		}
		must(t, l.root().WriteFile(name, b, 0600))
	}
}

// Until everything that was fixed beforehand is met, a refusal is the same for a
// run with a result, for one without and for one that nobody can tell about.
func TestRefusalTellsNothing(t *testing.T) {
	hour := start.Add(24 * time.Hour)
	for name, rule := range map[string]Rule{"seat": {When: allJudged, Absent: wait}, "time": {When: atTime, At: &hour, Absent: wait}, "other arm": {When: manual, Absent: wait}} {
		got := map[string]string{}
		for _, how := range []string{"2", "", "unread"} {
			l := fresh(t)
			d := l.protocol("p")
			if name == "seat" {
				round := l.give("round", "blind", "blind")
				l.rounds["blind"] = &Round{Seats: []string{"first"}}
				rule.Required = []Required{{round, []string{"first"}}}
			}
			if name == "other arm" {
				z := l.analysis("alt", "z", "slow")
				d.Arms = append(d.Arms, Arm{"alt", &z, ptr(l.passed(z))})
			}
			d.Reveal = rule
			x := l.locked("p", 0, d)
			l.begin(x, l.grant(x, "main"), "job")
			if name == "other arm" {
				l.pass(5 * time.Minute)
				l.begin(x, l.grant(x, "alt"), "alt")
			}
			if how == "unread" {
				l.jobs["job"].Started = Unreadable
				_, err := l.Reconcile(study, "job")
				must(t, err)
			} else {
				l.end("job", how)
			}
			l.pass(11 * time.Minute)
			_, err := l.uncover(x)
			got[how] = text(t, []any{err, err.Error()})
			if name != "other arm" {
				continue
			}
			l.pass(time.Hour)
			l.jobs["alt"].Process = Absent
			_, err = l.Reconcile(study, "alt")
			must(t, err)
			if _, err = l.uncover(x); (how == "unread") != errors.Is(err, ErrReconciling) {
				t.Fatal(how, err)
			}
		}
		if got["2"] != got[""] || got["2"] != got["unread"] {
			t.Error(name, got)
		}
	}
	// Nor does something that cannot be read tell them apart.
	answers := map[string][]string{}
	for _, estimate := range []string{"2", ""} {
		l := fresh(t)
		x := l.locked("p", 0, l.protocol("p"))
		g := l.grant(x, "main")
		l.begin(x, g, "job")
		l.end("job", estimate)
		must(t, l.root().Remove(l.file("p-analysis/")))
		for range 2 {
			_, err := l.run(x, g, "again")
			answers[estimate] = append(answers[estimate], err.Error(), text(t, []any{l.ask(x), l.Abandon(study, me, AbandonRequest{l.id(), "p", 1, "main", "no"})}))
			l.pass(time.Hour)
		}
	}
	equal(t, answers["2"], answers[""])
}

func TestPeek(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	item := slot(x, "main-1")
	_, err := l.PreviewPeek(study, bot, item, ScopeContent)
	is(t, err, refs.ErrIdentity)
	for _, bad := range []Item{{}, {Snapshot: "x", Slot: item.Slot}} {
		_, err = l.PreviewPeek(study, me, bad, ScopeContent)
		is(t, err, refs.ErrInvalid)
	}
	_, err = l.PreviewPeek(study, me, item, "all")
	is(t, err, refs.ErrInvalid)
	_, err = l.PreviewPeek(study, me, slot(x, "main-2"), ScopeContent)
	is(t, err, refs.ErrNotFound)
	for code, want := range map[string]error{"sealed_set": ErrSealedSet, "sealed_round": ErrSealedRound} {
		l.sealed[l.inside(x).Data.Snapshot.ID] = code
		_, err = l.PreviewPeek(study, me, item, ScopeStatus)
		is(t, err, want)
		_, err = l.uncover(x)
		is(t, err, want)
	}
	clear(l.sealed)

	p, err := l.PreviewPeek(study, me, item, ScopeStatus)
	must(t, err)
	if len(p.Impacts) != 1 || p.Impacts[0].Independence != New || !slices.Equal(p.Impacts[0].Kinds, []string{byStatus}) || !slices.Equal(p.Impacts[0].Arms, []string{"main"}) {
		t.Fatal(text(t, p))
	}
	_, err = l.Peek(study, bot, PeekRequest{l.id(), item, ScopeStatus, p.SHA256})
	is(t, err, refs.ErrIdentity)
	_, err = l.Peek(study, me, PeekRequest{l.id(), item, ScopeStatus, ""})
	is(t, err, ErrChanged)
	s, err := l.peek(item, ScopeStatus)
	must(t, err)
	page := l.show("p", 1)
	if !s.Status.Result || s.Report != nil || page.Eligibility.Independence != New || page.Changed || !slices.Equal(page.Eligibility.Status, []string{"main-1"}) || page.Arms[0].State != done {
		t.Fatal(text(t, s), text(t, page))
	}

	// The answer to a repeated request is the same, and it is one look.
	p, err = l.PreviewPeek(study, me, item, ScopeContent)
	must(t, err)
	if len(p.Impacts) != 1 || !slices.Equal(p.Impacts[0].Kinds, []string{byResult, bySample}) {
		t.Fatal(text(t, p))
	}
	q := PeekRequest{l.id(), item, ScopeContent, p.SHA256}
	first, err := l.Peek(study, me, q)
	must(t, err)
	again, err := l.Peek(study, me, q)
	must(t, err)
	equal(t, again, first)
	if first.Report == nil || first.Report.Results[primary].Estimate != "2" || first.Exposure != 2 {
		t.Fatal(text(t, first))
	}
	if e := l.fit(x); e.Independence != Seen {
		t.Fatal(text(t, e))
	}
	_, err = l.uncover(x)
	is(t, err, ErrEligibility)
	l.acknowledge(x)
	r, err := l.uncover(x)
	must(t, err)
	if r.Eligibility.Independence != Seen || len(r.Outcomes[0].Criteria) != 2 || r.Outcomes[0].Criteria[0].Order != Before {
		t.Fatal(text(t, r))
	}
	_, err = l.PreviewPeek(study, me, item, ScopeContent)
	is(t, err, refs.ErrNotFound)
}

func TestPeekIsOnRecordFirst(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	recorded, whole := false, l.reports["run-job-p"]
	l.Reports = report(func() Report {
		b, _ := l.root().ReadFile("protocols/" + study.Dir() + "/_study/exposures.jsonl")
		recorded = strings.Contains(string(b), "run-job-p")
		return whole
	})
	p, err := l.peek(slot(x, "main-1"), ScopeContent)
	must(t, err)
	if !recorded || p.Report == nil {
		t.Fatal("the content came before the record")
	}
}

type report func() Report

func (r report) Report(refs.Study, string) (Report, error) { return r(), nil }

func TestRevealRule(t *testing.T) {
	l := fresh(t)
	round := l.give("round", "blind", "blind")
	l.rounds["blind"] = &Round{Seats: []string{"first", "second"}}
	made := func(id string, rule Rule) Saved {
		d := l.protocol(id)
		d.Reveal = rule
		x := l.locked(id, 0, d)
		l.begin(x, l.grant(x, "main"), "job-"+id)
		return x
	}
	needs := []Required{{round, []string{"first", "second"}}}
	hour := start.Add(24 * time.Hour)
	all, late, at := made("all", Rule{When: allJudged, Absent: wait, Required: needs}),
		made("late", Rule{When: allJudged, Absent: proceedAfter, AbsentAfter: &hour, Required: needs}), made("at", Rule{When: atTime, At: &hour, Absent: wait})
	unmet := func(x Saved, reasons ...string) {
		t.Helper()
		_, err := l.uncover(x)
		var u *Unmet
		if !errors.As(err, &u) || !errors.Is(err, ErrReveal) || !slices.Equal(u.Reasons, reasons) {
			t.Fatal(err)
		}
	}
	_, err := l.uncover(all)
	is(t, err, ErrNotYet)
	l.pass(11 * time.Minute)
	unmet(all, "judgments.blind") // that it has not ended yet is not for this answer to say
	for _, x := range []Saved{all, late, at} {
		l.end("job-"+x.ID, "0.5")
	}
	unmet(all, "judgments.blind")
	unmet(late, "judgments.blind")
	unmet(at, "at")
	l.rounds["blind"].Submitted = []string{"first", "third"}
	unmet(all, "judgments.blind")
	l.time = hour.Add(time.Minute)
	_, err = l.uncover(at)
	must(t, err)
	_, err = l.uncover(late)
	is(t, err, ErrSealedRound)
	unmet(all, "judgments.blind")
	l.rounds["blind"].Replaced = map[string]string{"second": "third"}
	_, err = l.uncover(all)
	is(t, err, ErrSealedRound)
	early, after := Moment{start, start, true}, Moment{l.time, l.time, true}
	l.rounds["blind"].Opened = &l.time
	l.rounds["blind"].Judgments = []SeatJudgment{{"first", "main", json.RawMessage(`"yes"`), early}, {"third", "", json.RawMessage(`"no"`), after}, {"third", "alt", json.RawMessage(`1`), early}}
	// The data of the protocol that was revealed are in another domain, so nobody
	// can say that they were not the same.
	_, err = l.uncover(all)
	is(t, err, ErrEligibility)
	l.acknowledge(all)
	r, err := l.uncover(all)
	must(t, err)
	o := r.Outcomes[0]
	if len(r.Absent) != 0 || len(o.Judgments) != 2 || o.Judgments[0].Order != Before || o.Judgments[1].Order != Unverified || *o.Criteria[0].Met || o.Criteria[1].Met != nil {
		t.Fatal(text(t, r))
	}
	l.rounds["blind"].Replaced = nil
	l.rounds["blind"].Submitted = []string{"first"}
	l.acknowledge(late)
	r, err = l.uncover(late)
	must(t, err)
	if len(r.Absent) != 1 || !slices.Equal(r.Absent[0].Seats, []Waiting{{Seat: "second"}}) {
		t.Fatal(text(t, r))
	}
}

func TestRevealShowsWhatWentOtherwise(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.locked("p", 0, d)
	l.wrong = &Inputs{l.analysis("wrong", "y", "fast"), *d.Data.Snapshot}
	l.begin(x, l.grant(x, "main"), "job-p")
	l.jobs["job-p"].Process, l.jobs["job-p"].Receipt = Absent, &Receipt{"run-job-p", true, 7}
	l.reports["run-job-p"] = Report{Run: "run-job-p", Analysis: l.wrong.Analysis, Snapshot: l.wrong.Snapshot,
		Results: map[string]Estimate{primary: {"2", "0.5", "1", "3", "3"}}, Deviations: []Deviation{{"exclusion", "one row"}}}
	_, err := l.Reconcile(study, "job-p")
	must(t, err)
	l.pass(time.Hour)
	l.acknowledge(x)
	_, err = l.Reveal(study, bot, RevealRequest{l.id(), "p", 1, ""})
	is(t, err, refs.ErrIdentity)
	_, err = l.Reveal(study, me, RevealRequest{l.id(), "p", 1, ""})
	is(t, err, ErrEligibility)
	q := RevealRequest{l.id(), "p", 1, l.fit(x).SHA256}
	first, err := l.Reveal(study, me, q)
	must(t, err)
	equal(t, first.Outcomes[0].Deviations, []Deviation{{"sample", "3"}, {"settings", "wrong"}, {"exclusion", "one row"}})
	if first.Outcomes[0].Criteria[0].Met != nil || first.Outcomes[0].Criteria[0].Order != Before {
		t.Fatal(text(t, first))
	}
	again, err := l.Reveal(study, me, q)
	must(t, err)
	equal(t, again, first)
	_, err = l.uncover(x)
	is(t, err, ErrPhase)
	p := l.show("p", 1)
	if p.Phase != Revealed || len(p.Refs) != 2 || p.Refs[0].SHA256 == "" || p.Eligibility.Independence != Unverified {
		t.Fatal(text(t, p))
	}
	// Whoever uses the same data next is not on new units.
	d = l.inside(x).Draft
	if e := l.show(l.put("next", 0, d).ID, 1).Eligibility; e.Independence != Seen {
		t.Fatal(text(t, e))
	}
}

func TestRevealOfAFailure(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "")
	r, err := l.uncover(x)
	must(t, err)
	if o := r.Outcomes[0]; o.State != Failed || o.Report != nil || o.Criteria[0].Met != nil || o.Reason != "receipt" {
		t.Fatal(text(t, r))
	}
	if e := l.fit(x); e.Independence != New {
		t.Fatal("a run without a result took the units", text(t, e))
	}
}

func TestDepartures(t *testing.T) {
	got := departures(design.Assigned{Groups: map[string]string{"t1": "slow", "t2": "fast"},
		Received: []design.Receipt{{Assign: "t1", Received: "slow"}, {Assign: "t2", Received: "slow"}}, Lost: []design.Loss{{Observe: "p9"}}})
	equal(t, got, []Deviation{{"received", "t2"}, {"lost", "p9"}})
}

func TestExactComparisons(t *testing.T) {
	r := map[string]Estimate{primary: {Estimate: "0.1"}}
	k := Criterion{Comparison: primary}
	for test, want := range map[Test]bool{
		{"estimate", ">=", "0.1"}: true, {"estimate", ">", "0.1"}: false, {"estimate", "<=", "1e-1"}: true, {"estimate", "<", "0.10000000000000001"}: true,
		{"estimate", "<", "0.1"}: false, {"estimate", ">", "0.09999999999999999999"}: true,
	} {
		k.Test = &test
		if got := k.met(r); got == nil || *got != want {
			t.Error(test, got)
		}
	}
	k.Comparison = "second"
	if k.met(r) != nil {
		t.Error("an answer without an estimate")
	}
	for _, bad := range []Number{"", "x", "1e999", "1e-999", "NaN", Number(strings.Repeat("1", 41))} {
		if _, ok := exact(bad); ok {
			t.Error(bad)
		}
	}
	if x, ok := exact("0.00"); !ok || x.Sign() != 0 {
		t.Error("zero")
	}
}

func (l *lab) cites(x Saved, version int, ids ...string) []Cite {
	out := []Cite{}
	for _, k := range l.show(x.ID, version).Criteria {
		if slices.Contains(ids, k.ID) {
			out = append(out, Cite{version, k.Arm, k.ID, k.Ref.SHA256})
		}
	}
	return out
}

func (l *lab) revise(x Saved, cites []Cite, more bool) PublicRevision {
	l.t.Helper()
	_, r, err := l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id()}, Protocol: x.ID, Version: x.Version, Cites: cites, NewEvidence: more, Reason: "it fell short"})
	must(l.t, err)
	return r
}

func TestRevise(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	q := RevisionRequest{Head: design.Head{RequestID: l.id(), ID: "r"}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1"), Reason: "because"}
	_, _, err := l.Revise(study, me, q)
	is(t, err, ErrPhase)
	_, err = l.uncover(x)
	must(t, err)
	_, _, err = l.Revise(study, bot, q)
	is(t, err, refs.ErrIdentity)
	for name, c := range map[string]struct {
		change func(*RevisionRequest)
		want   error
	}{
		"nothing":  {func(q *RevisionRequest) { q.Cites = nil }, refs.ErrInvalid},
		"why":      {func(q *RevisionRequest) { q.Reason = " " }, refs.ErrInvalid},
		"digest":   {func(q *RevisionRequest) { q.Cites = []Cite{{1, "main", "k1", ""}} }, ErrChanged},
		"unknown":  {func(q *RevisionRequest) { q.Cites = []Cite{{1, "main", "k3", ""}} }, refs.ErrInvalid},
		"evidence": {func(q *RevisionRequest) { q.Evidence = []refs.Ref{{Study: study, Kind: "run", ID: "none"}} }, refs.ErrNotFound},
	} {
		y := q
		y.RequestID = l.id()
		c.change(&y)
		if _, _, err := l.Revise(study, me, y); !errors.Is(err, c.want) {
			t.Fatal(name, err)
		}
	}
	ref, r, err := l.Revise(study, me, q)
	must(t, err)
	if r.Kind != CriteriaMet || !*r.Cites[0].Met || r.Cites[0].Order != Before || r.Cites[0].Ref.SHA256 != q.Cites[0].SHA256 {
		t.Fatal(text(t, r))
	}
	if x := l.revise(x, q.Cites, true); x.Kind != Both {
		t.Fatal(x.Kind)
	}

	// A judgment counts once the researcher has confirmed it.
	k2 := l.cites(x, 1, "k2")
	if x := l.revise(x, k2, false); x.Kind != Undetermined || *x.Cites[0].Met {
		t.Fatal(text(t, x))
	}
	decide := func(by refs.Actor, fn func(*DecideRequest)) (PublicRef, error) {
		q := DecideRequest{RequestID: l.id(), Protocol: "p", Version: 1, Value: true, Reason: "enough"}
		fn(&q)
		return l.Decide(study, by, q)
	}
	confirm := func(q *DecideRequest) { q.Kind, q.Criterion = "criterion_confirmed", &k2[0] }
	_, err = decide(bot, confirm)
	is(t, err, refs.ErrIdentity)
	_, err = decide(me, func(q *DecideRequest) { q.Kind, q.Criterion = "criterion_confirmed", &l.cites(x, 1, "k1")[0] })
	is(t, err, refs.ErrInvalid)
	_, err = decide(me, func(q *DecideRequest) { confirm(q); q.Reason = "" })
	is(t, err, refs.ErrInvalid)
	d, err := decide(me, confirm)
	must(t, err)
	if x := l.revise(x, k2, false); x.Kind != CriteriaMet || *x.Cites[0].Confirmation != d {
		t.Fatal(text(t, x))
	}

	// A model is judged by a decision of its own, and a revision holds only when
	// it is adopted.
	model := l.keep("model", "warm", 0, map[string]string{"id": "warm"})
	_, err = decide(me, func(q *DecideRequest) { q.Kind, q.Model = "mechanism_interpretation", &model })
	must(t, err)
	_, err = decide(me, func(q *DecideRequest) { q.Kind = "mechanism_interpretation" })
	is(t, err, refs.ErrInvalid)
	if ok, err := l.Adopted(study, Target{ref.ID, ref.Version}); err != nil || ok {
		t.Fatal(ok, err)
	}
	adopt := func(r PublicRef) func(*DecideRequest) {
		return func(q *DecideRequest) { q.Kind, q.Revision = "revision_adopted", &Target{r.ID, r.Version} }
	}
	_, err = decide(me, adopt(ref))
	must(t, err)
	if ok, err := l.Adopted(study, Target{ref.ID, ref.Version}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	q.Head = design.Head{RequestID: l.id(), ID: "r", BaseVersion: 1}
	q.Reason = "for another reason"
	next, _, err := l.Revise(study, me, q)
	must(t, err)
	if ok, err := l.Adopted(study, Target{next.ID, next.Version}); err != nil || ok {
		t.Fatal("a new version was adopted by itself", err)
	}
	_, err = decide(me, adopt(ref))
	is(t, err, refs.ErrInvalid)
}

func TestReviseWithLaterStandards(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	first := l.cites(x, 1, "k1")
	_, err := l.uncover(x)
	must(t, err)
	d := l.inside(x).Draft
	for _, s := range l.show("p", 1).Eligibility.Affected {
		if s.Kind == bySample {
			_, err = l.Design.AcceptOverlap(study, me, design.AcceptRequest{RequestID: l.id(), Source: l.inside(x).source(l), Domain: l.stored("unit_domain", "p-units", 1), Reason: "seen"})
			must(t, err)
			break
		}
	}
	d.RevisionCriteria = slices.Clone(d.RevisionCriteria)
	d.RevisionCriteria[0].Test = &Test{"estimate", "<", "5"}
	l.locked("p", 1, d)
	later := l.cites(x, 2, "k1")
	if r := l.revise(x, later, false); r.Kind != CriteriaAdded || r.Cites[0].Order != After {
		t.Fatal(text(t, r))
	}
	if r := l.revise(x, append(first, later...), false); r.Kind != Both {
		t.Fatal(text(t, r))
	}
	l.logs["activity"].fails = errors.New("no")
	if r := l.revise(x, first, false); r.Kind != OrderUnverified {
		t.Fatal(text(t, r))
	}
}

func (p Protocol) source(l *lab) (out refs.Ref) {
	must(l.t, l.read(study, func(o *op) error {
		x, err := o.snapshot(*p.Data.Snapshot)
		out = x.Source
		return err
	}))
	return out
}

func TestReviseAfterAFailure(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "")
	_, err := l.uncover(x)
	must(t, err)
	if r := l.revise(x, l.cites(x, 1, "k1"), false); r.Kind != Undetermined || r.Cites[0].Met != nil {
		t.Fatal(text(t, r))
	}
	_, err = l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "criterion_confirmed", Protocol: "p", Version: 1, Criterion: &l.cites(x, 1, "k2")[0], Value: true, Reason: "yes"})
	is(t, err, ErrPhase)
}

func TestCorrect(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	right := l.analysis("right", "y", "fast")
	q := CorrectRequest{l.id(), "p", 1, "main-1", "the wrong file", "correction", right, ptr(l.passed(right))}
	_, err := l.Correct(study, me, q)
	is(t, err, ErrPhase)
	_, err = l.uncover(x)
	must(t, err)
	_, err = l.Correct(study, bot, q)
	is(t, err, refs.ErrIdentity)
	bad := q
	bad.RequestID, bad.Analysis = l.id(), *l.inside(x).Arms[0].Analysis
	_, err = l.Correct(study, me, bad)
	refused(t, err, "same_analysis")
	bad = q
	bad.RequestID, bad.Branch = l.id(), "explore"
	_, err = l.Correct(study, me, bad)
	is(t, err, refs.ErrInvalid)
	before := l.files("protocols")
	y, err := l.Correct(study, me, q)
	must(t, err)
	again, err := l.Correct(study, me, q)
	must(t, err)
	equal(t, again, y)
	p := l.show("p", 2)
	if y.Version != 2 || p.Phase != Drafted || p.Protocol.Amends.Version != 1 || p.Protocol.Corrects.Slot != "main-1" || p.Protocol.Corrects.Reason != "the wrong file" ||
		*p.Protocol.Arms[0].Analysis != right || p.Eligibility.Independence != Seen {
		t.Fatal(text(t, p))
	}
	after := l.files("protocols")
	for name, content := range before {
		if !strings.HasPrefix(after[name], content) {
			t.Fatal("changed:", name)
		}
	}
	if p := l.show("p", 1); p.Phase != Revealed || p.Arms[0].Runs[0].Slot != "main-1" {
		t.Fatal(text(t, p))
	}

	// What the new version gives stands beside the first result.
	_, err = l.Design.AcceptOverlap(study, me, design.AcceptRequest{RequestID: l.id(), Source: l.inside(x).source(l), Domain: l.stored("unit_domain", "p-units", 1), Reason: "seen"})
	must(t, err)
	_, err = l.lockIt(y)
	must(t, err)
	l.begin(y, l.grant(y, "main"), "again")
	l.end("again", "-1")
	l.pass(time.Hour)
	first := l.files("protocols/" + study.Dir() + "/p/reveals")
	r, err := l.uncover(y)
	must(t, err)
	if r.Eligibility.Independence != Seen || *r.Outcomes[0].Criteria[0].Met {
		t.Fatal(text(t, r))
	}
	both := l.files("protocols/" + study.Dir() + "/p/reveals")
	for name, content := range first {
		if both[name] != content || len(first) != 1 || len(both) != 2 {
			t.Fatal("the first reveal changed")
		}
	}
}

func TestVisibility(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.locked("p", 0, d)
	run, chart := refs.Ref{Study: study, Kind: "run", ID: "run-job"}, refs.Ref{Study: study, Kind: "chart", ID: "chart", Version: 1}
	l.origins["chart"] = []refs.Ref{run}
	l.begin(x, l.grant(x, "main"), "job")
	l.end("job", "2")
	l.pass(time.Hour)
	mode := func(by refs.Actor, r refs.Ref) string {
		t.Helper()
		v, err := l.Visibility(study, by, r)
		must(t, err)
		if (v.Confirm != nil) != (v.Mode == Neutral) || (len(v.By) > 0) != (v.Mode != Full) {
			t.Fatal(text(t, v))
		}
		return v.Mode
	}
	source := l.inside(x).source(l)
	for _, r := range []refs.Ref{run, chart, source, *d.Data.Snapshot, {Study: study, Kind: "job", ID: "job"}} {
		if mode(me, r) != Neutral || mode(bot, r) != Sealed {
			t.Fatal(r.Kind)
		}
	}
	free := refs.Ref{Study: study, Kind: "run", ID: "old"}
	l.origins["old"] = []refs.Ref{{Study: study, Kind: "dataset", ID: "elsewhere"}}
	if mode(me, free) != Full || mode(bot, free) != Full {
		t.Fatal("closed without a reason")
	}
	_, err := l.peek(slot(x, "main-1"), ScopeContent)
	must(t, err)
	if mode(me, run) != Full || mode(me, chart) != Full || mode(bot, run) != Sealed || mode(me, source) != Neutral {
		t.Fatal("a look opened too little or too much")
	}
	l.acknowledge(x)
	_, err = l.uncover(x)
	must(t, err)
	if mode(bot, run) != Full || mode(bot, source) != Full {
		t.Fatal("still closed after the reveal")
	}
	// Another protocol that is still open keeps the same data closed.
	l.put("q", 0, d)
	if mode(bot, source) != Full {
		t.Fatal("a draft closes nothing")
	}
	_, err = l.Design.AcceptOverlap(study, me, design.AcceptRequest{RequestID: l.id(), Source: source, Domain: l.stored("unit_domain", "p-units", 1), Reason: "seen"})
	must(t, err)
	l.locked("r", 0, d)
	if mode(bot, source) != Sealed || mode(bot, run) != Full {
		t.Fatal("open while another protocol is still sealed")
	}
	l.sealed["old"] = "sealed_set"
	if mode(me, free) != Sealed {
		t.Fatal("another package keeps it closed")
	}
	l.Origins = nil
	if v, err := l.Visibility(study, me, free); err == nil || v.Mode != Sealed {
		t.Fatal(v, err)
	}
}

func TestCompare(t *testing.T) {
	l := fresh(t)
	d := l.protocol("a")
	l.locked("a", 0, d)
	b := l.analysis("other", "z", "fast")
	d.Arms, d.Data.PublishedN = []Arm{{"main", &b, ptr(l.passed(b))}}, 8
	l.locked("b", 0, d)
	_, err := l.Compare(study, []Target{{"a", 1}})
	is(t, err, refs.ErrInvalid)
	c, err := l.Compare(study, []Target{{"a", 1}, {"b", 1}})
	must(t, err)
	got := map[string]bool{}
	for _, d := range c.Dimensions {
		if len(d.Values) != 2 {
			t.Fatal(text(t, d))
		}
		got[d.Name] = d.Same
	}
	equal(t, got, map[string]bool{"hypothesis": true, "data": true, "sample": false, "definitions": true, "model": true, "test": false})
	if len(c.Sides) != 2 || c.Sides[0].Phase != Locked || len(c.Sides[0].Shown) != 0 {
		t.Fatal(text(t, c))
	}
}

// Without the packages that know, the answer is an error and never a guess.
func TestNotWired(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	whole := *l.Store
	for name, c := range map[string]struct {
		take func()
		ask  func() error
	}{
		"clock":   {func() { l.Clock = nil }, func() error { _, err := l.Page(study, "p", 1); return err }},
		"sources": {func() { l.Sources = nil }, func() error { _, err := l.Seal(study, me, SealRequest{RequestID: l.id()}); return err }},
		"work":    {func() { l.Work = nil }, func() error { _, err := l.Reconcile(study, "job-p"); return err }},
		"seals":   {func() { l.Seals = nil }, func() error { _, err := l.PreviewPeek(study, me, slot(x, "main-1"), ScopeContent); return err }},
		"reports": {func() { l.Reports = nil }, func() error { _, err := l.Reveal(study, me, RevealRequest{l.id(), "p", 1, ""}); return err }},
	} {
		c.take()
		if err := c.ask(); !errors.Is(err, design.ErrNotWired) {
			t.Error(name, err)
		}
		*l.Store = whole
	}
}
