package simulate

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func (l *lab) used(plan refs.Ref) (*account, *total) {
	l.t.Helper()
	x, err := l.load(plan)
	must(l.t, err)
	a, _, err := l.account(plan.Study, plan.ID)
	must(l.t, err)
	return a, a.of(x.binding)
}

// A softer target must not drop the replicates that spoke against the analysis.
func TestEveryReplicateCounts(t *testing.T) {
	t.Parallel()
	l, n := fresh(t), 0
	l.office.price = 1
	run := but("zero", func(rep int, r *Rep) {
		if rep > 400 {
			r.Terms[0].Estimate = 0
		}
	})
	l.arithmetic(func(x *setup, s stream, rep int) (Rep, error) { n++; return run(x, s, rep) })
	p := plan(t, "simulation.json", l.analyse(nil))
	p.Precision.MCSEPower, p.Caps.CostMicros = "0.006", 1_000_000
	_, a := l.finish(l.save(p, 0))
	if n != 2600 || a.CostMicros != 2600 || a.Scenarios[0].Reps != 800 || a.Scenarios[0].Verdict != Fail {
		t.Fatal(n, a)
	}
	// Nothing is worked out from a part of the replicates.
	x, err := l.load(a.Plan)
	must(t, err)
	logs := map[string]map[int]Rep{}
	for _, st := range x.streams {
		logs[st.key], _, err = l.reps(x, st)
		must(t, err)
	}
	_, used := l.used(a.Plan)
	_, err = x.conclude(logs, used, "")
	must(t, err)
	delete(logs["zero"], 5)
	_, err = x.conclude(logs, used, stopCost)
	is(t, err, refs.ErrDamaged)

	// The same softer target from the start would have ended before.
	softer := p
	softer.Precision.MCSEPower, softer.Seed = "0.02", ptr(uint64(42))
	other, err := l.Save(study, me, PlanRequest{l.head("other", 0), softer})
	must(t, err)
	if _, r := l.finish(other.Ref); r.Scenarios[0].Reps != 400 || r.Scenarios[0].Verdict != Pass {
		t.Fatal(r)
	}
	n = 0
	second := l.save(softer, 1)
	// Taking the later ones away does not help, since the account knows them.
	whole, err := l.root().ReadFile(x.log("zero"))
	must(t, err)
	must(t, l.root().WriteFile(x.log("zero"), []byte(strings.Join(strings.SplitAfter(string(whole), "\n")[:600], "")), 0o600))
	_, err = l.Run(context.Background(), l.dispatch(second), second)
	is(t, err, refs.ErrDamaged)
	must(t, l.root().WriteFile(x.log("zero"), whole, 0o600))
	_, b := l.finish(second)
	if n != 0 || b.CostMicros != 2600 || b.Scenarios[0].Reps != 800 || b.Scenarios[0].Verdict != Fail || b.Earlier[0].Reps["zero"] != 800 {
		t.Fatal(n, b)
	}

	// Caps below what was used are refused, and those just at it are not.
	for name, c := range map[string][2]Caps{
		"caps.reps":        {{799, 2600, 1}, {800, 2600, 1}},
		"caps.cost_micros": {{800, 2599, 1}, {800, 2600, 1}},
	} {
		q := softer
		q.Caps = c[0]
		_, err := l.Save(study, me, PlanRequest{l.head("simulation", 2), q})
		field(t, err, name)
		q.Caps = c[1]
		_, used := l.used(b.Plan)
		must(t, (&setup{plan: q}).room(used))
	}
	ref := l.save(softer, 2)
	l.spent(ref, 90_000)
	q := softer
	q.Caps.Minutes = 1
	_, err = l.Save(study, me, PlanRequest{l.head("simulation", 3), q})
	field(t, err, "caps.minutes")
	q.Caps.Minutes = 2
	l.save(q, 3)
}

// The version before may go on while a lower cap is saved.
func TestLowCapsAreRefusedLater(t *testing.T) {
	t.Parallel()
	l, n := fresh(t), 0
	p := plan(t, "simulation.json", l.analyse(nil))
	first := l.save(p, 0)
	job := l.dispatch(first)
	var second refs.Ref
	var next string
	l.arithmetic(counted(&n, 150, func() {
		p.Caps.Reps = 200
		second = l.save(p, 1)
		next = l.dispatch(second)
	}))
	_, err := l.Run(context.Background(), job, first)
	must(t, err)
	_, err = l.Run(context.Background(), next, second)
	field(t, err, "caps.reps")
	_, err = l.Dispatch(me, "again", second)
	field(t, err, "caps.reps")
	if _, err = l.finished(second); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// What an interrupted version ran is listed as the work of that version.
func TestInterruptedVersion(t *testing.T) {
	t.Parallel()
	l, n := fresh(t), 0
	l.office.price = 3
	ctx, cancel := context.WithCancel(context.Background())
	l.arithmetic(counted(&n, 151, cancel))
	p := plan(t, "simulation.json", l.analyse(nil))
	p.Caps.CostMicros = 1_000_000
	ref := l.save(p, 0)
	_, err := l.Run(ctx, l.dispatch(ref), ref)
	is(t, err, context.Canceled)
	p.Caps.Reps--
	n = 0
	l.arithmetic(counted(&n, 0, nil))
	done, r := l.finish(l.save(p, 1))
	if n != 2050 || r.CostMicros != 6600 || len(r.Earlier) != 1 {
		t.Fatal(n, r)
	}
	if e := r.Earlier[0]; e.Plan != ref || len(e.Reps) != 1 || e.Reps["zero"] != 150 || e.CostMicros != 450 || len(e.Stops) != 0 {
		t.Fatal(e)
	}
	// Without the account nobody knows what the replicates have cost.
	name := usageFile(study, ref.ID)
	b, err := l.root().ReadFile(name)
	must(t, err)
	must(t, l.root().Remove(name))
	_, err = l.Result(done)
	is(t, err, refs.ErrDamaged)
	p.Caps.Reps++
	third := l.save(p, 2)
	x, err := l.load(third)
	must(t, err)
	last, err := l.root().ReadFile(x.log("unequal"))
	must(t, err)
	must(t, l.root().Remove(x.log("unequal")))
	n = 0
	_, err = l.Run(context.Background(), l.dispatch(third), third)
	is(t, err, refs.ErrDamaged)
	if n != 0 {
		t.Fatal("ran before it looked", n)
	}
	must(t, l.root().WriteFile(x.log("unequal"), last, 0o600))
	// The replicates and the account have to speak of the same ones.
	log, err := l.root().ReadFile(x.log("loss"))
	must(t, err)
	must(t, l.root().WriteFile(name, b, 0o600))
	must(t, l.root().Remove(x.log("loss")))
	_, err = l.Run(context.Background(), l.dispatch(third), third)
	is(t, err, refs.ErrDamaged)
	must(t, l.root().WriteFile(x.log("loss"), log, 0o600))
	if _, r = l.finish(third); len(r.Earlier) != 2 || r.Earlier[0].Reps["zero"] != 150 || r.Earlier[1].Reps["zero"] != 250 || r.Earlier[1].Stops["zero"] != stopPrecision {
		t.Fatal(r.Earlier)
	}
}

var errDied = errors.New("died")

// A process may die after each write, and before it is safe. Another job goes on
// with the same bytes in the end, counts each replicate once and all of the time.
func TestAccountAfterACrash(t *testing.T) {
	t.Parallel()
	const reps, price, pause = 3, 10, 20 * time.Millisecond
	const start, row, end = 1, 2, 0
	want := ""
	for at := 0; at <= 3*reps; at++ {
		for _, half := range []bool{false, true} {
			if half && at%3 != row {
				continue
			}
			l, n, writes := fresh(t), 0, 0
			l.office.price = price
			next := team(0)
			l.arithmetic(func(x *setup, s stream, rep int) (Rep, error) {
				n++
				time.Sleep(pause)
				return next(x, s, rep)
			})
			files := []string{}
			l.flush = func(f *os.File) error {
				files = append(files, filepath.Base(f.Name()))
				if writes++; writes == at {
					return errDied
				}
				return nil
			}
			p := plan(t, "simulation.json", l.analyse(nil))
			p.Caps.CostMicros = price * reps
			ref := l.save(p, 0)
			job := l.dispatch(ref)
			o, err := l.Run(context.Background(), job, ref)
			if at == 0 {
				must(t, err)
				want = string(o.Content)
				continue
			}
			is(t, err, errDied)
			if half {
				for name, text := range l.logs() {
					must(t, os.Truncate(name, int64(len(text)-9)))
				}
			}
			open := at%3 != end
			if a, _ := l.used(ref); (a.open != nil) != open {
				t.Fatal(at, a.open)
			}
			// As long as nobody knows what the first job left, nothing goes on.
			l.office.lost = errors.New("no record of the group")
			second := l.dispatch(ref)
			o, err = l.Run(context.Background(), second, ref)
			if open {
				is(t, err, ErrRunning)
				l.office.lost = nil
				o, err = l.Run(context.Background(), second, ref)
			}
			must(t, err)
			if open != slices.Contains(l.office.cleared, job) {
				t.Fatal(at, l.office.cleared)
			}
			// A line that was found is made safe before it is settled.
			if next := files[at:]; open && (next[0] != "usage.jsonl") != (at%3 == row && !half) {
				t.Fatal(at, half, next[:2])
			}
			ran := reps
			if half {
				ran++
			}
			a, used := l.used(ref)
			if n != ran || string(o.Content) != want || used.cost != price*reps || a.open != nil {
				t.Fatalf("%d %v: ran %d, cost %d, got %s", at, half, n, used.cost, o.Content)
			}
			if used.ms < int64(ran)*pause.Milliseconds() || used.ms > 60_000 {
				t.Fatal(at, half, used.ms)
			}
		}
	}
}

// Time is gone once it was used, whatever it gave and whatever is raised.
func TestTimeIsNotGivenTwice(t *testing.T) {
	t.Parallel()
	l, n := fresh(t), 0
	ctx, cancel := context.WithCancel(context.Background())
	l.arithmetic(func(x *setup, s stream, rep int) (Rep, error) {
		time.Sleep(50 * time.Millisecond)
		cancel()
		return team(0)(x, s, rep)
	})
	p := plan(t, "simulation.json", l.analyse(nil))
	p.Caps.Minutes = 1
	ref := l.save(p, 0)
	_, err := l.Run(ctx, l.dispatch(ref), ref)
	is(t, err, context.Canceled)
	if _, used := l.used(ref); used.ms < 50 || used.cost != 0 || len(used.prices) != 0 {
		t.Fatal(used)
	}
	l.spent(ref, 60_000) // a last command may end a little late
	l.arithmetic(counted(&n, 0, nil))
	if _, r := l.finish(ref); n != 0 || r.Scenarios[0].Stop != stopMinutes {
		t.Fatal(n, r)
	}
	p.Caps.Reps, p.Caps.Minutes = 4000, 2
	second := l.save(p, 1)
	l.spent(second, 60_000)
	if _, r := l.finish(second); n != 0 || r.Scenarios[0].Stop != stopMinutes {
		t.Fatal(n, r)
	}
	p.Caps.Minutes = 5
	if _, r := l.finish(l.save(p, 2)); n != 2200 || r.Verdict != Pass {
		t.Fatal(n, r)
	}
}

func TestAccountRules(t *testing.T) {
	t.Parallel()
	source := refs.Ref{Study: study, Kind: planKind, ID: "p", Version: 1}
	start := func(rep int, price int64) use {
		return use{Event: "start", Source: source, Job: "job", Stream: "zero", Rep: rep, PriceMicros: price}
	}
	end := func(rep int, ms int64, settled bool) use {
		return use{Event: "end", Source: source, Stream: "zero", Rep: rep, MS: ms, Settled: settled}
	}
	other := end(1, 1, true)
	other.Stream = "known"
	version, content := end(1, 1, true), end(1, 1, true)
	version.Source.Version, content.Binding = 2, "x"
	for name, c := range map[string]struct {
		list []use
		ok   bool
	}{
		"one":              {[]use{start(1, 5), end(1, 1, true)}, true},
		"again":            {[]use{start(1, 5), end(1, 1, false), start(1, 5), end(1, 1, true)}, true},
		"most":             {[]use{start(1, math.MaxInt64-5), end(1, 1, true), start(2, 5), end(2, maxMS, true)}, true},
		"too much":         {[]use{start(1, math.MaxInt64-5), end(1, 1, true), start(2, 6), end(2, 1, true)}, false},
		"too long":         {[]use{start(1, 5), end(1, maxMS+1, true)}, false},
		"back in time":     {[]use{start(1, 5), end(1, -1, true)}, false},
		"back in cost":     {[]use{start(1, -5)}, false},
		"twice":            {[]use{start(1, 5), end(1, 1, true), start(1, 5)}, false},
		"two at once":      {[]use{start(1, 5), start(2, 5)}, false},
		"no start":         {[]use{end(1, 1, true)}, false},
		"another rep":      {[]use{start(1, 5), end(2, 1, true)}, false},
		"another stream":   {[]use{start(1, 5), other}, false},
		"another version":  {[]use{start(1, 5), version}, false},
		"another content":  {[]use{start(1, 5), content}, false},
		"rep zero":         {[]use{start(0, 5)}, false},
		"stopped while":    {[]use{start(1, 5), {Event: "stop", Source: source}}, false},
		"stopped":          {[]use{start(1, 5), end(1, 1, true), {Event: "stop", Source: source}}, true},
		"unknown":          {[]use{{Event: "pause", Source: source}}, false},
		"no job":           {[]use{{Event: "start", Source: source, Stream: "zero", Rep: 1}}, false},
		"rep out of range": {[]use{start(most+1, 5)}, false},
	} {
		a := &account{totals: map[string]*total{}}
		var err error
		for i, u := range c.list {
			if err = a.enter(u); err != nil && (c.ok || i != len(c.list)-1) {
				t.Fatal(name, i, err)
			}
		}
		if (err == nil) != c.ok {
			t.Error(name, err)
		}
	}
	a := &account{totals: map[string]*total{}}
	a.of("").ms = math.MaxInt64 - 1
	must(t, a.enter(start(1, 0)))
	is(t, a.enter(end(1, 2, false)), refs.ErrDamaged)
	must(t, a.enter(end(1, 1, false)))
}

const turns = `import os,sys,time
note, go = os.environ["SLEEPERS"], os.environ["SLEEPERS"]+".go"
if os.path.exists(note): raise SystemExit("quick: done")
open(note,"w").write("x")
while not os.path.exists(go): time.sleep(.01)
raise SystemExit("slow: done")
`

// Two plans with the same content run at the same time, each in its own folder.
func TestPlansRunApart(t *testing.T) {
	note := filepath.Join(t.TempDir(), "child")
	t.Setenv("SLEEPERS", note)
	l := fresh(t)
	p := plan(t, "simulation.json", l.analyse(l.uses(turns)))
	o, err := l.Save(study, me, PlanRequest{l.head("other", 0), p})
	must(t, err)
	a, b := l.begin(l.save(p, 0)), l.begin(o.Ref)
	type end struct {
		r   Rep
		err error
	}
	done := make(chan end)
	go func() {
		r, err := a.replicate(context.Background(), a.at("zero"), 1)
		done <- end{r, err}
	}()
	await(t, note)
	r, err := b.replicate(context.Background(), b.at("zero"), 1)
	must(t, err)
	must(t, os.WriteFile(note+".go", nil, 0o600))
	e := <-done
	if e.err != nil || e.r.Class != "slow" || r.Class != "quick" {
		t.Fatal(e, r)
	}
	empty(t, l)
}

// Nothing is published without a grant, even if nothing has to run for it.
func TestGrantBeforeResult(t *testing.T) {
	t.Parallel()
	l, n := fresh(t), 0
	l.arithmetic(counted(&n, 0, nil))
	p := plan(t, "simulation.json", l.analyse(nil))
	p.Caps.Reps = 199
	ref := l.save(p, 0)
	_, err := l.Run(context.Background(), "nobody", ref)
	is(t, err, errNoGrant)
	if _, err = l.finished(ref); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, r := l.finish(ref); n != 0 || r.Scenarios[0].Stop != stopReps || r.Verdict != Inconclusive {
		t.Fatal(n, r)
	}

	// The grant is asked for once more at the end. All is stored by then.
	p.Caps.Reps = 5000
	ref = l.save(p, 1)
	job := l.dispatch(ref)
	revoked := errors.New("revoked")
	l.arithmetic(counted(&n, 2200, func() { l.office.revoked = revoked }))
	_, err = l.Run(context.Background(), job, ref)
	is(t, err, revoked)
	if _, err = l.finished(ref); n != 2200 || !errors.Is(err, os.ErrNotExist) {
		t.Fatal(n, err)
	}
	l.office.revoked = nil
	done, err := l.Run(context.Background(), job, ref)
	must(t, err)
	if n != 2200 {
		t.Fatal(n)
	}

	// A result that is there is worked out again before it is given.
	name := resultFile(study, ref.ID, 2)
	r, err := l.Result(done.Ref)
	must(t, err)
	r.Verdict = Fail
	must(t, l.root().Remove(name))
	must(t, l.publish(name, r))
	_, err = l.Run(context.Background(), job, ref)
	is(t, err, refs.ErrDamaged)
	r.Verdict = Pass
	must(t, l.root().Remove(name))
	must(t, l.publish(name, r))
	o, err := l.Run(context.Background(), job, ref)
	must(t, err)
	if o.Ref != done.Ref || n != 2200 {
		t.Fatal(o.Ref, n)
	}
}

// Whatever is stored can be read again, or it is refused before.
func TestSizes(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	name := func(i int, fill string) string {
		return strings.Repeat(fill, 198) + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	r := Rep{Source: refs.Ref{Study: study, Kind: planKind, ID: strings.Repeat("x", 180), Version: 1, SHA256: digestOf("")},
		Stream: name(0, `"`) + "/" + name(1, `"`), Rep: most, Manifest: digestOf(""), Outcome: NoEstimate, Class: strings.Repeat(`"`, maxClass), Seal: digestOf("")}
	for i := range maxNames {
		r.Flags = append(r.Flags, name(i, `"`))
		r.Terms = append(r.Terms, Term{Term: name(i, `"`), Estimate: -math.MaxFloat64, SE: math.SmallestNonzeroFloat64, DF: ptr(math.MaxFloat64), CI: [2]float64{-math.MaxFloat64, math.MaxFloat64}})
	}
	w, err := l.open("a/log.jsonl", 0, maxLine, maxLog)
	must(t, err)
	must(t, w.append(r))
	for i := range maxNames { // five bytes more for each character, if they were escaped
		r.Flags[i], r.Terms[i].Term = name(i, "<"), name(i, "<")
	}
	must(t, w.append(r))
	w.Close()

	// Each limit holds to the byte.
	w, err = l.open("a/small.jsonl", 0, 10, 25)
	must(t, err)
	defer w.Close()
	is(t, w.append("12345678"), errFull) // with quotes and the line break 11 bytes
	must(t, w.append("1234567"))
	must(t, w.append("1234567"))
	is(t, w.append("123"), errFull)
	must(t, w.append("12"))
	read := func(line int, size int64) (list []string, err error) {
		_, err = lines(l.root(), "a/small.jsonl", line, size, func(s string) error { list = append(list, s); return nil })
		return list, err
	}
	// A reader takes at least 16 bytes at a time, so its limit is that of the file.
	if got, err := read(16, 25); err != nil || len(got) != 3 {
		t.Fatal(got, err)
	}
	_, err = read(16, 24)
	is(t, err, refs.ErrDamaged)
	must(t, l.root().WriteFile("a/small.jsonl", []byte(`"`+strings.Repeat("x", 14)+"\"\n"), 0o600))
	_, err = read(16, 25)
	is(t, err, refs.ErrDamaged)

	// Any number of errors fits into a result.
	l.arithmetic(but("loss", func(rep int, r *Rep) { *r = lost(Failed, "e"+strings.Repeat("x", rep%maxNames)+"_"+digestOf(rep)[:9]) }))
	p := plan(t, "simulation.json", l.analyse(nil))
	ref, got := l.finish(l.save(p, 0))
	if c := scenario(got, "loss").Classes; len(c) != maxClasses+1 || c["other"] != hopeless-maxClasses {
		t.Fatal(len(c))
	}
	_, err = l.Page(ref)
	must(t, err)

	// A number may be written with any number of digits, but not in any plan.
	p.Alpha = longNumber("0.05", maxFile)
	_, err = l.Save(study, me, PlanRequest{l.head("large", 0), p})
	field(t, err, "size")
	if n, err := l.latest(study, "large"); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	p.Alpha = longNumber("0.05", maxFile/2)
	o, err := l.Save(study, me, PlanRequest{l.head("large", 0), p})
	must(t, err)
	_, err = l.load(o.Ref)
	must(t, err)

	// Nothing starts that could not be entered to its end.
	v := l.begin(o.Ref)
	v.account, v.ledger = &account{totals: map[string]*total{}}, &writer{end: 1, limit: 4 * maxUse}
	_, _, err = v.next(context.Background(), nil, v.streams[0], 1)
	is(t, err, errFull)
	if v.account.open != nil {
		t.Fatal("started")
	}

	// Only what the commands write or print counts for them.
	dir := t.TempDir()
	for _, c := range []struct {
		name  string
		size  int64
		large bool
	}{{"evidence/files/a", 9, false}, {"outputs/out/a", maxOutput - 1, false}, {"logs/a", 1, false}, {"logs/b", 1, true}} {
		file := filepath.Join(dir, filepath.FromSlash(c.name))
		must(t, os.MkdirAll(filepath.Dir(file), 0o700))
		must(t, os.WriteFile(file, nil, 0o600))
		must(t, os.Truncate(file, c.size))
		if large, err := oversized(dir); err != nil || large != c.large {
			t.Fatal(c.name, large, err)
		}
	}
}

// All files of an analysis have a limit, which a dispatch already holds to.
func TestScriptsTogether(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	for version, count := range []int{3, 4} {
		list := []any{}
		for i := range count {
			name := "part" + string(rune('0'+i)) + ".txt"
			list = append(list, map[string]string{"path": name, "role": "support", "sha256": l.script(name, strings.Repeat(string(rune('a'+i)), maxScript))})
		}
		ref := l.save(plan(t, "simulation.json", l.analyse(func(a *design.Analysis) { l.support(a, list...) })), version)
		if count == 4 {
			_, err := l.Dispatch(me, "big", ref)
			if !errors.Is(err, refs.ErrInvalid) || len(l.office.jobs) != 1 {
				t.Fatal(err)
			}
			continue
		}
		w := l.begin(ref)
		r, err := w.replicate(context.Background(), w.at("known"), 1)
		must(t, err)
		if r.Outcome != Estimated { // what a script reads is not what it wrote
			t.Fatal(r)
		}
	}
}

func TestAccountIsWhole(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		logs map[string]map[int]Rep
		ok   bool
	}{
		"same":           {map[string]map[int]Rep{"zero": {1: {}, 2: {}}, "known": {}}, true},
		"another rep":    {map[string]map[int]Rep{"zero": {1: {}, 3: {}}}, false},
		"another stream": {map[string]map[int]Rep{"known": {1: {}, 2: {}}}, false},
		"one less":       {map[string]map[int]Rep{"zero": {1: {}}}, false},
		"one more":       {map[string]map[int]Rep{"zero": {1: {}, 2: {}}, "known": {1: {}}}, false},
	} {
		w := &work{setup: &setup{}, logs: c.logs, account: &account{totals: map[string]*total{}}}
		w.account.of("").prices["zero"] = map[int]int64{1: 5, 2: 5}
		if err := w.whole(); (err == nil) != c.ok {
			t.Error(name, err)
		}
	}
}
