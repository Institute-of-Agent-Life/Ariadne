package tree

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func (v *View) tells(record string) bool {
	return slices.ContainsFunc(v.Problems, func(p Problem) bool { return strings.HasPrefix(p.Record, record) && p.Reason != "" })
}

func (d *desk) adopt(t *testing.T, p *branch.Proposal, run string) *record.Decision {
	t.Helper()
	return d.decide(t, record.AdoptException, func(q *decision.Request) { q.Exception = &record.Exception{Proposal: p.ID, Run: run} })
}

func (d *desk) withdraw(t *testing.T, of *record.Decision, point ...int) *record.Decision {
	t.Helper()
	return d.decide(t, record.Withdraw, func(q *decision.Request) {
		q.Withdraw = &decision.Withdraw{TargetDecision: of.ID}
		if len(point) > 0 {
			q.Withdraw.FromPoint = &point[0]
		}
	})
}

func (d *desk) choose(t *testing.T, run string, base int) *record.Decision {
	t.Helper()
	return d.decide(t, record.Mainline, func(q *decision.Request) { q.Mainline = &record.Choice{Run: run, Scope: "整支", BaseVersion: base} })
}

// away takes a file or a folder out of the workspace until it is put back.
func (d *desk) away(t *testing.T, name string) (back func()) {
	t.Helper()
	at := t.TempDir() + "/gone"
	must(t, os.Rename(name, at))
	return func() { must(t, os.Rename(at, name)) }
}

func (d *desk) previewed(t *testing.T, p *branch.Proposal) *branch.Proposal {
	t.Helper()
	_, e := d.Preview(p.ID)
	must(t, e)
	return p
}

// states says what became of each of these, in one line.
func states(v *View, keys ...Key) string {
	out := []string{}
	for _, k := range keys {
		out = append(out, v.nodes[k].state)
	}
	return strings.Join(out, " ")
}

// An adoption with a conflict never applied, and one that was withdrawn applies no
// more. Neither comes back because another record is damaged.
func TestDamageRevivesNoAdoption(t *testing.T) {
	t.Parallel()
	d := setup(t)
	other := d.propose(t, users)
	p := d.previewed(t, d.restore(t))
	run := d.run(t, p)
	first := d.adopt(t, p, run)
	q := d.previewed(t, d.exception(t, run, branch.Change{Lever: "restore", Base: []string{unit}, Remove: []string{unit}}))
	back := d.run(t, q)
	d.adopt(t, q, back) // against the first
	no := d.reject(t, other)
	all := []Key{proposal(p), {Run, run}, proposal(q), {Run, back}, proposal(other)}
	same(t, "whole", states(d.see(t, t01), all...), "adopted adopted open open rejected")

	mend := d.spoil(t, d.work+"/decisions/"+no.ID+".json")
	v := d.see(t, t01)
	same(t, "a damaged rejection", states(v, all...), "adopted adopted open open unknown")
	if !v.tells("decisions/"+no.ID) || v.nodes[proposal(other)].Problem != "" {
		t.Errorf("%+v", v.Problems)
	}
	if v = d.see(t, refs.Study{ID: t01.ID}); len(v.Problems) != 0 {
		t.Errorf("it is about another study: %+v", v.Problems)
	}
	mend()

	gone := d.withdraw(t, first)
	same(t, "withdrawn", states(d.see(t, t01), all...), "open open open open rejected")
	mend = d.spoil(t, d.work+"/decisions/"+gone.ID+".json")
	same(t, "a damaged withdrawal", states(d.see(t, t01), all...), "unknown unknown open open rejected")
	// Without the other copy nobody can tell what it was about.
	again := d.spoil(t, d.work+"/decisions/intents/"+gone.RequestID+".json")
	v = d.see(t, t01)
	same(t, "nothing left of a withdrawal", states(v, all...), "unknown unknown unknown unknown unknown")
	if n := v.nodes[proposal(p)]; n.verdict == nil || v.unverified(n) == "" {
		t.Errorf("%+v", n)
	}
	again()
	mend()

	// The file of an adoption is gone, or says something else.
	d.adopt(t, p, run)
	files, e := filepath.Glob(d.work + "/adoptions/*.json")
	must(t, e)
	for _, name := range files {
		raw, e := os.ReadFile(name)
		must(t, e)
		var a branch.Adoption
		must(t, json.Unmarshal(raw, &a))
		if a.Status != "undetermined" {
			continue
		}
		changed := strings.Replace(string(raw), `"undetermined"`, `"adopted"`, 1)
		must(t, os.WriteFile(name, []byte(changed), 0600))
		same(t, "a changed adoption", states(d.see(t, t01), all...), "adopted adopted unknown unknown rejected")
		must(t, os.Remove(name))
		same(t, "a lost adoption", states(d.see(t, t01), all...), "adopted adopted unknown unknown rejected")
		must(t, os.WriteFile(name, raw, 0600))
	}
	same(t, "mended", states(d.see(t, t01), all...), "adopted adopted open open rejected")
}

// Without the last choice nobody knows which run counts. No earlier one comes back,
// and least of all the one from before the first choice.
func TestLostMainline(t *testing.T) {
	t.Parallel()
	d := setup(t)
	base, idle := Key{Run, d.base}, d.propose(t, users)
	made := Key{Run, d.run(t, d.previewed(t, d.propose(t, every)))}
	d.choose(t, made.ID, 0)
	last := d.choose(t, d.base, 2)
	unknown := func(when string) {
		t.Helper()
		v := d.see(t, t01)
		if v.nodes[base].Mainline || v.nodes[made].Mainline || !v.tells("mainline") {
			t.Errorf("%s: %v %v %+v", when, v.nodes[base].Mainline, v.nodes[made].Mainline, v.Problems)
		}
		same(t, when, states(v, base, made), "unknown unknown")
		if v.nodes[proposal(idle)].state == Unknown {
			t.Errorf("%s: it is about another node", when)
		}
		if v = d.see(t, refs.Study{ID: t01.ID}); len(v.Problems) != 0 {
			t.Errorf("%s: it is about another study: %+v", when, v.Problems)
		}
	}
	mark := func(when string, main Key, want string) {
		t.Helper()
		v := d.see(t, t01)
		if !v.nodes[main].Mainline || len(v.Problems) != 0 {
			t.Errorf("%s: %+v", when, v.Problems)
		}
		same(t, when, states(v, base, made), want)
	}
	mark("chosen", base, "adopted open")
	dir := d.work + "/mainline"
	back := d.away(t, d.work+"/"+record.MainlineFile(t01, 3))
	unknown("the last version is lost")
	back()
	back = d.away(t, dir)
	unknown("all versions are lost")
	back()
	d.withdraw(t, last, 1)
	mark("back to the time before the first choice", base, "open open")
	back = d.away(t, d.work+"/"+record.MainlineFile(t01, 4))
	unknown("the version of the withdrawal is lost")
	back()

	mend := d.spoil(t, d.work+"/decisions/"+d.reject(t, idle).ID+".json")
	v := d.see(t, t01)
	if !v.nodes[base].Mainline || v.nodes[base].state != Open || v.nodes[proposal(idle)].state != Unknown || v.tells("mainline") {
		t.Errorf("the decision about another node is damaged: %+v", v.Problems)
	}
	mend()

	d.receive(t, t01, nil)
	d.away(t, dir)
	unknown("an opened handoff")
}

// What applies without a choice is the newest baseline, and an archive that cannot
// be read may be that.
func TestImplicitMainlineUnsure(t *testing.T) {
	t.Parallel()
	d := setup(t)
	base := Key{Run, d.base}
	made := d.run(t, d.previewed(t, d.propose(t, every)))
	mend := d.spoil(t, d.runs+"/"+made+"/run.json")
	if v := d.see(t, t01); !v.nodes[base].Mainline || v.tells("mainline") {
		t.Errorf("the damaged run is no baseline: %+v", v.Problems)
	}
	mend()
	newer := d.archive(t, func(map[string]any) {})
	d.spoil(t, d.runs+"/"+newer+"/run.json")
	if v := d.see(t, t01); v.nodes[base].Mainline || !v.tells("mainline") {
		t.Errorf("an older baseline came back: %+v", v.Problems)
	}
}

// A run states what it was made from. Its proposal can be damaged, and still the
// way back to the base is there.
func TestOriginStays(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	made := Key{Run, d.run(t, p)}
	reaches := func(when string) {
		t.Helper()
		a, e := d.see(t, t01).Ancestors(made)
		must(t, e)
		if !slices.ContainsFunc(a.Paths, func(way []Key) bool { return slices.Contains(way, Key{Run, d.base}) }) {
			t.Errorf("%s: %+v", when, a.Paths)
		}
	}
	reaches("whole")
	mend := d.spoil(t, d.work+"/proposals/"+p.ID+"/proposal.json")
	reaches("the proposal is damaged")
	mend()

	// The base of a merged proposal is a remark, also for its run.
	right := d.restore(t)
	cell := d.previewed(t, d.propose(t, branch.Change{}, p.ID, right.ID))
	run := Key{Run, d.run(t, cell)}
	v := d.see(t, t01)
	if n := v.nodes[run]; slices.Contains(n.parents, Key{Run, d.base}) || !slices.Contains(n.parents, proposal(cell)) {
		t.Errorf("%+v", n.parents)
	}
}

func TestIncompletePreviews(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	dir := d.work + "/proposals/" + p.ID + "/previews/"
	raw, e := os.ReadFile(dir + "index.json")
	must(t, e)
	for _, index := range []string{"", "[]"} {
		if must(t, os.Remove(dir+"index.json")); index != "" {
			must(t, os.WriteFile(dir+"index.json", []byte(index), 0600))
		}
		v := d.see(t, t01)
		if n := v.nodes[proposal(p)]; !v.tells("proposals/"+p.ID+"/previews") || n.Problem == "" {
			t.Errorf("index %q: %+v", index, v.Problems)
		}
		must(t, os.WriteFile(dir+"index.json", raw, 0600))
	}
	d.authorize(t, p)
	back := d.away(t, dir[:len(dir)-1])
	if v := d.see(t, t01); !v.tells("proposals/" + p.ID + "/previews") {
		t.Errorf("an authorized preview is lost: %+v", v.Problems)
	}
	back()
	if v := d.see(t, t01); len(v.Problems) != 0 {
		t.Errorf("%+v", v.Problems)
	}
}

func TestIncompleteJobs(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	d.ask(t, jobs.Synthetic, "task-1", p)
	name, at := d.work+"/"+jobLog, Key{Branch, "base"}
	whole, e := os.ReadFile(name)
	must(t, e)
	look := func(when, activity string) {
		t.Helper()
		v := d.see(t, t01)
		sum, e := v.Summary(at)
		must(t, e)
		if v.tells(jobLog) != (activity == Unknown) || sum.Activity.State != activity {
			t.Errorf("%s: %s %+v", when, sum.Activity.State, v.Problems)
		}
		if v = d.see(t, refs.Study{ID: t01.ID}); v.tells(jobLog) {
			t.Errorf("%s: it is about another study: %+v", when, v.Problems)
		}
	}
	look("whole", Waiting)
	back := d.away(t, name)
	look("no log", Unknown)
	back()

	all := strings.SplitAfter(strings.TrimSpace(string(whole))+"\n", "\n")
	lost := -1 // the last state of the work that waits for money
	for i, line := range all {
		if strings.Contains(line, `"waiting":"budget_confirm"`) {
			lost = i
		}
	}
	for _, end := range []int{lost, lost - 1} {
		must(t, os.WriteFile(name, []byte(strings.Join(all[:end], "")), 0600))
		look("the end of the log is lost", Unknown)
	}

	var ev map[string]any
	empty := func(at int) {
		t.Helper()
		must(t, json.Unmarshal([]byte(all[at]), &ev))
		ev["data"] = map[string]any{}
		line, e := json.Marshal(ev)
		must(t, e)
		must(t, os.WriteFile(name, []byte(strings.Join(all[:at], "")+string(line)+"\n"+strings.Join(all[at+1:], "")), 0600))
	}
	empty(lost)
	look("an event without its state", Unknown)
	job := ev["job_id"].(string)
	empty(slices.IndexFunc(all, func(line string) bool { return strings.Contains(line, `"job_id":"`+job+`"`) }))
	v := d.see(t, t01)
	first, e := v.Summary(at)
	must(t, e)
	if first.Activity.State != Waiting || !v.tells(jobLog) {
		t.Errorf("an earlier event without its state: %s %+v", first.Activity.State, v.Problems)
	}
	must(t, os.WriteFile(name, whole, 0600))
	look("mended", Waiting)

	// Behind a line that cannot be read there may be a newer state.
	must(t, os.WriteFile(name, append(slices.Clone(whole), "x\n"...), 0600))
	sum, e := d.see(t, t01).Summary(at)
	must(t, e)
	same(t, "the log breaks off", sum.Activity.State, Unknown)
}

// Of a decision that lies on disk only once and has no finished index, nobody can
// tell whether it was changed, and so not what it was about either.
func TestOneCopyIsNoProof(t *testing.T) {
	t.Parallel()
	d := setup(t)
	idle, base := d.propose(t, users), Key{Run, d.base}
	no := d.reject(t, idle)
	d.away(t, d.work+"/"+record.IndexFile("decision", no.RequestID))
	v := d.see(t, t01)
	same(t, "two copies agree", states(v, proposal(idle), base), "unknown open")
	if !v.nodes[base].Mainline || v.tells("mainline") {
		t.Errorf("%+v", v.Problems)
	}
	d.spoil(t, d.work+"/decisions/"+no.ID+".json")
	v = d.see(t, t01)
	same(t, "one copy", states(v, proposal(idle), base), "unknown unknown")
	if v.nodes[base].Mainline || !v.tells("mainline") {
		t.Errorf("it may have chosen a mainline: %+v", v.Problems)
	}
}

// Adoptions from before decisions existed have only their own record.
func TestLegacyAdoptions(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	run := Key{Run, d.run(t, p)}
	old := branch.Adoption{Study: t01.ID, Synthetic: true, ID: "adopt-old", Proposal: p.ID, Run: run.ID, By: "decider", At: "2025-05-01T00:00:00Z", Status: "adopted", Reason: "旧的理由"}
	for _, c := range []struct {
		name string
		edit func(*branch.Adoption)
		want string
		told bool
	}{
		{"adopted", func(*branch.Adoption) {}, "adopted adopted", false},
		{"never settled", func(a *branch.Adoption) { a.Status = "undetermined" }, "open open", false},
		{"of the real study with the same id", func(a *branch.Adoption) { a.Synthetic = false }, "open open", false},
		{"by a decision that is not there", func(a *branch.Adoption) { a.DecisionRequestID = "nobody" }, "unknown unknown", true},
	} {
		a := old
		c.edit(&a)
		raw, e := json.Marshal(a)
		must(t, e)
		must(t, os.MkdirAll(d.work+"/adoptions", 0700))
		must(t, os.WriteFile(d.work+"/adoptions/adopt-old.json", raw, 0600))
		v := d.see(t, t01)
		same(t, c.name, states(v, proposal(p), run), c.want)
		if v.tells("adoptions/adopt-old") != c.told {
			t.Errorf("%s: %+v", c.name, v.Problems)
		}
	}
}

// A damaged authorization is told to the study that it still names, and to all if
// it names none.
func TestSpoiltAuthorization(t *testing.T) {
	t.Parallel()
	d := setup(t)
	id := "authorizations/" + d.authorize(t, d.previewed(t, d.propose(t, every)))
	name := d.work + "/" + id + "/authorization.json"
	raw, e := os.ReadFile(name)
	must(t, e)
	other := refs.Study{ID: t01.ID}
	must(t, os.WriteFile(name, []byte(strings.Replace(string(raw), "合成授权", "改过的授权", 1)), 0600))
	if !d.see(t, t01).tells(id) || d.see(t, other).tells(id) {
		t.Error("told to the wrong study")
	}
	must(t, os.WriteFile(name, []byte("x"), 0600))
	if !d.see(t, t01).tells(id) || !d.see(t, other).tells(id) {
		t.Error("nobody can tell whose it is, and somebody is not told")
	}
}

// What another record still points to was there, so it is lost and not missing.
func TestLostRecords(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	auth := d.authorize(t, p)
	_, e := d.Run(branch.Request{Proposal: p.ID, Authorization: auth, RequestID: d.id("run"), RequestedBy: "authorizer"})
	must(t, e)
	q := d.previewed(t, d.propose(t, users))
	d.ask(t, jobs.Synthetic, "task-1", p)
	check := func(when, record string, want ...string) {
		t.Helper()
		v := d.see(t, t01)
		if record == "" && len(v.Problems) != 0 || record != "" && !v.tells(record) {
			t.Errorf("%s: %+v", when, v.Problems)
		}
		if want != nil {
			same(t, when, v.asks(p.ID), want)
		}
	}
	check("whole", "", RunAuthorization, ToolGrant)
	uses, e := filepath.Glob(d.work + "/authorizations/" + auth + "/uses/0/*.json")
	must(t, e)
	if len(uses) != 1 {
		t.Fatal(uses)
	}
	for _, name := range []string{uses[0], filepath.Dir(uses[0]), d.work + "/authorizations/" + auth + "/uses"} {
		back := d.away(t, name)
		check("a use is lost", "authorizations/"+auth, RunAuthorization, ToolGrant)
		back()
	}
	for _, name := range []string{"/authorization.json", ""} {
		back := d.away(t, d.work+"/authorizations/"+auth+name)
		check("the authorization is lost"+name, "authorizations/"+auth)
		back()
	}
	back := d.away(t, d.work+"/authorizations")
	check("all authorizations are lost", "authorizations/"+auth)
	back()

	// Nothing but the job of it speaks of the preview.
	back = d.away(t, d.work+"/proposals/"+q.ID+"/previews")
	check("a preview is lost", "proposals/"+q.ID+"/previews")
	back()

	d.authorize(t, q)
	back = d.away(t, d.work+"/proposals/"+q.ID)
	check("a proposal is lost", "proposals/"+q.ID)
	back()
	check("all is back", "")
}

// swap changes one byte of a file and puts its time back.
func swap(t *testing.T, name string) {
	t.Helper()
	i, e := os.Stat(name)
	must(t, e)
	raw, e := os.ReadFile(name)
	must(t, e)
	at := strings.Index(string(raw), `"schema":"`) + len(`"schema":"`)
	raw[at] = 'x'
	must(t, os.WriteFile(name, raw, 0600))
	must(t, os.Chtimes(name, i.ModTime(), i.ModTime()))
}

// A file whose time was put back does not look as it did before.
func TestCacheNotFooled(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	made := d.run(t, p)
	time.Sleep(tick + 100*time.Millisecond) // so that the first reading is kept
	d.see(t, t01)
	kept := d.from.archives[made]
	if d.see(t, t01); d.from.archives[made] != kept {
		t.Fatal("verified again, although nothing changed")
	}
	swap(t, d.runs+"/"+made+"/run.json")
	swap(t, d.work+"/proposals/"+p.ID+"/previews/1/preview.json")
	time.Sleep(tick + 100*time.Millisecond) // so that it is not read for being new
	v := d.see(t, t01)
	fresh := &Tree{Root: d.Workspace(), Sources: []Source{&Records{Dispatcher: d.Dispatcher, Runs: d.runs, Library: d.from.Library}}}
	w, e := fresh.Open(t01)
	must(t, e)
	same(t, "a reader that knew the files before", v.Graph(), w.Graph())
	if !v.tells("runs/"+made) || !v.tells("proposals/"+p.ID+"/previews") {
		t.Errorf("%+v", v.Problems)
	}
}

// What was read right after it was written may change once more within the same
// tick of the clock, so it is verified again.
func TestCacheTooFresh(t *testing.T) {
	t.Parallel()
	d := setup(t)
	made := d.archive(t, func(map[string]any) {})
	d.see(t, t01)
	kept := d.from.archives[made]
	if d.see(t, t01); d.from.archives[made] == kept {
		t.Error("kept what had just been written")
	}
}
