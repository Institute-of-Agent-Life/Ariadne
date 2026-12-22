package decision

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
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
	if o, e := History(f.Dispatcher, "mainline:t01"); e != nil || len(o) != 1 || o[0].Run != f.user || len(o[0].Outputs) != 2 {
		t.Error(o, e)
	}
	for object, want := range map[string]error{"run:none": os.ErrNotExist, "decision:none": os.ErrNotExist, "colour:red": branch.ErrInvalid, "note:t01": branch.ErrInvalid, "note:../x/y": branch.ErrInvalid} {
		if _, e := History(f.Dispatcher, object); !errors.Is(e, want) {
			t.Error(object, e)
		}
	}
	f.save(t, "user", "idea", "甲乙", 0)
	f.save(t, "base", "idea", "一二", 0)
	f.decide(t, f.withdrawal(f.log(t)[2].ID, 1))
	text := f.decide(t, f.passage("insert", 1, [2]int{0, 1}, [2]int{0, 0}))
	for _, object := range []string{"note:t01/base/idea", "note:t01/user/idea"} {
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
		if len(x.Required) != len(v.Downstream) || x.Required[0].ID != v.Downstream[0].ID || x.Required[0].Detail != "未重算" {
			t.Fatalf("%+v", x.Required)
		}
		if len(x.Candidates) != len(v.NearMisses) {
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
	w, e := f.Preview(whole.ID)
	must(t, e)
	if g = f.examine(t, hold).Groups; len(g) != 1 || !g[0].Previewed || len(names(g[0].Computed, "unit")) != len(w.Units) {
		t.Fatalf("%+v", g)
	}
	if g = f.examine(t, f.withdrawal(f.decide(t, hold).ID)).Groups; len(g) != 1 || !g[0].Cause.Leaves || len(g[0].Required) != len(w.Downstream) {
		t.Fatalf("%+v", g)
	}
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
