package suggest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const examples = "../../examples/p10-literature/"

var (
	study = refs.Study{ID: "t10", Synthetic: true}
	me    = refs.Researcher()
	bot   = refs.Assistant("job-1", "seat-1")
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func is(t testing.TB, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}
func refused(t testing.TB, err error, reasons ...string) {
	t.Helper()
	var r *library.Refused
	if !errors.As(err, &r) || !slices.Equal(r.Reasons, reasons) {
		t.Fatalf("got %v, want %v", err, reasons)
	}
}
func equal(t testing.TB, got, want any) {
	t.Helper()
	a, b := raw(t, got), raw(t, want)
	if string(a) != string(b) {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}
func raw(t testing.TB, x any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(x)
	must(t, err)
	return b
}
func decode[T any](t testing.TB, content []byte) (x T) {
	t.Helper()
	must(t, fs.Decode(content, &x))
	return x
}

type lab struct {
	*Store
	lib            *library.Store
	models         *modeller
	article, start refs.Ref
	calls          int
}

func open(t testing.TB, dir string) *lab {
	t.Helper()
	root, err := os.OpenRoot(dir)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	lib := &library.Store{Journal: &refs.Journal{Root: root}}
	m := &modeller{lib: lib}
	return &lab{Store: New(lib, m), lib: lib, models: m}
}

func (l *lab) request() string { l.calls++; return fmt.Sprintf("r%d", l.calls) }

// fresh has one article and a complete phenomenon.
func fresh(t testing.TB) *lab {
	t.Helper()
	l := open(t, t.TempDir())
	data, err := os.ReadFile(examples + "sources/s2.txt")
	must(t, err)
	sha, err := l.lib.AddFile(study, me, data)
	must(t, err)
	o, err := l.lib.AddSource(study, me, library.SourceRequest{Head: library.Head{RequestID: l.request(), ID: "s2"},
		Article: library.Article{Title: "s2", Edition: "published", File: library.File{SHA256: sha, Kind: "text"}}})
	must(t, err)
	l.article = o.Ref
	o, err = l.lib.SaveStart(study, me, library.StartRequest{RequestID: l.request(), Kind: "phenomenon", Original: "有人抱怨被代选。",
		Phenomenon: &library.Observed{Scene: "选择页", Falsifiers: []string{"自行选择也抱怨"}}})
	must(t, err)
	l.start = o.Ref
	return l
}

func (l *lab) excerpt(paragraph int, quote string) library.Excerpt {
	return library.Excerpt{Source: l.article, Loc: library.Loc{Page: 1, Paragraph: paragraph}, Quote: quote, Span: library.Span{0, len(quote)}}
}

func said(relation string, passages ...int) Claim {
	c := Claim{Statement: library.Statement{Text: "主张", Relation: relation, Scope: library.Scope{Design: "survey"}, Strength: "unclear", Measurable: "pending"}}
	for _, i := range passages {
		c.Passages = append(c.Passages, Cited{Pointer{Index: i}, "support"})
	}
	return c
}

// claims proposes two claims that share a passage. The first has a number.
func (l *lab) claims() ClaimSet {
	s := ClaimSet{
		Passages: []library.Excerpt{l.excerpt(2, "Delay coefficient 0.42."), l.excerpt(4, "Same population."), l.excerpt(3, "Response scale")},
		Claims:   []Claim{said("theoretical", 0, 1), said("descriptive", 1, 2)},
	}
	s.Claims[0].Statistics = []Number{{library.Statistic{Kind: "coef", Value: "0.42", Unit: "raw", ValueSpan: library.Span{18, 22}}, Pointer{Index: 0}}}
	return s
}

func (l *lab) submit(t testing.TB, kind string, content any) refs.Object {
	t.Helper()
	o, err := l.propose(t, kind, content)
	must(t, err)
	return o
}
func (l *lab) propose(t testing.TB, kind string, content any) (refs.Object, error) {
	t.Helper()
	tool := ""
	for name, kinds := range Tools {
		if slices.Contains(kinds, kind) {
			tool = name
		}
	}
	return l.Submit(study, bot, Submission{l.request(), tool, kind, raw(t, content)})
}

func (l *lab) preview(t testing.TB, q Choice) Preview {
	t.Helper()
	p, err := l.Preview(study, q)
	must(t, err)
	return p
}

func (l *lab) adopt(q Choice, p Preview) (refs.Result, error) {
	return l.Adopt(study, me, AdoptRequest{l.request(), q, p.Suggestion.SHA256, p.SHA256, "理由"})
}

// formal counts the objects of a kind that a study may rest on.
func (l *lab) formal(t testing.TB, kind string) (ids []string) {
	t.Helper()
	must(t, l.Journal.Read(study, locks, func(v *refs.View) (err error) { ids, err = v.IDs(kind); return err }))
	return ids
}

func (l *lab) admit(t testing.TB, ref refs.Ref, p library.Parts) []string {
	t.Helper()
	var v library.Verdict
	must(t, l.lib.Read(study, func(r *library.Reader) (err error) { v, err = r.Admissible(ref, "support", p); return err }))
	return v.Reasons
}

func TestAdoptClaims(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	o := l.submit(t, "claim", l.claims())
	if x := decode[Suggestion](t, o.Content); x.Job != "job-1" || x.ProposedBy != bot || len(x.Checks) != 0 {
		t.Fatalf("%+v", x)
	}
	if n := len(l.formal(t, "claim")) + len(l.formal(t, "passage")); n != 0 {
		t.Fatal("a suggestion became evidence", n)
	}
	one := Choice{ID: o.Ref.ID, Selection: Selection{Claims: []int{0}}}
	p := l.preview(t, one)
	if len(p.Outputs) != 3 || len(l.formal(t, "claim")) != 0 {
		t.Fatalf("%+v", p.Outputs)
	}
	equal(t, p.Omitted, []Omitted{{"claims[1]", "not_selected"}})
	equal(t, l.preview(t, one), p)

	// Only what was confirmed is written.
	both, twice := one, one
	both.Selection.Claims, twice.Selection.Claims = []int{0, 1}, []int{0, 0}
	_, err := l.Preview(study, twice)
	is(t, err, refs.ErrInvalid)
	_, err = l.adopt(both, p)
	var changed *Changed
	if !errors.As(err, &changed) || len(changed.Now.Outputs) != 5 {
		t.Fatal(err)
	}
	_, err = l.Adopt(study, bot, AdoptRequest{l.request(), one, p.Suggestion.SHA256, p.SHA256, "理由"})
	is(t, err, refs.ErrIdentity)
	_, err = l.Adopt(study, me, AdoptRequest{l.request(), one, fs.Hash(nil), p.SHA256, "理由"})
	is(t, err, refs.ErrDigest)
	if len(l.formal(t, "claim")) != 0 {
		t.Fatal("a refused adoption wrote a claim")
	}

	r, err := l.adopt(one, p)
	must(t, err)
	for i, out := range r.Outputs {
		if want := p.Outputs[i]; out.Ref.ID != want.ID || out.Ref.Version != want.Version || string(out.Content) != string(want.Content) {
			t.Errorf("wrote %s, showed %s", out.Content, want.Content)
		}
	}
	claim := r.Outputs[2]
	c := decode[library.Claim](t, claim.Content)
	if c.Status != library.Adopted || *c.Origin.Origin != o.Ref || !c.DecidedBy.IsResearcher() || c.Statistics[0].Check != library.OK {
		t.Fatalf("%+v", c)
	}
	equal(t, l.admit(t, claim.Ref, library.Parts{Passages: []int{0}, Statistics: []int{0}}), []string{})
	if ids := l.formal(t, "claim"); len(ids) != 1 {
		t.Fatal("a claim that was left out became formal", ids)
	}
	d := decode[refs.Decision](t, r.Decisions[0].Content)
	if d.Kind != "suggestion_adopt" || d.Target != o.Ref || d.Supersedes != nil {
		t.Fatalf("%+v", d)
	}

	// The rest can follow. It uses the passage that is there.
	_, err = l.Preview(study, both)
	refused(t, err, "already_adopted")
	shared := r.Outputs[1].Ref
	_, err = l.lib.AddPassage(study, me, library.PassageRequest{Head: library.Head{RequestID: l.request(), ID: shared.ID, BaseVersion: 1}, Excerpt: l.excerpt(1, "Synthetic")})
	must(t, err)
	two := Choice{ID: o.Ref.ID, Selection: Selection{Claims: []int{1}}}
	r, err = l.adopt(two, l.preview(t, two))
	must(t, err)
	if len(r.Outputs) != 2 || len(l.formal(t, "passage")) != 3 || decode[library.Claim](t, r.Outputs[1].Content).Passages[0].Ref != shared {
		t.Fatal(r.Outputs)
	}

	// A correction reopens such a claim too, whatever changes beside it.
	_, err = l.lib.SetStatus(study, me, library.StatusRequest{RequestID: l.request(), ID: "s2", Status: library.Amended, Reason: "误植",
		Affected: library.Affected{Passages: []refs.Ref{c.Passages[0].Ref}}})
	must(t, err)
	next, err := l.lib.SetMeasurable(study, me, library.MeasurableRequest{Head: library.Head{RequestID: l.request(), ID: claim.Ref.ID, BaseVersion: 1}, Measure: new("量表"), Measurable: "yes"})
	must(t, err)
	equal(t, l.admit(t, next.Ref, library.Parts{Passages: []int{1}}), []string{"review_open"})

	for name, bad := range map[string]Selection{"nothing": {}, "absent": {Claims: []int{2}}, "negative": {Claims: []int{-1}}} {
		if _, err := l.Preview(study, Choice{ID: o.Ref.ID, Selection: bad}); err == nil {
			t.Error("chose", name)
		}
	}
}

func TestSubmit(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	wrong := l.claims()
	wrong.Passages[0].Quote = "Delay coefficient 0.43."
	wrong.Claims[1].Scope.Design = "interview"
	wrong.Claims[1].Statistics = []Number{{library.Statistic{Kind: "share", Value: "1", Unit: "raw", ValueSpan: library.Span{0, 1}}, Pointer{Index: 1}}}
	o := l.submit(t, "claim", wrong)
	equal(t, decode[Suggestion](t, o.Content).Checks, []Check{{"passages[0]", library.QuoteMismatch}, {"claims[0].statistics[0]", library.ValueMismatch}, {"claims[1]", "interview_share"}})
	_, err := l.Preview(study, Choice{ID: o.Ref.ID, Selection: Selection{Claims: []int{0}}})
	refused(t, err, library.ValueMismatch, library.QuoteMismatch)

	with := func(change func(map[string]any)) json.RawMessage {
		var m map[string]any
		must(t, json.Unmarshal(raw(t, l.claims()), &m))
		change(m)
		return raw(t, m)
	}
	first := func(m map[string]any, list string) map[string]any { return m[list].([]any)[0].(map[string]any) }
	for field, content := range map[string]struct {
		kind string
		body json.RawMessage
	}{
		"claims.status":             {"claim", with(func(m map[string]any) { first(m, "claims")["status"] = "adopted" })},
		"claims.decision":           {"claim", with(func(m map[string]any) { first(m, "claims")["decision"] = l.start })},
		"passages.check":            {"claim", with(func(m map[string]any) { first(m, "passages")["check"] = "ok" })},
		"passages.corrected":        {"claim", with(func(m map[string]any) { first(m, "passages")["corrected"] = map[string]any{"text": "7"} })},
		"passages.column_confirmed": {"claim", with(func(m map[string]any) { first(m, "passages")["column_confirmed"] = true })},
		"decided_by":                {"claim", with(func(m map[string]any) { m["decided_by"] = "researcher" })},
		"rule.discriminant":         {"experiment", raw(t, map[string]any{"rule": map[string]any{"discriminant": "pass"}})},
		"rule.order_evidence":       {"experiment", raw(t, map[string]any{"rule": map[string]any{"order_evidence": "sufficient"}})},
		"rule.discriminant.state":   {"experiment", raw(t, map[string]any{"rule": map[string]any{"discriminant": map[string]any{"state": "pass"}}})},
		"seen":                      {"experiment", raw(t, map[string]any{"seen": map[string]any{}})},
		"set_at":                    {"experiment", raw(t, map[string]any{"set_at": "2026-10-01"})},
		"sample.by":                 {"experiment", raw(t, map[string]any{"sample": map[string]any{"by": "researcher"}})},
		"rule.proposed_by":          {"experiment", raw(t, map[string]any{"rule": map[string]any{"proposed_by": nil}})},
		"basis.kind":                {"experiment", raw(t, map[string]any{"basis": []any{refs.Ref{Study: study, Kind: "decision", ID: "d", Version: 1}}})},
		"grounds.kind":              {"direction", raw(t, map[string]any{"grounds": refs.Ref{Study: study, Kind: "research_decision", ID: "d"}})},
		"sample.n":                  {"experiment", raw(t, map[string]any{"sample": map[string]any{"n": 312}})},
		"pass":                      {"direction", raw(t, map[string]any{"pass": true})},
	} {
		_, err := l.propose(t, content.kind, content.body)
		is(t, err, refs.ErrInvalid)
		if !strings.Contains(err.Error(), field) {
			t.Errorf("%s is not named: %v", field, err)
		}
	}
	// The rules for every request hold here too, however deep a member is, and more
	// of them for an assistant.
	for member, value := range map[string]any{"decision": "d", "origin": nil, "supersedes": nil, "status": "adopted", "check": "ok", "checks": nil, "table_check": "ok",
		"timing": "before", "favors": "a", "pass": true, "sufficient": true, "state": "pass", "verdict": "sufficient", "set_at": "2026-10-01", "set_seq": 1,
		"seen": nil, "proposed_by": "researcher", "kind": "decision", "Kind": "research_decision"} {
		_, err := l.propose(t, "experiment", raw(t, map[string]any{"rule": []any{map[string]any{"text": "a", member: value}}}))
		if fields := (*refs.FieldError)(nil); !errors.As(err, &fields) || !slices.Equal(fields.Fields, []string{"rule." + member}) {
			t.Error(member, err)
		}
	}
	if left := l.formal(t, "suggestion"); len(left) != 1 {
		t.Error("refused suggestions were stored:", left)
	}
	for name, content := range map[string]json.RawMessage{
		"unknown": with(func(m map[string]any) { m["note"] = "已核对" }),
		"empty":   raw(t, ClaimSet{}),
		"passage": with(func(m map[string]any) { m["passages"] = []any{} }),
	} {
		if _, err := l.propose(t, "claim", content); !errors.Is(err, refs.ErrInvalid) {
			t.Error(name, err)
		}
	}
	_, err = l.Submit(study, me, Submission{l.request(), "extract_claims", "claim", raw(t, l.claims())})
	is(t, err, ErrAssistant)
	_, err = l.Submit(study, bot, Submission{l.request(), "extract_claims", "model", raw(t, l.claims())})
	is(t, err, ErrNotSupported)
	// An empty number of participants is what a draft should have.
	draft := l.submit(t, "experiment", map[string]any{"sample": map[string]any{"n": nil}, "rule": map[string]any{"discriminant": "untested", "state": "untested", "verdict": "unreviewed"}})
	_, err = l.Preview(study, Choice{ID: draft.Ref.ID})
	is(t, err, ErrNotSupported)
}

func (l *lab) plan() library.Plan {
	return library.Plan{Phenomenon: l.start, StopWhen: "无法取得选择记录", Searched: []library.RefOrText{{Text: "fixture"}},
		Explanations: []library.Explanation{{ID: "a", Text: "自主感下降", Predictions: []library.Prediction{{Observation: "o", Expected: "+"}}},
			{ID: "b", Text: "等待成本增加", Predictions: []library.Prediction{{Observation: "o", Expected: "-"}}}},
		Observations: []library.Watch{{ID: "o", Text: "恢复选择后抱怨减少", Measurable: "yes"}},
		NextTest:     library.NextTest{What: "恢复选择", Observations: []string{"o"}}}
}

// known stores a claim of the researcher and returns it.
func (l *lab) known(t testing.TB, relation string) refs.Ref {
	t.Helper()
	p, err := l.lib.AddPassage(study, me, library.PassageRequest{Head: library.Head{RequestID: l.request()}, Excerpt: l.excerpt(4, "Same population.")})
	must(t, err)
	x := library.Statement{Text: "主张", Relation: relation, Scope: library.Scope{Design: "survey"}, Strength: "unclear", Measurable: "pending", Passages: []library.Cited{{Ref: p.Ref, Role: "support"}}}
	c, err := l.lib.AddClaim(study, me, library.ClaimRequest{Head: library.Head{RequestID: l.request()}, Statement: x})
	must(t, err)
	c, err = l.lib.AdoptClaim(study, me, library.AdoptRequest{Head: library.Head{RequestID: l.request(), ID: c.Ref.ID, BaseVersion: 1}, Reason: "理由"})
	must(t, err)
	return c.Ref
}

func (l *lab) withdraw(t testing.TB) {
	t.Helper()
	_, err := l.lib.SetStatus(study, me, library.StatusRequest{RequestID: l.request(), ID: "s2", Target: &l.article, Status: library.Retracted, Reason: "撤稿", Affected: library.Affected{All: true}})
	must(t, err)
}

func TestAdoptDirection(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	claim := l.known(t, "theoretical")
	part := library.Cite{Ref: claim, Parts: library.Parts{Passages: []int{0}}}
	plan := l.plan()
	plan.Explanations[0].Support = []library.Cite{part}
	o := l.submit(t, "direction", plan)
	q := Choice{ID: o.Ref.ID}
	r, err := l.adopt(q, l.preview(t, q))
	must(t, err)
	first := r.Outputs[0].Ref
	if d := decode[library.Direction](t, r.Outputs[0].Content); *d.Origin.Origin != o.Ref {
		t.Fatalf("%+v", d)
	}
	judged, err := l.lib.AddEvidence(study, me, library.EvidenceRequest{Head: library.Head{RequestID: l.request(), ID: first.ID, BaseVersion: 1}, Observation: "o", Cite: part, Favors: "a", Reason: "理由"})
	must(t, err)

	// Applied to a direction it makes the next version, which keeps the judgment.
	plan.StopWhen = "三次未找到"
	o = l.submit(t, "direction", plan)
	stale := Choice{ID: o.Ref.ID, Target: &first}
	_, err = l.Preview(study, stale)
	if old := (*refs.Stale)(nil); !errors.As(err, &old) || old.Latest.Ref != judged.Ref {
		t.Fatal(err)
	}
	other := judged.Ref
	other.SHA256 = first.SHA256
	_, err = l.Preview(study, Choice{ID: o.Ref.ID, Target: &other})
	if old := (*refs.Stale)(nil); !errors.As(err, &old) {
		t.Fatal("another content under the latest number", err)
	}
	q = Choice{ID: o.Ref.ID, Target: &judged.Ref}
	p := l.preview(t, q)
	if d := decode[library.Direction](t, p.Outputs[0].Content); p.Outputs[0].Version != 3 || len(d.Observations[0].Evidence) != 1 {
		t.Fatalf("%+v", d)
	}
	_, err = l.Preview(study, Choice{ID: o.Ref.ID, Target: &l.start})
	is(t, err, refs.ErrInvalid)

	// What it rests on changed after the preview.
	l.withdraw(t)
	_, err = l.adopt(q, p)
	var changed *Changed
	if !errors.As(err, &changed) || len(changed.Now.Admissible) != 1 || changed.Now.Admissible[0].State == p.Admissible[0].State {
		t.Fatal(err)
	}
	_, err = l.adopt(q, changed.Now)
	must(t, err)

	plan.Searched, plan.Explanations[0].Support = nil, nil
	o = l.submit(t, "direction", plan)
	equal(t, decode[Suggestion](t, o.Content).Checks, []Check{{"direction", "searched_missing"}})
}

func TestAdoptWording(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	o := l.submit(t, "alternative_wording", Rewording{"代选是否降低满意度？"})
	q := Choice{ID: o.Ref.ID, Target: &l.start}
	r, err := l.adopt(q, l.preview(t, q))
	must(t, err)
	s := decode[library.Start](t, r.Outputs[0].Content)
	if s.Original != "有人抱怨被代选。" || len(s.Wordings) != 1 || s.Wordings[0].Text != "代选是否降低满意度？" || *s.Wordings[0].Origin.Origin != o.Ref {
		t.Fatalf("%+v", s)
	}
	_, err = l.Preview(study, Choice{ID: o.Ref.ID})
	is(t, err, refs.ErrInvalid)
	_, err = l.propose(t, "alternative_wording", Rewording{" "})
	is(t, err, refs.ErrInvalid)
}

func TestReject(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	o := l.submit(t, "alternative_wording", Rewording{"另一种问法"})
	reject := func(by refs.Actor, sha, reason string) (refs.Result, error) {
		return l.Reject(study, by, RejectRequest{l.request(), o.Ref.ID, sha, reason})
	}
	_, err := reject(bot, o.Ref.SHA256, "不合适")
	is(t, err, refs.ErrIdentity)
	_, err = reject(me, o.Ref.SHA256, "")
	is(t, err, refs.ErrInvalid)
	_, err = reject(me, fs.Hash(nil), "不合适")
	is(t, err, refs.ErrDigest)
	r, err := reject(me, o.Ref.SHA256, "不合适")
	must(t, err)
	if len(r.Outputs) != 0 {
		t.Fatal(r.Outputs)
	}
	all, err := l.List(study)
	must(t, err)
	if len(all) != 1 || all[0].Decision.Kind != "suggestion_reject" || all[0].Decision.Reason != "不合适" {
		t.Fatalf("%+v", all)
	}
	// The researcher may think again, in another decision.
	q := Choice{ID: o.Ref.ID, Target: &l.start}
	r, err = l.adopt(q, l.preview(t, q))
	must(t, err)
	if d := decode[refs.Decision](t, r.Decisions[0].Content); d.Supersedes == nil || *d.Supersedes != all[0].Decision.Ref.ID {
		t.Fatalf("%+v", d)
	}
	_, err = reject(me, o.Ref.SHA256, "又不合适")
	refused(t, err, "already_adopted")
}

// A preview shows what the researcher decided so far. Once another decision
// falls, the preview says nothing about it and cannot be confirmed any more.
func TestDecidedMeanwhile(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	o := l.submit(t, "claim", l.claims())
	one, two := Choice{ID: o.Ref.ID, Selection: Selection{Claims: []int{0}}}, Choice{ID: o.Ref.ID, Selection: Selection{Claims: []int{1}}}
	old, other := l.preview(t, one), l.preview(t, two)
	rejected, err := l.Reject(study, me, RejectRequest{l.request(), o.Ref.ID, o.Ref.SHA256, "不合适"})
	must(t, err)
	_, err = l.adopt(one, old)
	var changed *Changed
	if !errors.As(err, &changed) {
		t.Fatal("an old preview overruled a decision that it did not show", err)
	}
	if n := len(l.formal(t, "claim")) + len(l.formal(t, "passage")); n != 0 {
		t.Fatal("a refused adoption wrote something", n)
	}
	all, err := l.List(study)
	must(t, err)
	if all[0].Decision.Ref != rejected.Decisions[0].Ref {
		t.Fatalf("%+v", all[0].Decision)
	}
	now := l.preview(t, one)
	equal(t, now, changed.Now)
	if now.Decision == nil || *now.Decision != rejected.Decisions[0].Ref {
		t.Fatalf("the preview hides the decision %+v", now.Decision)
	}
	r, err := l.adopt(one, now)
	must(t, err)
	if d := decode[refs.Decision](t, r.Decisions[0].Content); d.Supersedes == nil || *d.Supersedes != rejected.Decisions[0].Ref.ID {
		t.Fatalf("%+v", d)
	}
	// An adoption of another part is a decision too.
	_, err = l.adopt(two, other)
	if !errors.As(err, &changed) {
		t.Fatal(err)
	}
	_, err = l.adopt(two, changed.Now)
	must(t, err)
}

// The name that a passage of a suggestion gets can be taken. What stands there
// is not what the assistant quoted.
func TestTakenPlace(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	o := l.submit(t, "claim", l.claims())
	suffix := strings.TrimPrefix(o.Ref.ID, "s-")
	taken, err := l.lib.AddPassage(study, me, library.PassageRequest{Head: library.Head{RequestID: l.request(), ID: "passage-" + suffix + "-0"}, Excerpt: l.excerpt(4, "Same population.")})
	must(t, err)
	// The same words are not the same passage: this one came from nobody.
	same, err := l.lib.AddPassage(study, me, library.PassageRequest{Head: library.Head{RequestID: l.request(), ID: "passage-" + suffix + "-2"}, Excerpt: l.claims().Passages[2]})
	must(t, err)
	for i, want := range []refs.Ref{taken.Ref, same.Ref} {
		_, err = l.Preview(study, Choice{ID: o.Ref.ID, Selection: Selection{Claims: []int{i}}})
		var stale *refs.Stale
		if !errors.As(err, &stale) || stale.Latest.Ref != want {
			t.Errorf("claim %d took another passage for its own: %v", i, err)
		}
	}

	o = l.submit(t, "claim", l.claims())
	statement := library.Statement{Text: "主张", Relation: "descriptive", Scope: library.Scope{Design: "survey"}, Strength: "unclear", Measurable: "pending"}
	mine, err := l.lib.AddClaim(study, me, library.ClaimRequest{Head: library.Head{RequestID: l.request(), ID: "claim-" + strings.TrimPrefix(o.Ref.ID, "s-") + "-0"}, Statement: statement})
	must(t, err)
	_, err = l.Preview(study, Choice{ID: o.Ref.ID, Selection: Selection{Claims: []int{0}}})
	var stale *refs.Stale
	if !errors.As(err, &stale) || stale.Latest.Ref != mine.Ref {
		t.Error("a claim of the researcher is called an adopted suggestion:", err)
	}
}

// A claim may name a construct by reference, or in words while there is none.
// Nothing else can stand there, and least of all a decision.
func TestConstructs(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	r, err := l.Journal.Write(refs.Request{Study: study, ID: l.request(), By: me, Locks: locks}, func(tx *refs.Tx) error {
		c, err := tx.Put("construct", "autonomy", 0, map[string]any{"name": "自主感"})
		if err != nil {
			return err
		}
		_, err = tx.Decide(refs.Decision{Kind: "focal", Target: c.Ref, Value: raw(t, nil)}, nil)
		return err
	})
	must(t, err)
	construct, decision := r.Outputs[0].Ref, r.Decisions[0].Ref
	with := func(change func(*refs.Ref)) refs.Ref { ref := construct; change(&ref); return ref }
	for name, c := range map[string]struct {
		is   library.RefOrText
		want error
	}{
		"decision":  {library.RefOrText{Ref: &decision}, refs.ErrInvalid},
		"study":     {library.RefOrText{Ref: new(with(func(r *refs.Ref) { r.Study.ID = "other" }))}, refs.ErrStudy},
		"version":   {library.RefOrText{Ref: new(with(func(r *refs.Ref) { r.Version = 2 }))}, refs.ErrNotFound},
		"digest":    {library.RefOrText{Ref: new(with(func(r *refs.Ref) { r.SHA256 = fs.Hash(nil) }))}, refs.ErrDigest},
		"passage":   {library.RefOrText{Ref: &l.article}, refs.ErrInvalid},
		"no name":   {library.RefOrText{Text: " "}, refs.ErrInvalid},
		"construct": {library.RefOrText{Ref: &construct}, nil},
		"words":     {library.RefOrText{Text: "自主感"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			before := len(l.formal(t, "claim"))
			set := l.claims()
			set.Claims[0].Constructs = []library.RefOrText{c.is}
			statement := set.Claims[0].Statement
			_, err := l.lib.AddClaim(study, me, library.ClaimRequest{Head: library.Head{RequestID: l.request()}, Statement: statement})
			if !errors.Is(err, c.want) {
				t.Errorf("request: got %v, want %v", err, c.want)
			}
			o, err := l.propose(t, "claim", set)
			if !errors.Is(err, c.want) {
				t.Errorf("suggestion: got %v, want %v", err, c.want)
			}
			if c.want != nil {
				if n := len(l.formal(t, "claim")); n != before {
					t.Error("stored", n-before)
				}
				if name == "decision" && !strings.Contains(err.Error(), "claims.constructs.kind") {
					t.Error("the field is not named:", err)
				}
				return
			}
			must(t, err)
			q := Choice{ID: o.Ref.ID, Selection: Selection{Claims: []int{0}}}
			r, err := l.adopt(q, l.preview(t, q))
			must(t, err)
			equal(t, decode[library.Claim](t, r.Outputs[len(r.Outputs)-1].Content).Constructs, []library.RefOrText{c.is})
		})
	}
	// Neither may any other suggestion or request name one.
	plan := l.plan()
	plan.Searched = []library.RefOrText{{Ref: &decision}}
	_, err = l.propose(t, "direction", plan)
	is(t, err, refs.ErrInvalid)
	_, err = l.lib.SaveDirection(study, me, library.DirectionRequest{Head: library.Head{RequestID: l.request()}, Plan: plan})
	is(t, err, refs.ErrInvalid)
	var q library.ClaimRequest
	err = refs.Parse(raw(t, map[string]any{"request_id": "r", "constructs": []any{decision}}), &q)
	if !errors.Is(err, refs.ErrInvalid) || !strings.Contains(err.Error(), "constructs.kind") {
		t.Error(err)
	}
}

// modeller stands for the package that keeps the models. A suggestion brings
// claims and one model that rests on them.
type modeller struct {
	lib    *library.Store
	impact []string // the experiments that use the edge
}

type modelBody struct {
	ClaimSet
	Recommendation *Recommendation `json:"recommendation"`
	Evidence       []int           `json:"evidence"`
}

func (*modeller) Kind() string { return "model" }

func (m *modeller) Preview(r refs.Resolver, c Content, _ *refs.Ref, s Selection) ([]refs.Output, error) {
	body, err := parse[modelBody](c.Body)
	if err != nil {
		return nil, err
	}
	out, claims, err := ClaimOutputs(m.lib, r.(*refs.View), c, body.ClaimSet, s.Claims)
	if err != nil {
		return nil, err
	}
	evidence := []refs.Ref{}
	for _, i := range body.Evidence {
		if ref, ok := claims[i]; ok {
			evidence = append(evidence, ref)
		}
	}
	b, err := json.Marshal(map[string]any{"origin": c.Origin.Origin, "evidence": evidence})
	return append(out, refs.Output{Kind: "model", ID: "m-" + strings.TrimPrefix(c.Origin.Origin.ID, "s-"), Content: b}), err
}

func (m *modeller) Explain(_ refs.Resolver, c Content, _ *refs.Ref, s Selection) (Details, error) {
	body, err := parse[modelBody](c.Body)
	if err != nil {
		return Details{}, err
	}
	d := Details{Omitted: body.Omitted(s.Claims)}
	for k, i := range body.Evidence {
		if !slices.Contains(s.Claims, i) {
			d.Omitted = append(d.Omitted, Omitted{fmt.Sprintf("evidence[%d]", k), "claim_not_selected"})
		}
	}
	d.Impact, err = json.Marshal(m.impact)
	return d, err
}

func (l *lab) model(node, expected string) modelBody {
	return modelBody{ClaimSet: l.claims(), Evidence: []int{0, 1}, Recommendation: &Recommendation{Role: "mediator", Theory: "理论推演", Claims: []Pointer{{Index: 0}},
		Node: node, Edge: "speed-resp", Indicator: "trust", Time: "0", Competitor: "招聘时间压力", Test: "固定紧迫性后比较", Expected: expected, Opposite: "信任较高时减弱"}}
}

func TestAdoptModel(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	o := l.submit(t, "model", l.model("trust", "+"))
	q := Choice{ID: o.Ref.ID, Selection: Selection{Claims: []int{0}}}
	p := l.preview(t, q)
	equal(t, p.Omitted, []Omitted{{"claims[1]", "not_selected"}, {"evidence[1]", "claim_not_selected"}})

	// An experiment that began to use the edge is news to the researcher.
	l.models.impact = []string{"experiment"}
	_, err := l.adopt(q, p)
	var changed *Changed
	if !errors.As(err, &changed) || string(changed.Now.Impact) != `["experiment"]` {
		t.Fatal(err)
	}
	if len(l.formal(t, "model"))+len(l.formal(t, "claim")) != 0 {
		t.Fatal("a refused adoption wrote something")
	}
	_, err = l.adopt(q, changed.Now)
	must(t, err)
	if len(l.formal(t, "model")) != 1 || len(l.formal(t, "claim")) != 1 {
		t.Fatal("not everything was written")
	}
}

// adoption writes passages, claims, a model and a decision. The process ends in
// the middle, and whoever comes next sees all of it or nothing.
func TestCrash(t *testing.T) {
	request := func(l *lab, id string) (AdoptRequest, error) {
		q := Choice{ID: id, Selection: Selection{Claims: []int{0, 1}}}
		p, err := l.Preview(study, q)
		return AdoptRequest{"adopt", q, p.Suggestion.SHA256, p.SHA256, "理由"}, err
	}
	if dir := os.Getenv("SUGGEST_DIR"); dir != "" {
		l := open(t, dir)
		q, err := request(l, os.Getenv("SUGGEST_ID"))
		must(t, err)
		l.Journal.Fault = func(at string) {
			if at == os.Getenv("SUGGEST_AT") {
				json.NewEncoder(os.Stdout).Encode(at)
				io.Copy(io.Discard, os.Stdin) // with the locks held, until the parent kills
				os.Exit(3)
			}
		}
		l.Adopt(study, me, q)
		os.Exit(4)
	}
	t.Parallel()
	for _, at := range []string{"prepared", "marked", "committed", "first-output", "outputs", "published"} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			o := l.submit(t, "model", l.model("trust", "+"))
			dir := l.Journal.Root.Name()
			c := exec.Command(os.Args[0], "-test.run=^TestCrash$")
			c.Env = append(os.Environ(), "SUGGEST_DIR="+dir, "SUGGEST_AT="+at, "SUGGEST_ID="+o.Ref.ID)
			in, err := c.StdinPipe()
			must(t, err)
			defer in.Close()
			out, err := c.StdoutPipe()
			must(t, err)
			must(t, c.Start())
			var got string
			err = json.NewDecoder(out).Decode(&got)
			c.Process.Signal(syscall.SIGKILL)
			c.Wait()
			if err != nil || got != at || c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal("did not end at", at, got, err)
			}

			again := open(t, dir)
			seen := len(again.formal(t, "passage")) + len(again.formal(t, "claim")) + len(again.formal(t, "model"))
			all, err := again.List(study)
			must(t, err)
			want := map[bool]int{true: 0, false: 6}[at == "prepared" || at == "marked"]
			if seen != want || (all[0].Decision != nil) != (want > 0) {
				t.Fatalf("%d objects are visible, want %d, with the decision %v", seen, want, all[0].Decision)
			}
			if want > 0 {
				return
			}
			q, err := request(again, o.Ref.ID)
			must(t, err)
			if r, err := again.Adopt(study, me, q); err != nil || len(r.Outputs) != 6 {
				t.Fatal(r, err)
			}
		})
	}
}

type candidate struct {
	Theory                                         *string
	Claim, Edge, Indicator, Competitor, Test, Node string
	Expected, Opposite                             string
	Time                                           int
}

// submitAll submits the candidates of the script.
func (l *lab) submitAll(t testing.TB) (list []refs.Ref, aliases map[string]string) {
	t.Helper()
	var story struct {
		Candidates []candidate
		Aliases    map[string]string
	}
	b, err := os.ReadFile(examples + "story.json")
	must(t, err)
	must(t, json.Unmarshal(b, &story))
	claims := map[string]refs.Ref{"mixed": l.known(t, "theoretical"), "survey": l.known(t, "association")}
	for _, c := range story.Candidates {
		r := Recommendation{Role: "mediator", Claims: []Pointer{{Ref: new(claims[c.Claim])}}, Node: c.Node, Edge: c.Edge, Indicator: c.Indicator,
			Time: fmt.Sprint(c.Time), Competitor: c.Competitor, Test: c.Test, Expected: c.Expected, Opposite: c.Opposite}
		if c.Theory != nil {
			r.Theory = *c.Theory
		}
		list = append(list, l.submit(t, "model", modelBody{Recommendation: &r}).Ref)
	}
	return list, story.Aliases
}

func (l *lab) sorted(t testing.TB, list []refs.Ref) (groups [][]int, clues map[string]string) {
	t.Helper()
	b, err := l.Board(study)
	must(t, err)
	for _, g := range b.Groups {
		var places []int
		for _, r := range g {
			places = append(places, slices.Index(list, r))
		}
		slices.Sort(places)
		groups = append(groups, places)
	}
	slices.SortFunc(groups, func(a, b []int) int { return a[0] - b[0] })
	clues = map[string]string{}
	for _, c := range b.Clues {
		clues[fmt.Sprint(slices.Index(list, c.Suggestion))] = c.Reason
	}
	return groups, clues
}

func TestP10_R04_10_Recommendation(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	var want struct {
		Story struct {
			Candidates [][]int
			Clues      map[string]string
		}
	}
	b, err := os.ReadFile(examples + "expected.json")
	must(t, err)
	must(t, json.Unmarshal(b, &want))
	list, aliases := l.submitAll(t)
	l.Aliases = func(*refs.View) (map[string]string, error) { return aliases, nil }
	groups, clues := l.sorted(t, list)
	equal(t, groups, want.Story.Candidates)
	equal(t, clues, want.Story.Clues)
	for i, reason := range clues {
		var n int
		fmt.Sscan(i, &n)
		_, err := l.Preview(study, Choice{ID: list[n].ID})
		refused(t, err, reason)
	}

	// Every part has to be there.
	for name, change := range map[string]func(*Recommendation){
		"theory": func(r *Recommendation) { r.Theory = " " }, "claims": func(r *Recommendation) { r.Claims = nil },
		"edge": func(r *Recommendation) { r.Edge = "" }, "indicator": func(r *Recommendation) { r.Indicator = "" },
		"time": func(r *Recommendation) { r.Time = "" }, "competitor": func(r *Recommendation) { r.Competitor = "" },
		"test": func(r *Recommendation) { r.Test = "" }, "role": func(r *Recommendation) { r.Role = "" },
		"expected": func(r *Recommendation) { r.Expected = "" }, "opposite": func(r *Recommendation) { r.Opposite = "" },
	} {
		m := l.model("trust", "+")
		change(m.Recommendation)
		o := l.submit(t, "model", m)
		if checks := decode[Suggestion](t, o.Content).Checks; !slices.Equal(checks, []Check{{"recommendation", MissingFields}}) {
			t.Error(name, checks)
		}
	}
	m := l.model("trust", "+")
	m.Claims[0].Relation = "association"
	equal(t, decode[Suggestion](t, l.submit(t, "model", m).Content).Checks, []Check{{"recommendation", AssociationOnly}})
	m.Recommendation = nil
	equal(t, decode[Suggestion](t, l.submit(t, "model", m).Content).Checks, []Check{{"recommendation", MissingFields}})
	m = l.model("trust", "+")
	m.Recommendation.Claims = []Pointer{{Index: 5}}
	_, err = l.propose(t, "model", m)
	is(t, err, refs.ErrInvalid)
}

func TestP10_R05_13_Group(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	list, aliases := l.submitAll(t)
	apart, _ := l.sorted(t, list)
	equal(t, apart, [][]int{{0}, {2}, {3}})
	l.Aliases = func(*refs.View) (map[string]string, error) { return aliases, nil }
	joined, _ := l.sorted(t, list)
	equal(t, joined, [][]int{{0, 2}, {3}})

	// The same variable elsewhere, or in the other role, is another structure.
	other := l.model("trust", "+")
	other.Recommendation.Edge = "resp-intent"
	list = append(list, l.submit(t, "model", other).Ref)
	other = l.model("trust", "+")
	other.Recommendation.Role = "moderator"
	list = append(list, l.submit(t, "model", other).Ref)
	joined, _ = l.sorted(t, list)
	equal(t, joined, [][]int{{0, 2}, {3}, {5}, {6}})
}

func TestP10_Q5780_Masking(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	raise, mask := l.model("ability", "+"), l.model("ability", "-")
	raise.Recommendation.Theory = "暖心措辞提升能力感知"
	mask.Recommendation.Theory = "暖心措辞掩盖低能力"
	list := []refs.Ref{l.submit(t, "model", raise).Ref, l.submit(t, "model", mask).Ref}
	groups, _ := l.sorted(t, list)
	equal(t, groups, [][]int{{0}, {1}})
	// The researcher can keep both. Neither replaces the other.
	for i, ref := range list {
		q := Choice{ID: ref.ID, Selection: Selection{Claims: []int{0}}}
		_, err := l.adopt(q, l.preview(t, q))
		must(t, err)
		if ids := l.formal(t, "model"); len(ids) != i+1 {
			t.Fatal(ids)
		}
	}
}

func TestParseObject(t *testing.T) {
	t.Parallel()
	ref := func(kind string) refs.Ref {
		return refs.Ref{Study: study, Kind: kind, ID: "a", Version: 1, SHA256: fs.Hash(nil)}
	}
	source := library.Allowed{Source: ref("source"), Level: "passages", Passages: []refs.Ref{ref("passage")}}
	good := map[string]any{
		"model_call":     ModelCall{study, nil, []refs.Ref{ref("start")}, []string{"m"}, []library.Allowed{source}},
		"propose":        Propose{study, nil, []string{"m"}, []string{"extract_claims"}},
		"read_source":    ReadSource{study, nil, []library.Allowed{source}},
		"search_library": SearchLibrary{study, nil, []Scope{{"fixture", []string{"psychology"}}}},
	}
	for action, x := range good {
		got, err := ParseObject(action, raw(t, x))
		must(t, err)
		equal(t, got, x)
		var m map[string]any
		must(t, json.Unmarshal(raw(t, x), &m))
		for name := range m {
			value := m[name]
			delete(m, name)
			if _, err := ParseObject(action, raw(t, m)); err == nil {
				t.Errorf("%s without %s", action, name)
			}
			m[name] = value
		}
		m["run"] = ref("run")
		if _, err := ParseObject(action, raw(t, m)); err == nil {
			t.Error(action, "with a run")
		}
		m["run"], m["more"] = nil, 1
		if _, err := ParseObject(action, raw(t, m)); err == nil {
			t.Error(action, "with another member")
		}
	}
	other := source
	other.Source.Study.ID = "other"
	level := source
	level.Level = "all"
	for name, c := range map[string]struct {
		action string
		x      any
	}{
		"tool":         {"propose", Propose{study, nil, []string{}, []string{"run"}}},
		"no tool":      {"propose", Propose{study, nil, []string{}, nil}},
		"start kind":   {"model_call", ModelCall{study, nil, []refs.Ref{ref("claim")}, nil, nil}},
		"no start":     {"model_call", ModelCall{study, nil, nil, nil, nil}},
		"other study":  {"read_source", ReadSource{study, nil, []library.Allowed{other}}},
		"level":        {"read_source", ReadSource{study, nil, []library.Allowed{level}}},
		"no source":    {"read_source", ReadSource{study, nil, nil}},
		"disciplines":  {"search_library", SearchLibrary{study, nil, []Scope{{"fixture", nil}}}},
		"no libraries": {"search_library", SearchLibrary{study, nil, nil}},
		"action":       {"run", good["propose"]},
	} {
		if _, err := ParseObject(c.action, raw(t, c.x)); !errors.Is(err, refs.ErrInvalid) {
			t.Error(name, err)
		}
	}
}
