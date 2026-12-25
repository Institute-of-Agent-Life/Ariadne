package reasoning

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	versionfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

func TestEvidence(t *testing.T) {
	l := setup(t, "minus")
	q := l.literature("paper", "study-A", "published")
	first, e := l.AddEvidence(study, other, q)
	app.Must(t, e)
	again, e := l.AddEvidence(study, other, q)
	app.Must(t, e)
	equal(t, again, first)
	renamed := q
	renamed.RequestID, renamed.Title, renamed.File.Path = l.next("evi"), "另一个标题", "副本.txt"
	copied, e := l.AddEvidence(study, me, renamed)
	app.Must(t, e)
	equal(t, copied, first)

	q.Title = "同一请求换内容"
	_, e = l.AddEvidence(study, other, q)
	refused(t, e, refs.ErrConflict)

	for name, edit := range map[string]func(*EvidenceRequest){
		"kind":    func(q *EvidenceRequest) { q.Kind = "rumor" },
		"title":   func(q *EvidenceRequest) { q.Title = " " },
		"digest":  func(q *EvidenceRequest) { q.File.SHA256 = "abc" },
		"path":    func(q *EvidenceRequest) { q.File.Path = "" },
		"work":    func(q *EvidenceRequest) { q.Work.ID = "" }, // literature has to say of which study
		"version": func(q *EvidenceRequest) { q.Work.Version = "" },
	} {
		bad := l.literature("bad "+name, "study-A", "published")
		edit(&bad)
		if _, e = l.AddEvidence(study, me, bad); !errors.Is(e, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, e)
		}
	}
	missing := l.literature("kept", "study-A", "published")
	missing.File.SHA256 = strings.Repeat("0", 64)
	_, e = l.AddEvidence(study, me, missing)
	refused(t, e, refs.ErrNotFound)

	// Data without a declared work are a study of their own.
	data := l.literature("data", "", "dataset")
	data.Kind = "data"
	m, e := l.AddEvidence(study, me, data)
	app.Must(t, e)
	if m.Work.ID != "file:"+m.File.SHA256 {
		t.Fatal(m.Work)
	}

	// A correction is another version.
	fix := CorrectRequest{RequestID: l.next("fix"), BaseVersion: 1, Work: Work{"study-B", "published"}, Title: "改正", Reason: "登记错了"}
	_, e = l.CorrectEvidence(study, other, first.ID, fix)
	refused(t, e, refs.ErrIdentity)
	now, e := l.CorrectEvidence(study, me, first.ID, fix)
	app.Must(t, e)
	if now.Version != 2 || now.Work.ID != "study-B" {
		t.Fatal(now)
	}
	app.Must(t, l.read(study, func(o *op) error {
		old, _, e := load[Evidence](o, evidence, first.ID, 1)
		equal(t, old, first.Evidence)
		return e
	}))

	// A run is evidence only if it can be trusted.
	run := l.run("minus")
	q = EvidenceRequest{RequestID: l.next("evi"), Kind: "run", File: File{run.Run + "/run.json", run.RunSHA256}, Work: Work{"", "dataset"}, Title: "合成运行"}
	app.Quarantine(t, l.Workspace, run.Run)
	_, e = l.AddEvidence(study, me, q)
	refused(t, e, trust.ErrUntrusted)
}

func TestReopenCounts(t *testing.T) {
	l := setup(t)
	h, d, r, pre := l.rejected()
	_ = h
	paper := l.material("paper", "study-A", "published")
	intro := l.material("intro", "study-A", "commentary")
	more := l.material("supplement", "study-A", "other")

	x := l.reopen(r, answer("short", pre.ID, paper.ID, intro.ID, more.ID, paper.ID))
	if x.Status != Pending || x.Material.Materials != 3 || x.Material.Studies != 1 {
		t.Fatalf("%+v", x.Material)
	}
	equal(t, x.Material.Duplicates, []Mention{{"short", pre.ID, "considered"}, {"short", paper.ID, "repeated"}})
	equal(t, x.Material.SameWork, []string{paper.ID, intro.ID, more.ID})

	// The same materials cannot carry a second request, unless the first is over.
	files := l.files("reasoning")
	_, e := l.Reopen(study, other, l.ask(r, answer("shared", pre.ID, paper.ID)))
	refused(t, e, ErrDuplicate)
	var no *Refusal
	if !errors.As(e, &no) || no.Material == nil || no.Material.Materials != 0 {
		t.Fatal(e)
	}
	equal(t, no.Material.Duplicates, []Mention{{"shared", pre.ID, "considered"}, {"shared", paper.ID, "earlier_request"}})
	equal(t, l.files("reasoning"), files)

	// What another rejection was answered with counts there only.
	h2 := l.register(l.hypothesis(l.predict("minus", "negative")))
	d2 := l.reject("hypothesis", h2.ID, 1, h2.SHA256)
	if y := l.reopen(l.grounds(d2), answer("short", paper.ID)); y.Material.Materials != 1 || len(y.Material.SameWork) != 0 {
		t.Fatalf("%+v", y.Material)
	}

	_, e = l.Decline(study, other, x.ID, CloseRequest{l.next("no"), "不够"})
	refused(t, e, refs.ErrIdentity)
	gone, e := l.Decline(study, me, x.ID, CloseRequest{l.next("no"), "不够"})
	app.Must(t, e)
	if gone.Status != Declined || gone.Reason != "不够" {
		t.Fatal(gone)
	}
	y := l.reopen(r, answer("short", paper.ID), answer("shared", paper.ID, intro.ID))
	if y.Material.Materials != 2 || len(y.Material.Duplicates) != 0 {
		t.Fatalf("%+v", y.Material) // one material may answer two grounds
	}
	_, e = l.WithdrawRequest(study, me, y.ID, CloseRequest{l.next("back"), "算了"})
	refused(t, e, refs.ErrIdentity) // the seat made the request
	_, e = l.WithdrawRequest(study, other, y.ID, CloseRequest{l.next("back"), "算了"})
	app.Must(t, e)
	_, e = l.Confirm(study, me, y.ID, ConfirmRequest{RequestID: l.next("yes"), Confirmed: []string{"short"}})
	refused(t, e, ErrSettled)

	// Dropping a material from the grounds does not make it new.
	q := ReasonsRequest{RequestID: l.next("why"), BaseVersion: 1, Reasons: r.Reasons.Reasons, Considered: []string{}}
	r, e = l.WriteReasons(study, me, d.ID, q)
	app.Must(t, e)
	_, e = l.Reopen(study, other, l.ask(r, answer("short", pre.ID)))
	refused(t, e, ErrDuplicate)

	for name, list := range map[string][]Address{
		"nothing":        {},
		"unknown ground": {answer("nobody", more.ID)},
		"ground twice":   {answer("short", more.ID), answer("short", intro.ID)},
		"no material":    {answer("short")},
		"no argument":    {{"short", []string{more.ID}, ""}},
	} {
		if _, e = l.Reopen(study, other, l.ask(r, list...)); !errors.Is(e, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, e)
		}
	}
	_, e = l.Reopen(study, other, l.ask(r, answer("short", "e-nobody")))
	refused(t, e, refs.ErrNotFound)
}

// What the decision itself rests on was considered, whoever writes the grounds.
func TestReopenDecisionEvidence(t *testing.T) {
	l := setup(t, "minus", "plus")
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	run := l.run("minus")
	d := l.decide(decision.Request{Kind: record.Reject, Evidence: []record.Ref{{Kind: "run", ID: run.Run}},
		Hold: &decision.Hold{Target: &record.Ref{Kind: "hypothesis", ID: h.ID, Version: 1, SHA256: h.SHA256}, ReopenCondition: "合成", Impact: record.Impact{Scope: "hypothesis", ID: h.ID}}})
	r := l.grounds(d)
	add := func(name string) Material {
		x := l.run(name)
		m, e := l.AddEvidence(study, me, EvidenceRequest{RequestID: l.next("evi"), Kind: "run", File: File{x.Run + "/run.json", x.RunSHA256}, Work: Work{"", "dataset"}, Title: "合成运行"})
		app.Must(t, e)
		return m
	}
	_, e := l.Reopen(study, other, l.ask(r, answer("short", add("minus").ID)))
	refused(t, e, ErrDuplicate)
	x := l.reopen(r, answer("short", add("plus").ID))

	// The run is isolated before the researcher confirms.
	app.Quarantine(t, l.Workspace, l.id("plus"))
	_, e = l.Confirm(study, me, x.ID, ConfirmRequest{RequestID: l.next("yes"), Confirmed: []string{"short"}})
	refused(t, e, ErrEvidence)
}

func TestReasons(t *testing.T) {
	l := setup(t, "minus")
	h, d, r, pre := l.rejected()
	equal(t, r.Scope, Scope{record.Thought(study, "hypothesis", h.ID, 1, h.SHA256), d.Hold.ClaimSHA256, record.Impact{Scope: "hypothesis", ID: h.ID}})
	want, e := refs.Digest(map[string]any{"kind": "hypothesis", "id": h.ID, "version": 1, "sha256": h.SHA256})
	app.Must(t, e)
	equal(t, d.Hold.ClaimSHA256, want)

	good := ReasonsRequest{RequestID: "x", BaseVersion: 1, Reasons: []Reason{{"short", "期数不足", "八个月"}}, Considered: []string{pre.ID}}
	for name, edit := range map[string]func(*ReasonsRequest){
		"none":      func(q *ReasonsRequest) { q.Reasons = nil },
		"twice":     func(q *ReasonsRequest) { q.Reasons = append(q.Reasons, q.Reasons[0]) },
		"no text":   func(q *ReasonsRequest) { q.Reasons = []Reason{{"short", "", "八个月"}} },
		"no way":    func(q *ReasonsRequest) { q.Reasons = []Reason{{"short", "期数不足", ""}} },
		"unstated":  func(q *ReasonsRequest) { q.Considered = nil },
		"bad ident": func(q *ReasonsRequest) { q.Reasons = []Reason{{"../x", "期数不足", "八个月"}} },
	} {
		q := good
		q.RequestID = l.next("why")
		edit(&q)
		if _, e := l.WriteReasons(study, me, d.ID, q); !errors.Is(e, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, e)
		}
	}
	good.RequestID = l.next("why")
	_, e = l.WriteReasons(study, other, d.ID, good)
	refused(t, e, refs.ErrIdentity)
	_, e = l.WriteReasons(study, me, "dec-nobody", good)
	refused(t, e, refs.ErrNotFound)
	_, e = l.WriteReasons(refs.Study{ID: study.ID}, me, d.ID, good)
	refused(t, e, refs.ErrStudy)
	stale := good
	stale.BaseVersion = 0
	var old *refs.Stale
	if _, e = l.WriteReasons(study, me, d.ID, stale); !errors.As(e, &old) {
		t.Fatal(e)
	}
	// The grounds are about the decision as it was, even if every record of it
	// agrees on another one.
	file := l.Workspace + "/" + record.Path(d.ID)
	was := versionfs.Hash(readFile(t, file))
	reworded := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("合成理由"), []byte("别的理由")) }
	back := []func(){l.spoil(record.Path(d.ID), reworded)}
	now := versionfs.Hash(readFile(t, file))
	for _, name := range []string{"decisions/intents/" + d.RequestID + ".json", record.IndexFile("decision", d.RequestID)} {
		back = append(back, l.spoil(name, func(b []byte) []byte { return bytes.ReplaceAll(reworded(b), []byte(was), []byte(now)) }))
	}
	if x, e := record.All(l.Journal.Root); e != nil || x.Find(d.ID).Reason != "别的理由" {
		t.Fatal("the other decision is not consistent", e)
	}
	_, e = l.Rejection(study, d.ID)
	refused(t, e, refs.ErrDamaged)
	for _, undo := range back {
		undo()
	}
	// A deferral is no rejection.
	later := l.decide(decision.Request{Kind: record.Defer, Hold: &decision.Hold{Target: &record.Ref{Kind: "hypothesis", ID: h.ID, Version: 1}, ReopenCondition: "以后", Impact: record.Impact{Scope: "hypothesis", ID: h.ID}}})
	good.BaseVersion = 0
	_, e = l.WriteReasons(study, me, later.ID, good)
	refused(t, e, refs.ErrInvalid)
}

func (l *lab) confirm(id string, reasons []string, notes ...Novelty) (Confirmation, error) {
	return l.Confirm(study, me, id, ConfirmRequest{RequestID: l.next("yes"), Confirmed: reasons, Novelty: notes})
}

func TestConfirmHypothesis(t *testing.T) {
	l := setup(t)
	h, d, r, pre := l.rejected()
	decided := l.files("decisions")
	paper, data := l.material("paper", "study-A", "published"), l.material("data", "study-C", "dataset")
	unused := l.material("unused", "study-D", "published")
	x := l.reopen(r, answer("short", pre.ID, paper.ID), answer("shared", data.ID))
	if x.Material.Materials != 2 || slices.Contains(x.Material.New, unused.ID) {
		t.Fatalf("%+v", x.Material)
	}

	_, e := l.Confirm(study, other, x.ID, ConfirmRequest{RequestID: l.next("yes"), Confirmed: []string{"shared"}})
	refused(t, e, refs.ErrIdentity)
	_, e = l.confirm(x.ID, []string{"short"})
	refused(t, e, ErrNovelty)
	_, e = l.confirm(x.ID, []string{"short"}, Novelty{paper.ID, " "})
	refused(t, e, refs.ErrInvalid)
	_, e = l.confirm(x.ID, []string{"short"}, Novelty{unused.ID, "没有引用"})
	refused(t, e, refs.ErrInvalid)
	_, e = l.confirm(x.ID, nil)
	refused(t, e, refs.ErrInvalid)
	_, e = l.confirm(x.ID, []string{"nobody"})
	refused(t, e, refs.ErrInvalid)

	c, e := l.confirm(x.ID, []string{"short", "shared"}, Novelty{paper.ID, "新增三个月数据"})
	app.Must(t, e)
	equal(t, c.Output, Output{Kind: "hypothesis", ID: h.ID, Version: 2})
	if c.State != Created || c.Reopens != d.ID {
		t.Fatalf("%+v", c)
	}
	v, e := l.Hypothesis(study, h.ID, 2)
	app.Must(t, e)
	if v.Reopens != d.ID || v.Statement != h.Statement || v.State != Active {
		t.Fatalf("%+v", v)
	}
	equal(t, l.files("decisions"), decided)
	_, e = l.Reopen(study, other, l.ask(r, answer("short", paper.ID)))
	refused(t, e, ErrDuplicate) // it has been answered with that

	// Sent again under another id, or after the rejection was withdrawn, it is the
	// same confirmation. Another one is refused.
	again, e := l.confirm(x.ID, []string{"short", "shared"}, Novelty{paper.ID, "新增三个月数据"})
	app.Must(t, e)
	equal(t, again, c)
	_, e = l.confirm(x.ID, []string{"shared"})
	refused(t, e, ErrSettled)
	// So it is when the first one was stored after the second had looked.
	refused(t, l.Dispatcher.Transact(func(*branch.Dispatcher) error {
		return l.settle(study, me, x.ID, ConfirmRequest{RequestID: l.next("yes"), Confirmed: []string{"shared"}, Novelty: []Novelty{}}, nil)
	}), ErrSettled)
	l.withdraw(d.ID)
	again, e = l.confirm(x.ID, []string{"short", "shared"}, Novelty{paper.ID, "新增三个月数据"})
	app.Must(t, e)
	equal(t, again, c)
	_, e = l.Decline(study, me, x.ID, CloseRequest{l.next("no"), "晚了"})
	refused(t, e, ErrSettled)
	if v, e = l.Hypothesis(study, h.ID, 2); e != nil || v.Latest != 2 {
		t.Fatal(v.Latest, e)
	}
}

// A ground whose only materials are old ones cannot be confirmed, though the
// request brings something new for another ground.
func TestConfirmUnanswered(t *testing.T) {
	l := setup(t)
	_, _, r, pre := l.rejected()
	data := l.material("data", "study-C", "dataset")
	x := l.reopen(r, answer("short", pre.ID), answer("shared", data.ID))
	_, e := l.confirm(x.ID, []string{"short", "shared"})
	refused(t, e, ErrNotAnswered)
	_, e = l.confirm(x.ID, []string{"shared"})
	app.Must(t, e)
}

// The researcher finds out after the request that a material is about the known
// study after all.
func TestConfirmCorrectedWork(t *testing.T) {
	l := setup(t)
	_, _, r, _ := l.rejected()
	data := l.material("data", "study-C", "dataset")
	x := l.reopen(r, answer("short", data.ID))
	_, e := l.CorrectEvidence(study, me, data.ID, CorrectRequest{RequestID: l.next("fix"), BaseVersion: 1, Work: Work{"study-A", "dataset"}, Title: "改正", Reason: "同一研究"})
	app.Must(t, e)
	_, e = l.confirm(x.ID, []string{"short"})
	refused(t, e, ErrNovelty)
	_, e = l.confirm(x.ID, []string{"short"}, Novelty{data.ID, "新增地区"})
	app.Must(t, e)
}

func TestConfirmAfterChange(t *testing.T) {
	l := setup(t)
	h, d, r, pre := l.rejected()
	data, more := l.material("data", "study-C", "dataset"), l.material("more", "study-D", "dataset")
	x := l.reopen(r, answer("short", data.ID))

	r2, e := l.WriteReasons(study, me, d.ID, ReasonsRequest{RequestID: l.next("why"), BaseVersion: 1, Reasons: r.Reasons.Reasons[:1], Considered: []string{pre.ID}})
	app.Must(t, e)
	_, e = l.confirm(x.ID, []string{"short"})
	refused(t, e, ErrReasons)
	if now, e := l.Reopening(study, x.ID); e != nil || now.Status != Expired || now.Reason != ErrReasons.Code {
		t.Fatal(now.Status, now.Reason, e)
	}
	_, e = l.Reopen(study, other, l.ask(r, answer("short", more.ID)))
	refused(t, e, ErrReasons)

	// The expired request has used nothing up.
	y := l.reopen(r2, answer("short", data.ID))
	l.withdraw(d.ID)
	_, e = l.confirm(y.ID, []string{"short"})
	refused(t, e, ErrWithdrawn)
	_, e = l.Reopen(study, other, l.ask(r2, answer("short", more.ID)))
	refused(t, e, ErrWithdrawn)
	_, e = l.WriteReasons(study, me, d.ID, ReasonsRequest{RequestID: l.next("why"), BaseVersion: 2, Reasons: r.Reasons.Reasons, Considered: []string{}})
	refused(t, e, ErrWithdrawn)
	if v, e := l.Hypothesis(study, h.ID, 1); e != nil || v.Latest != 1 {
		t.Fatal(v.Latest, e)
	}
}

func TestConfirmLostMaterial(t *testing.T) {
	l := setup(t)
	_, _, r, _ := l.rejected()
	data := l.material("data", "study-C", "dataset")
	x := l.reopen(r, answer("short", data.ID))
	kept := "library/" + study.Dir() + "/files/" + data.File.SHA256
	more := l.material("more", "study-D", "dataset")
	back := l.spoil("library/"+study.Dir()+"/files/"+more.File.SHA256, removed)
	_, e := l.Reopen(study, other, l.ask(r, answer("short", more.ID)))
	refused(t, e, refs.ErrNotFound)
	back()
	for _, edit := range []func([]byte) []byte{removed, func(b []byte) []byte { return append(b, '!') }} {
		back := l.spoil(kept, edit)
		_, e := l.confirm(x.ID, []string{"short"})
		refused(t, e, ErrEvidence)
		back()
	}
	_, e = l.confirm(x.ID, []string{"short"})
	app.Must(t, e)
}

func TestConfirmCrash(t *testing.T) {
	for _, at := range []string{"prepared", "marked", "committed", "first-output", "outputs", "published"} {
		t.Run(at, func(t *testing.T) {
			l := setup(t)
			h, _, r, _ := l.rejected()
			data := l.material("data", "study-C", "dataset")
			x := l.reopen(r, answer("short", data.ID))
			q := ConfirmRequest{RequestID: "confirm", Confirmed: []string{"short"}}
			l.crash(at, func() error { _, e := l.Confirm(study, me, x.ID, q); return e })
			for range 2 {
				c, e := l.Confirm(study, me, x.ID, q)
				app.Must(t, e)
				equal(t, c.Output, Output{Kind: "hypothesis", ID: h.ID, Version: 2})
			}
			if v, e := l.Hypothesis(study, h.ID, 1); e != nil || v.Latest != 2 {
				t.Fatal(v.Latest, e)
			}
		})
	}
}

func (l *lab) proposal(scope string) (*branch.Proposal, *record.Decision, Rejection) {
	l.t.Helper()
	p, e := l.Dispatcher.Propose(branch.Input{RequestID: l.next("prop"), Base: branch.Base{Run: l.id("minus")}, Scope: "batch", Changes: []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}},
		Reason: "合成理由", Label: "合成", Purpose: "核对", CreatedBy: "tester"})
	app.Must(l.t, e)
	impact := record.Impact{Scope: scope, ID: p.ID}
	if scope == "branch" {
		impact.ID = p.Base.Branch
	}
	d := l.decide(decision.Request{Kind: record.Reject, Hold: &decision.Hold{Proposal: p.ID, ReopenCondition: "补齐材料", Impact: impact}})
	return p, d, l.grounds(d)
}

func (l *lab) grant(p *branch.Proposal, scopes ...string) {
	l.t.Helper()
	l.grants(study, policy.Object{BaseRunSHA256: p.Base.RunSHA256, Scopes: scopes}, time.Now().Add(time.Hour))
}

// grants gives the researcher the word to propose something in a study.
func (l *lab) grants(study refs.Study, o policy.Object, until time.Time) {
	l.t.Helper()
	s, kind := l.Dispatcher.Jobs(), jobs.KindOf(study.Synthetic)
	now, e := policy.Current(s, study)
	app.Must(l.t, e)
	o.Study, o.Synthetic = study.ID, kind
	app.Must(l.t, policy.Publish(s, policy.Policy{Study: study.ID, Synthetic: kind, Grants: []policy.Grant{{ID: "mine", Fingerprint: policy.Local(), Action: "propose",
		Object: o, ExpiresAt: until}}}, true, now.Version))
}

func (l *lab) proposals() map[string]branch.Proposal {
	l.t.Helper()
	list, e := l.Dispatcher.Proposals()
	app.Must(l.t, e)
	out := map[string]branch.Proposal{}
	for _, p := range list {
		out[p.ID] = p
	}
	return out
}

func (l *lab) try(p string) error {
	l.t.Helper()
	v, e := l.Dispatcher.Preview(p)
	if e != nil {
		return e
	}
	a, e := l.Dispatcher.Authorize("tester", "合成授权", []branch.Item{{Proposal: p, Version: v.Version}}, 1)
	app.Must(l.t, e)
	_, e = l.Dispatcher.Run(branch.Request{Proposal: p, Authorization: a.ID, RequestID: l.next("run"), RequestedBy: "tester"})
	return e
}

func TestConfirmProposal(t *testing.T) {
	for _, scope := range []string{"proposal", "branch"} {
		t.Run(scope, func(t *testing.T) {
			l := setup(t, "minus")
			p, d, r := l.proposal(scope)
			decided := l.files("decisions")
			data := l.material("data", "study-C", "dataset")
			x := l.reopen(r, answer("short", data.ID))

			// Without a grant the confirmation stands and says what is missing. One
			// that cannot stand is refused for its own reason.
			_, e := l.confirm(x.ID, []string{"shared"})
			refused(t, e, refs.ErrInvalid)
			c, e := l.confirm(x.ID, []string{"short"})
			app.Must(t, e)
			if c.State != Prepared || c.Proposal != nil || c.Lacks == nil || c.Lacks.Action != "propose" || c.Lacks.Executor != policy.Local() ||
				c.Lacks.Object.BaseRunSHA256 != p.Base.RunSHA256 || !slices.Equal(c.Lacks.Object.Scopes, []string{"batch"}) || !strings.Contains(c.Text, "授予") {
				t.Fatalf("%+v", c)
			}
			if len(l.proposals()) != 1 {
				t.Fatal("made without a grant")
			}
			l.grant(p, "group") // of another scope
			if c, e = l.confirm(x.ID, []string{"short"}); e != nil || c.State != Prepared || c.Lacks == nil {
				t.Fatalf("%+v %v", c, e)
			}

			l.grants(refs.Study{ID: study.ID}, policy.Object{BaseRunSHA256: p.Base.RunSHA256, Scopes: []string{"batch"}}, time.Now().Add(time.Hour))
			if c, e = l.confirm(x.ID, []string{"short"}); e != nil || c.State != Prepared || c.Lacks == nil {
				t.Fatalf("by the grant of the real study with the same id: %+v %v", c, e)
			}

			l.grant(p, "batch")
			c, e = l.confirm(x.ID, []string{"short"})
			app.Must(t, e)
			all := l.proposals()
			if c.State != Created || c.Proposal == nil || c.Lacks != nil || len(all) != 2 {
				t.Fatalf("%+v", c)
			}
			now := all[c.Proposal.ID]
			equal(t, now.Changes, p.Changes)
			equal(t, now.Base, p.Base)
			if c.Proposal.ID == p.ID || now.ContentSHA256 != c.Proposal.ContentSHA256 {
				t.Fatal(c.Proposal)
			}
			equal(t, l.files("decisions"), decided)

			// The rejection of the whole branch still stops the new proposal, and the
			// answer says so.
			e = l.try(c.Proposal.ID)
			if scope == "proposal" {
				app.Must(t, e)
				if c.HeldBy != "" {
					t.Fatal(c.HeldBy)
				}
				return
			}
			if e == nil || c.HeldBy != d.ID || !strings.Contains(c.Text, "原否决仍挡住运行") {
				t.Fatal(e, c.HeldBy, c.Text)
			}
			l.withdraw(d.ID)
			app.Must(t, l.try(c.Proposal.ID))
			if y, e := l.Reopening(study, x.ID); e != nil || y.Confirmation.HeldBy != "" {
				t.Fatal(y.Confirmation, e)
			}
		})
	}
}

// upload is the one script that a proposal can put in the place of another.
type upload []byte

func (u upload) Open(branch.Source) ([]byte, string, refs.Study, error) {
	return u, versionfs.Hash(u), study, nil
}

// A rejected proposal with another script is made again with all that it had. What
// the answer says is missing is what the grant has to be.
func TestConfirmReplacedScript(t *testing.T) {
	l := setup(t, "minus")
	const name = "scripts/pipeline.py"
	old := readFile(t, l.Runs+"/"+l.id("minus")+"/evidence/files/"+name)
	next := upload(append(slices.Clone(old), "\n# 合成改动\n"...))
	l.Dispatcher.Inputs = next
	sha := versionfs.Hash(next)
	p, e := l.Dispatcher.Propose(branch.Input{RequestID: l.next("prop"), Base: branch.Base{Run: l.id("minus")}, Scope: "inputs",
		Replace: []branch.Replace{{Path: name, Role: "script", Old: versionfs.Hash(old), SHA256: sha, Source: branch.Source{Script: &branch.ScriptSource{Upload: sha}}}},
		Reason:  "合成理由", Label: "合成", Purpose: "核对", CreatedBy: "tester"})
	app.Must(t, e)
	d := l.decide(decision.Request{Kind: record.Reject, Hold: &decision.Hold{Proposal: p.ID, ReopenCondition: "补齐材料", Impact: record.Impact{Scope: "proposal", ID: p.ID}}})
	x := l.reopen(l.grounds(d), answer("short", l.material("data", "study-C", "dataset").ID))
	c, e := l.confirm(x.ID, []string{"short"})
	app.Must(t, e)
	if c.State != Prepared || c.Lacks == nil || c.Lacks.Object.ChangeSHA256 == "" {
		t.Fatalf("%+v", c)
	}
	l.grants(study, c.Lacks.Object, time.Now().Add(time.Hour))
	c, e = l.confirm(x.ID, []string{"short"})
	app.Must(t, e)
	if c.State != Created || c.Proposal == nil {
		t.Fatalf("%+v", c)
	}
	again := l.proposals()[c.Proposal.ID]
	equal(t, again.Replace, p.Replace)
	equal(t, again.Code, p.Code)
}

func TestConfirmProposalCrash(t *testing.T) {
	// The confirmation is the first change of the journal, and the link the second.
	for _, at := range []string{"prepared", "committed", "published"} {
		for _, second := range []bool{false, true} {
			t.Run(at, func(t *testing.T) {
				l := setup(t, "minus")
				p, _, r := l.proposal("proposal")
				l.grant(p, "batch")
				data := l.material("data", "study-C", "dataset")
				x := l.reopen(r, answer("short", data.ID))
				q := ConfirmRequest{RequestID: "confirm", Confirmed: []string{"short"}}
				skip := second
				stop := errors.New("crash")
				func() {
					defer func() {
						if x := recover(); x != nil && x != stop {
							panic(x)
						}
					}()
					l.Journal.Fault = func(p string) {
						if p != at {
							return
						}
						if skip {
							skip = false
							return
						}
						panic(stop)
					}
					_, e := l.Confirm(study, me, x.ID, q)
					t.Fatal("no crash", e)
				}()
				l.open()
				var ids []string
				for range 2 {
					c, e := l.Confirm(study, me, x.ID, q)
					app.Must(t, e)
					if c.State != Created || c.Proposal == nil {
						t.Fatalf("%+v", c)
					}
					ids = append(ids, c.Proposal.ID)
				}
				if all := slices.Collect(maps.Keys(l.proposals())); len(all) != 2 || ids[0] != ids[1] {
					t.Fatal(all, ids)
				}
			})
		}
	}
}

// A damaged link takes away what is known of its own confirmation, and of no other.
func TestConfirmLostLink(t *testing.T) {
	l := setup(t, "minus")
	var ids, made []string
	for i := range 4 { // the first has no grant and so no proposal
		p, _, r := l.proposal("proposal")
		if i == 1 {
			l.grant(p, "batch")
		}
		x := l.reopen(r, answer("short", l.material(fmt.Sprint("data", i), fmt.Sprint("study-", i), "dataset").ID))
		c, e := l.confirm(x.ID, []string{"short"})
		app.Must(t, e)
		if (c.Proposal != nil) != (i > 0) {
			t.Fatalf("%+v", c)
		}
		id := ""
		if i > 0 {
			id = c.Proposal.ID
		}
		ids, made = append(ids, x.ID), append(made, id)
	}
	sound := func(which ...int) {
		t.Helper()
		for i, id := range ids {
			x, e := l.Reopening(study, id)
			switch {
			case !slices.Contains(which, i):
				refused(t, e, refs.ErrDamaged)
			case e != nil:
				t.Fatal(i, e)
			case i == 0 && (x.Confirmation.State != Prepared || x.Confirmation.Proposal != nil), i > 0 && (x.Confirmation.Proposal == nil || x.Confirmation.Proposal.ID != made[i]):
				t.Fatalf("%d: %+v", i, x.Confirmation)
			}
		}
	}
	garbled := func([]byte) []byte { return []byte("{}") }
	for _, edit := range []func([]byte) []byte{removed, garbled} {
		back := l.spoil("reasoning/"+study.Dir()+"/links/"+made[2]+".json", edit)
		sound(0, 1, 3)
		list, bad, e := l.Reopenings(study)
		if e != nil || len(list) != 3 || len(bad) != 1 || bad[0].ID != ids[2] {
			t.Fatal(len(list), bad, e)
		}
		// If the proposal is lost as well, nobody can tell whose the link was. Those
		// that have their own are none the worse.
		too := l.spoil("proposals/"+made[2]+"/proposal.json", garbled)
		sound(1, 3)
		too()
		back()
	}
	sound(0, 1, 2, 3)
}

// Nothing is made any more when the rejection was withdrawn before the grant came.
func TestConfirmProposalLater(t *testing.T) {
	l := setup(t, "minus")
	p, d, r := l.proposal("proposal")
	data := l.material("data", "study-C", "dataset")
	x := l.reopen(r, answer("short", data.ID))
	_, e := l.confirm(x.ID, []string{"short"})
	app.Must(t, e)
	l.withdraw(d.ID)
	l.grant(p, "batch")
	_, e = l.confirm(x.ID, []string{"short"})
	refused(t, e, ErrWithdrawn)
	if len(l.proposals()) != 1 {
		t.Fatal("made after the withdrawal")
	}
}

// Reads the sample of the plan and answers it with this package. The copy has an
// id of its own there. Here the same content is the same material, so the copy is
// the paper, mentioned twice.
func TestReopenSample(t *testing.T) {
	var in struct {
		Reasons    []Reason
		Considered []string
		Evidence   []struct {
			ID, Kind, Title string
			File            File
			Work            Work
		}
		Requests []struct {
			Decision  string
			Addresses []Address
		}
	}
	var want struct {
		Reopen []struct {
			Status             string
			Materials, Studies int
			Duplicates         []string `json:"duplicate_material"`
			SameWork           []string `json:"same_work_as_considered"`
		}
	}
	dir := root + "/examples/p07-deliberation/"
	readJSON(t, dir+"reasoning.json", &in)
	readJSON(t, dir+"expected.json", &want)
	if len(in.Requests) != 4 || len(want.Reopen) != 4 {
		t.Fatal("the sample has other cases now")
	}
	l := setup(t)
	names, ids := map[string]string{}, map[string]string{}
	for _, x := range in.Evidence {
		b := readFile(t, dir+x.File.Path)
		app.Must(t, l.Journal.Keep(study, "files/"+x.File.SHA256, b))
		m, e := l.AddEvidence(study, me, EvidenceRequest{l.next("evi"), x.Kind, x.File, x.Work, x.Title})
		app.Must(t, e)
		ids[x.ID] = m.ID
		if names[m.ID] == "" {
			names[m.ID] = x.ID
		}
	}
	if ids["copy"] != ids["paper"] {
		t.Fatal("the renamed copy is another material")
	}
	mine := func(list []string) []string {
		out := []string{}
		for _, x := range list {
			out = append(out, ids[x])
		}
		return out
	}
	rejections := map[string]Rejection{}
	for _, name := range []string{"r1", "r2"} {
		h := l.register(l.hypothesis(l.predict("minus", "positive")))
		d := l.reject("hypothesis", h.ID, 1, h.SHA256)
		r, e := l.WriteReasons(study, me, d.ID, ReasonsRequest{l.next("why"), 0, in.Reasons, mine(in.Considered)})
		app.Must(t, e)
		if rejections[name] = r; name == "r2" {
			l.withdraw(d.ID)
		}
	}
	for i, q := range in.Requests {
		for j, a := range q.Addresses {
			q.Addresses[j].Evidence = mine(a.Evidence)
		}
		x, e := l.Reopen(study, other, l.ask(rejections[q.Decision], q.Addresses...))
		got, status := x.Material, x.Status
		if no := (*Refusal)(nil); errors.As(e, &no) {
			if status = no.Code; no.Material != nil {
				got = *no.Material
			}
		} else {
			app.Must(t, e)
		}
		w := want.Reopen[i]
		if status != w.Status || got.Materials != w.Materials || got.Studies != w.Studies {
			t.Errorf("%d: %s %+v, want %+v", i, status, got, w)
		}
		var twice []string
		for _, m := range got.Duplicates {
			twice = append(twice, m.Evidence)
		}
		if !slices.Equal(twice, mine(w.Duplicates)) || !slices.Equal(got.SameWork, mine(w.SameWork)) && len(got.SameWork)+len(w.SameWork) > 0 {
			t.Errorf("%d: %+v, want %+v", i, got, w)
		}
	}
}

func (l *lab) archived(name string) Material {
	l.t.Helper()
	x := l.run(name)
	m, e := l.AddEvidence(study, me, l.runEvidence(x))
	app.Must(l.t, e)
	return m
}

func (l *lab) runEvidence(x Tested) EvidenceRequest {
	return EvidenceRequest{RequestID: l.next("evi"), Kind: "run", File: File{x.Run + "/run.json", x.RunSHA256}, Work: Work{"", "dataset"}, Title: "合成运行"}
}

// What was on record before can still be looked at, but nothing new rests on it.
func TestEvidenceGoneBad(t *testing.T) {
	for name, spoil := range map[string]func(*lab){
		"quarantine": func(l *lab) { app.Quarantine(t, l.Workspace, l.id("minus")) },
		"lost":       func(l *lab) { app.Must(t, os.RemoveAll(l.Runs+"/"+l.id("minus"))) },
	} {
		l := setup(t, "minus")
		h := l.register(l.hypothesis(l.predict("minus", "positive")))
		m := l.archived("minus")
		q := CheckRequest{l.next("check"), 1, Check{"counterexample", "合成", []string{m.ID}}}
		first, e := l.AddCheck(study, me, h.ID, q)
		app.Must(t, e)
		spoil(l)
		if _, e = l.AddEvidence(study, me, l.runEvidence(l.run("minus"))); e == nil {
			t.Error(name, "registered again")
		}
		if again, e := l.AddCheck(study, me, h.ID, q); e != nil || len(again.Checks) != 1 {
			t.Error(name, "the old request has another answer", e)
		}
		q.RequestID = l.next("check")
		if _, e = l.AddCheck(study, me, h.ID, q); e == nil {
			t.Error(name, "checked with")
		}
		if now, e := l.Material(study, m.ID); e != nil || now.SHA256 != m.SHA256 {
			t.Error(name, e)
		}
		if now, e := l.Hypothesis(study, h.ID, 1); e != nil || len(now.Checks) != len(first.Checks) {
			t.Error(name, now.Checks, e)
		}
	}
}

// The runs that a decision cites belong to a study too, if they are registered.
func TestConsideredWork(t *testing.T) {
	l := setup(t, "minus", "plus")
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	cited, late := l.archived("minus"), l.archived("plus")
	fix := func(m Material, work string) {
		t.Helper()
		_, e := l.CorrectEvidence(study, me, m.ID, CorrectRequest{l.next("fix"), 1, Work{work, "dataset"}, "改正", "同一研究"})
		app.Must(t, e)
	}
	fix(cited, "study-A")
	fix(late, "study-A")
	d := l.decide(decision.Request{Kind: record.Reject, Evidence: []record.Ref{{Kind: "run", ID: l.id("minus")}},
		Hold: &decision.Hold{Target: &record.Ref{Kind: "hypothesis", ID: h.ID, Version: 1, SHA256: h.SHA256}, ReopenCondition: "合成", Impact: record.Impact{Scope: "hypothesis", ID: h.ID}}})
	x := l.reopen(l.grounds(d), answer("short", late.ID))
	if !slices.Equal(x.Material.SameWork, []string{late.ID}) {
		t.Error(x.Material)
	}
	_, e := l.confirm(x.ID, []string{"short"})
	refused(t, e, ErrNovelty)
	_, e = l.confirm(x.ID, []string{"short"}, Novelty{late.ID, "新增地区"})
	app.Must(t, e)
}

// A material is used up by every request that cites it and still stands, not only
// by the one that brought it first.
func TestReopenUsed(t *testing.T) {
	l := setup(t)
	_, _, r, _ := l.rejected()
	e1, e2 := l.material("one", "study-C", "dataset"), l.material("two", "study-D", "dataset")
	a := l.reopen(r, answer("short", e1.ID))
	b := l.reopen(r, answer("short", e1.ID, e2.ID))
	_, e := l.WithdrawRequest(study, other, a.ID, CloseRequest{l.next("back"), "算了"})
	app.Must(t, e)
	_, e = l.Reopen(study, other, l.ask(r, answer("short", e1.ID)))
	refused(t, e, ErrDuplicate)
	_, e = l.WithdrawRequest(study, other, b.ID, CloseRequest{l.next("back"), "算了"})
	app.Must(t, e)
	l.reopen(r, answer("short", e1.ID))
}

// What is damaged about one rejection is no matter to another one.
func TestReopenBesideDamage(t *testing.T) {
	l := setup(t, "minus")
	p, _, r := l.proposal("proposal")
	l.grant(p, "batch")
	x := l.reopen(r, answer("short", l.material("data", "study-C", "dataset").ID))
	c, e := l.confirm(x.ID, []string{"short"})
	app.Must(t, e)
	_, _, r2, _ := l.rejected()
	for _, name := range []string{"links/" + c.Proposal.ID, "confirmations/" + x.ID} {
		back := l.spoil("reasoning/"+study.Dir()+"/"+name+".json", removed)
		l.reopen(r2, answer("short", l.material(name, "study-"+strings.ToLower(name[:4]), "dataset").ID))
		_, e = l.Reopening(study, x.ID)
		refused(t, e, refs.ErrDamaged)
		// The damaged one has still used its material up.
		if _, e = l.Reopen(study, other, l.ask(r, answer("shared", x.Material.New[0]))); !errors.Is(e, ErrDuplicate) {
			t.Error(name, e)
		}
		back()
	}

	// There is more of a request than the order names. Which rejection it is about is
	// still certain.
	y := l.reopen(r, answer("short", l.material("more", "study-D", "dataset").ID))
	_, e = l.WithdrawRequest(study, other, y.ID, CloseRequest{l.next("back"), "合成"})
	app.Must(t, e)
	app.Must(t, os.WriteFile(l.Workspace+"/reasoning/"+study.Dir()+"/reopens/"+y.ID+"/v2.json", []byte("{}"), 0600))
	last := l.material("last", "study-L", "dataset").ID
	l.reopen(r2, answer("short", last))
	_, e = l.Reopen(study, other, l.ask(r, answer("short", last)))
	refused(t, e, refs.ErrDamaged)
	if _, bad, e := l.Reopenings(study); e != nil || len(bad) != 1 || bad[0].ID != y.ID {
		t.Error(bad, e)
	}
}

// swapped puts the proposal of the same request with another content, made in
// another workspace, in the place of one.
func (l *lab) swapped(p *branch.Proposal) func() {
	l.t.Helper()
	x := setup(l.t, "minus")
	y, e := x.Dispatcher.Propose(branch.Input{RequestID: p.RequestID, Base: branch.Base{Run: l.id("minus")}, Scope: "batch", Changes: []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}},
		Reason: "别的理由", Label: "别的", Purpose: "别的目的", CreatedBy: "tester"})
	app.Must(l.t, e)
	if y.ID != p.ID || y.ContentSHA256 == p.ContentSHA256 {
		l.t.Fatal("it is no other proposal of that id")
	}
	name := "proposals/" + p.ID + "/proposal.json"
	return l.spoil(name, func([]byte) []byte { return readFile(l.t, x.Workspace+"/"+name) })
}

func TestConfirmSwappedProposal(t *testing.T) {
	l := setup(t, "minus")
	p, _, r := l.proposal("proposal")
	x := l.reopen(r, answer("short", l.material("data", "study-C", "dataset").ID))
	back := l.swapped(p)
	if _, e := l.confirm(x.ID, []string{"short"}); e == nil {
		t.Error("confirmed another proposal")
	}
	if y, e := l.Reopening(study, x.ID); e != nil || y.Status != Pending {
		t.Error(y.Status, e)
	}
	back()
	c, e := l.confirm(x.ID, []string{"short"})
	if e != nil || c.State != Prepared {
		t.Fatal(c.State, e)
	}
	back = l.swapped(p)
	l.grant(p, "batch")
	c, _ = l.confirm(x.ID, []string{"short"})
	if c.Proposal != nil || len(l.proposals()) != 1 {
		t.Error("made what nobody confirmed")
	}
	back()
	c, e = l.confirm(x.ID, []string{"short"})
	if e != nil || c.State != Created {
		t.Fatal(c.State, c.Text, e)
	}
	if now := l.proposals()[c.Proposal.ID]; now.Reason != p.Reason || now.Purpose != p.Purpose {
		t.Error(now)
	}
}

// What a confirmation made can get lost. The confirmation says so and stays.
func TestConfirmLostOutput(t *testing.T) {
	l := setup(t, "minus")
	p, _, r := l.proposal("proposal")
	l.grant(p, "batch")
	x := l.reopen(r, answer("short", l.material("data", "study-C", "dataset").ID))
	c, e := l.confirm(x.ID, []string{"short"})
	app.Must(t, e)
	h, _, r2, _ := l.rejected()
	y := l.reopen(r2, answer("short", l.material("more", "study-D", "dataset").ID))
	_, e = l.confirm(y.ID, []string{"short"})
	app.Must(t, e)
	for name, id := range map[string]string{"proposals/" + c.Proposal.ID + "/proposal.json": x.ID, "reasoning/" + study.Dir() + "/hypotheses/" + h.ID + "/v2.json": y.ID} {
		for _, edit := range []func([]byte) []byte{removed, func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("合成"), []byte("别的")) }} {
			back := l.spoil(name, edit)
			before := l.files("proposals")
			v, e := l.Reopening(study, id)
			if e != nil || v.Status != Confirmed || v.Confirmation == nil || v.Confirmation.State == Created || !strings.Contains(v.Confirmation.Text, "遗失") {
				t.Errorf("%s: %v %+v", name, e, v.Confirmation)
			}
			q := ConfirmRequest{RequestID: l.next("yes"), Confirmed: []string{"short"}}
			if c, e := l.Confirm(study, me, id, q); e != nil || c.State != Lost {
				t.Error(name, e, c.State)
			}
			l.taken(q.RequestID)
			equal(t, l.files("proposals"), before)
			back()
			if v, e = l.Reopening(study, id); e != nil || v.Confirmation.State != Created {
				t.Errorf("%s: %v %+v", name, e, v.Confirmation)
			}
		}
	}
}

// The proposal is there and the link to it is not. Whoever looks is told so.
func TestConfirmUnlinked(t *testing.T) {
	for _, at := range []string{"", "committed", "outputs", "published"} {
		unlinked(t, at)
	}
}

// unlinked cuts the confirmation off once more at a point, while it writes the link.
func unlinked(t *testing.T, at string) {
	l := setup(t, "minus")
	p, _, r := l.proposal("proposal")
	l.grant(p, "batch")
	x := l.reopen(r, answer("short", l.material("data", "study-C", "dataset").ID))
	n := 0
	func() {
		defer func() { _ = recover() }()
		l.Journal.Fault = func(at string) {
			if at == "prepared" {
				if n++; n == 2 {
					panic("crash")
				}
			}
		}
		_, _ = l.confirm(x.ID, []string{"short"})
	}()
	l.open()
	if n != 2 || len(l.proposals()) != 2 {
		t.Fatal("not cut off before the link", n)
	}
	l.material("another", "study-D", "dataset") // an ordinary change, after recovery
	v, e := l.Reopening(study, x.ID)
	app.Must(t, e)
	c := v.Confirmation
	if c.State == Prepared || c.State == Created || c.Proposal == nil || c.Lacks != nil || !strings.Contains(c.Text, "提案已建立") || !strings.Contains(c.Text, "重新提交这次确认") {
		t.Errorf("%+v", c)
	}
	q := ConfirmRequest{RequestID: l.next("yes"), Confirmed: []string{"short"}}
	if at != "" {
		cut := false
		func() {
			defer func() { _ = recover() }()
			l.Journal.Fault = func(p string) {
				if p == at && l.linking() {
					cut = true
					panic("crash")
				}
			}
			_, _ = l.Confirm(study, me, x.ID, q)
		}()
		l.open()
		if !cut {
			t.Fatal("never wrote the link", at)
		}
		l.taken(q.RequestID)
	}
	again, e := l.Confirm(study, me, x.ID, q)
	if e != nil || again.State != Created || again.Proposal == nil || len(l.proposals()) != 2 {
		t.Errorf("%v %+v", e, again)
	}
	l.taken(q.RequestID)
	if again, e = l.Confirm(study, me, x.ID, q); e != nil || again.State != Created || len(l.proposals()) != 2 {
		t.Errorf("%v %+v", e, again)
	}
}

// The short way for a confirmation that is there already asks no less of the
// request.
func TestConfirmRequestID(t *testing.T) {
	l := setup(t)
	_, _, r, _ := l.rejected()
	x := l.reopen(r, answer("short", l.material("data", "study-C", "dataset").ID))
	c, e := l.confirm(x.ID, []string{"short"})
	app.Must(t, e)
	ask := func(id string) (Confirmation, error) {
		return l.Confirm(study, me, x.ID, ConfirmRequest{RequestID: id, Confirmed: []string{"short"}})
	}
	_, e = ask("")
	refused(t, e, refs.ErrInvalid)
	_, e = ask("../x")
	refused(t, e, refs.ErrInvalid)
	q := l.literature("used", "study-D", "published")
	_, e = l.AddEvidence(study, me, q)
	app.Must(t, e)
	_, e = ask(q.RequestID)
	refused(t, e, refs.ErrConflict)
	id := l.next("yes")
	again, e := ask(id)
	app.Must(t, e)
	equal(t, again, c)
	l.taken(id)
	again, e = ask(id)
	app.Must(t, e)
	equal(t, again, c)
	if v, e := l.Hypothesis(study, c.Output.ID, 1); e != nil || v.Latest != 2 {
		t.Error("made twice", v.Latest, e)
	}
}

// linking says whether a link is being written, by what the journal has of it.
func (l *lab) linking() bool {
	for name := range app.Tree(l.t, l.Workspace) {
		if text := string(readFile(l.t, l.Workspace+"/"+name)); strings.Contains(text, `"reasoning_link"`) && !strings.Contains(text, `"void"`) {
			return true
		}
	}
	return false
}

// taken makes sure that a request id stands for something already.
func (l *lab) taken(id string) {
	l.t.Helper()
	q := l.literature("for "+id, "study-E", "published")
	q.RequestID = id
	_, e := l.AddEvidence(study, me, q)
	refused(l.t, e, refs.ErrConflict)
}

// Two windows confirm different grounds at once. One of them is told that the
// other was first.
func TestConfirmTwice(t *testing.T) {
	l := setup(t, "minus")
	p, _, r := l.proposal("proposal")
	l.grant(p, "batch")
	x := l.reopen(r, answer("short", l.material("data", "study-C", "dataset").ID), answer("shared", l.material("more", "study-D", "dataset").ID))
	var wait sync.WaitGroup
	got, errs := [2]Confirmation{}, [2]error{}
	asked := [2][]string{{"short"}, {"shared"}}
	for i := range 2 {
		q := ConfirmRequest{RequestID: l.next("yes"), Confirmed: asked[i]}
		wait.Go(func() { got[i], errs[i] = l.Confirm(study, me, x.ID, q) })
	}
	wait.Wait()
	won := 0
	if errs[0] != nil {
		won = 1
	}
	if errs[won] != nil || got[won].State != Created || !slices.Equal(got[won].Confirmed, asked[won]) {
		t.Fatal(errs, got[won])
	}
	refused(t, errs[1-won], ErrSettled)
	if len(l.proposals()) != 2 {
		t.Error("made twice")
	}
	// The other one looked before there was a confirmation, and goes on after all of it.
	late := ConfirmRequest{RequestID: l.next("late"), Confirmed: asked[1-won], Novelty: []Novelty{}}
	refused(t, l.repropose(study, me, x.ID, got[won].Output.ChildRequestID, r, late, nil), ErrSettled)
	q := l.literature("free", "study-F", "published")
	q.RequestID = late.RequestID
	_, e := l.AddEvidence(study, me, q)
	app.Must(t, e)
}

// The grant runs out while the confirmation is being stored.
func TestConfirmGrantEnds(t *testing.T) {
	l := setup(t, "minus")
	p, _, r := l.proposal("proposal")
	x := l.reopen(r, answer("short", l.material("data", "study-C", "dataset").ID))
	end := time.Now().Add(1500 * time.Millisecond)
	l.grants(study, policy.Object{BaseRunSHA256: p.Base.RunSHA256, Scopes: []string{"batch"}}, end)
	l.Journal.Fault = func(at string) {
		if at == "prepared" {
			time.Sleep(time.Until(end) + 50*time.Millisecond)
		}
	}
	c, e := l.confirm(x.ID, []string{"short"})
	l.Journal.Fault = nil
	if e != nil || c.State != Prepared || c.Lacks == nil || len(l.proposals()) != 1 {
		t.Fatalf("%v %+v", e, c)
	}
}

// A version is no target before its change is published as a whole.
func TestRejectHalfWritten(t *testing.T) {
	l := setup(t)
	q := l.hypothesis(l.predict("minus", "positive"))
	l.crash("first-output", func() error { _, e := l.Hypothesize(study, me, q); return e })
	id := newID("h", q.RequestID, study)
	ask := decision.Request{RequestID: l.next("dec"), Study: study, By: "tester", Reason: "合成理由", Kind: record.Reject,
		Hold: &decision.Hold{Target: &record.Ref{Kind: "hypothesis", ID: id, Version: 1}, ReopenCondition: "合成", Impact: record.Impact{Scope: "hypothesis", ID: id}}}
	if _, e := decision.Examine(l.Dispatcher, ask); e == nil {
		t.Error("rejected what is not published")
	}
	app.Must(t, l.read(study, func(*op) error { return nil }))
	_, e := decision.Examine(l.Dispatcher, ask)
	app.Must(t, e)
}
