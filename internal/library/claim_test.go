package library

import (
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestP10_R04_04_Measurement(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	x := statement("theoretical", append(l.cite("support", "coef"), l.cite("against", "other")...)...)
	x.Constructs = []RefOrText{{Text: "自主感"}}
	before := decode[Claim](t, l.draft(t, "autonomy", 0, x))
	if before.Measurable != "pending" || before.Measure != nil {
		t.Fatalf("%+v", before)
	}
	x.Measurable = "yes"
	_, err := l.AddClaim(study, me, ClaimRequest{l.head("m", 0), x, nil})
	is(t, err, refs.ErrInvalid) // nothing measures it yet

	before = l.adopt(t, "autonomy")
	o, err := l.SetMeasurable(study, me, MeasurableRequest{l.head("autonomy", 2), new("三题量表"), "yes"})
	must(t, err)
	after := decode[Claim](t, o)
	if after.Measurable != "yes" || *after.Measure != "三题量表" {
		t.Fatalf("%+v", after)
	}
	after.Measurable, after.Measure = before.Measurable, before.Measure
	equal(t, after, before)
	equal(t, l.admit(t, o.Ref, "support", Parts{[]int{0}, nil}), []string{})
}

func TestP10_R04_07_Association(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	survey := decode[Claim](t, l.latest(t, "claim", "survey"))
	if survey.Direction() != "unverified" || survey.Statistics[0].Check != OK || survey.Status != Adopted {
		t.Fatalf("%+v", survey)
	}
	if c := decode[Claim](t, l.latest(t, "claim", "effect")); c.Direction() != "" {
		t.Fatal(c.Direction())
	}
	cited := statement("association", append(l.cite("support", "survey"), l.cite("background", "other")...)...)
	number := func(change func(*Statistic)) Statistic {
		x := l.stat()
		change(&x)
		return x
	}
	l.draft(t, "sign", 0, cited, l.stat(), number(func(x *Statistic) { x.Value = "0.21" }))
	if c := decode[Claim](t, l.latest(t, "claim", "sign")); c.Statistics[0].Check != OK || c.Statistics[1].Check != ValueMismatch {
		t.Fatalf("%+v", c.Statistics)
	}
	_, err := l.AdoptClaim(study, me, AdoptRequest{l.head("sign", 1), "理由"})
	refused(t, err, ValueMismatch)
	// Without the wrong number it can be adopted.
	l.draft(t, "sign", 1, cited, l.stat())
	l.adopt(t, "sign")
	_, err = l.AdoptClaim(study, me, AdoptRequest{l.head("sign", 3), "理由"})
	refused(t, err, "already_adopted")

	for name, x := range map[string]Statistic{
		"background": number(func(x *Statistic) { x.Passage = l.passage["other"] }),
		"not cited":  number(func(x *Statistic) { x.Passage = l.passage["coef"] }),
		"kind":       number(func(x *Statistic) { x.Kind = "p" }),
		"unit":       number(func(x *Statistic) { x.Unit = "" }),
	} {
		if _, err := l.AddClaim(study, me, ClaimRequest{l.head("bad", 0), cited, []Statistic{x}}); err == nil {
			t.Error("accepted", name)
		}
	}
	// The number of a passage that cuts it is not a number of the article.
	q := l.quote(t, "cut", Excerpt{Source: l.source["s5"], Loc: Loc{Page: 1, Paragraph: 2}, Quote: "0.21", Span: Span{5, 9}})
	if q.Check != OK {
		t.Fatal(q.Check)
	}
	o := l.draft(t, "cut", 0, statement("association", l.cite("support", "cut")...), Statistic{Kind: "corr", Value: "0.21", Unit: "raw", Passage: l.passage["cut"], ValueSpan: Span{0, 4}})
	if c := decode[Claim](t, o); c.Statistics[0].Check != ValueMismatch {
		t.Fatal("a quote hid the sign")
	}
}

func (l *lab) latest(t testing.TB, kind, id string) (o refs.Object) {
	t.Helper()
	must(t, l.Read(study, func(r *Reader) (err error) { o, err = r.Latest(kind, id); return err }))
	return o
}

func TestP10_R04_15_Interview(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	s, _ := script()
	in := s.Literature.Interview
	x := statement("descriptive", l.cite("support", "interview")...)
	x.Scope.Design = "interview"
	x.Refutes, x.InferenceScope = &Refutes{in.Refutes, in.Form}, in.Inference_Scope
	l.draft(t, "one", 0, x)
	l.adopt(t, "one")

	share := Statistic{Kind: "share", Value: "1", Unit: "raw", Passage: l.passage["interview"], ValueSpan: Span{0, 1}}
	_, err := l.AddClaim(study, me, ClaimRequest{l.head("two", 0), x, []Statistic{share}})
	refused(t, err, "interview_share")
	for name, change := range map[string]func(*Statement){
		"form":        func(x *Statement) { x.Refutes = &Refutes{in.Refutes, "share"} },
		"proposition": func(x *Statement) { x.Refutes = &Refutes{"", in.Form} },
		"scope":       func(x *Statement) { x.InferenceScope = "" },
	} {
		bad := x
		change(&bad)
		if _, err := l.AddClaim(study, me, ClaimRequest{l.head("two", 0), bad, nil}); err == nil {
			t.Error("accepted without", name)
		}
	}
}

func TestAdmission(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	mixed, stable := l.claim["mixed"], l.claim["stable"]
	for _, c := range []struct {
		ref   refs.Ref
		use   string
		parts Parts
		want  []string
	}{
		{mixed, "support", Parts{[]int{0, 1}, nil}, []string{}},
		{mixed, "support", Parts{}, []string{"no_passage"}},
		{stable, "background", Parts{[]int{1}, nil}, []string{}},
		{stable, "against", Parts{[]int{1}, nil}, []string{"no_support"}},
		{stable, "inference", Parts{[]int{1}, nil}, []string{"no_support"}},
		{stable, "measurement", Parts{[]int{1}, nil}, []string{"no_support"}},
	} {
		equal(t, l.admit(t, c.ref, c.use, c.parts), c.want)
	}
	first := l.claim["effect"]
	o := l.latest(t, "claim", "effect")
	draft, err := l.AddClaim(study, me, ClaimRequest{l.head("effect", o.Ref.Version), statement("theoretical", l.cite("support", "coef")...), nil})
	must(t, err)
	equal(t, l.admit(t, draft.Ref, "support", Parts{[]int{0}, nil}), []string{"not_adopted"})
	equal(t, l.admit(t, first, "support", Parts{[]int{0}, nil}), []string{})

	// A claim that only has a counterexample or background supports nothing.
	l.draft(t, "bare", 0, statement("descriptive", l.cite("against", "other")...))
	l.adopt(t, "bare")
	equal(t, l.admit(t, l.claim["bare"], "support", Parts{[]int{0}, nil}), []string{"no_support"})
	must(t, l.Read(study, func(r *Reader) error {
		for name, p := range map[string]Parts{"passage": {[]int{9}, nil}, "statistic": {[]int{0}, []int{0}}, "negative": {[]int{-1}, nil}} {
			if _, err := r.Admissible(mixed, "support", p); err == nil {
				t.Error("accepted a part that is not there:", name)
			}
		}
		_, err := r.Admissible(mixed, "proof", Parts{[]int{0}, nil})
		is(t, err, refs.ErrInvalid)
		_, err = r.Admissible(l.source["s1"], "support", Parts{})
		is(t, err, refs.ErrKind)
		return nil
	}))
}

func TestP10_R04_11_Alignment(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	a, b := l.claim["effect"], l.claim["survey"]
	rows := func() []AlignedRow {
		var out []AlignedRow
		for _, d := range dimensions {
			row := AlignedRow{d, []AlignedCell{{a, "甲", "unknown", nil}, {b, "乙", "unknown", nil}}}
			if d == "time" || d == "definition" {
				row.Cells = []AlignedCell{{a, "甲", "same", []refs.Ref{l.passage["coef"]}}, {b, "甲", "same", []refs.Ref{l.passage["survey"]}}}
			}
			if d == "statistic" {
				row.Cells = []AlignedCell{{a, "0.42", "different", []refs.Ref{l.passage["coef"]}}, {b, "-0.21", "different", []refs.Ref{l.passage["survey"]}}}
			}
			out = append(out, row)
		}
		return out
	}
	conflict := Conflict{"时点与定义相同，方向仍相反", []refs.Ref{a, b}}
	o, err := l.SaveAlignment(study, me, AlignmentRequest{l.head("a", 0), Alignment{[]refs.Ref{a, b}, rows(), []Conflict{conflict}}})
	must(t, err)
	if x := decode[Alignment](t, o); len(x.Conflicts) != 1 || x.Conflicts[0].Text != conflict.Text {
		t.Fatalf("%+v", x)
	}
	for name, change := range map[string]func(*Alignment){
		"one claim":      func(x *Alignment) { x.Claims = x.Claims[:1] },
		"claim twice":    func(x *Alignment) { x.Claims = []refs.Ref{a, a} },
		"dimension":      func(x *Alignment) { x.Rows = x.Rows[1:] },
		"no passage":     func(x *Alignment) { x.Rows[0].Cells[0].State = "same" },
		"state":          func(x *Alignment) { x.Rows[0].Cells[0].State = "majority" },
		"other's words":  func(x *Alignment) { x.Rows[1].Cells[0].Passages = []refs.Ref{l.passage["survey"]} },
		"order":          func(x *Alignment) { slices.Reverse(x.Rows[0].Cells) },
		"other conflict": func(x *Alignment) { x.Conflicts = []Conflict{{"甲", []refs.Ref{a, l.claim["mixed"]}}} },
	} {
		x := Alignment{[]refs.Ref{a, b}, rows(), []Conflict{conflict}}
		change(&x)
		if _, err := l.SaveAlignment(study, me, AlignmentRequest{l.head("a", 1), x}); err == nil {
			t.Error("accepted", name)
		}
	}
}
