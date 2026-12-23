package simulate

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// counted counts the replicates that really run, and may end the run at one.
func counted(n *int, at int, stop func()) func(*setup, stream, int) (Rep, error) {
	next := team(0)
	return func(x *setup, s stream, rep int) (Rep, error) {
		*n++
		if *n == at {
			stop()
		}
		return next(x, s, rep)
	}
}

func (l *lab) logs() map[string]string {
	out := map[string]string{}
	must(l.t, filepath.WalkDir(filepath.Join(l.root().Name(), "simulations"), func(p string, e os.DirEntry, err error) error {
		if err == nil && filepath.Base(filepath.Dir(filepath.Dir(p))) == "reps" {
			var b []byte
			b, err = os.ReadFile(p)
			out[p] = string(b)
		}
		return err
	}))
	return out
}

// However often a simulation is cut short, it ends with the bytes of one that ran
// through, and no replicate runs twice.
func TestResume(t *testing.T) {
	t.Parallel()
	l, whole := fresh(t), 0
	l.arithmetic(counted(&whole, 0, nil))
	ref := l.save(plan(t, "simulation.json", l.analyse(nil)), 0)
	done, _ := l.finish(ref)
	want := contents(t, l.Store, done)
	if whole != 4*400+600 {
		t.Fatal(whole)
	}

	again := fresh(t)
	ref = again.save(plan(t, "simulation.json", again.analyse(nil)), 0)
	job, total := again.dispatch(ref), 0
	for _, at := range []int{1, 7, 199, 200, 650} {
		ctx, cancel := context.WithCancel(context.Background())
		n := 0
		again.arithmetic(counted(&n, at, cancel))
		_, err := again.Run(ctx, job, ref)
		is(t, err, context.Canceled)
		if _, err = again.Get(done); !errors.Is(err, design.ErrNoSimulation) {
			t.Fatal(err)
		}
		total += n - 1 // the one that was cut off does not count
		// The order of the lines does not matter, nor does half a line at the end.
		for name, text := range again.logs() {
			if text == "" { // the first replicate was cut off
				continue
			}
			rows := strings.SplitAfter(strings.TrimSuffix(text, "\n"), "\n")
			rows[len(rows)-1] += "\n"
			rand.New(rand.NewPCG(1, 2)).Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
			must(t, os.WriteFile(name, []byte(strings.Join(rows, "")+rows[0][:len(rows[0])/2]), 0o600))
		}
	}
	n := 0
	again.arithmetic(counted(&n, 0, nil))
	o, err := again.Run(context.Background(), job, ref)
	must(t, err)
	if total+n != whole {
		t.Fatal(total, n)
	}
	if o.Ref != done || string(o.Content) != want {
		t.Fatalf("got  %s\nwant %s", o.Content, want)
	}
	// A repeated call finds the result.
	n = 0
	o, err = again.Run(context.Background(), job, ref)
	must(t, err)
	if n != 0 || o.Ref != done {
		t.Fatal(n, o.Ref)
	}
}

// spent enters time that an attempt used which gave nothing.
func (l *lab) spent(plan refs.Ref, ms int64) {
	l.t.Helper()
	l.enters(plan, use{Event: "start", Job: "job-0", Stream: "zero", Rep: most}, use{Event: "end", Stream: "zero", Rep: most, MS: ms})
}

// enters adds lines to the account of a plan.
func (l *lab) enters(plan refs.Ref, list ...use) {
	l.t.Helper()
	x, err := l.load(plan)
	must(l.t, err)
	w := &work{setup: x, store: l.Store}
	w.account, w.end, err = l.account(plan.Study, plan.ID)
	must(l.t, err)
	w.ledger, err = l.open(usageFile(plan.Study, plan.ID), w.end, maxUse, maxUsage)
	must(l.t, err)
	defer w.ledger.Close()
	for _, u := range list {
		must(l.t, w.note(u))
	}
}

// Replicates serve another version only when nothing changed but how many there
// are to be.
func TestReplicatesBelongToTheirPlan(t *testing.T) {
	t.Parallel()
	l, n := fresh(t), 0
	l.arithmetic(counted(&n, 0, nil))
	first := plan(t, "simulation.json", l.analyse(nil))
	first.Caps.Reps = 400
	ref, r := l.finish(l.save(first, 0))
	if r.Verdict != Inconclusive || r.Scenarios[3].Stop != stopReps || r.Scenarios[3].Verdict != Inconclusive || r.Scenarios[0].Verdict != Pass || n != 2000 {
		t.Fatal(r, n)
	}
	page, err := l.Page(ref)
	must(t, err)
	if got := codes(page.Notes); !slices.Equal(got, []string{"cap bad", "cells_missing", "convergence_not_reported", "layered", "lost bad"}) {
		t.Fatal(got)
	}
	n = 0
	more := first
	more.Caps = Caps{Reps: 5000, CostMicros: 1, Minutes: 31}
	_, r = l.finish(l.save(more, 1))
	if n != 200 || r.Verdict != Pass || len(r.Earlier) != 1 || r.Earlier[0].Plan.Version != 1 || r.Earlier[0].Stops["bad"] != stopReps || r.Earlier[0].Reps["bad"] != 400 {
		t.Fatal(n, r)
	}
	// The older result still stands on the replicates that it used.
	_, err = l.Result(ref)
	must(t, err)
	n = 0
	closer := more
	closer.Precision.MCSEPower = "0.01"
	_, r = l.finish(l.save(closer, 2))
	if n != 200 || len(r.Earlier) != 2 || r.Scenarios[0].Reps != 600 || r.Verdict != Pass {
		t.Fatal(n, r)
	}
	version := 3
	for name, change := range map[string]func(*Plan){
		"seed":     func(p *Plan) { p.Seed = ptr(uint64(43)) },
		"scenario": func(p *Plan) { p.Scenarios[4].Params.Ratio = []int{1, 3} },
		"name":     func(p *Plan) { p.Scenarios[4].ID = "uneven" },
		"people":   func(p *Plan) { p.Generator.Params.Members = 8 },
		"level":    func(p *Plan) { p.Alpha = "0.06" },
		"valid":    func(p *Plan) { p.Precision.MinValid = 401 },
		"analysis": func(p *Plan) {
			p.Analysis = l.analyse(func(a *design.Analysis) { a.Manifest = edit(t, a.Manifest, 61, "steps", 0, "timeout_seconds") })
		},
	} {
		n = 0
		p := first
		p.Scenarios = slices.Clone(first.Scenarios)
		change(&p)
		_, r := l.finish(l.save(p, version))
		version++
		if n < 2000 || len(r.Earlier) != 0 {
			t.Fatal(name, n, r.Earlier)
		}
	}
	// A line of another plan or stream, or one that was changed, is damage and no
	// replicate. Those with a new seal are found by what they hold.
	x, err := l.load(first2(l, ref))
	must(t, err)
	reps, _, err := l.reps(x, x.at("zero"))
	must(t, err)
	later, err := l.version(study, x.ref.ID, 2)
	must(t, err)
	other, err := l.Save(study, me, PlanRequest{l.head("other", 0), first})
	must(t, err)
	written := func(rows ...Rep) error {
		text := ""
		for _, r := range rows {
			b, err := json.Marshal(r)
			must(t, err)
			text += string(b) + "\n"
		}
		must(t, l.root().WriteFile(x.log("zero"), []byte(text), 0o600))
		_, _, err = l.reps(x, x.at("zero"))
		return err
	}
	must(t, written(reps[2], reps[1]))
	is(t, written(reps[2], reps[1], reps[2]), refs.ErrDamaged)
	digest := func(x *setup, source refs.Ref) string {
		d, err := l.digest(x, source, x.at("zero"), 1)
		must(t, err)
		return d
	}
	term := func(change func(*Term)) func(*Rep) {
		return func(r *Rep) { r.Terms = slices.Clone(r.Terms); change(&r.Terms[0]) }
	}
	for name, change := range map[string]func(*Rep){
		"stream":   func(r *Rep) { r.Stream = "known" },
		"rep":      func(r *Rep) { r.Rep = 3 },
		"none":     func(r *Rep) { r.Rep = 0 },
		"far":      func(r *Rep) { r.Rep = most + 1 },
		"manifest": func(r *Rep) { r.Manifest = "" },
		"swapped":  func(r *Rep) { r.Manifest = reps[2].Manifest },
		"sha":      func(r *Rep) { r.Source.SHA256 = later.Ref.SHA256; r.Manifest = digest(x, r.Source) },
		"plan":     func(r *Rep) { r.Source = other.Ref; r.Manifest = digest(x, r.Source) },
		"empty":    func(r *Rep) { r.Terms = nil },
		"class":    func(r *Rep) { r.Outcome = Failed },
		"named":    func(r *Rep) { r.Class = "x" },
		"unnamed":  func(r *Rep) { r.Outcome, r.Terms = Failed, nil },
		"outcome":  func(r *Rep) { r.Outcome, r.Class, r.Terms = "lost", "x", nil },
		"flag":     func(r *Rep) { r.Flags = []string{"few answers"} },
		"twice":    func(r *Rep) { r.Terms = append(slices.Clone(r.Terms), r.Terms[0]) },
		"term":     term(func(m *Term) { m.Term = "other" }),
		"se":       term(func(m *Term) { m.SE = 0 }),
		"df":       term(func(m *Term) { m.DF = ptr(0.0) }),
		"few df":   term(func(m *Term) { m.DF = ptr(0.09) }),
		"ci":       term(func(m *Term) { m.CI[1] = m.Estimate - 1 }),
	} {
		bad := reps[1]
		change(&bad)
		bad.Seal = bad.sealed()
		if err := written(reps[2], bad); !errors.Is(err, refs.ErrDamaged) && !errors.Is(err, refs.ErrDigest) {
			t.Error(name, err)
		}
	}
	// A version with other people, or whatever, has none of its replicates here.
	last, err := l.version(study, x.ref.ID, version)
	must(t, err)
	y, err := l.load(last.Ref)
	must(t, err)
	moved := reps[1]
	moved.Manifest = digest(y, moved.Source)
	moved.Seal = moved.sealed()
	b, err := json.Marshal(moved)
	must(t, err)
	must(t, l.root().WriteFile(y.log("zero"), append(b, '\n'), 0o600))
	_, _, err = l.reps(y, y.at("zero"))
	is(t, err, refs.ErrDamaged)
	for name, change := range map[string]func(*Rep){
		"freedom":  term(func(m *Term) { m.DF = ptr(1e6) }),
		"estimate": term(func(m *Term) { m.Estimate = (m.CI[0] + m.Estimate) / 2 }),
	} {
		bad := reps[1]
		change(&bad)
		if err := written(reps[2], bad); !errors.Is(err, refs.ErrDamaged) {
			t.Error(name, err)
		}
		bad.Seal = bad.sealed()
		must(t, written(reps[2], bad)) // only the seal tells
	}
}

// first2 is the plan that a result belongs to.
func first2(l *lab, result refs.Ref) refs.Ref {
	o, err := l.Resolve(result)
	must(l.t, err)
	r, err := refs.Read[Result](o)
	must(l.t, err)
	return r.Plan
}

// The caps on cost and time end the plan. What was found so far is listed, and
// only a new version goes on.
func TestCaps(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*lab, *Plan)
		stop   string
		runs   int
	}{
		"cost": {func(l *lab, p *Plan) { l.office.price = 10; p.Caps.CostMicros = 4509 }, stopCost, 450},
		// Everything that has to pass did, but the plan is not finished.
		"late": {func(l *lab, p *Plan) { l.office.price = 10; p.Caps.CostMicros = 18509 }, "", 1850},
		"none": {func(l *lab, p *Plan) { l.office.price = 10; p.Caps.CostMicros = 9 }, stopCost, 0},
	} {
		l, n := fresh(t), 0
		l.arithmetic(counted(&n, 0, nil))
		p := plan(t, "simulation.json", l.analyse(nil))
		c.change(l, &p)
		ref, r := l.finish(l.save(p, 0))
		if n != c.runs || r.CostMicros != int64(10*n) || r.Verdict != Inconclusive || c.stop != "" && r.Scenarios[1].Stop != c.stop || r.Scenarios[4].Verdict != ReportOnly || r.Scenarios[4].Stop != stopCost {
			t.Fatalf("%s: %d %+v", name, n, r)
		}
		page, err := l.Page(ref)
		must(t, err)
		if !slices.Contains(codes(page.Notes), "cost unequal") {
			t.Fatal(codes(page.Notes))
		}
		is(t, func() error { _, err := l.Dispatch(me, "again", r.Plan); return err }(), ErrFinished)
		n = 0
		p.Caps.CostMicros = 1_000_000
		if _, r = l.finish(l.save(p, 1)); n != 2200-c.runs || r.Verdict != Pass || r.CostMicros != 22000 || c.runs == 0 != (len(r.Earlier) == 0) || c.runs > 0 && r.Earlier[0].CostMicros != int64(10*c.runs) {
			t.Fatal(name, n, r)
		}
	}

	// Time that earlier processes used counts as well.
	l, n := fresh(t), 0
	l.arithmetic(counted(&n, 0, nil))
	p := plan(t, "simulation.json", l.analyse(nil))
	p.Caps.Minutes = 1
	ref := l.save(p, 0)
	l.spent(ref, 60_000)
	_, got := l.finish(ref)
	if n != 0 || got.Scenarios[0].Stop != stopMinutes || got.Scenarios[0].Reps != 0 || got.Verdict != Inconclusive {
		t.Fatal(n, got)
	}
}

// The time cap also ends a replicate that is under way. It is not counted.
func TestTimeCapDuringAReplicate(t *testing.T) {
	note := filepath.Join(t.TempDir(), "child")
	t.Setenv("SLEEPERS", note)
	l := fresh(t)
	p := plan(t, "simulation.json", l.analyse(l.uses(sleeper)))
	p.Caps.Minutes = 1
	ref := l.save(p, 0)
	l.spent(ref, 57_000)
	_, r := l.finish(ref)
	if r.Scenarios[0].Stop != stopMinutes || r.Scenarios[0].Reps != 0 || r.Scenarios[0].Lost.TimedOut != 0 || alive(t, note) {
		t.Fatal(r)
	}
	empty(t, l)
}

func TestDispatch(t *testing.T) {
	t.Parallel()
	l, n := fresh(t), 0
	l.arithmetic(counted(&n, 0, nil))
	p := plan(t, "simulation.json", l.analyse(nil))
	ref := l.save(p, 0)
	_, err := l.Dispatch(bot, "a", ref)
	is(t, err, refs.ErrIdentity)
	_, err = l.Save(study, bot, PlanRequest{l.head("other", 0), p})
	is(t, err, refs.ErrIdentity)
	job, err := l.Dispatch(me, "a", ref)
	must(t, err)
	same, err := l.Dispatch(me, "a", ref)
	must(t, err)
	if same != job || len(l.office.jobs) != 1 {
		t.Fatal(same, job)
	}
	if got := l.office.jobs[job]; got.Kind != "simulate" || got.Plan != ref || got.CostMicros != p.Caps.CostMicros || got.Minutes != p.Caps.Minutes || got.Binding == "" {
		t.Fatal(got)
	}
	// A job without a grant runs nothing, and neither does one of another plan.
	_, err = l.Run(context.Background(), "job-9", ref)
	is(t, err, errNoGrant)
	next := p
	next.Caps.Minutes = 5
	second := l.save(next, 1)
	_, err = l.Run(context.Background(), job, second)
	is(t, err, errNoGrant)
	if n != 0 {
		t.Fatal(n)
	}
	var stale *refs.Stale
	if _, err = l.Dispatch(me, "b", ref); !errors.As(err, &stale) || stale.Latest.Ref != second {
		t.Fatal(err)
	}
	if _, err = l.Run(context.Background(), job, ref); !errors.As(err, &stale) {
		t.Fatal(err)
	}
	job = l.dispatch(second)
	// A grant that is taken back ends the work at the next batch.
	revoked := errors.New("revoked")
	l.arithmetic(counted(&n, 150, func() { l.office.revoked = revoked }))
	_, err = l.Run(context.Background(), job, second)
	is(t, err, revoked)
	if n != 200 {
		t.Fatal(n)
	}
	l.office.revoked, l.office.price = nil, -1
	_, err = l.Run(context.Background(), job, second)
	field(t, err, "price_micros")
	l.office.price = 0

	// A script that is no longer the one of the analysis does not run.
	l.run = nil
	l.script("analyze.py", "raise SystemExit(0)\n")
	_, err = l.Run(context.Background(), job, second)
	is(t, err, refs.ErrDigest)
	must(t, os.Truncate(filepath.Join(l.folder, "analyze.py"), maxScript+1))
	_, err = l.Run(context.Background(), job, second)
	field(t, err, "analysis.files.analyze.py")
	l.Files = nil
	_, err = l.Run(context.Background(), job, second)
	is(t, err, design.ErrNotWired)
	l.Jobs = nil
	_, err = l.Run(context.Background(), job, second)
	is(t, err, design.ErrNotWired)
	_, err = l.Dispatch(me, "c", second)
	is(t, err, design.ErrNotWired)
}

// A result has to follow from the replicates that are stored.
func TestForgedResults(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.arithmetic(team(2))
	ref := l.save(plan(t, "simulation.json", l.analyse(nil)), 0)
	_, err := l.Get(resultRef(ref, strings.Repeat("0", 64)))
	is(t, err, design.ErrNoSimulation)
	done, r := l.finish(ref)
	if r.Verdict != Fail {
		t.Fatal(r)
	}
	name := resultFile(study, ref.ID, 1)
	for _, change := range []func(*Result){
		func(r *Result) { r.Verdict = Pass },
		func(r *Result) { r.Simulated = false },
		func(r *Result) { r.Scenarios = r.Scenarios[:4] },
		func(r *Result) { r.Scenarios[1].Verdict = ReportOnly },
		func(r *Result) { r.Scenarios[0].Reps = 200 },
		func(r *Result) { r.Plan.Version = 2 },
	} {
		forged := r
		forged.Scenarios = slices.Clone(r.Scenarios)
		change(&forged)
		must(t, l.root().Remove(name))
		must(t, l.publish(name, forged))
		b, err := l.read(name, 1<<20)
		must(t, err)
		if _, err = l.Get(resultRef(ref, fs.Hash(b))); !errors.Is(err, refs.ErrDamaged) {
			t.Fatal(err)
		}
		_, err = l.Get(done)
		is(t, err, refs.ErrDigest)
	}
	must(t, l.root().Remove(name))
	must(t, l.publish(name, r))
	_, err = l.Get(done)
	must(t, err)
	_, err = l.Get(ref)
	is(t, err, refs.ErrKind)
	for _, id := range []string{"simulation", "simulation.v0", "simulation.v01", "../simulation.v1", "Simulation.v1", "simulation.v2"} {
		x := done
		x.ID = id
		_, err = l.Get(x)
		is(t, err, design.ErrNoSimulation)
	}
	// Other packages find both kinds through the journal.
	for _, x := range []refs.Ref{ref, done} {
		must(t, l.Design.Read(study, func(r *design.Reader) error { _, err := r.Resolve(x); return err }))
	}
	x, err := l.load(ref)
	must(t, err)
	must(t, l.root().Remove(x.log("loss")))
	_, err = l.Get(done)
	is(t, err, refs.ErrDamaged)
}

func TestSave(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := plan(t, "simulation.json", l.analyse(nil))
	q := PlanRequest{design.Head{RequestID: "same"}, p}
	o, err := l.Save(study, me, q)
	must(t, err)
	again, err := l.Save(study, me, q)
	must(t, err)
	if again.Ref != o.Ref || o.Ref.Version != 1 {
		t.Fatal(again.Ref)
	}
	q.Plan.Alpha = "0.04"
	var stale *refs.Stale
	if _, err = l.Save(study, me, q); !errors.As(err, &stale) || stale.Latest.Ref != o.Ref {
		t.Fatal(err)
	}
	q.ID, q.BaseVersion = o.Ref.ID, 2
	_, err = l.Save(study, me, q)
	is(t, err, refs.ErrNotFound)
	q.BaseVersion = 1
	// What a crash left behind does not stand in the way.
	must(t, l.root().WriteFile(filepath.Join(home(study, o.Ref.ID), ".tmp-v2.json"), []byte("{"), 0o600))
	next, err := l.Save(study, me, q)
	must(t, err)
	if next.Ref.Version != 2 {
		t.Fatal(next.Ref)
	}
	for _, h := range []design.Head{{RequestID: ""}, {RequestID: "x", ID: "../x"}, {RequestID: "x", ID: "X"}, {RequestID: "x", BaseVersion: 1}, {RequestID: "x", ID: "x", BaseVersion: -1}} {
		_, err = l.Save(study, me, PlanRequest{h, p})
		is(t, err, refs.ErrInvalid)
	}
}

// ungrouped is a job layer that does not say which processes it started.
type ungrouped struct{ *office }

func (ungrouped) Open(string) (*baseline.Control, func() error, error) {
	return &baseline.Control{}, func() error { return nil }, nil
}

func TestNoGroup(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.Jobs = ungrouped{l.office}
	ref := l.save(plan(t, "simulation.json", l.analyse(nil)), 0)
	_, err := l.Run(context.Background(), l.dispatch(ref), ref)
	is(t, err, ErrRunning)
	empty(t, l)
	if a, _ := l.used(ref); a.open == nil {
		t.Fatal("nothing would be cleared")
	}
}

func TestTooLargeToRead(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.arithmetic(team(0))
	ref := l.save(plan(t, "simulation.json", l.analyse(nil)), 0)
	must(t, os.Truncate(filepath.Join(l.root().Name(), planFile(study, ref.ID, 1)), 16<<20+1))
	_, err := l.Resolve(ref)
	is(t, err, refs.ErrDamaged)
}

// An analysis may bring the declaration as a file of its own. The two have to
// say the same.
func TestDeclarationFile(t *testing.T) {
	t.Parallel()
	l, version := fresh(t), 0
	for same, text := range map[bool]string{true: string(analysis(t).Decl), false: string(edit(t, analysis(t).Decl, "0.9", "base", "level"))} {
		sha := l.script("model.json", text)
		ref := l.analyse(func(a *design.Analysis) {
			var m struct{ Files []any }
			must(t, json.Unmarshal(a.Manifest, &m))
			a.Manifest = edit(t, a.Manifest, append(m.Files, map[string]string{"path": "model.json", "role": "support", "sha256": sha}), "files")
		})
		x, err := l.load(l.save(plan(t, "simulation.json", ref), version))
		must(t, err)
		version++
		_, err = l.Dispatch(me, l.head("", 0).RequestID, x.ref)
		if same {
			must(t, err)
			continue
		}
		field(t, err, "analysis.decl")
	}
}

// The same holds with the real command. A cost cap keeps the plan short.
func TestRealRunResumes(t *testing.T) {
	t.Parallel()
	const reps = 6
	results, logs := []string{}, [][]Rep{}
	for _, cut := range []bool{false, true} {
		l := fresh(t)
		l.office.price = 10
		p := plan(t, "simulation.json", l.analyse(nil))
		p.Caps.CostMicros = 10 * reps
		ref := l.save(p, 0)
		job := l.dispatch(ref)
		if cut {
			ctx, cancel := context.WithCancel(context.Background())
			l.office.at = func(opened int) {
				if opened == 3 {
					cancel()
				}
			}
			_, err := l.Run(ctx, job, ref)
			is(t, err, context.Canceled)
		}
		o, err := l.Run(context.Background(), job, ref)
		must(t, err)
		x, err := l.load(ref)
		must(t, err)
		got, _, err := l.reps(x, x.at("zero"))
		must(t, err)
		list := []Rep{}
		for i := range reps {
			list = append(list, got[i+1])
		}
		r, err := l.Result(o.Ref)
		must(t, err)
		if len(got) != reps || r.Scenarios[0].Stop != stopCost || r.Scenarios[0].Valid != reps || r.CostMicros != 10*reps {
			t.Fatal(r)
		}
		results, logs = append(results, string(o.Content)), append(logs, list)
		empty(t, l)
	}
	if results[0] != results[1] || !reflect.DeepEqual(logs[0], logs[1]) {
		t.Fatal(results, logs)
	}
}
