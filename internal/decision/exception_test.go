package decision

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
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
