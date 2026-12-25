package reasoning

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

// group are the products of dev3 in the synthetic study.
func (l *lab) group() []string {
	l.t.Helper()
	out := []string{}
	lines := strings.Split(strings.TrimSpace(string(readFile(l.t, root+"/examples/p07-app/data/panel.csv"))), "\n")
	seen := map[string]bool{}
	for _, line := range lines[1:] {
		if f := strings.Split(line, ","); f[4] == "1" && !seen[f[1]] {
			seen[f[1]] = true
			out = append(out, f[1])
		}
	}
	if len(out) == 0 {
		l.t.Fatal("no group")
	}
	return out
}

func (l *lab) finding() FindingRequest {
	return FindingRequest{RequestID: l.next("find"), Group: Group{l.group()}, TestSpec: TestSpec{"dev3", "x", "x_dev3"}, Method: "逐群重估", SearchRange: "全部开发者",
		CommonFeatures: []string{"同一开发者"}, Counterexamples: []string{"找过，没有找到"}, Alternatives: []string{"上架时间不同"}}
}

func (l *lab) find(q FindingRequest) FindingView {
	l.t.Helper()
	f, e := l.Find(study, other, q)
	app.Must(l.t, e)
	return f
}

// compare saves the comparison of the four cells, as the trial of a change does.
func (l *lab) compare(id string, q specdiff.SequenceRequest) string {
	l.t.Helper()
	x, e := specdiff.Sequence(l.Runs, l.Workspace, q)
	app.Must(l.t, e)
	for _, c := range x.Cells {
		if c.Run != "" && c.Status != specdiff.OK {
			l.t.Fatalf("cell %s: %s %s %v", c.Cell, c.Status, c.Reason, c.Fields)
		}
	}
	b, e := json.Marshal(x)
	app.Must(l.t, e)
	app.Must(l.t, os.MkdirAll(l.Workspace+"/comparisons", 0700))
	app.Must(l.t, os.WriteFile(l.Workspace+"/comparisons/"+id+".json", b, 0600))
	return id
}

func (l *lab) cells() specdiff.SequenceRequest {
	return specdiff.SequenceRequest{OriginalOld: l.id("minus"), CommonOld: l.id("common"), CommonNew: l.id("split"), OriginalNew: l.id("wide")}
}

func TestFindingFields(t *testing.T) {
	l := setup(t)
	good := l.finding()
	for name, edit := range map[string]func(*FindingRequest){
		"no group":        func(q *FindingRequest) { q.Group.Products = nil },
		"twice":           func(q *FindingRequest) { q.Group.Products = []string{"a01", "a01"} },
		"indicator":       func(q *FindingRequest) { q.TestSpec.Indicator = "" },
		"same column":     func(q *FindingRequest) { q.TestSpec.InteractionColumn = "x" },
		"method":          func(q *FindingRequest) { q.Method = "" },
		"search range":    func(q *FindingRequest) { q.SearchRange = "" },
		"features":        func(q *FindingRequest) { q.CommonFeatures = nil },
		"counterexamples": func(q *FindingRequest) { q.Counterexamples = nil },
		"alternatives":    func(q *FindingRequest) { q.Alternatives = []string{} },
		"blank":           func(q *FindingRequest) { q.Alternatives = []string{" "} },
	} {
		q := good
		q.RequestID = l.next("bad")
		edit(&q)
		if _, e := l.Find(study, other, q); !errors.Is(e, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, e)
		}
	}
	f := l.find(good)
	if f.Status != Exploratory || f.Established != nil {
		t.Fatalf("%+v", f)
	}
	again, e := l.Find(study, other, good)
	app.Must(t, e)
	equal(t, again, f)
}

func TestPromote(t *testing.T) {
	l := setup(t, "minus", "common", "split", "wide")
	f := l.find(l.finding())
	table := l.compare("main", l.cells())
	q := PromoteRequest{RequestID: l.next("up"), BaseVersion: 1, Test: l.run("wide"), Comparison: table, Reason: "合成理由"}
	_, e := l.Promote(study, other, f.ID, q)
	refused(t, e, refs.ErrIdentity)
	blankReason := q
	blankReason.Reason = ""
	_, e = l.Promote(study, me, f.ID, blankReason)
	refused(t, e, refs.ErrInvalid)

	v, e := l.Promote(study, me, f.ID, q)
	app.Must(t, e)
	if v.Status != Established || v.Version != 2 || v.Established == nil || v.Established.Reason != q.Reason || !v.Established.By.IsResearcher() || v.Doubt != "" {
		t.Fatalf("%+v", v)
	}
	equal(t, v.Established.Base, l.run("minus"))
	again, e := l.Promote(study, me, f.ID, q)
	app.Must(t, e)
	equal(t, again, v)
	next := q
	next.RequestID, next.BaseVersion = l.next("up"), 2
	_, e = l.Promote(study, me, f.ID, next)
	refused(t, e, ErrEstablished)

	// The other step of the same table is about the common sample.
	g := l.find(l.finding())
	q.RequestID, q.Test = l.next("up"), l.run("split")
	v, e = l.Promote(study, me, g.ID, q)
	app.Must(t, e)
	equal(t, v.Established.Base, l.run("common"))

	app.Quarantine(t, l.Workspace, l.id("common"))
	if v, e = l.Finding(study, g.ID); e != nil || !strings.Contains(v.Doubt, l.id("common")) {
		t.Fatal(v.Doubt, e)
	}
	if v, e = l.Finding(study, f.ID); e != nil || v.Doubt != "" {
		t.Fatal(v.Doubt, e)
	}
}

func TestPromoteRefuses(t *testing.T) {
	l := setup(t, "minus", "common", "split", "wide", "settings", "again", "minus2", "common2", "split2", "bent", "less", "miscount", "quoted", "twofold", "almost", "endless", "moved", "moved1", "moved2", "moved3", "other")
	moved := l.compare("moved", specdiff.SequenceRequest{OriginalOld: l.id("moved1"), CommonOld: l.id("moved2"), CommonNew: l.id("moved3"), OriginalNew: l.id("moved")})
	table := l.compare("main", l.cells())
	cut := l.cells()
	cut.OriginalNew = ""
	short := l.compare("short", cut)
	base, wide := l.run("minus"), l.run("wide")
	raw := readFile(t, l.Workspace+"/comparisons/main.json")
	save := func(name, old, next string) {
		t.Helper()
		if !strings.Contains(string(raw), old) {
			t.Fatal("no " + old)
		}
		app.Must(t, os.WriteFile(l.Workspace+"/comparisons/"+name+".json", []byte(strings.Replace(string(raw), old, next, 1)), 0600))
	}
	save("edited", `"run_sha256":"`+wide.RunSHA256, `"run_sha256":"`+base.RunSHA256)
	save("other", specdiff.SequenceSchema, specdiff.ListsSchema)
	// It is changed throughout, so that the test stands against a run of the
	// original sample.
	b, common := raw, l.run("common")
	for old, next := range map[string]string{common.Run: base.Run, common.RunSHA256: base.RunSHA256} {
		b = bytes.ReplaceAll(b, []byte(old), []byte(next))
	}
	app.Must(t, os.WriteFile(l.Workspace+"/comparisons/sample.json", b, 0600))
	terms := l.compare("terms", specdiff.SequenceRequest{OriginalOld: l.id("minus2"), CommonOld: l.id("common2"), CommonNew: l.id("split2")})

	wrong := func(edit func(*FindingRequest)) FindingRequest {
		q := l.finding()
		edit(&q)
		return q
	}
	members := l.group()
	for name, x := range map[string]struct {
		finding FindingRequest
		test    Tested
		table   string
		want    error
		why     string
	}{
		"other product":     {l.finding(), l.run("bent"), table, ErrPromote, "交互栏不等于"},
		"row left out":      {l.finding(), l.run("less"), table, ErrPromote, "模型框与估计样本不同"},
		"other count":       {l.finding(), l.run("miscount"), table, ErrPromote, "样本量"},
		"quoted number":     {l.finding(), l.run("quoted"), table, ErrPromote, "报告"},
		"two intervals":     {l.finding(), l.run("twofold"), table, ErrPromote, "两个不同的"},
		"almost one":        {l.finding(), l.run("almost"), table, ErrPromote, "指示栏"},
		"endless number":    {l.finding(), l.run("endless"), table, ErrPromote, "无法读取的数"},
		"audited frame":     {l.finding(), l.run("other"), table, ErrPromote, "指示栏"},
		"digest":            {l.finding(), Tested{wide.Run, base.RunSHA256}, table, refs.ErrDigest, ""},
		"no such run":       {l.finding(), Tested{"nobody", wide.RunSHA256}, table, refs.ErrNotFound, ""},
		"no interaction":    {l.finding(), base, table, ErrPromote, "报告没有"},
		"fewer members":     {wrong(func(q *FindingRequest) { q.Group.Products = members[1:] }), wide, table, ErrPromote, "群体成员"},
		"more members":      {wrong(func(q *FindingRequest) { q.Group.Products = append(slices.Clone(members), "a99") }), wide, table, ErrPromote, "群体成员"},
		"other members":     {wrong(func(q *FindingRequest) { q.Group.Products = append(slices.Clone(members), "a01") }), wide, table, ErrPromote, "群体成员"},
		"no indicator":      {wrong(func(q *FindingRequest) { q.TestSpec.Indicator = "dev9" }), wide, table, ErrPromote, "模型框没有 dev9"},
		"other indicator":   {wrong(func(q *FindingRequest) { q.TestSpec.Indicator = "y" }), wide, table, ErrPromote, "群体成员"},
		"other interaction": {wrong(func(q *FindingRequest) { q.TestSpec.InteractionColumn = "y" }), wide, table, ErrPromote, "报告没有 y"},
		"other runs":        {l.finding(), wide, short, ErrPromote, "没有引用"}, // which compares the runs of the common sample only
		"no table":          {l.finding(), wide, "nobody", ErrPromote, "比较表"},
		"edited table":      {l.finding(), wide, "edited", ErrPromote, "比较表"},
		"other table":       {l.finding(), wide, "other", ErrPromote, "比较表"},
		"other sample":      {l.finding(), l.run("split"), "sample", ErrPromote, "比较表"},
		"other model":       {l.finding(), l.run("split2"), terms, ErrPromote, "同一模型"}, // which differs by two terms
	} {
		t.Run(name, func(t *testing.T) {
			f := l.find(x.finding)
			_, e := l.Promote(study, me, f.ID, PromoteRequest{l.next("up"), 1, x.test, x.table, "合成理由"})
			refused(t, e, x.want)
			if e == nil || !strings.Contains(e.Error(), x.why) {
				t.Error(e)
			}
			if now, e := l.Finding(study, f.ID); e != nil || now.Status != Exploratory || now.Version != 1 {
				t.Fatalf("%+v %v", now, e)
			}
		})
	}
	// The frame counts that the audit went by, whatever its name is.
	f := l.find(l.finding())
	if v, e := l.Promote(study, me, f.ID, PromoteRequest{l.next("up"), 1, l.run("moved"), moved, "合成理由"}); e != nil || v.Status != Established {
		t.Error(v.Status, e)
	}
	app.Quarantine(t, l.Workspace, wide.Run)
	f = l.find(l.finding())
	_, e := l.Promote(study, me, f.ID, PromoteRequest{l.next("up"), 1, wide, table, "合成理由"})
	refused(t, e, trust.ErrUntrusted)
}

func TestExplain(t *testing.T) {
	l := setup(t, "minus")
	h := l.register(l.hypothesis(l.predict("settings", "positive")))
	files := l.files("reasoning/" + study.Dir() + "/hypotheses")
	run := l.run("minus")
	good := ExplanationRequest{RequestID: "why", Trigger: []Trigger{{refs.Ref{Study: study, Kind: "run", ID: run.Run, SHA256: run.RunSHA256}, "区间在另一侧"}},
		AlternativePredictions: []string{"平均值未必下降"}, FalsifiableIf: []string{"跨群差异消失"}, NextStep: "核对周期", Origin: Origin{"hypothesis", h.ID}}
	for name, edit := range map[string]func(*ExplanationRequest){
		"trigger":     func(q *ExplanationRequest) { q.Trigger = nil },
		"what":        func(q *ExplanationRequest) { q.Trigger = []Trigger{{good.Trigger[0].Ref, ""}} },
		"predictions": func(q *ExplanationRequest) { q.AlternativePredictions = nil },
		"falsifiable": func(q *ExplanationRequest) { q.FalsifiableIf = []string{""} },
		"next step":   func(q *ExplanationRequest) { q.NextStep = "" },
		"origin":      func(q *ExplanationRequest) { q.Origin.Kind = "rumor" },
	} {
		q := good
		q.RequestID = l.next("bad")
		edit(&q)
		if _, e := l.Explain(study, other, q); !errors.Is(e, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, e)
		}
	}
	q := good
	q.RequestID, q.Origin.ID = l.next("bad"), "h-nobody"
	_, e := l.Explain(study, other, q)
	refused(t, e, refs.ErrNotFound)
	q.RequestID, q.Origin = l.next("bad"), Origin{"deliberation", "d1"}
	_, e = l.Explain(study, other, q)
	refused(t, e, ErrNotWired)
	l.Deliberation = func(s refs.Study, id string) error {
		if s != study || id != "d1" {
			return refs.ErrNotFound
		}
		return nil
	}
	q.RequestID = l.next("ok")
	_, e = l.Explain(study, other, q)
	app.Must(t, e)

	x, e := l.Explain(study, other, good)
	app.Must(t, e)
	if !x.At.Equal(l.clock.at) {
		t.Fatal(x.At)
	}
	equal(t, l.files("reasoning/"+study.Dir()+"/hypotheses"), files)

	// It can be rejected and taken up again as another one.
	d := l.reject("explanation", x.ID, 1, x.SHA256)
	r := l.reopen(l.grounds(d), answer("short", l.material("data", "study-C", "dataset").ID))
	c, e := l.confirm(r.ID, []string{"short"})
	app.Must(t, e)
	y, e := l.Explanation(study, c.Output.ID)
	app.Must(t, e)
	if y.ID == x.ID || y.Reopens != d.ID || y.NextStep != x.NextStep {
		t.Fatalf("%+v", y)
	}
	if list, bad, e := l.Explanations(study); e != nil || len(list) != 3 || len(bad) != 0 {
		t.Fatal(len(list), bad, e)
	}
}

// A finding that was established and then rejected starts over as exploratory.
func TestReopenFinding(t *testing.T) {
	l := setup(t, "minus", "common", "split", "wide")
	f := l.find(l.finding())
	f, e := l.Promote(study, me, f.ID, PromoteRequest{l.next("up"), 1, l.run("wide"), l.compare("main", l.cells()), "合成理由"})
	app.Must(t, e)
	d := l.reject("finding", f.ID, 2, f.SHA256)
	r := l.reopen(l.grounds(d), answer("short", l.material("data", "study-C", "dataset").ID))
	c, e := l.confirm(r.ID, []string{"short"})
	app.Must(t, e)
	g, e := l.Finding(study, c.Output.ID)
	app.Must(t, e)
	if g.ID == f.ID || g.Version != 1 || g.Status != Exploratory || g.Established != nil || g.Reopens != d.ID {
		t.Fatalf("%+v", g)
	}
	if old, e := l.Finding(study, f.ID); e != nil || old.Status != Established || old.Version != 2 {
		t.Fatal(old, e)
	}
}

// The runs were good when the researcher asked, and one of them is not by the time
// that the answer would be stored.
func TestEvidenceMeanwhile(t *testing.T) {
	for _, run := range []string{"wide", "minus"} {
		l := setup(t, "minus", "common", "split", "wide")
		f := l.find(l.finding())
		q := PromoteRequest{l.next("up"), 1, l.run("wide"), l.compare("main", l.cells()), "合成理由"}
		l.clock.call = func() { app.Quarantine(t, l.Workspace, l.id(run)) }
		_, e := l.Promote(study, me, f.ID, q)
		l.clock.call = nil
		refused(t, e, trust.ErrUntrusted)
		if now, e := l.Finding(study, f.ID); e != nil || now.Status != Exploratory {
			t.Error(run, now.Status, e)
		}
	}
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	// The last reading of the clock is the one before the state is written.
	probe := l.register(l.hypothesis(l.predict("minus", "negative")))
	calls := 0
	l.clock.call = func() { calls++ }
	_, e := l.SetState(study, me, probe.ID, StateRequest{l.next("state"), 1, Supported, "合成理由"})
	app.Must(t, e)
	last := calls
	calls = 0
	l.clock.call = func() {
		if calls++; calls == last {
			app.Quarantine(t, l.Workspace, l.id("minus"))
		}
	}
	_, e = l.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "合成理由"})
	l.clock.call = nil
	if e == nil {
		t.Error("supported by a run in quarantine")
	}

	// The same for one that is supported already. That it is not any more stays on
	// record.
	free := func() { app.Must(t, os.Remove(l.Workspace+"/quarantine/"+l.id("minus")+".json")) }
	free()
	calls = 0
	l.clock.call = func() {
		if calls++; calls == 2 { // the first one is when the archive is read
			app.Quarantine(t, l.Workspace, l.id("minus"))
		}
	}
	refused(t, l.support(probe), ErrUnsupported)
	l.clock.call = nil
	free()
	for _, v := range l.both(probe.ID) {
		if v.State != Active || !v.Lapsed {
			t.Error("forgotten", v.State, v.Lapsed)
		}
	}
}

// An explanation comes out of something that is there.
func TestExplainOrigin(t *testing.T) {
	l := setup(t, "minus")
	run := l.run("minus")
	h := l.register(l.hypothesis(l.predict("settings", "positive")))
	f := l.find(l.finding())
	ask := func(x Origin) (ExplanationView, error) {
		return l.Explain(study, other, ExplanationRequest{RequestID: l.next("why"), Trigger: []Trigger{{refs.Ref{Study: study, Kind: "run", ID: run.Run, SHA256: run.RunSHA256}, "区间在另一侧"}},
			AlternativePredictions: []string{"平均值未必下降"}, FalsifiableIf: []string{"跨群差异消失"}, NextStep: "核对周期", Origin: x})
	}
	first, e := ask(Origin{"finding", f.ID})
	app.Must(t, e)
	_, e = ask(Origin{"explanation", first.ID})
	refused(t, e, refs.ErrInvalid)
	for file, x := range map[string]Origin{"hypotheses/" + h.ID: {"hypothesis", h.ID}, "findings/" + f.ID: {"finding", f.ID}} {
		back := l.spoil("reasoning/"+study.Dir()+"/"+file+"/v1.json", removed)
		before := l.files("reasoning")
		_, e = ask(x)
		refused(t, e, refs.ErrDamaged)
		equal(t, l.files("reasoning"), before)
		back()
	}
}
