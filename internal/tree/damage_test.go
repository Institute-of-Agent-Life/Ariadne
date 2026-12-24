package tree

import (
	"bytes"
	"encoding/json"
	"maps"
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
	papers "github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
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
	_, e := d.from.Library.SaveStart(t01, refs.Researcher(), papers.StartRequest{RequestID: "s", Kind: "question", Original: "起点的问题"})
	must(t, e)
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
	// It can have been about anything, so nothing stays certain, whatever its index
	// says about the files that it wrote.
	for k, n := range v.nodes {
		if n.Mainline || n.state != Unknown {
			t.Errorf("nobody knows, and still %v is %s, mainline %v", k, n.state, n.Mainline)
		}
	}
	if !v.tells("mainline") || v.nodes[Key{Start, refs.Sole}] == nil {
		t.Errorf("%+v", v.Problems)
	}
	again()
	mend()
	if v = d.see(t, t01); !v.nodes[Key{Run, d.base}].Mainline || v.nodes[Key{Start, refs.Sole}].state != Open || len(v.Problems) != 0 {
		t.Errorf("mended: %+v", v.Problems)
	}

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

	// The authorization is for the first one. A second one does not stand for it.
	d.previewed(t, p)
	last := d.see(t, t01).nodes[proposal(p)].Evidence
	both, e := os.ReadFile(dir + "index.json")
	must(t, e)
	index := raw
	must(t, os.WriteFile(dir+"index.json", index, 0600))
	if v := d.see(t, t01); !v.tells("proposals/" + p.ID + "/previews") {
		t.Errorf("the index is older than the second one: %+v", v.Problems)
	}
	log, records := d.away(t, d.work+"/"+jobLog), d.away(t, d.work+"/jobs") // which name both as well
	if v := d.see(t, t01); !v.tells("proposals/" + p.ID + "/previews") {
		t.Errorf("only the second one says that it is there: %+v", v.Problems)
	}
	records()
	log()
	must(t, os.WriteFile(dir+"index.json", both, 0600))
	first := func(when string, bad bool) {
		t.Helper()
		v := d.see(t, t01)
		told := slices.ContainsFunc(v.Problems, func(x Problem) bool { return strings.Contains(x.Reason, "第 1 次预览") })
		if told != bad || !bad && len(v.Problems) != 0 {
			t.Errorf("%s: %+v", when, v.Problems)
		}
		same(t, when, v.nodes[proposal(p)].Evidence, last)
	}
	first("whole", false)
	for _, name := range []string{"1", "1/complete", "1/preview.json"} {
		back := d.away(t, dir+name)
		first(name+" is gone", true)
		back()
	}
	back = edit(t, dir+"1/preview.json", func(m map[string]any) { m["status"] = "failed" })
	first("one member was changed", true)
	back()
	// The second one under the name of the first agrees with itself.
	whole, e := os.ReadFile(dir + "1/preview.json")
	must(t, e)
	mark, e := os.ReadFile(dir + "1/complete")
	must(t, e)
	var other branch.Preview
	must(t, json.Unmarshal(whole, &other))
	other.UnchangedCount++
	raw, e = json.Marshal(other)
	must(t, e)
	must(t, os.WriteFile(dir+"1/preview.json", raw, 0600))
	must(t, os.WriteFile(dir+"1/complete", []byte(fs.Hash(raw)), 0600))
	first("another preview has its name", true)
	if v := d.see(t, t01); len(v.Problems) == 0 || !strings.Contains(v.Problems[0].Reason, "不符") {
		t.Errorf("%+v", v.Problems)
	}
	must(t, os.WriteFile(dir+"1/preview.json", whole, 0600))
	must(t, os.WriteFile(dir+"1/complete", mark, 0600))
	first("all is back", false)

	// The one that is shown was lost, or changed, since it was authorized. Neither
	// the one before it nor what has its name now is shown in its place.
	d.authorize(t, p)
	shown := func(v *View) bool {
		return slices.ContainsFunc(v.nodes[proposal(p)].Evidence, func(r refs.Ref) bool { return r.Kind == "preview" })
	}
	if v := d.see(t, t01); len(v.Problems) != 0 || !shown(v) {
		t.Errorf("%+v", v.Problems)
	}
	back = d.away(t, dir+"2")
	must(t, os.WriteFile(dir+"index.json", index, 0600))
	if v := d.see(t, t01); !v.tells("proposals/"+p.ID+"/previews") || shown(v) {
		t.Errorf("the last one is lost: %+v %+v", v.nodes[proposal(p)].Evidence, v.Problems)
	}
	back()
	must(t, os.WriteFile(dir+"index.json", both, 0600))
	whole, e = os.ReadFile(dir + "2/preview.json")
	must(t, e)
	other = branch.Preview{}
	must(t, json.Unmarshal(whole, &other))
	other.UnchangedCount++
	raw, e = json.Marshal(other)
	must(t, e)
	must(t, os.WriteFile(dir+"2/preview.json", raw, 0600))
	must(t, os.WriteFile(dir+"2/complete", []byte(fs.Hash(raw)), 0600))
	if v := d.see(t, t01); !v.tells("proposals/"+p.ID+"/previews") || shown(v) {
		t.Errorf("the last one is another: %+v %+v", v.nodes[proposal(p)].Evidence, v.Problems)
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
	// The record of a job alone does not end it, and with it what it waits for.
	stuck := item(t, d.see(t, t01), BudgetConfirm)
	for _, change := range []map[string]any{{"exec": "exited", "waiting": nil}, {"exec": "abandoned", "waiting": nil}, {"waiting": nil}} {
		back := edit(t, d.work+"/jobs/"+stuck.Object.ID+"/job.json", func(m map[string]any) { maps.Copy(m, change) })
		look("the job itself says something else", Unknown)
		if now := item(t, d.see(t, t01), BudgetConfirm); now.ID != stuck.ID {
			t.Errorf("%+v", now)
		}
		back()
	}
	call := item(t, d.see(t, t01), ToolGrant).From.ID
	back := edit(t, d.work+"/"+call+"/job.json", func(m map[string]any) { m["outcome"], m["required"] = "succeeded", nil })
	if v := d.see(t, t01); !v.tells(jobLog) { // the other job is still known to wait
		t.Errorf("a request says that it is done: %+v", v.Problems)
	}
	same(t, "what it lacks", d.see(t, t01).asks(p.ID), []string{RunAuthorization, ToolGrant})
	sum, e := d.see(t, t01).Summary(proposal(p))
	must(t, e)
	if i := slices.IndexFunc(sum.Activity.Works, func(w Work) bool { return "jobs/"+w.ID == call }); i < 0 || sum.Activity.Works[i].State != Unknown {
		t.Errorf("the log and the job disagree on how it ended: %+v", sum.Activity.Works)
	}
	back()
	// What happened, and when, is said once.
	for _, c := range [][2]string{{`"at":"2`, `"at":"x`}, {`"at":"`, `"then":"`}, {`"type":"`, `"was":"`}, {`"type":"`, `"type":"x`}} {
		last := bytes.LastIndexByte(whole[:len(whole)-1], '\n') + 1
		bad := append(slices.Clone(whole[:last]), bytes.Replace(whole[last:], []byte(c[0]), []byte(c[1]), 1)...)
		must(t, os.WriteFile(name, bad, 0600))
		if v := d.see(t, t01); !v.tells(jobLog) {
			t.Errorf("%s instead of %s went unnoticed", c[1], c[0])
		}
	}
	must(t, os.WriteFile(name, whole, 0600))
	back = d.away(t, name)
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
	sum, e = d.see(t, t01).Summary(at)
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

// Adoptions from before decisions existed have only their own record. Which study an
// adoption belongs to is told by the proposal and the run as well, and all has to
// agree.
func TestLegacyAdoptions(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p, other := d.previewed(t, d.propose(t, every)), d.propose(t, users)
	run := Key{Run, d.run(t, p)}
	facts, e := d.Facts(d.base)
	must(t, e)
	sha := d.see(t, t01).nodes[run].Evidence[0].SHA256
	old := branch.Adoption{Schema: "ariadne.adoption/v1", Study: t01.ID, Synthetic: true, ID: "adopt-old", Proposal: p.ID, Run: run.ID, RunSHA256: sha, By: "decider", At: "2025-05-01T00:00:00Z", Status: "adopted", Reason: "旧的理由", Conflicts: []string{}}
	must(t, os.MkdirAll(d.work+"/adoptions", 0700))
	name := d.work + "/adoptions/adopt-old.json"
	unknown := "unknown unknown open"
	for _, c := range []struct {
		name string
		edit func(map[string]any)
		want string
		// told says in which trees there is a problem, that of the real study with the
		// same id being the other one.
		told, elsewhere bool
	}{
		{"adopted", func(map[string]any) {}, "adopted adopted open", false, false},
		{"never settled", func(m map[string]any) { m["status"], m["conflicts"] = "undetermined", []string{"x"} }, "open open open", false, false},
		{"it does not say which of the two studies", func(m map[string]any) { delete(m, "synthetic") }, unknown, true, true},
		{"it says null", func(m map[string]any) { m["synthetic"] = nil }, unknown, true, true},
		{"it says the real study", func(m map[string]any) { m["synthetic"] = false }, unknown, true, true},
		{"it says another study", func(m map[string]any) { m["study"] = "t02" }, unknown, true, false},
		{"adopted against another one", func(m map[string]any) { m["conflicts"] = []string{"x"} }, unknown, true, false},
		{"it does not say whether it conflicts", func(m map[string]any) { delete(m, "conflicts") }, unknown, true, false},
		{"it names a run that is not there", func(m map[string]any) { m["run"] = "r-gone" }, "unknown open open", true, false},
		{"it names another proposal", func(m map[string]any) { m["proposal"] = other.ID }, "unknown unknown unknown", true, false},
		{"it names the base", func(m map[string]any) { m["run"], m["run_sha256"] = d.base, facts.RunSHA256 }, "unknown open open", true, false},
		{"it names another run of that name", func(m map[string]any) { m["run_sha256"] = strings.Repeat("0", 64) }, unknown, true, false},
		{"it does not say which run it was", func(m map[string]any) { delete(m, "run_sha256") }, unknown, true, false},
		{"it does not say who", func(m map[string]any) { delete(m, "by") }, unknown, true, false},
		{"it does not say why", func(m map[string]any) { delete(m, "reason") }, unknown, true, false},
		{"it is of another format", func(m map[string]any) { m["schema"] = "ariadne.adoption/v9" }, unknown, true, false},
		{"it does not say how it ended", func(m map[string]any) { delete(m, "status") }, unknown, true, false},
		{"by a decision that is not there", func(m map[string]any) { m["decision_request_id"] = "nobody" }, unknown, true, false},
	} {
		raw, e := json.Marshal(old)
		must(t, e)
		must(t, os.WriteFile(name, raw, 0600))
		edit(t, name, c.edit)
		v := d.see(t, t01)
		same(t, c.name, states(v, proposal(p), run, proposal(other)), c.want)
		if v.tells("adoptions/adopt-old") != c.told {
			t.Errorf("%s: %+v", c.name, v.Problems)
		}
		f, e := v.Search(Query{Text: "合成"})
		must(t, e)
		for _, h := range f.Hits {
			if h.Node == proposal(p) && (h.State == Adopted) != strings.HasPrefix(c.want, Adopted) {
				t.Errorf("%s: %+v", c.name, h)
			}
		}
		v = d.see(t, refs.Study{ID: t01.ID})
		if len(v.nodes) != 0 || v.tells("adoptions/adopt-old") != c.elsewhere {
			t.Errorf("%s, in the real study: %d nodes, %+v", c.name, len(v.nodes), v.Problems)
		}
	}
	// Nothing is left to tell which of the two it is.
	old.Proposal, old.Run = "p-gone", "r-gone"
	raw, e := json.Marshal(old)
	must(t, e)
	must(t, os.WriteFile(name, raw, 0600))
	if v := d.see(t, t01); v.nodes[Key{Run, "r-gone"}].state != Unknown || !v.tells("adoptions/adopt-old") || v.nodes[run].state != Open {
		t.Errorf("it says which study, and nothing bears it out: %+v", v.Problems)
	}
	edit(t, name, func(m map[string]any) { delete(m, "synthetic") })
	for _, s := range []refs.Study{t01, {ID: t01.ID}} {
		if v := d.see(t, s); v.nodes[Key{Run, "r-gone"}] == nil || v.nodes[Key{Run, "r-gone"}].state != Unknown || !v.tells("adoptions/adopt-old") || s == t01 && v.nodes[run].state != Open {
			t.Errorf("%v: %+v", s, v.Problems)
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
	// The receipts of all runs lie beside them.
	receipts := d.runs + "/RECEIPTS.jsonl"
	raw, e := os.ReadFile(receipts)
	must(t, e)
	agrees := func(when string, damaged bool) *View {
		t.Helper()
		v := d.see(t, t01)
		fresh := &Tree{Root: d.Workspace(), Sources: []Source{&Records{Dispatcher: d.Dispatcher, Runs: d.runs, Library: d.from.Library}}}
		w, e := fresh.Open(t01)
		must(t, e)
		k := Key{Run, made}
		one, e := v.Summary(k)
		must(t, e)
		two, e := w.Summary(k)
		must(t, e)
		same(t, when, []any{v.Graph(), one, v.Problems}, []any{w.Graph(), two, w.Problems})
		if v.tells("runs/"+made) != damaged || v.tells("runs/"+d.base) {
			t.Errorf("%s: %+v", when, v.Problems)
		}
		return v
	}
	lines := strings.SplitAfter(string(raw), "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.Contains(line, `"run_id":"`+made+`"`) })
	must(t, os.WriteFile(receipts, []byte(strings.Join(lines, "")), 0600))
	agrees("its receipt is gone", true)
	must(t, os.WriteFile(receipts, raw, 0600))
	agrees("its receipt is back", false)
	kept = d.from.archives[made]
	must(t, os.WriteFile(receipts, append(raw, `{"type":"run","run_id":"another"}`+"\n"...), 0600))
	agrees("a receipt of another run", false)
	if d.from.archives[made] != kept {
		t.Error("verified again for the receipt of another run")
	}
	swap(t, d.runs+"/"+made+"/run.json")
	swap(t, d.work+"/proposals/"+p.ID+"/previews/1/preview.json")
	time.Sleep(tick + 100*time.Millisecond) // so that it is not read for being new
	if v := agrees("a reader that knew the files before", true); !v.tells("proposals/" + p.ID + "/previews") {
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
