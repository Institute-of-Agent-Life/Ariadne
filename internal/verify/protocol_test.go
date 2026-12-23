package verify

import (
	"encoding/json"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestLockNeedsEverything(t *testing.T) {
	l := fresh(t)
	good := l.protocol("p")
	other := l.analysis("other", "y", "fast")
	round := l.give("round", "blind", "blind")
	l.rounds["blind"] = &Round{Seats: []string{"first"}}
	failed := l.give("simulation_result", "failed", "failed")
	l.verdict["failed"] = design.SimSummary{Analysis: *good.Arms[0].Analysis, Verdict: "inconclusive"}
	unknown := l.give("simulation_result", "unknown", "unknown")
	rule := l.give("ruleset", "rules", "rules")
	l.drafts["rules"] = true
	loose := l.analysis("loose", "y", "fast", rule)
	arms := func(d *Draft, a, sim refs.Ref) { d.Arms = []Arm{{"main", &a, &sim}} }
	criterion := func(d *Draft, fn func(*Criterion)) {
		d.RevisionCriteria = slices.Clone(d.RevisionCriteria)
		fn(&d.RevisionCriteria[0])
	}
	for _, c := range []struct {
		reason string
		change func(*Draft)
	}{
		{"origin", func(d *Draft) { d.Origin.Reason = " " }},
		{"origin", func(d *Draft) { d.Origin.Branch = "" }},
		{"hypothesis", func(d *Draft) { d.Hypothesis = nil }},
		{"stop_rule", func(d *Draft) { d.StopRule = "" }},
		{"data.published_n", func(d *Draft) { d.Data.PublishedN = 0 }},
		{"caps", func(d *Draft) { d.Caps.Attempts = 0 }},
		{"caps", func(d *Draft) { d.Caps.Minutes = 0 }},
		{"revision_criteria", func(d *Draft) { d.RevisionCriteria = nil }},
		{"revision_criteria.k1", func(d *Draft) { criterion(d, func(k *Criterion) { k.Evidence = "" }) }},
		{"revision_criteria.k1", func(d *Draft) { criterion(d, func(k *Criterion) { k.WouldChange = "" }) }},
		{"revision_criteria.k1", func(d *Draft) { criterion(d, func(k *Criterion) { k.Test = nil }) }},
		{"revision_criteria.k1", func(d *Draft) { criterion(d, func(k *Criterion) { k.Kind = Judgment }) }},
		{"revision_criteria.k1", func(d *Draft) { criterion(d, func(k *Criterion) { k.Test = &Test{"p", ">", "1"} }) }},
		{"revision_criteria.k1", func(d *Draft) { criterion(d, func(k *Criterion) { k.Test = &Test{"n", "=", "1"} }) }},
		{"revision_criteria.k1", func(d *Draft) { criterion(d, func(k *Criterion) { k.Test = &Test{"n", ">", "1e-9999"} }) }},
		{"revision_criteria.k1", func(d *Draft) { criterion(d, func(k *Criterion) { k.Comparison = "third" }) }},
		{"revision_criteria.k1", func(d *Draft) { criterion(d, func(k *Criterion) { k.Arm = "alt" }) }},
		{"reveal", func(d *Draft) { d.Reveal.When = "" }},
		{"reveal", func(d *Draft) { d.Reveal.When = atTime }},
		{"reveal", func(d *Draft) { d.Reveal.Absent = proceedAfter }},
		{"reveal", func(d *Draft) { d.Reveal.When = allJudged }},
		{"reveal", func(d *Draft) {
			d.Reveal = Rule{When: allJudged, Absent: wait, Required: []Required{{round, []string{"nobody"}}}}
		}},
		{"reveal", func(d *Draft) {
			d.Reveal = Rule{When: allJudged, Absent: wait, Required: []Required{{round, []string{"first", "first"}}}}
		}},
		{"simulation_result.main", func(d *Draft) { d.Arms = []Arm{{"main", d.Arms[0].Analysis, nil}} }},
		{"simulation_result.main", func(d *Draft) { arms(d, *d.Arms[0].Analysis, unknown) }},
		{"simulation_not_passed.main", func(d *Draft) { arms(d, *d.Arms[0].Analysis, failed) }},
		{"simulation_of_another_analysis.main", func(d *Draft) { arms(d, other, *d.Arms[0].SimulationResult) }},
		{"rule_is_a_draft.rules", func(d *Draft) { arms(d, loose, l.passed(loose)) }},
	} {
		d := good
		c.change(&d)
		x := l.put("", 0, d)
		_, err := l.lockIt(x)
		refused(t, err, c.reason)
		if p := l.show(x.ID, 1); p.Phase != Drafted || !slices.Equal(p.Lacks, []string{c.reason}) {
			t.Fatalf("%s: %s %v", c.reason, p.Phase, p.Lacks)
		}
	}
	d := good
	d.Data.Snapshot = nil
	_, err := l.lockIt(l.put("", 0, d))
	refused(t, err, "data.snapshot")
	d = good
	d.Arms = nil
	_, err = l.lockIt(l.put("", 0, d))
	refused(t, err, "arms", "revision_criteria.k1", "revision_criteria.k2")

	l.drafts["rules"] = false
	d = good
	arms(&d, loose, l.passed(loose))
	_, err = l.lockIt(l.put("", 0, d))
	must(t, err)
	if x := l.show(l.put("p", 0, good).ID, 1); len(x.Lacks) != 0 {
		t.Fatal(x.Lacks)
	}
}

func TestLockIsTheResearchers(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.put("p", 0, d)
	q := LockRequest{l.id(), "p", 1, x.ProtocolSHA256}
	_, err := l.Lock(study, bot, q)
	is(t, err, refs.ErrIdentity)
	_, err = l.Save(study, bot, SaveRequest{design.Head{RequestID: l.id()}, d})
	is(t, err, refs.ErrIdentity)
	wrong := q
	wrong.RequestID, wrong.ProtocolSHA256 = l.id(), strings.Repeat("0", 64)
	_, err = l.Lock(study, me, wrong)
	is(t, err, ErrChanged)
	first, err := l.Lock(study, me, q)
	must(t, err)
	if first.Eligibility.Independence != New || !first.At.Equal(start) {
		t.Fatal(text(t, first))
	}
	l.pass(time.Hour)
	again, err := l.Lock(study, me, q)
	must(t, err)
	equal(t, again, first)
	_, err = l.lockIt(x)
	is(t, err, ErrPhase)
}

// files gives everything in the workspace below a folder.
func (l *lab) files(dir string) map[string]string {
	l.t.Helper()
	out := map[string]string{}
	must(l.t, fs.WalkDir(l.root().FS(), dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := l.root().ReadFile(name)
		out[name] = string(b)
		return err
	}))
	return out
}

func TestLockedVersionStays(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.locked("p", 0, d)
	before := l.files("protocols")
	seen := l.show("p", 1)
	l.pass(time.Hour)

	_, err := l.Save(study, me, SaveRequest{design.Head{RequestID: l.id(), ID: "p"}, d})
	is(t, err, ErrVersion)
	d.StopRule = "two attempts"
	y := l.put("p", 1, d)
	if p := l.show("p", 2); p.Phase != Drafted || p.Protocol.Amends == nil || p.Protocol.Amends.Version != 1 || p.Protocol.Amends.SHA256 != "" || p.Protocol.Amends.Token == "" {
		t.Fatal(text(t, p))
	}
	if p := l.show("p", 1); p.SupersededBy != 0 {
		t.Fatal("a draft replaced a locked version")
	}
	_, err = l.lockIt(x)
	is(t, err, ErrVersion)
	_, err = l.lockIt(y)
	must(t, err)
	p := l.show("p", 1)
	if p.SupersededBy != 2 || p.Phase != Locked || p.ProtocolSHA256 != seen.ProtocolSHA256 {
		t.Fatal(text(t, p))
	}
	after := l.files("protocols")
	for name, content := range before {
		if strings.HasSuffix(name, ".jsonl") || strings.Contains(name, "/events/") {
			if !strings.HasPrefix(after[name], content) {
				t.Fatal("rewritten:", name)
			}
		} else if after[name] != content {
			t.Fatal("changed:", name)
		}
	}
	// A third version that nobody locked amends the last one that was.
	d.StopRule = "three attempts"
	l.put("p", 2, d)
	d.StopRule = "four attempts"
	l.put("p", 3, d)
	if p := l.show("p", 4); p.Protocol.Amends.Version != 2 {
		t.Fatal(p.Protocol.Amends)
	}
}

func TestNamesDoNotMeet(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	for _, id := range []string{"_study", "_tokens", "a/b", "..", "P", ""} {
		_, err := l.Save(study, me, SaveRequest{design.Head{RequestID: l.id(), ID: id}, d})
		if id != "" {
			is(t, err, refs.ErrInvalid)
		} else {
			must(t, err)
		}
	}
	for _, id := range []string{"a.b", "k1.v2", "k1/2", "K"} {
		x := d
		x.RevisionCriteria = slices.Clone(d.RevisionCriteria)
		x.RevisionCriteria[0].ID = id
		_, err := l.Save(study, me, SaveRequest{design.Head{RequestID: l.id()}, x})
		is(t, err, refs.ErrInvalid)
		x = d
		x.Arms = []Arm{{id, d.Arms[0].Analysis, d.Arms[0].SimulationResult}}
		_, err = l.Save(study, me, SaveRequest{design.Head{RequestID: l.id()}, x})
		is(t, err, refs.ErrInvalid)
	}
	// Names that end in a version belong to different protocols all the same.
	for _, id := range []string{"p", "p.v1", "p.v2", "p.main.k1.v1"} {
		l.locked(id, 0, d)
		l.locked(id, 1, d)
	}
	seen := map[refs.Ref]bool{}
	ids := map[string]bool{}
	list, err := l.Store.List(study)
	must(t, err)
	for _, p := range list {
		ids[p.ID] = true
		for _, k := range p.Criteria {
			if k.Protocol != p.ID || k.Version != p.Version || k.Arm != "main" || !slices.Contains([]string{"k1", "k2"}, k.ID) || seen[k.Ref] {
				t.Fatal(text(t, k))
			}
			seen[k.Ref] = true
			if o, err := l.journal().Resolve(k.Ref); err != nil || o.Ref != k.Ref {
				t.Fatal(k.Ref, err)
			}
		}
	}
	if len(seen) != 16 || len(ids) != 5 || ids["_study"] || ids["_tokens"] {
		t.Fatal(len(seen), ids)
	}
}

func TestCriterionIsItsContent(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	l.locked("p", 0, d)
	sha := func(id string, version, i int) string { return l.show(id, version).Criteria[i].Ref.SHA256 }
	first := sha("p", 1, 0)
	l.locked("p", 1, d)
	if sha("p", 2, 0) != first {
		t.Fatal("the same standard changed")
	}
	x := d
	x.RevisionCriteria = slices.Clone(d.RevisionCriteria)
	x.RevisionCriteria[0].ID = "renamed"
	l.locked("p", 2, x)
	if sha("p", 3, 0) != first {
		t.Fatal("another name made another standard")
	}
	x.RevisionCriteria[0] = d.RevisionCriteria[0]
	x.RevisionCriteria[0].Test = &Test{"estimate", ">=", "0"}
	l.locked("p", 3, x)
	x = d
	b := l.analysis("b", "z", "fast")
	x.Arms = []Arm{{"main", &b, ptr(l.passed(b))}}
	l.locked("p", 4, x)
	// The second comparison is the same in both of these, and the first is not.
	x.RevisionCriteria = slices.Clone(d.RevisionCriteria)
	x.RevisionCriteria[0].Comparison = "second"
	for i, term := range []string{"fast", "slow"} {
		a := l.analysis("by-"+term, "y", term)
		x.Arms = []Arm{{"main", &a, ptr(l.passed(a))}}
		l.locked("p", 5+i, x)
	}
	if sha("p", 6, 0) == sha("p", 7, 0) {
		t.Fatal("another main comparison is another standard")
	}
	l.locked("q", 0, d)
	other := map[string]bool{first: true, sha("p", 4, 0): true, sha("p", 5, 0): true, sha("q", 1, 0): true}
	if len(other) != 4 {
		t.Fatal("a changed standard, another analysis or another protocol passed for the same")
	}
}

func TestLaunchIsBoundOnce(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	plan := l.keep("design", "design", 0, design.Design{})
	a, err := l.journal().Resolve(*d.Arms[0].Analysis)
	must(t, err)
	an, err := refs.Read[design.Analysis](a)
	must(t, err)
	an.Design = &plan
	bound := l.keep("analysis", "bound", 0, an)
	d.Arms, d.Design = []Arm{{"main", &bound, ptr(l.passed(bound))}}, &plan
	_, err = l.lockIt(l.put("", 0, d))
	refused(t, err, "assignment")
	d.Assignment = &Assignment{Method: BySeed, Unit: "team", Seed: [2]uint64{1, 2}}
	x := l.locked("p", 0, d)
	launch := func(id string, seed uint64) refs.Ref {
		return l.keep("launch", id, 0, design.Launch{Design: plan, Analysis: &bound, Assignment: design.Assignment{Unit: "team", Seed: [2]uint64{1, seed}}, Review: design.SignedEthics{By: me}})
	}
	good, swapped := launch("good", 2), launch("swapped", 3)
	received := l.keep("received", "got", 0, design.Received{Launch: good, ProtocolVersion: 1})
	elsewhere := l.keep("received", "elsewhere", 0, design.Received{Launch: swapped, ProtocolVersion: 1})
	bind := func(launch, received *refs.Ref) error {
		return l.Bind(study, me, BindRequest{l.id(), "p", 1, launch, received})
	}
	_, err = l.Authorize(study, me, l.request(x, "main"))
	refused(t, err, "launch", "received")
	refused(t, bind(&swapped, nil), "launch")
	refused(t, bind(nil, &received), "received")
	refused(t, bind(&good, &elsewhere), "received")
	is(t, l.Bind(study, bot, BindRequest{l.id(), "p", 1, &good, nil}), refs.ErrIdentity)
	must(t, bind(&good, nil))
	is(t, bind(&good, nil), refs.ErrInvalid)
	must(t, bind(nil, &received))
	l.grant(x, "main")
	is(t, bind(nil, &received), ErrPhase)
}

func TestStudiesAreApart(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	l.locked("p", 0, d)
	l.saw(Content{Outcomes: []string{"y"}, Unknown: true})
	real := refs.Study{ID: study.ID}
	// The other study has the same id, the same names and nothing of the first one.
	o, err := l.journal().Write(refs.Request{Study: real, ID: "source", Op: "put", By: me, Locks: every}, func(tx *refs.Tx) error {
		_, err := tx.Put("dataset", "p-data", 0, "real")
		return err
	})
	must(t, err)
	source := o.Outputs[0].Ref
	x, err := l.Seal(real, me, SealRequest{RequestID: "seal", Source: source, Columns: []string{"unit"}})
	must(t, err)
	_, err = l.Save(real, me, SaveRequest{design.Head{RequestID: "save", ID: "p"}, Draft{Schema: "ariadne.protocol/v1"}})
	must(t, err)
	_, err = l.Note(real, me, NoteRequest{RequestID: "note", What: "a talk", Note: "heard it", Content: Content{Outcomes: []string{"y"}}})
	must(t, err)
	list, err := l.Store.List(real)
	must(t, err)
	if len(list) != 1 || list[0].Phase != Drafted {
		t.Fatal(text(t, list))
	}
	seen, err := l.Seen(real)
	must(t, err)
	if len(seen) != 1 || seen[0].Source.Study != real {
		t.Fatal(text(t, seen))
	}
	if p := l.show("p", 1); p.Eligibility.Independence != Unverified || !slices.Contains(p.Eligibility.Reasons, Reason{"exposure.1", "main"}) || slices.Contains(p.Eligibility.Reasons, Reason{"exposure.2", "main"}) {
		t.Fatal(text(t, p.Eligibility))
	}
	for _, top := range []string{"protocols", "snapshots", "sealed", "sealed-index"} {
		for name := range l.files(top) {
			if rest := strings.TrimPrefix(name, top+"/"); !strings.HasPrefix(rest, study.Dir()+"/") && !strings.HasPrefix(rest, real.Dir()+"/") {
				t.Fatal("outside of both studies:", name)
			}
		}
	}
	if len(l.files("sealed-index/"+real.Dir())) != 1 || len(l.files("protocols/"+real.Dir()+"/_study")) != 2 {
		t.Fatal(x)
	}
}

func TestDraftMayNotLie(t *testing.T) {
	l := fresh(t)
	good := l.protocol("p")
	for name, change := range map[string]func(*Draft){
		"schema":       func(d *Draft) { d.Schema = "x" },
		"kind":         func(d *Draft) { d.Hypothesis = d.Data.Snapshot },
		"three arms":   func(d *Draft) { a := d.Arms[0]; d.Arms = []Arm{a, {"b", a.Analysis, nil}, {"c", a.Analysis, nil}} },
		"twice":        func(d *Draft) { d.Arms = append(slices.Clone(d.Arms), d.Arms[0]) },
		"twice a rule": func(d *Draft) { d.RevisionCriteria = append(slices.Clone(d.RevisionCriteria), d.RevisionCriteria[0]) },
		"caps":         func(d *Draft) { d.Caps.CostMicros = -1 },
		"minutes":      func(d *Draft) { d.Caps.Minutes = 1 << 40 },
	} {
		d := good
		change(&d)
		if _, err := l.Save(study, me, SaveRequest{design.Head{RequestID: l.id()}, d}); err == nil {
			t.Fatal(name)
		}
	}
	d := good
	d.Hypothesis = ptr(*good.Hypothesis)
	d.Hypothesis.SHA256 = strings.Repeat("0", 64)
	_, err := l.Save(study, me, SaveRequest{design.Head{RequestID: l.id()}, d})
	is(t, err, refs.ErrNotFound)
	// The request itself has no room for what the core adds.
	var q SaveRequest
	for _, field := range []string{"pilot_overlap", "amends", "corrects"} {
		b, err := json.Marshal(map[string]any{"request_id": "r", field: nil})
		must(t, err)
		is(t, refs.Parse(b, &q), refs.ErrInvalid)
	}
}
