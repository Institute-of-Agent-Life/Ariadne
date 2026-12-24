package night

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
)

func TestWhatIsWorthTelling(t *testing.T) {
	core := func(i *Item) { i.ShakeCore = 2 }
	p := night(t, nil, item("a"), item("core", core), item("near", func(i *Item) { i.ShakeCore = 1 }))
	for _, x := range []struct {
		item, status, flag, found, want string
	}{
		{"a", "queued", "", "", ""}, {"a", "running", "", "", ""}, {"a", "no_hit", "", "", "progress"}, {"a", "evidence", "", "", "progress"},
		{"near", "evidence", "", "", "progress"}, {"core", "evidence", "", "", "important"}, {"core", "no_hit", "", "", "progress"},
		{"a", "failed", "", "", "important"}, {"a", "failed", "", "input", ""}, {"a", "no_hit", "no_valid_claim", "", "important"},
		{"a", "no_hit", "no_valid_claim", "probe", ""}, {"a", "no_hit", "no_report", "", "progress"}, {"a", "offline", "", "", "progress"},
		{"core", "evidence", "", "verification", "important"}, {"a", "unreadable", "", "", "important"},
		{"core", "evidence", "no_valid_claim", "probe", "important"}, {"near", "evidence", "no_valid_claim", "probe", ""}, {"core", "no_hit", "no_valid_claim", "probe", ""},
		{"core", "evidence", "call_failed", "input", "important"}, {"a", "evidence", "call_failed", "", "progress"},
	} {
		r := Result{Batch: p.Batch(), Item: x.item, Status: x.status, Flags: []string{x.flag}}
		n, send, e := ResultNotice(p, r, x.found)
		if e != nil || n.Kind != x.want || send != (x.want != "") {
			t.Errorf("%+v: %q %v %v", x, n.Kind, send, e)
		}
	}
	if _, _, e := ResultNotice(p, Result{Batch: p.Batch(), Item: "a", Status: "failed"}, "luck"); !errors.Is(e, ErrState) {
		t.Errorf("a cause that nobody looks for: %v", e)
	}
}

func TestNoticesAreSentOnce(t *testing.T) {
	p := night(t, nil, item("a"))
	r := Result{Batch: p.Batch(), Item: "a", Status: "failed", Reasons: []string{"tool_error"}}
	of := func(p Plan, r Result) Notice {
		r.Batch = p.Batch()
		n, _, e := ResultNotice(p, r, "")
		if e != nil {
			t.Fatal(e)
		}
		return n
	}
	first := of(p, r)
	if n, changed := Post(&first, of(p, r)); changed || n.Version != 1 {
		t.Errorf("the same content is a new version: %+v", n)
	}
	seen, e := Ack(first, 1)
	if e != nil || seen.State != "delivered" || len(Prompt([]Notice{seen})) != 0 || len(Prompt([]Notice{first})) != 1 {
		t.Fatalf("%+v %v", seen, e)
	}
	r.Reasons = []string{"model_error"}
	second, changed := Post(&seen, of(p, r))
	if !changed || second.Version != 2 || second.State != "pending" || second.ID != first.ID {
		t.Errorf("new content: %+v", second)
	}
	if n, e := Ack(second, 1); e != nil || n.State != "pending" {
		t.Errorf("an answer to the old version: %+v %v", n, e)
	}
	if _, e := Ack(second, 3); !errors.Is(e, ErrState) {
		t.Errorf("an answer to a version that was never shown: %v", e)
	}
	next, real := p, p
	next.Version, real.Study.Synthetic = 2, false
	if of(next, r).ID == first.ID || of(real, r).ID == first.ID {
		t.Error("another night or study has the same notice")
	}
}

func TestHostIsReported(t *testing.T) {
	p := night(t, nil, item("a"))
	good := clock.Reading{At: after(1), Trusted: true}
	events := []Event{{Track: "deadline", Kind: missed, Target: "submit", At: after(1)}, {Track: "host", Kind: "sleep"}}
	for name, x := range map[string]struct {
		events    []Event
		clock     clock.Reading
		workspace bool
		want      string
	}{
		"all well":  {nil, good, true, ""},
		"missed":    {events, good, true, "important submit missed_while_asleep"},
		"untrusted": {nil, clock.Reading{At: after(1)}, true, "important  clock_untrusted"},
		"lost":      {nil, clock.Reading{Lost: true}, true, "important  clock_untrusted"},
		"offline":   {nil, good, false, "important  workspace_offline"},
	} {
		list, e := HostNotices(p, x.events, x.clock, x.workspace)
		if e != nil {
			t.Fatal(e)
		}
		var out []string
		for _, n := range list {
			out = append(out, n.Kind+" "+n.Item+" "+n.Reason)
		}
		if got := strings.Join(out, ", "); got != x.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	stops := []Stop{{Batch: p.Batch(), Scope: "item", Target: "a", Reason: "needs_decision"}, {Batch: p.Batch(), Reason: "window_end"}, {Batch: "np-0123456789abcdef@9", Target: "a", Reason: "needs_decision"}}
	if list, e := StopNotices(p, stops); e != nil || len(list) != 1 || list[0].Kind != "decision" || list[0].Item != "a" {
		t.Errorf("%+v %v", list, e)
	}
}

func TestReconciliationListsEveryItem(t *testing.T) {
	p := night(t, nil, item("found"), item("late"), item("stuck"), item("cut"), item("lost"), item("odd"))
	claim := Claim{"c1", run("other")}
	results := map[string]Result{
		"found": {Status: "evidence", Hits: []Claim{claim}, Prepared: []string{"proposal"}, Cost: Cost{Settled: 3}, CarriedFrom: "np-0123456789abcdef@0"},
		"late":  {Status: "not_started", Reasons: []string{"asleep", "window_end"}},
		"stuck": {Status: "blocked"},
		"cut":   {Status: "offline", Cost: Cost{Unknown: 2, Committed: 5}},
		"odd":   {Status: "fine"},
	}
	for id, r := range results {
		r.Item, r.Batch = id, p.Batch()
		results[id] = r
	}
	gaps := []Interval{{Reason: "asleep", From: after(-60), To: after(0)}, {Reason: "core_down", From: after(500), To: after(600)}, {Reason: "network_offline", From: after(3)}}
	stops := []Stop{{Batch: p.Batch(), Reason: "window_end"}, {Batch: "np-0123456789abcdef@0", Reason: "window_end"}}
	x := Reconcile(p, results, gaps, stops)
	var got []string
	for n, i := range x.Items {
		if i.Ordered.ID != p.Items[n].ID || i.Ordered.Goal == "" || (i.Result == nil) != (i.Section == "unreadable") {
			t.Errorf("%+v", i)
		}
		got = append(got, i.Section)
	}
	if strings.Join(got, " ") != "delivered not_run blocked fault unreadable unreadable" {
		t.Errorf("%v", got)
	}
	if x.Complete || x.Cost != (Cost{3, 2, 5}) || len(x.Counterexamples) != 1 || x.Counterexamples[0].Item != "found" || !slices.Equal(x.Alternatives, []string{"proposal"}) {
		t.Errorf("%+v", x)
	}
	if len(x.Interruptions) != 2 || len(x.Stops) != 1 || x.Items[0].Result.CarriedFrom == "" || x.Items[1].Result.Reasons[0] != "asleep" {
		t.Errorf("%+v", x)
	}
	delete(results, "found")
	other := p
	other.Version = 2
	if y := Reconcile(other, results, nil, nil); y.Complete || y.Cost != (Cost{}) {
		t.Errorf("results of another batch are counted: %+v", y)
	}
	for _, id := range []string{"found", "lost", "odd"} {
		results[id] = Result{Batch: p.Batch(), Item: id, Status: "no_hit"}
	}
	if !Reconcile(p, results, nil, nil).Complete {
		t.Error("a complete batch is called incomplete")
	}
}
