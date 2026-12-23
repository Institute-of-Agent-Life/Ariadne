package decision

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	versionfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// The records of one result name who proposed it, who ran it and who decided,
// with the versions and what had been seen at that moment.
func TestHistory(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.view(t, f.base)
	p, run := f.result(t, f.base, "group", restore)
	f.view(t, run)
	r := f.adoption(p, run)
	r.Reason = "采纳的合成理由"
	r.Evidence = []record.Ref{{Kind: "run", ID: run}}
	x := f.decide(t, r)
	f.view(t, f.user)
	end := f.decide(t, f.withdrawal(x.ID))
	f.decide(t, f.choice(f.user, 0))
	h, e := History(f.Dispatcher, "run:"+run)
	must(t, e)
	var actions []string
	at := map[string]Entry{}
	for _, y := range h {
		actions = append(actions, y.Action)
		at[y.Action] = y
	}
	if !slices.Equal(actions, []string{"proposed", "previewed", "authorized", "ran", "adopt_exception", "withdraw"}) {
		t.Fatal(actions)
	}
	facts, e := f.Facts(run)
	must(t, e)
	ran := at["ran"]
	if ran.Run != run || ran.JobID == "" || ran.ExecutedBy == "" || ran.ProposedBy != "proposer" || ran.Outputs[0].SHA256 != facts.RunSHA256 || ran.Inputs[0].ID != p.ID {
		t.Fatalf("%+v", ran)
	}
	if y := at["authorized"]; y.DecidedBy != "authorizer" || y.Reason != "合成授权" || y.Inputs[1].Version != 1 || y.Status != "1/1" {
		t.Fatalf("%+v", y)
	}
	y := at["adopt_exception"]
	if y.ProposedBy != "proposer" || y.ExecutedBy != ran.ExecutedBy || y.DecidedBy != "decider" || y.Reason != r.Reason || y.Entry != record.EntryDecision || y.Status != "withdrawn" || y.WithdrawnBy != end.ID {
		t.Fatalf("%+v", y)
	}
	if y.Inputs[0].SHA256 != facts.RunSHA256 || y.Evidence[len(y.Evidence)-1].SHA256 == "" || len(y.Seen.Objects) != 2 || y.Seen.Objects[1].Run != run || y.Seen.Objects[1].RunSHA256 != facts.RunSHA256 {
		t.Fatalf("%+v", y)
	}
	if len(at["withdraw"].Seen.Objects) != 3 {
		t.Fatalf("%+v", at["withdraw"].Seen)
	}
	a, e := f.AdoptionHistory()
	must(t, e)
	for _, object := range []string{"adoption:" + a[0].ID, "proposal:" + p.ID, "decision:" + x.ID, "job:" + ran.JobID} {
		if o, e := History(f.Dispatcher, object); e != nil || len(o) != len(h) {
			t.Error(object, len(o), e)
		}
	}
	if o, e := History(f.Dispatcher, "mainline:t01@synthetic"); e != nil || len(o) != 1 || o[0].Run != f.user || len(o[0].Outputs) != 2 {
		t.Error(o, e)
	}
	for object, want := range map[string]error{"run:none": os.ErrNotExist, "decision:none": os.ErrNotExist, "colour:red": branch.ErrInvalid, "note:t01": branch.ErrInvalid, "note:t01/base/idea": branch.ErrInvalid, "mainline:t01": branch.ErrInvalid, "note:../x/y": branch.ErrInvalid} {
		if _, e := History(f.Dispatcher, object); !errors.Is(e, want) {
			t.Error(object, e)
		}
	}
	f.save(t, "user", "idea", "甲乙", 0)
	f.save(t, "base", "idea", "一二", 0)
	f.decide(t, f.withdrawal(f.log(t)[2].ID, 1))
	text := f.decide(t, f.passage("insert", 1, [2]int{0, 1}, [2]int{0, 0}))
	for _, object := range []string{"note:t01@synthetic/base/idea", "note:t01@synthetic/user/idea"} {
		if o, e := History(f.Dispatcher, object); e != nil || len(o) != 1 || o[0].Object.ID != text.ID {
			t.Error(object, o, e)
		}
	}
}

func names(list []Affected, kind string) (ids []string) {
	for _, x := range list {
		if x.Kind == kind {
			ids = append(ids, x.ID)
		}
	}
	return ids
}

// reaches checks what the declared flow of the study leads to. Only the estimate
// has to run again. The rest is what lies on the way.
func reaches(t *testing.T, g Group, detail string) {
	t.Helper()
	if !slices.Equal(g.Required, []Affected{{"estimate", "f-est", detail}}) || g.Untraceable {
		t.Fatalf("%+v", g.Required)
	}
	for _, want := range []Affected{{"aggregate", "f-agg", detail}, {"sample", "f-sample", detail}, {"coefficient", "x", detail}} {
		if !slices.Contains(g.Candidates, want) {
			t.Fatalf("%+v without %+v", g.Candidates, want)
		}
	}
}

// Each exception lists the estimates to run again, what was left out, and what
// was computed for it.
func TestImpactGroups(t *testing.T) {
	t.Parallel()
	f := setup(t)
	class := []string{"08-2025-03", other, unit, "08-2025-06"}
	p, run := f.result(t, f.base, "class", branch.Change{Lever: "restore", Add: class})
	v, e := f.ReadPreview(p.ID, 1)
	must(t, e)
	g := f.examine(t, f.adoption(p, run)).Groups
	if len(g) != len(class) {
		t.Fatal(len(g))
	}
	units, records := 0, 0
	for i, x := range g {
		if x.Cause.Key != class[i] || x.Cause.Lever != "restore" || x.Cause.Proposal != p.ID || !x.Previewed {
			t.Fatalf("%+v", x.Cause)
		}
		reaches(t, x, "未重算")
		if len(names(x.Candidates, "unit")) != len(v.NearMisses) {
			t.Fatalf("%+v", x.Candidates)
		}
		if u := names(x.Computed, "unit"); !slices.Equal(u, []string{class[i]}) {
			t.Fatal(class[i], u)
		}
		units++
		records += len(names(x.Computed, "record"))
	}
	if units != len(v.Units) || records != len(v.Records) || records == 0 {
		t.Fatal(units, len(v.Units), records, len(v.Records))
	}
	// A change of one lever for all is one cause.
	whole := f.propose(t, f.base, "batch", global)
	hold := f.deferral(whole)
	if g = f.examine(t, hold).Groups; len(g) != 1 || g[0].Previewed || len(g[0].Computed) != 0 || g[0].Cause.Old != "text" {
		t.Fatalf("%+v", g)
	}
	reaches(t, g[0], "未计算")
	w, e := f.Preview(whole.ID)
	must(t, e)
	if g = f.examine(t, hold).Groups; len(g) != 1 || !g[0].Previewed || len(names(g[0].Computed, "unit")) != len(w.Units) {
		t.Fatalf("%+v", g)
	}
	if g = f.examine(t, f.withdrawal(f.decide(t, hold).ID)).Groups; len(g) != 1 || !g[0].Cause.Leaves {
		t.Fatalf("%+v", g)
	}
	reaches(t, g[0], "未重算")
	// A mainline that carries the result shows the same causes.
	if v := f.examine(t, f.choice(run, 0)); len(v.Groups) != len(class) || v.Groups[0].Cause.Leaves {
		t.Fatalf("%+v", v.Groups)
	}
	f.decide(t, f.choice(run, 0))
	if v := f.examine(t, f.choice(f.base, 2)); len(v.Groups) != len(class) || !v.Groups[0].Cause.Leaves {
		t.Fatalf("%+v", v.Groups)
	}
	f.save(t, "user", "idea", "甲乙", 0)
	f.save(t, "base", "idea", "一二", 0)
	f.decide(t, f.withdrawal(f.log(t)[1].ID, 1))
	if g = f.examine(t, f.passage("insert", 1, [2]int{0, 1}, [2]int{0, 0})).Groups; len(g) != 1 || !slices.Equal(names(g[0].Computed, "note"), []string{"base/idea"}) || !slices.Equal(names(g[0].Candidates, "note"), []string{"user/idea"}) {
		t.Fatalf("%+v", g)
	}
}

// The history of a run names the preview that it rests on, not the others of the
// same proposal. A change whose base is gone leads nowhere that could be told.
func TestBoundHistory(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p := f.propose(t, f.base, "group", restore)
	authorized := f.authorize(t, p)
	_, e := f.Preview(p.ID)
	must(t, e)
	res, e := f.Run(authorized)
	must(t, e)
	previews := func(object string) (versions []int) {
		t.Helper()
		h, e := History(f.Dispatcher, object)
		must(t, e)
		for _, x := range h {
			if x.Action == "previewed" {
				versions = append(versions, x.Outputs[0].Version)
			}
		}
		return versions
	}
	if got := previews("run:" + res.Run); !slices.Equal(got, []int{1}) {
		t.Fatal(got)
	}
	if got := previews("proposal:" + p.ID); !slices.Equal(got, []int{1, 2}) {
		t.Fatal(got)
	}
	x := f.decide(t, f.deferral(f.propose(t, f.user, "batch", elsewhere)))
	file := f.runs + "/" + f.user + "/run.json"
	must(t, os.WriteFile(file, append(read(t, file), '\n'), 0600))
	for _, gone := range []bool{false, true} { // it is another run by now
		if gone {
			must(t, os.RemoveAll(f.runs+"/"+f.user))
		}
		g := f.examine(t, f.withdrawal(x.ID)).Groups
		if len(g) != 1 || !g[0].Untraceable || g[0].Previewed || len(g[0].Required)+len(g[0].Candidates) != 0 || g[0].Cause.Lever != "dedupe" {
			t.Fatalf("%+v", g)
		}
	}
	f.decide(t, f.withdrawal(x.ID))
	// Once the proposal is lost, nobody can tell who made it, wherever one asks.
	y := f.decide(t, f.adoption(p, res.Run))
	for _, lost := range []bool{false, true} {
		if lost {
			must(t, os.RemoveAll(f.work+"/proposals/"+p.ID))
		}
		for _, object := range []string{"run:" + res.Run, "decision:" + y.ID, "adoption:" + y.Outputs[0].ID} {
			h, e := History(f.Dispatcher, object)
			must(t, e)
			if (h[0].Action == "unverified") != lost || lost && len(h) != 2 || h[len(h)-1].Object.ID != y.ID {
				t.Errorf("%s: %+v", object, h)
			}
		}
	}
}

// A derived run from another workspace says how it was made, but not by whom.
func TestForeignRun(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, run := f.result(t, f.base, "group", restore)
	f.Close()
	f.work = t.TempDir()
	f.Dispatcher = nil
	f.open(t)
	x := f.decide(t, f.choice(run, 0))
	if x.ExecutedBy != record.Unknown {
		t.Fatalf("%+v", x)
	}
	if y := f.decide(t, f.choice(f.base, 2)); y.ExecutedBy != "" {
		t.Fatalf("%+v", y)
	}
	if h, e := History(f.Dispatcher, "run:"+run); e != nil || len(h) != 2 || h[0].Action != "unverified" || h[1].JobID != "" || h[1].ExecutedBy != record.Unknown || h[1].DecidedBy == "" {
		t.Fatal(h, e)
	}
}

// Two workspaces share the archive of runs, and gave proposals on the same run
// the same request id. The run of one says nothing about the proposal of the
// other.
func TestSameName(t *testing.T) {
	t.Parallel()
	f := setup(t)
	send := func(by string, c branch.Change) *branch.Proposal {
		t.Helper()
		p, e := f.Propose(branch.Input{RequestID: "shared", Base: branch.Base{Run: f.base}, Scope: "batch", Changes: []branch.Change{c}, Reason: "理由 " + by, Label: "合成", Purpose: "核对", CreatedBy: by})
		must(t, e)
		return p
	}
	theirs := send("theirs", global)
	res, e := f.Run(f.authorize(t, theirs))
	must(t, e)
	first, previewed := f.work, ""
	check := func(want string) {
		t.Helper()
		g := f.examine(t, f.choice(res.Run, 0)).Groups
		h, e := History(f.Dispatcher, "run:"+res.Run)
		must(t, e)
		if want == "" {
			if len(g) != 1 || !g[0].Untraceable || g[0].Previewed || g[0].Cause.New != "" || len(g[0].Computed) != 0 {
				t.Errorf("borrowed a change: %+v", g)
			}
			if len(h) != 1 || h[0].Action != "unverified" || h[0].ProposedBy != record.Unknown || h[0].ExecutedBy != record.Unknown || h[0].Run != res.Run || len(h[0].Evidence) != 0 {
				t.Errorf("borrowed a past: %+v", h)
			}
			return
		}
		if len(g) != 1 || g[0].Untraceable || !g[0].Previewed || g[0].Cause.New != want || len(g[0].Computed) == 0 {
			t.Errorf("%+v", g)
		}
		if len(h) != 4 || h[0].ProposedBy != "theirs" || h[1].Action != "previewed" {
			t.Fatalf("%+v", h)
		}
		previewed = h[1].Outputs[0].SHA256
	}
	check("all")
	f.work = t.TempDir()
	f.open(t)
	check("")
	ours := send("ours", branch.Change{Lever: "dedupe", Old: "text", New: "user"})
	if ours.ID != theirs.ID || ours.ContentSHA256 == theirs.ContentSHA256 {
		t.Fatal(ours.ID, theirs.ID)
	}
	_, e = f.Preview(ours.ID)
	must(t, e)
	check("")
	// A decision about our proposal is none about their run.
	f.decide(t, f.deferral(ours))
	check("")
	// The same proposal, and another preview of it.
	f.work = t.TempDir()
	f.open(t)
	_, e = f.Preview(send("theirs", global).ID)
	must(t, e)
	v, e := f.ReadPreview(theirs.ID, 1)
	must(t, e)
	replace := func() {
		dir := f.work + "/proposals/" + theirs.ID + "/previews/1/"
		must(t, os.WriteFile(dir+"preview.json", encode(v), 0600))
		must(t, os.WriteFile(dir+"complete", []byte(versionfs.Hash(encode(v))), 0600))
	}
	actions := func() (out []string) {
		h, e := History(f.Dispatcher, "run:"+res.Run)
		must(t, e)
		for _, x := range h {
			if out = append(out, x.Action); x.Action == "unverified" && (x.Object != record.Ref{Kind: "preview", ID: theirs.ID, Version: 1, SHA256: previewed} || x.Status != record.Unknown || len(x.Outputs) != 0) {
				t.Errorf("%+v", x)
			}
		}
		return out
	}
	groups := func(r Request, own bool) {
		t.Helper()
		if g := f.examine(t, r).Groups; len(g) != 1 || g[0].Cause.New != "all" || g[0].Previewed != own || (len(g[0].Computed) > 0) != own {
			t.Errorf("own %v: %+v", own, g)
		}
	}
	groups(f.choice(res.Run, 0), true)
	if got := actions(); !slices.Equal(got, []string{"proposed", "previewed"}) {
		t.Error(got)
	}
	v.UnchangedCount++
	replace()
	groups(f.choice(res.Run, 0), false)
	// The job tells that this workspace had computed the one of the run, too.
	if got := actions(); !slices.Equal(got, []string{"proposed", "unverified", "previewed"}) {
		t.Error("borrowed a preview", got)
	}
	// It still is a preview of this proposal, until it is one of another.
	groups(f.deferral(theirs), true)
	v.ContentSHA256 = ours.ContentSHA256
	replace()
	groups(f.deferral(theirs), false)
	f.work = first
	f.open(t)
	check("all")
}

// An earlier adoption came along with the archive into a workspace that has a
// proposal with the same name, reason and changes. Somebody else made that one.
func TestMigratedName(t *testing.T) {
	t.Parallel()
	f := setup(t)
	in := branch.Input{RequestID: "shared", Base: branch.Base{Run: f.base}, Selection: &branch.Reference{ID: f.selection(t, f.base, "c00650")}, Scope: "group", Changes: []branch.Change{restore}, Reason: "同一个理由", Label: "合成", Purpose: "核对", CreatedBy: "theirs"}
	theirs, e := f.Propose(in)
	must(t, e)
	res, e := f.Run(f.authorize(t, theirs))
	must(t, e)
	a, e := f.Adopt(theirs.ID, res.Run, "earlier")
	must(t, e)
	a.DecisionRequestID = ""
	selections := os.DirFS(f.work + "/selections")
	for _, by := range []string{"theirs", "ours"} {
		f.work = t.TempDir()
		must(t, os.CopyFS(f.work+"/selections", selections))
		f.open(t)
		in.CreatedBy = by
		p, e := f.Propose(in)
		must(t, e)
		if p.ID != theirs.ID || p.Reason != a.Reason || (p.ContentSHA256 == theirs.ContentSHA256) != (by == "theirs") {
			t.Fatal(by, p)
		}
		must(t, os.MkdirAll(f.work+"/adoptions", 0700))
		must(t, os.WriteFile(f.work+"/adoptions/"+a.ID+".json", encode(a), 0600))
		must(t, f.Transact(func(*branch.Dispatcher) error { return nil }))
		log := f.log(t)
		if len(log) != 1 {
			t.Fatal(by, log)
		}
		x, known := log[0], by == "theirs"
		if (x.ProposedBy == "theirs") != known || (x.ProposedBy == record.Unknown) == known || (x.Evidence != nil) != known || (x.Input("proposal").ID != "") != known || x.DecidedBy != "earlier" {
			t.Errorf("%s: %+v", by, x)
		}
		h, e := History(f.Dispatcher, "proposal:"+p.ID)
		must(t, e)
		if slices.ContainsFunc(h, func(y Entry) bool { return y.Object.ID == x.ID }) != known {
			t.Errorf("%s: %+v", by, h)
		}
	}
}

// Work was cut off after its grant was used up. Unless something shows that it
// started, nobody is said to have done it.
func TestUnprovenWork(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p := f.propose(t, f.base, "group", restore)
	for stage, proven := range map[string]bool{"consumed": false, "after-holder": true} {
		for _, op := range []string{"preview", "run"} {
			r := branch.Request{RequestID: f.id(op), Proposal: p.ID}
			if op == "run" {
				r = f.authorize(t, p)
			}
			c := f.start(t, order{Op: op, Kill: stage, Run: r})
			if line := c.says(t); line != "" {
				t.Fatal(stage, op, line)
			}
			c.Wait()
			var j *jobs.Job
			for end := time.Now().Add(60 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				must(t, f.Jobs().Recover())
				if j = f.job(t, r.RequestID); j.Terminal() {
					break
				} else if time.Now().After(end) {
					t.Fatalf("%+v", j)
				}
			}
			if j.Exec != "unverified" || j.Executed != proven || j.Receipt != nil {
				t.Fatalf("%s %s %+v", stage, op, j)
			}
			tell := func(want string) {
				t.Helper()
				for _, object := range []string{"proposal:" + p.ID, "job:" + j.ID} {
					h, e := History(f.Dispatcher, object)
					must(t, e)
					h = slices.DeleteFunc(h, func(x Entry) bool { return x.JobID != j.ID })
					if len(h) != 1 || h[0].Action != want || (h[0].ExecutedBy != "") != proven || len(h[0].Outputs) != 0 || h[0].Run != "" || h[0].ReusedFrom != "" {
						t.Errorf("%s %s, %s: %+v", stage, op, object, h)
					}
				}
			}
			if proven {
				tell(map[string]string{"preview": "previewed", "run": "ran"}[op])
				continue
			}
			tell("unverified")
			if op == "run" {
				must(t, f.Jobs().Resolve(j.ID, jobs.Resolution{Outcome: "abandoned"}))
				tell("requested") // by now it is known that it never ran
			}
		}
	}
}

// A result that is used again was computed once. What never ran is no run.
func TestReusedRun(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p := f.propose(t, f.base, "group", restore)
	r := f.authorize(t, p)
	opt := branch.RunOptions{Deterministic: true, Random: "none"}
	first, e := f.RunWithOptions(r, opt)
	must(t, e)
	origin := f.job(t, r.RequestID)
	r.RequestID = "again"
	opt.ReuseFrom, opt.Expected = origin.ID, origin.Conditions
	again, e := f.RunWithOptions(r, opt)
	must(t, e)
	if again.Run != first.Run || again.ReuseFrom != origin.ID {
		t.Fatal(again)
	}
	x := f.decide(t, f.deferral(p))
	if _, e = f.PreviewRequest("refused", p.ID); !errors.Is(e, jobs.ErrHeld) {
		t.Fatal(e)
	}
	f.decide(t, f.withdrawal(x.ID))
	for _, object := range []string{"run:" + first.Run, "proposal:" + p.ID, "job:" + again.JobID} {
		h, e := History(f.Dispatcher, object)
		must(t, e)
		by := map[string][]Entry{}
		for _, x := range h {
			by[x.Action] = append(by[x.Action], x)
		}
		if n := by["ran"]; len(n) != 1 || n[0].JobID != origin.ID || n[0].ReusedFrom != "" || n[0].ExecutedBy == "" {
			t.Errorf("%s ran: %+v", object, n)
		}
		if n := by["reused"]; len(n) != 1 || n[0].JobID != again.JobID || n[0].ReusedFrom != origin.ID || n[0].At <= by["ran"][0].At || n[0].Run != first.Run || n[0].ExecutedBy != "" {
			t.Errorf("%s reused: %+v", object, n)
		}
		if n := by["authorized"]; len(n) != 1 || n[0].Status != "1/1" {
			t.Errorf("%s authorized: %+v", object, n)
		}
		if n := by["previewed"]; len(n) != 1 || n[0].Status != "succeeded" {
			t.Errorf("%s previewed: %+v", object, n)
		}
		if n := by["requested"]; len(n) != map[bool]int{true: 1}[strings.HasPrefix(object, "proposal")] {
			t.Errorf("%s requested: %+v", object, n)
		}
	}
	// Running it once more is another execution.
	a, e := f.Authorize("authorizer", "合成授权", []branch.Item{{Proposal: p.ID, Version: 1}}, 1)
	must(t, e)
	second, e := f.RunWithOptions(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "rerun", RequestedBy: "authorizer"}, branch.RunOptions{Deterministic: true, Random: "none", Rerun: true})
	must(t, e)
	h, e := History(f.Dispatcher, "proposal:"+p.ID)
	must(t, e)
	n := 0
	for _, x := range h {
		if x.Action == "ran" {
			n++
		}
	}
	if second.Run == first.Run || n != 2 {
		t.Fatal(second, n)
	}
	// Nobody can check any more what was used again, and then the job names a run
	// that it had nothing to do with.
	unproven := func(when string) {
		for _, object := range []string{"proposal:" + p.ID, "job:" + again.JobID} {
			h, e := History(f.Dispatcher, object)
			must(t, e)
			if len(h) == 0 || h[0].Action != "proposed" || h[0].Object.ID != p.ID || slices.ContainsFunc(h, func(x Entry) bool { return x.Action == record.Mainline }) {
				t.Errorf("%s, %s: %+v", when, object, h)
			}
			h = slices.DeleteFunc(h, func(x Entry) bool { return x.JobID != again.JobID })
			if len(h) != 1 || h[0].Action != "unverified" || h[0].ReusedFrom != "" || h[0].Run != "" || len(h[0].Outputs) != 0 || h[0].ExecutedBy != "" {
				t.Errorf("%s, %s: %+v", when, object, h)
			}
		}
	}
	j := f.job(t, r.RequestID)
	f.decide(t, f.choice(f.user, 0))
	must(t, os.RemoveAll(f.runs+"/"+first.Run))
	unproven("the run is gone")
	wrong, e := f.Pin(record.Ref{Kind: "run", ID: f.user})
	must(t, e)
	j.Receipt.Run, j.Receipt.RunSHA256 = wrong.ID, wrong.SHA256
	must(t, os.WriteFile(f.work+"/jobs/"+j.ID+"/job.json", encode(j), 0600))
	unproven("another run")
}
