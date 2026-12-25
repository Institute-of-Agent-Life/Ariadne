package decision

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	versionfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// An adoption that is cut off anywhere becomes one decision, with what had been
// seen when it was made. It can be withdrawn and made again. The command line has
// the same test for the other entries.
func TestInterruptedAdoption(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	f.view(t, f.base)
	for i, stage := range []string{"decision-intent", "decision-output", "decision-recorded", "decision-indexed"} {
		r := f.adoption(p, run)
		r.PreviewSHA256 = f.examine(t, r).SHA256
		f.cut(stage)
		if _, e := Decide(f.Dispatcher, r); !errors.Is(e, errCut) {
			t.Fatal(stage, e)
		}
		f.open(t)
		f.view(t, run)
		for range 2 {
			_, e := Decide(f.Dispatcher, r)
			must(t, e)
		}
		x := f.log(t).Find(record.ID(r.RequestID))
		if x == nil || x.Entry != record.EntryDecision || *x.PreviewSHA256 != r.PreviewSHA256 {
			t.Fatalf("%s %+v", stage, x)
		}
		if x.Seen.Events != int64(i+1) || x.Seen.Objects[0].Run != f.base || len(x.Seen.Objects) != min(i+1, 2) {
			t.Fatalf("%s: what had been seen was computed again: %+v", stage, x.Seen)
		}
		now := f.log(t).Effective()
		if n := len(slices.DeleteFunc(now, func(d record.Decision) bool { return d.Kind != record.AdoptException })); n != 1 {
			t.Fatal(stage, n, "adoptions in force")
		}
		list, e := f.Adoptions()
		must(t, e)
		if len(list) != 1 || list[0].Status != "adopted" || list[0].DecisionRequestID != r.RequestID {
			t.Fatalf("%s %+v", stage, list)
		}
		if index := read(t, f.work+"/http-requests/decision/"+r.RequestID+".json"); !bytes.Contains(index, []byte(`"complete":true`)) {
			t.Fatal(stage, string(index))
		}
		f.decide(t, f.withdrawal(x.ID))
		if list, e = f.Adoptions(); e != nil || len(list) != 0 {
			t.Fatal(stage, "still adopted", list, e)
		}
	}
	all, e := f.AdoptionHistory()
	must(t, e)
	if len(all) != 4 {
		t.Fatal(len(all), "adoptions on record")
	}
}

type shelf map[string][]byte

func shelved(x branch.Source) string { return string(encode(x)) }
func (s shelf) Open(x branch.Source) ([]byte, string, refs.Study, error) {
	b := s[shelved(x)]
	return b, versionfs.Hash(b), refs.Study{ID: "t04", Synthetic: true}, nil
}

// A decision about a proposal with other inputs lists what its preview lists: the
// same steps, and every row of the three tables that differs in any column.
func TestReplacedInputs(t *testing.T) {
	t.Parallel()
	const panel, notices, pipeline = "data/panel.csv", "data/notices.csv", "scripts/pipeline.py"
	moved := [3]string{notices, "n0003,a01-2025-01,", "n0003,a01-2025-02,"}
	for name, cases := range map[string]map[string]struct {
		change [3]string // a file, what it says, and what it says now
		listed []string  // rows that have to be there, with some of their fields
	}{
		"linked": {
			"panel":  {[3]string{panel, "a01-2025-01,a01,2025-01,8.7229786", "a01-2025-01,a01,2025-01,"}, []string{"sample a01-2025-01 removed：unit a01-2025-01 → —"}},
			"unit":   {moved, []string{"record n0003 moved：", "unit a01-2025-01 → a01-2025-02", "group a01-2025-01/g", " → a01-2025-02/g"}},
			"script": {[3]string{pipeline, "month=row[\"month\"], x=100*num/den", "month=row[\"month\"], x=50*num/den"}, []string{"unit a01-2025-01 x "}},
		},
		// Nothing declared leads from the sample to the estimate here.
		"unlinked": {"unit": {moved, []string{"record n0003 moved："}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tmp := t.TempDir()
			examples := tmp + "/src/"
			must(t, os.CopyFS(examples, os.DirFS("../../examples/p06-app")))
			if name == "unlinked" {
				old := read(t, examples+"t04.lineage.json")
				var x map[string]any
				must(t, json.Unmarshal(old, &x))
				flow := x["flow"].(map[string]any)
				n := len(flow["edges"].([]any))
				flow["edges"] = slices.DeleteFunc(flow["edges"].([]any), func(e any) bool { return e.(map[string]any)["id"] == "fe-5" })
				if len(flow["edges"].([]any)) != n-1 {
					t.Fatal("fixture mismatch")
				}
				next := encode(x)
				manifest := bytes.Replace(read(t, examples+"A.manifest.json"), []byte(versionfs.Hash(old)), []byte(versionfs.Hash(next)), 1)
				must(t, os.WriteFile(examples+"t04.lineage.json", next, 0600))
				must(t, os.WriteFile(examples+"A.manifest.json", manifest, 0600))
			}
			f := &fixture{runs: tmp + "/runs", work: tmp + "/work"}
			line, code, e := baseline.Run(examples+"A.manifest.json", f.runs)
			if e != nil || code != 0 {
				t.Fatal(line, e)
			}
			f.base = strings.Fields(line)[1]
			must(t, os.Mkdir(f.work, 0700))
			f.open(t)
			t.Cleanup(func() { f.Close() })
			source := shelf{}
			f.Inputs = source
			for request, tc := range cases {
				file, raw := tc.change[0], read(t, examples+tc.change[0])
				if bytes.Count(raw, []byte(tc.change[1])) != 1 {
					t.Fatal("fixture mismatch", file)
				}
				data := bytes.Replace(raw, []byte(tc.change[1]), []byte(tc.change[2]), 1)
				r := branch.Replace{Path: file, Role: "input", Old: versionfs.Hash(raw), SHA256: versionfs.Hash(data)}
				if r.Source.Output = (&branch.Archived{Run: refs.Ref{Study: refs.Study{ID: "t04", Synthetic: true}, Kind: "run", ID: f.base, SHA256: strings.Repeat("a", 64)}, Path: "out/" + r.SHA256}); file == pipeline {
					r.Role, r.Source = "script", branch.Source{Script: &branch.ScriptSource{Upload: r.SHA256}}
				}
				source[shelved(r.Source)] = data
				p, e := f.Propose(branch.Input{RequestID: "inputs-" + request, Base: branch.Base{Run: f.base}, Scope: "inputs", Reason: "合成提案理由", Label: "合成", Purpose: "核对", CreatedBy: "proposer", Replace: []branch.Replace{r}})
				must(t, e)
				if p.Code != nil {
					f.granted(t, p)
				}
				for _, previewed := range []bool{false, true} {
					v := &branch.Preview{}
					if previewed {
						v, e = f.Preview(p.ID)
						must(t, e)
					}
					f.sameAsPreview(t, p, v, previewed, name == "linked", tc.listed)
				}
			}
		})
	}
}

// sameAsPreview compares the groups of a decision with the preview of its proposal.
func (f *fixture) sameAsPreview(t *testing.T, p *branch.Proposal, v *branch.Preview, previewed, linked bool, listed []string) {
	t.Helper()
	r := f.deferral(p)
	r.Study = record.Study{ID: "t04", Synthetic: true}
	groups := f.examine(t, r).Groups
	if len(groups) == 0 {
		t.Fatal(p.RequestID, "no groups")
	}
	for _, g := range groups {
		var steps, want, rows, differ []string
		for _, a := range append(slices.Clone(g.Required), g.Candidates...) {
			steps = append(steps, a.ID+" "+a.Detail)
		}
		if at := slices.ContainsFunc(steps, func(s string) bool { return strings.HasPrefix(s, "x ") }); at != linked || linked == (len(g.Required) == 0) || g.Untraceable == linked || g.Previewed != previewed {
			t.Errorf("%s: %+v", p.RequestID, g)
		}
		if !linked && !slices.ContainsFunc(steps, func(s string) bool { return strings.HasPrefix(s, "f-sample ") }) {
			t.Error("the known steps are gone", steps)
		}
		if strings.HasSuffix(p.RequestID, "panel") && slices.ContainsFunc(steps, func(s string) bool { return strings.HasPrefix(s, "f-agg ") }) {
			t.Error("the panel does not reach the shares", steps)
		}
		if !previewed {
			continue
		}
		for _, d := range v.Downstream {
			want = append(want, d.ID+" "+d.Status)
		}
		shown := ""
		for _, a := range g.Computed {
			if a.Detail == "" {
				t.Error(p.RequestID, "nothing is said about", a.ID)
			}
			rows = append(rows, a.Kind+" "+a.ID)
			shown += a.Kind + " " + a.ID + " " + a.Detail + "\n"
		}
		for _, c := range v.DataChanges {
			if kind := map[string]string{"membership": "record", "unit": "unit", "sample": "sample"}[c.Level]; kind != "" {
				differ = append(differ, kind+" "+c.Key)
			}
		}
		for _, list := range [][]string{steps, want, rows, differ} {
			slices.Sort(list)
		}
		if !slices.Equal(steps, want) || !slices.Equal(rows, differ) {
			t.Errorf("%s: %+v\n%v\n%v\n%v\n%v", p.RequestID, g.Cause, steps, want, rows, differ)
		}
		for _, text := range listed {
			if !strings.Contains(shown, text) {
				t.Errorf("%s: %q is not listed\n%s", p.RequestID, text, shown)
			}
		}
	}
}

// granted lets the researcher preview a proposal with other scripts.
func (f *fixture) granted(t *testing.T, p *branch.Proposal) {
	t.Helper()
	v, e := baseline.OpenVerified(f.runs + "/" + f.base)
	must(t, e)
	defer v.Close()
	o, scripts := policy.Object{Study: "t04", Synthetic: jobs.Synthetic, BaseRunSHA256: v.RunSHA256(), Scopes: []string{p.Scope}}, map[string]string{}
	for _, x := range v.Record.Files {
		if x.Role == "script" {
			scripts[x.Path] = x.SHA256
		}
	}
	raw, e := branch.ReadChange(f.Workspace(), p.Code.ID)
	must(t, e)
	o, e = policy.ChangedObject(o, scripts, raw)
	must(t, e)
	must(t, policy.Publish(f.Jobs(), policy.Policy{Study: "t04", Synthetic: jobs.Synthetic, Grants: []policy.Grant{{ID: "view", Fingerprint: policy.Local(), Action: "preview", Object: o, ExpiresAt: time.Now().Add(time.Hour)}}}, true, 0))
}

// The same content with the same id through the other of the two entries that take
// a preview is another request, however far the first one got.
func TestOtherEntry(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	for i, stage := range []string{"indexed", "decision-intent", "decision-indexed", ""} {
		for _, entries := range [][2]string{{record.EntryDecision, record.EntryCLI}, {record.EntryCLI, record.EntryDecision}} {
			r := f.adoption(p, run)
			r.PreviewSHA256, r.Entry = f.examine(t, r).SHA256, entries[0]
			other := r
			other.Entry = entries[1]
			index := f.work + "/" + record.IndexFile("decision", r.RequestID)
			if f.cut(stage); stage == "indexed" {
				f.cut("decision-intent")
			}
			if _, e := Decide(f.Dispatcher, r); stage != "" && !errors.Is(e, errCut) || stage == "" && e != nil {
				t.Fatal(stage, e)
			}
			f.open(t)
			if stage == "indexed" { // nothing but the index was written yet
				must(t, os.Remove(f.work+"/decisions/intents/"+r.RequestID+".json"))
				must(t, os.Remove(f.work+"/decisions/.tmp-open"))
			}
			before := read(t, index)
			for range 2 {
				if _, e := Decide(f.Dispatcher, other); !errors.Is(e, branch.ErrConflict) || errors.As(e, new(*Stale)) {
					t.Error(stage, entries, e)
				}
			}
			if stage == "indexed" && !bytes.Equal(read(t, index), before) {
				t.Error(entries, "the index was changed")
			}
			x, e := Decide(f.Dispatcher, r)
			must(t, e)
			if x.Entry != entries[0] || x.ID != record.ID(r.RequestID) {
				t.Errorf("%s %v %+v", stage, entries, x)
			}
			f.decide(t, f.withdrawal(x.ID))
		}
		if n := len(f.log(t)); n != 4*(i+1) {
			t.Fatal(stage, n)
		}
	}
}

func TestMalformed(t *testing.T) {
	f := &fixture{}
	for name, change := range map[string]func(*Request){
		"nobody":     func(r *Request) { r.By = " " },
		"no reason":  func(r *Request) { r.Reason = "" },
		"no study":   func(r *Request) { r.Study.ID = "../x" },
		"no content": func(r *Request) { r.Withdraw = nil },
		"two":        func(r *Request) { r.Hold = &Hold{} },
		"other kind": func(r *Request) { r.Kind = record.Mainline },
		"no kind":    func(r *Request) { r.Kind = "" },
	} {
		r := f.withdrawal("dec-x")
		change(&r)
		r.PreviewSHA256 = strings.Repeat("0", 64)
		if _, e := Examine(nil, r); !errors.Is(e, branch.ErrInvalid) {
			t.Error(name, e)
		}
		if _, e := Decide(nil, r); !errors.Is(e, branch.ErrInvalid) {
			t.Error(name, e)
		}
	}
}

func TestAdoptionRequests(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	r := f.adoption(p, run)
	if _, e := Decide(f.Dispatcher, r); !errors.Is(e, branch.ErrInvalid) {
		t.Fatal("decided without a preview", e)
	}
	r.PreviewSHA256 = f.examine(t, r).SHA256
	x, e := Decide(f.Dispatcher, r)
	must(t, e)
	other := r
	other.Reason = "另一个理由"
	if _, e = Decide(f.Dispatcher, other); !errors.Is(e, branch.ErrConflict) {
		t.Fatal("one request with two contents", e)
	}
	if _, e = f.AdoptRequest(r.RequestID, p.ID, run, "decider"); !errors.Is(e, branch.ErrConflict) {
		t.Fatal("one request through two entries", e)
	}
	foreign := f.adoption(p, run)
	foreign.Study.Synthetic = false
	if _, e = Examine(f.Dispatcher, foreign); e == nil {
		t.Fatal("decided for another study")
	}
	_, e = f.AdoptRequest("first", p.ID, run, "decider")
	must(t, e)
	late := f.adoption(p, run)
	late.RequestID = "first"
	late.PreviewSHA256 = f.examine(t, late).SHA256
	if _, e = Decide(f.Dispatcher, late); !errors.Is(e, branch.ErrConflict) || errors.As(e, new(*Stale)) {
		t.Fatal("one request through two entries", e)
	}
	for name, ref := range map[string]record.Ref{"missing": {Kind: "run", ID: "none"}, "changed": {Kind: "run", ID: run, SHA256: strings.Repeat("0", 64)}, "outside": {Kind: "note", File: "dispatch.lock", Version: 1}} {
		bad := f.adoption(p, run)
		bad.Evidence = []record.Ref{ref}
		if _, e = Examine(f.Dispatcher, bad); !errors.Is(e, branch.ErrInvalid) {
			t.Error(name, e)
		}
	}
	if _, e = Examine(f.Dispatcher, f.withdrawal(x.ID, 1)); !errors.Is(e, branch.ErrInvalid) {
		t.Fatal("an exception has no version to go back to", e)
	}
	back := f.withdrawal(x.ID)
	end := f.decide(t, back)
	if _, e = Examine(f.Dispatcher, f.withdrawal(end.ID)); !errors.Is(e, ErrFinal) {
		t.Fatal("withdrew a withdrawal", e)
	}
	if _, e = Examine(f.Dispatcher, f.withdrawal(x.ID)); !errors.Is(e, branch.ErrConflict) {
		t.Fatal("withdrew twice", e)
	}
	if _, e = Examine(f.Dispatcher, f.withdrawal("dec-none")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	if len(f.log(t)) != 3 {
		t.Fatal(f.log(t))
	}
}

// Taking back the exception of one group leaves everything else as it was.
func TestWithdrawException(t *testing.T) {
	t.Parallel()
	f := setup(t)
	whole := f.propose(t, f.base, "batch", global)
	_, e := f.Preview(whole.ID)
	must(t, e)
	p, run := f.result(t, f.base, "group", restore)
	x := f.decide(t, f.adoption(p, run))
	a, e := f.Adoptions()
	must(t, e)
	before := files(t, f.runs, f.work+"/adoptions", f.work+"/decisions", f.work+"/proposals", f.work+"/jobs", f.work+"/authorizations")
	costs := func() map[string]int64 {
		out := map[string]int64{}
		list, e := f.Jobs().Jobs("")
		must(t, e)
		for _, j := range list {
			out[j.ID+j.CostState] = j.Cost
		}
		return out
	}
	spent := costs()
	back := f.withdrawal(x.ID)
	back.Reason = "撤回的合成理由"
	seen := f.examine(t, back)
	if len(seen.Content.Withdraw.NotCarried) != 1 || seen.Content.Withdraw.NotCarried[0].ID != a[0].ID || !seen.Groups[0].Cause.Leaves || seen.Groups[0].Cause.Key != unit {
		t.Fatalf("%+v", seen)
	}
	end := f.decide(t, back)
	kept(t, before, files(t, f.runs, f.work+"/adoptions", f.work+"/decisions", f.work+"/proposals", f.work+"/jobs", f.work+"/authorizations"))
	if !reflect.DeepEqual(spent, costs()) {
		t.Fatal("costs changed")
	}
	all, e := f.AdoptionHistory()
	must(t, e)
	if len(all) != 1 || all[0].WithdrawnBy != end.ID || all[0].Reason != p.Reason || all[0].Effective() || all[0].Proposal == whole.ID {
		t.Fatalf("%+v", all)
	}
	if states, e := List(f.Dispatcher, study); e != nil || len(states) != 2 || states[0].Reason != "合成理由" || states[0].WithdrawnBy != end.ID || states[1].Reason != back.Reason {
		t.Fatal(states, e)
	}
	old, next := lineage.Open(filepath.Join(f.runs, f.base)), lineage.Open(filepath.Join(f.runs, run))
	for key, changed := range map[string]bool{unit: true, other: false, "01-2025-05": false} {
		u, e := old.Unit(key)
		must(t, e)
		v, e := next.Unit(key)
		must(t, e)
		same := reflect.DeepEqual(u.Denominator.Members, v.Denominator.Members) && u.Denominator.Value == v.Denominator.Value && u.Numerator.Value == v.Numerator.Value
		if same == changed {
			t.Error(key, u.Denominator, v.Denominator)
		}
	}
	f.decide(t, f.adoption(p, run))
	if a, e = f.Adoptions(); e != nil || len(a) != 1 || a[0].ID == all[0].ID {
		t.Fatal("not adopted again", a, e)
	}
}

// Work on the proposal that came since the preview of a withdrawal is news. It
// goes on beside the withdrawal once the researcher has seen it.
func TestWithdrawUnderWork(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	x := f.decide(t, f.adoption(p, run))
	r := f.withdrawal(x.ID)
	r.PreviewSHA256 = f.examine(t, r).SHA256
	child := f.start(t, order{Op: "preview", Stage: "before-lock", Run: branch.Request{RequestID: "queued", Proposal: p.ID}})
	child.ready(t)
	var stale *Stale
	if _, e := Decide(f.Dispatcher, r); !errors.Is(e, branch.ErrConflict) || !errors.As(e, &stale) {
		t.Fatal(e)
	}
	if w := stale.Preview.Work; len(w) != 1 || w[0].Job != jobs.ID("queued") || w[0].Effect != "continue" {
		t.Fatalf("%+v", w)
	}
	if a, e := f.Adoptions(); e != nil || len(a) != 1 || len(f.log(t)) != 1 {
		t.Fatal("withdrawn", a, e)
	}
	r.PreviewSHA256 = stale.Preview.SHA256
	_, e := Decide(f.Dispatcher, r)
	must(t, e)
	child.proceed(t)
	if line := child.says(t); line != "done" {
		t.Fatal(line)
	}
}

// Of two adoptions that contradict each other only one applies, and only one
// that applies can stand in the way.
func TestUndetermined(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	first := f.decide(t, f.adoption(p, run))
	q, back := f.result(t, run, "group", branch.Change{Lever: "restore", Base: []string{unit}, Remove: []string{unit}})
	r := f.adoption(q, back)
	if v := f.examine(t, r); v.Status != "undetermined" || len(v.Conflicts) != 1 {
		t.Fatal(v.Status, v.Conflicts)
	}
	open := f.decide(t, r)
	effective := func() (ids []string) {
		all, e := f.AdoptionHistory()
		must(t, e)
		for _, a := range all {
			if a.Effective() {
				ids = append(ids, a.Run)
			}
		}
		return ids
	}
	if now := effective(); !slices.Equal(now, []string{run}) {
		t.Fatal("an undetermined adoption applies", now)
	}
	f.decide(t, f.withdrawal(first.ID))
	first = f.decide(t, f.adoption(p, run))
	if now := effective(); !slices.Equal(now, []string{run}) {
		t.Fatal("an undetermined adoption stands in the way", now)
	}
	f.decide(t, f.withdrawal(open.ID))
	f.decide(t, f.withdrawal(first.ID))
	f.decide(t, f.adoption(q, back))
	if now := effective(); !slices.Equal(now, []string{back}) {
		t.Fatal("a withdrawn adoption still conflicts", now)
	}
}

// Adoptions from before decisions existed get one each, the first time that
// somebody holds the lock.
func TestMigration(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	a, e := f.Adopt(p.ID, run, "earlier")
	must(t, e)
	old := *a
	old.DecisionRequestID = ""
	for _, dir := range []string{"decisions", "http-requests/adoption"} {
		must(t, os.RemoveAll(f.work+"/"+dir))
	}
	must(t, os.WriteFile(f.work+"/adoptions/"+a.ID+".json", encode(old), 0600))
	f.view(t, run)
	f.cut("decision-intent")
	if e = f.Transact(func(*branch.Dispatcher) error { return nil }); !errors.Is(e, errCut) {
		t.Fatal(e)
	}
	f.open(t)
	// Any holder of the lock completes it, also one that knows nothing of runs.
	must(t, f.Jobs().Locked(func() error { return nil }))
	for range 2 {
		must(t, f.Transact(func(*branch.Dispatcher) error { return nil }))
	}
	log := f.log(t)
	if len(log) != 1 || log[0].Entry != record.EntryMigrated || log[0].Seen != nil || log[0].PreviewSHA256 != nil || log[0].At != a.At || log[0].DecidedBy != "earlier" || log[0].Output("adoption").ID != a.ID {
		t.Fatalf("%+v", log)
	}
	var raw map[string]any
	must(t, json.Unmarshal(read(t, f.work+"/"+record.Path(log[0].ID)), &raw))
	if v, ok := raw["seen"]; !ok || v != nil {
		t.Fatal(raw)
	}
	if !bytes.Equal(read(t, f.work+"/adoptions/"+a.ID+".json"), encode(old)) {
		t.Fatal("the old adoption was rewritten")
	}
	f.decide(t, f.withdrawal(log[0].ID))
	if list, e := f.Adoptions(); e != nil || len(list) != 0 {
		t.Fatal(list, e)
	}
	// The first one does not keep others from getting theirs.
	old.ID = "adopt-zz"
	must(t, os.WriteFile(f.work+"/adoptions/adopt-zz.json", encode(old), 0600))
	must(t, f.Transact(func(*branch.Dispatcher) error { return nil }))
	if log = f.log(t); len(log) != 3 || log.Made("adoption", old.ID) == nil {
		t.Fatalf("%+v", log)
	}
}

// The adoption of one place authorizes nothing in another.
func TestSeparateAuthorization(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	second := f.propose(t, f.base, "class", branch.Change{Lever: "restore", Add: []string{"08-2025-03", other, unit, "08-2025-06"}})
	v, e := f.Preview(second.ID)
	must(t, e)
	f.decide(t, f.adoption(p, run))
	if _, e = f.Run(branch.Request{Proposal: second.ID, RequestID: "unauthorized"}); !errors.Is(e, branch.ErrUnauthorized) {
		t.Fatal(v.Version, e)
	}
	if _, e = f.Jobs().Get(jobs.ID("unauthorized")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
}

// Part of what an adoption rested on is gone, or the adoption and its decision do
// not fit. What the adoption itself tells is enough to decide on it. Anything
// less is refused, and never passed over.
func TestLostRecords(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	_, back := f.result(t, run, "group", branch.Change{Lever: "restore", Base: []string{unit}, Remove: []string{unit}})
	opposite := f.adoption(p, back)
	facts, e := f.Facts(back)
	must(t, e)
	opposite.Exception.Proposal = facts.Origin.Proposal
	a, e := f.Adopt(p.ID, run, "earlier")
	must(t, e)
	f.Close()
	whole := f.work
	const file = "/adoptions/"
	earlier := func(t *testing.T, change func(*branch.Adoption)) {
		x := *a
		x.DecisionRequestID = ""
		change(&x)
		for _, dir := range []string{"/decisions", "/http-requests/adoption"} {
			must(t, os.RemoveAll(f.work+dir))
		}
		must(t, os.WriteFile(f.work+file+a.ID+".json", encode(x), 0600))
	}
	same := func(*branch.Adoption) {}
	for name, c := range map[string]struct {
		lose    func(*testing.T)
		by, ran string // who proposed and who ran it, if there is a decision
	}{
		"nothing":      {func(t *testing.T) { earlier(t, same) }, "proposer", policy.Local()},
		"the proposal": {func(t *testing.T) { earlier(t, same); must(t, os.RemoveAll(f.work+"/proposals/"+p.ID)) }, record.Unknown, policy.Local()},
		"the job": {func(t *testing.T) {
			earlier(t, same)
			for _, x := range []string{"/jobs", "/events.jsonl", "/active"} {
				must(t, os.RemoveAll(f.work+x))
			}
		}, "proposer", record.Unknown},
		"the run": {func(t *testing.T) { earlier(t, same); must(t, os.RemoveAll(f.runs+"/"+run)) }, record.Unknown, record.Unknown},
		// The names are there, but they are of something else.
		"another proposal": {func(t *testing.T) { earlier(t, func(x *branch.Adoption) { x.Reason += "。" }) }, record.Unknown, policy.Local()},
		"another run":      {func(t *testing.T) { earlier(t, func(x *branch.Adoption) { x.RunSHA256 = strings.Repeat("0", 64) }) }, record.Unknown, record.Unknown},
		"who adopted":      {func(t *testing.T) { earlier(t, func(x *branch.Adoption) { x.By = "" }) }, "", ""},
		"which content":    {func(t *testing.T) { earlier(t, func(x *branch.Adoption) { x.RunSHA256 = "" }) }, "", ""},
		"when":             {func(t *testing.T) { earlier(t, func(x *branch.Adoption) { x.At = "earlier" }) }, "", ""},
		"the decision":     {func(t *testing.T) { must(t, os.Remove(f.work+"/"+record.Path(record.ID(a.DecisionRequestID)))) }, "", ""},
		"the decision and its promise": {func(t *testing.T) {
			for _, x := range []string{record.Path(record.ID(a.DecisionRequestID)), "decisions/intents/" + a.DecisionRequestID + ".json"} {
				must(t, os.Remove(f.work+"/"+x))
			}
		}, "", ""},
		"the adoption": {func(t *testing.T) { must(t, os.Remove(f.work+file+a.ID+".json")) }, "", ""},
		"what was adopted": {func(t *testing.T) {
			x := *a
			x.Reason += "。"
			must(t, os.WriteFile(f.work+file+a.ID+".json", encode(x), 0600))
		}, "", ""},
		"what was adopted earlier": {func(t *testing.T) {
			earlier(t, same)
			d, e := branch.Open(f.runs, f.work)
			must(t, e)
			must(t, d.Transact(func(*branch.Dispatcher) error { return nil }))
			d.Close()
			x := *a
			x.DecisionRequestID = ""
			x.Reason += "。"
			must(t, os.WriteFile(f.work+file+a.ID+".json", encode(x), 0600))
		}, "", ""},
		"the shape of it": {func(t *testing.T) { must(t, os.WriteFile(f.work+file+a.ID+".json", []byte("{"), 0600)) }, "", ""},
		"which decision it is": {func(t *testing.T) {
			x := *a
			x.DecisionRequestID = "none"
			must(t, os.WriteFile(f.work+file+a.ID+".json", encode(x), 0600))
		}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			f.work = t.TempDir()
			must(t, os.CopyFS(f.work, os.DirFS(whole)))
			runs := f.runs
			f.runs = t.TempDir()
			must(t, os.CopyFS(f.runs, os.DirFS(runs)))
			defer func() { f.runs = runs }()
			c.lose(t)
			before := files(t, f.work+"/adoptions")
			f.Dispatcher = nil
			f.open(t)
			defer f.Close()
			for range 2 {
				must(t, f.Transact(func(*branch.Dispatcher) error { return nil }))
			}
			kept(t, before, files(t, f.work+"/adoptions"))
			all, e := f.AdoptionHistory()
			if c.by == "" {
				if !errors.Is(e, record.ErrDamaged) {
					t.Fatal(all, e)
				}
				if _, e = f.Adoptions(); !errors.Is(e, record.ErrDamaged) {
					t.Fatal(e)
				}
				if _, e = Examine(f.Dispatcher, opposite); !errors.Is(e, record.ErrDamaged) {
					t.Fatal("adopted beside it", e)
				}
				if _, e = History(f.Dispatcher, "adoption:"+a.ID); e == nil {
					t.Fatal("its history")
				}
				return
			}
			must(t, e)
			log := f.log(t)
			if len(all) != 1 || !all[0].Effective() || len(log) != 1 {
				t.Fatal(all, log)
			}
			x := log[0]
			if x.Entry != record.EntryMigrated || x.ProposedBy != c.by || x.ExecutedBy != c.ran || x.DecidedBy != "earlier" || (x.Evidence == nil) != (c.by == record.Unknown) || x.Output("adoption").SHA256 == "" {
				t.Fatalf("%+v", x)
			}
			if name != "the run" {
				if v, e := Examine(f.Dispatcher, opposite); name == "nothing" && (e != nil || v.Status != "undetermined") {
					t.Fatal("not in the way of its opposite", v, e)
				}
			}
			h, e := History(f.Dispatcher, "adoption:"+a.ID)
			if e != nil || h[len(h)-1].Object.ID != x.ID || h[len(h)-1].ProposedBy != c.by || (h[0].Action == "unverified") != (name == "the proposal") {
				t.Fatal(h, e)
			}
			// Without its run nobody can tell which proposal of that name it was.
			if h, e = History(f.Dispatcher, "proposal:"+p.ID); e != nil || (h[len(h)-1].Object.ID == x.ID) == (c.by == record.Unknown && name != "the proposal") {
				t.Fatal(h, e)
			}
			if name != "the run" {
				if h, e = History(f.Dispatcher, "run:"+run); e != nil || (h[len(h)-1].Object.ID == x.ID) == (name == "another run") {
					t.Fatal(h, e)
				}
			}
			f.decide(t, f.withdrawal(x.ID))
			if list, e := f.Adoptions(); e != nil || len(list) != 0 {
				t.Fatal(list, e)
			}
		})
	}
	f.work = whole
}

// An adoption that lost the name of its decision is not one from before there
// were any. Another decision would bring back what was withdrawn.
func TestForgottenDecision(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	whole := f.work
	for _, entry := range []string{"decision", "adoption"} {
		for _, forget := range []bool{false, true} {
			f.work = t.TempDir()
			must(t, os.CopyFS(f.work, os.DirFS(whole)))
			f.open(t)
			r := f.adoption(p, run)
			if entry == "decision" {
				f.decide(t, r)
			} else {
				_, e := f.AdoptRequest(r.RequestID, p.ID, run, "decider")
				must(t, e)
			}
			end := f.decide(t, f.withdrawal(record.ID(r.RequestID)))
			all, e := f.AdoptionHistory()
			if e != nil || len(all) != 1 || all[0].WithdrawnBy != end.ID {
				t.Fatal(entry, all, e)
			}
			file := f.work + "/adoptions/" + all[0].ID + ".json"
			if forget {
				x := all[0].Adoption
				x.DecisionRequestID = ""
				must(t, os.WriteFile(file, encode(x), 0600))
			}
			before := files(t, f.work+"/decisions", f.work+"/adoptions")
			for range 2 {
				must(t, f.Transact(func(*branch.Dispatcher) error { return nil }))
			}
			if after := files(t, f.work+"/decisions", f.work+"/adoptions"); !maps.Equal(before, after) {
				t.Error(entry, forget, "another decision", len(before), len(after))
			}
			list, e := f.Adoptions()
			if len(list) != 0 || errors.Is(e, record.ErrDamaged) != forget {
				t.Error(entry, forget, len(list), "in force", e)
			}
			if v, e := Examine(f.Dispatcher, f.adoption(p, run)); errors.Is(e, record.ErrDamaged) != forget {
				t.Error(entry, forget, "adopted beside it", v, e)
			}
		}
	}
}

// Reading needs no lock. An adoption that is being written is not there yet, and
// is no damage either.
func TestReadWhileDeciding(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	for _, stage := range []string{"decision-output", "decision-recorded", "decision-indexed"} {
		r := f.adoption(p, run)
		r.PreviewSHA256 = f.examine(t, r).SHA256
		child := f.start(t, order{Op: "decide", Request: r, Stage: stage})
		child.ready(t)
		want := 1
		if stage == "decision-output" {
			want = 0
		}
		if list, e := f.Adoptions(); e != nil || len(list) != want {
			t.Fatal(stage, list, e)
		}
		child.proceed(t)
		if line := child.says(t); line != "done" {
			t.Fatal(line)
		}
		list, e := f.Adoptions()
		if e != nil || len(list) != 1 || list[0].DecisionRequestID != r.RequestID {
			t.Fatal(stage, list, e)
		}
		f.decide(t, f.withdrawal(record.ID(r.RequestID)))
	}
}

// What was promised is completed as it was promised, or not at all. A change of
// one record alone shows, whichever it is, and no other record is touched.
func TestChangedPromise(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, run := f.result(t, f.base, "group", restore)
	f.view(t, f.base)
	whole := f.work
	for i, entry := range []string{"decision", "adoption"} {
		r := f.adoption(p, run)
		r.PreviewSHA256 = f.examine(t, r).SHA256
		send := func() error {
			if entry == "adoption" {
				_, e := f.AdoptRequest(r.RequestID, p.ID, run, "earlier")
				return e
			}
			_, e := Decide(f.Dispatcher, r)
			return e
		}
		f.cut("decision-intent")
		if e := send(); !errors.Is(e, errCut) {
			t.Fatal(entry, e)
		}
		f.open(t)
		f.view(t, run)
		intent, index := "/decisions/intents/"+r.RequestID+".json", "/"+record.IndexFile(entry, r.RequestID)
		for name, c := range map[string]struct{ file, at string }{
			"which request it was": {intent, `"content_sha256":"`},
			"when it came":         {intent, `"at":"`},
			"who decided":          {intent, `"decided_by":"`},
			"who proposed":         {intent, `"proposed_by":"`},
			"what had been seen":   {intent, `"events":`},
			"what it rests on":     {intent, `"evidence":[{"kind":"selection","id":"`},
			"the index":            {index, `"content_sha256":"`},
			"when it was given":    {index, `"at":"`},
			"nothing":              {},
		} {
			f.work = t.TempDir()
			must(t, os.CopyFS(f.work, os.DirFS(whole)))
			f.open(t)
			changed := name != "nothing"
			if changed {
				raw := read(t, f.work+c.file)
				at := bytes.LastIndex(raw, []byte(c.at)) + len(c.at)
				if at < len(c.at) {
					t.Fatal(name, string(raw))
				}
				raw[at] = map[bool]byte{true: '2', false: '1'}[raw[at] == '1']
				must(t, os.WriteFile(f.work+c.file, raw, 0600))
			}
			state := func() map[string]string { return files(t, f.work+"/decisions", f.work+"/http-requests") }
			before := state()
			for range 2 {
				must(t, f.Transact(func(*branch.Dispatcher) error { return nil }))
			}
			if maps.Equal(before, state()) != changed {
				t.Errorf("%s, %s: completed: %v", entry, name, !changed)
			}
			if all, e := record.All(f.Workspace()); errors.Is(e, record.ErrDamaged) != changed {
				t.Errorf("%s, %s: read %d %v", entry, name, len(all), e)
			}
			if e := send(); (e != nil) != changed {
				t.Errorf("%s, %s: sent again: %v", entry, name, e)
			}
		}
		f.work = whole
		f.open(t)
		for range 2 {
			must(t, send())
		}
		if x := f.log(t).Find(record.ID(r.RequestID)); x == nil || x.Seen.Events != int64(i+1) {
			t.Fatalf("%s %+v", entry, x)
		}
	}
}
