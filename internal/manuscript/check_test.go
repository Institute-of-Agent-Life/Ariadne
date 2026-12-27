package manuscript

import (
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

// check writes one sentence whose only number is bound, and checks it.
func (l *lab) number(sentence, words string, b Binding) Checked {
	l.t.Helper()
	l.write(sentence + "\n")
	b.ID, b.Anchor = "n", l.words(sentence, words)
	l.mark(Marks{Numbers: []Binding{b}})
	all := l.report().Numbers
	i := slices.IndexFunc(all, func(c Checked) bool { return c.Number.Text == words })
	if i < 0 {
		l.t.Fatal("not found", all)
	}
	return all[i]
}

func points(t *testing.T, texts []string) []bool {
	t.Helper()
	l := newLab(t)
	l.cells["sun/score"], l.cells["moon/score"] = "0.20", "0.21"
	out := []bool{}
	for _, text := range texts {
		args := []ResultLoc{measuredAt("sun"), measuredAt("moon")}
		op := "diff"
		if strings.HasPrefix(text, "相對") {
			op = "percent"
		}
		c := l.number(text, numbers(text)[0].Text, Binding{Value: Formula{Op: op, Args: args}, Unit: Fraction})
		out = append(out, c.State == Agrees)
		if text == "增加 1%" {
			equal(t, c.State, UnitMismatch)
		}
	}
	return out
}

func TestP13_Q7575(t *testing.T) {
	want, texts := script(t).Expected.Numbers, []string{}
	for _, f := range script(t).Numbers.Forms {
		texts = append(texts, f.Text)
	}
	equal(t, points(t, texts), want.Valid)
	texts[1] = "相對增加 1%"
	equal(t, points(t, texts), []bool{true, false, false, false})
	// The same four without any binding, by the two percentages of the sentence.
	problems := func(change string) []string {
		out := []string{}
		for _, x := range shares(refs.Ref{}, "比例從 20% 升至 21%，"+change+"。") {
			equal(t, []string{x.Points, x.Relative}, []string{strconv.Itoa(want.Points), strconv.Itoa(want.Relative)})
			out = append(out, x.Problem)
		}
		return out
	}
	for change, problem := range map[string][]string{"增加 1 個百分點": {}, "相對增加 5%": {}, "增加 1%": {"ambiguous"}, "相對增加 1%": {Mismatch}, "增加 5 個百分點": {Mismatch}, "共 3 組": {}} {
		equal(t, problems(change), problem)
	}
	equal(t, shares(refs.Ref{}, "From 0% to 5%, a relative increase of 5%.")[0].Problem, NoValue)
	equal(t, shares(refs.Ref{}, "From 20% to 21%, a change of 1 percentage points."), []Share{})
}

func TestP13_R16_05(t *testing.T) {
	s := script(t)
	wrong := func(texts []string) []int {
		out := []int{}
		for i, text := range texts {
			l := newLab(t)
			c := l.number("系数为 "+text+"。", text, Binding{Value: Formula{Loc: new(at("new", "speed", "estimate"))}, Digits: &s.Numbers.Digits})
			equal(t, c.Expected, "0.22")
			if c.State == Mismatch {
				out = append(out, i)
			} else {
				equal(t, c.State, Agrees)
			}
		}
		return out
	}
	texts := []string{}
	for _, x := range s.Numbers.Rounding {
		texts = append(texts, x.Text)
	}
	equal(t, wrong(texts), s.Expected.Numbers.Rounding)
	texts[1] = "0.22"
	equal(t, wrong(texts), []int{0, 2})
}

func TestNumberAgainstItsResult(t *testing.T) {
	value := Formula{Loc: new(at("new", "speed", "estimate"))} // 0.215
	n := Formula{Loc: new(at("new", "speed", "n"))}            // 4
	for _, x := range []struct {
		sentence, words string
		b               Binding
		want            string
	}{
		{"系数为 0.215。", "0.215", Binding{Value: value}, Agrees},
		{"系数为 0.22。", "0.22", Binding{Value: value}, Agrees}, // half goes away from zero
		{"系数为 0.21。", "0.21", Binding{Value: value}, Mismatch},
		{"系数为 -0.215。", "-0.215", Binding{Value: value}, Mismatch},
		{"系数为 0.215***。", "0.215", Binding{Value: value}, Agrees},
		{"系数为 ０．２１５。", "０．２１５", Binding{Value: value}, Agrees},
		{"占 21.5%。", "21.5%", Binding{Value: value, Unit: Fraction}, Unconfirmed}, // the report names no unit
		{"占 0.215。", "0.215", Binding{Value: value, Unit: Fraction}, Unconfirmed},
		{"占 0.215%。", "0.215%", Binding{Value: value, Unit: Percent}, Unconfirmed},
		{"占 21.5%。", "21.5%", Binding{Value: value}, Unconfirmed},
		{"高 21.5 个百分点。", "21.5 个百分点", Binding{Value: value, Unit: Fraction}, UnitMismatch},
		{"高 0.215 个百分点。", "0.215 个百分点", Binding{Value: value, Unit: Point}, Unconfirmed},
		{"高 0.215%。", "0.215%", Binding{Value: value, Unit: Point}, UnitMismatch},
		{"系数 > 0.2。", "0.2", Binding{Value: value}, Agrees},
		{"系数 < 0.2。", "0.2", Binding{Value: value}, Mismatch},
		{"系数 ≥ 0.215。", "0.215", Binding{Value: value}, Agrees},
		{"系数 < 0.215。", "0.215", Binding{Value: value}, Mismatch},
		{"共 4 组。", "4", Binding{Value: n}, Agrees},
		{"共 5 组。", "5", Binding{Value: n}, Mismatch},
	} {
		l := newLab(t)
		c := l.number(x.sentence, x.words, x.b)
		if c.State != x.want {
			t.Errorf("%s %+v", x.sentence, c)
		}
	}
	// Two relative changes and a quotient.
	l := newLab(t)
	args := []ResultLoc{at("old", "speed", "estimate"), at("new", "speed", "estimate")} // 0.20 to 0.215
	for sentence, want := range map[string]string{"相对增加 7.5%。": Agrees, "相对增加 8%。": Agrees, "增加 7.5%。": UnitMismatch} {
		equal(t, l.number(sentence, numbers(sentence)[0].Text, Binding{Value: Formula{Op: "percent", Args: args}}).State, want)
	}
	equal(t, l.number("是原来的 1.075 倍。", "1.075", Binding{Value: Formula{Op: "ratio", Args: args}}).State, Agrees)
	equal(t, l.number("差 0.015。", "0.015", Binding{Value: Formula{Op: "diff", Args: args}}).State, Agrees)
	mixed := []ResultLoc{args[0], at("new", "speed", "se")}
	equal(t, l.number("差 0.015。", "0.015", Binding{Value: Formula{Op: "diff", Args: mixed}}).State, UnitMismatch)
	// A report says nothing about its denominator.
	c := l.number("系数为 0.215，样本不同。", "0.215", Binding{Value: value, Context: Context{Denominator: "全部回复", Window: "2025"}})
	equal(t, *c.Context, Context{Denominator: "全部回复", Window: "2025"})
	equal(t, []any{c.State, c.Note, c.Source}, []any{Unconfirmed, "结果没有证实：分母、时间窗", nil})
	equal(t, c.Results, []refs.Ref{runRef("new")})
}

// Numbers of two kinds are not set against each other, whatever their size.
func TestUnitsOfTwoResults(t *testing.T) {
	l := newLab(t)
	l.cells["people/score"], l.cells["days/score"] = "20", "21"
	l.outputs["a.csv"], l.outputs["b.csv"] = []byte("group,rate,age\nfast,20,21\nslow,21,30\n"), []byte("group,rate,age\nslow,21,30\nfast,20,21\n")
	column := func(file, group, name string) ResultLoc {
		return ResultLoc{runRef("new"), Locator{Output: &OutputAt{Path: file, SHA256: fs.Hash(l.outputs[file]), Key: map[string]string{"group": group}, Column: name}}}
	}
	l.runs["other"] = report("speed", "1.215", "0.04", 4)
	l.runs["other"].Report.Formula.Outcome = "warmth"
	l.runs["wide"] = report("speed", "1.215", "0.04", 5)
	table := l.compared("comparison-0.0001.json")
	two := []ResultLoc{measuredAt("people"), measuredAt("days")}
	for _, x := range []struct {
		people, days string
		args         []ResultLoc
		want, note   string
	}{
		{"person", "day", two, UnitMismatch, "unit_mismatch"},
		{"?", "day", two, Unconfirmed, "unit_unknown"},
		{"?", "?", two, Unconfirmed, "unit_unknown"},
		{"day", "day", two, Agrees, ""},
		{"", "", []ResultLoc{column("a.csv", "fast", "rate"), column("a.csv", "slow", "age")}, Unconfirmed, "unit_unknown"},
		{"", "", []ResultLoc{column("a.csv", "fast", "rate"), column("b.csv", "slow", "rate")}, Unconfirmed, "unit_unknown"},
		{"", "", []ResultLoc{column("a.csv", "fast", "rate"), measuredAt("days")}, Unconfirmed, "unit_unknown"},
		{"", "", []ResultLoc{column("a.csv", "fast", "rate"), column("a.csv", "slow", "rate")}, Agrees, ""},
		{"", "", []ResultLoc{at("new", "speed", "estimate"), at("other", "speed", "estimate")}, UnitMismatch, "unit_mismatch"},
		{"", "", []ResultLoc{at("new", "speed", "estimate"), at("wide", "speed", "estimate")}, Agrees, ""},
		{"", "", []ResultLoc{at("other", "speed", "n"), at("wide", "speed", "n")}, Agrees, ""},
		{"", "", []ResultLoc{at("wide", "speed", "estimate"), cell(table, "cells", "A", "estimate")}, Unconfirmed, "unit_unknown"},
	} {
		l.units["people/score"], l.units["days/score"] = x.people, x.days
		c := l.number("差 1。", "1", Binding{Value: Formula{Op: "diff", Args: x.args}})
		equal(t, []string{c.State, c.Note}, []string{x.want, x.note})
	}
	// Two standardised scores are only alike on one scale.
	l.units["people/score"], l.units["days/score"] = "sd", "sd"
	l.contexts["people/score"] = Context{Scale: "within"}
	equal(t, l.number("差 1。", "1", Binding{Value: Formula{Op: "diff", Args: two}}).State, UnitMismatch)
	l.contexts["days/score"] = Context{Scale: "within"}
	equal(t, l.number("差 1。", "1", Binding{Value: Formula{Op: "diff", Args: two}}).State, Agrees)
}

// What the text says about a number has to be what the result says.
func TestContextOfAResult(t *testing.T) {
	l := newLab(t)
	source := Context{"全部回复", "2025", "within"}
	l.cells["sun/score"], l.contexts["sun/score"], l.units["sun/score"] = "0.2", source, "sd"
	value := Formula{Loc: new(measuredAt("sun"))}
	for _, x := range []struct {
		says Context
		note string
	}{
		{Context{}, ""}, {source, ""}, {Context{Window: "2025"}, ""},
		{Context{"部分回复", "2025", "within"}, "分母"}, {Context{"全部回复", "2024", "within"}, "时间窗"}, {Context{"全部回复", "2025", "overall"}, "尺度"},
		{Context{"部分回复", "2024", "overall"}, "分母、时间窗、尺度"},
	} {
		c := l.number("系数 0.2。", "0.2", Binding{Value: value, Context: x.says})
		equal(t, *c.Source, source)
		if x.note == "" {
			equal(t, []string{c.State, c.Note}, []string{Agrees, ""})
		} else {
			equal(t, []string{c.State, c.Note}, []string{Unconfirmed, "结果没有证实：" + x.note})
		}
	}
	// A wrong number stays wrong.
	equal(t, l.number("系数 0.3。", "0.3", Binding{Value: value, Context: Context{Window: "2024"}}).State, Mismatch)
	// The unit that the researcher names is the unit of the result.
	for unit, want := range map[string]string{"sd": UnitMismatch, Percent: UnitMismatch, "?": Unconfirmed, Fraction: Agrees} {
		l.units["sun/score"] = unit
		equal(t, l.number("占 20%。", "20%", Binding{Value: value, Unit: Fraction}).State, want)
	}
	l.units["sun/score"] = Fraction
	equal(t, l.number("占 0.2。", "0.2", Binding{Value: value}).State, UnitMismatch)
	// Of two results only what both say is known.
	l.cells["moon/score"], l.contexts["moon/score"] = "0.3", Context{"全部回复", "2024", "within"}
	args := []ResultLoc{measuredAt("sun"), measuredAt("moon")}
	equal(t, l.number("差 0.1。", "0.1", Binding{Value: Formula{Op: "ratio", Args: args}, Unit: Fraction}).State, Mismatch)
	equal(t, l.number("高 10 个百分点。", "10 个百分点", Binding{Value: Formula{Op: "diff", Args: args}, Unit: Fraction, Context: Context{Denominator: "全部回复"}}).State, Agrees)
	equal(t, l.number("高 10 个百分点。", "10 个百分点", Binding{Value: Formula{Op: "diff", Args: args}, Unit: Fraction, Context: Context{Window: "2024"}}).State, Unconfirmed)
}

func TestDirectionOfAShare(t *testing.T) {
	for text, want := range map[string]string{
		"从20%到21%，增加1个百分点。": "", "从20%到21%，减少1个百分点。": Mismatch, "从21%到20%，减少1个百分点。": "", "从21%到20%，增加1个百分点。": Mismatch,
		"从20%到21%，相对增加5%。": "", "从20%到21%，相对减少5%。": Mismatch, "从20%到19%，相对减少5%。": "", "从20%到19%，相对增加5%。": Mismatch,
		"从20%到21%，变化1个百分点。": "", "从20%到19%，变化1个百分点。": "", "从20%到19%，变化-1个百分点。": "", "从20%到21%，变化-1个百分点。": Mismatch,
		"从20%上升到21%。": "", "从20%下降到21%。": Mismatch, "从21%升至20%。": Mismatch, "从21%降至20%。": "",
		"从20%到19%，减少-1个百分点。": "ambiguous", "从20%到21%，没有增加1个百分点。": "ambiguous", "从20%到21%，有1个百分点的下降。": Mismatch,
		"从20%到21%，增加1个百分点，从30%升到40%。": "", "从20%到21%，增加1个百分点，从30%升到40%，增加9个百分点。": Mismatch,
		"From 20% to 21%, an increase of 1 percentage point.": "", "From 20% to 21%, a decrease of 1 percentage point.": Mismatch,
	} {
		got := []string{}
		for _, x := range shares(refs.Ref{}, text) {
			got = append(got, x.Problem)
		}
		if strings.Join(got, " ") != want {
			t.Error(text, got)
		}
	}
}

func TestDirectionOfABoundNumber(t *testing.T) {
	l := newLab(t)
	l.runs["less"] = report("speed", "-0.215", "0.04", 4)
	l.cells["low/score"], l.cells["high/score"] = "0.20", "0.21"
	rise, fall := []ResultLoc{measuredAt("low"), measuredAt("high")}, []ResultLoc{measuredAt("high"), measuredAt("low")}
	change := func(args []ResultLoc) Binding { return Binding{Value: Formula{Op: "diff", Args: args}, Unit: Fraction} }
	plus, minus := Binding{Value: Formula{Loc: new(at("new", "speed", "estimate"))}}, Binding{Value: Formula{Loc: new(at("less", "speed", "estimate"))}}
	for _, x := range []struct {
		sentence string
		b        Binding
		want     string
	}{
		{"增加 1 个百分点。", change(rise), Agrees}, {"减少 1 个百分点。", change(rise), Mismatch},
		{"增加 1 个百分点。", change(fall), Mismatch}, {"减少 1 个百分点。", change(fall), Agrees},
		{"变化为 -1 个百分点。", change(fall), Agrees}, {"减少 -1 个百分点。", change(fall), Unclear},
		{"没有减少 1 个百分点。", change(fall), Unclear}, {"有 1 个百分点的下降。", change(fall), Agrees}, {"有 1 个百分点的下降。", change(rise), Mismatch},
		{"回复变快以后意愿降低，约 1 个百分点。", change(fall), Agrees}, {"速度提高时，意愿减少 1 个百分点。", change(fall), Agrees},
		{"意愿下降了 0.215。", minus, Agrees}, {"意愿下降了 0.215。", plus, Mismatch}, {"意愿提高约 0.215。", plus, Agrees}, {"意愿提高约 0.215。", minus, Mismatch},
		{"Goodwill decreased by 0.215.", minus, Agrees}, {"Goodwill decreased by 0.215.", plus, Mismatch},
		{"系数为 -0.215。", minus, Agrees}, {"在更小的样本里系数为 0.215。", plus, Agrees},
		{"系数为 − 0.215。", plus, Unclear}, {"系数为 − 0.215。", minus, Unclear}, {"系数为 – 0.215。", plus, Unclear}, {"系数为 —— 0.215。", plus, Unclear},
	} {
		c := l.number(x.sentence, numbers(x.sentence)[0].Text, x.b)
		if c.State != x.want {
			t.Errorf("%s %+v", x.sentence, c)
		}
	}
	// A range is not a sign.
	for _, text := range []string{"0.1 - 0.2", "10% – 20%"} {
		all := numbers(text)
		equal(t, []string{all[0].Kind, all[1].Kind}, []string{Value, Value})
	}
}

func TestNumbersWithoutASource(t *testing.T) {
	l := newLab(t)
	l.write("系数为 0.21，见表 2，2024-05-01 收集。\n")
	r := l.report()
	equal(t, len(r.Numbers), 1)
	equal(t, []string{r.Numbers[0].State, r.Numbers[0].Note, r.Numbers[0].Expected}, []string{Unsourced, unsourcedText, ""})
	_, err := l.Store.Check(home, l.paper, "talk")
	is(t, err, refs.ErrNotFound)
}

func TestBindingOfAChangedSentence(t *testing.T) {
	l := newLab(t)
	value := Formula{Loc: new(at("new", "speed", "estimate"))}
	first := "这一组人的系数为 0.215，与预期一致。"
	x := l.write(first + "\n")
	l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(first, "0.215"), Value: value}}})
	next := func(text string) []Checked {
		l.write(text+"\n", Tie{x.Paragraphs[0].Sentences[0].ID, text})
		out := l.report().Numbers
		l.write(first + "\n")
		x = l.open(l.doc)
		l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(first, "0.215"), Value: value}}})
		return out
	}
	equal(t, l.report().Numbers[0].Pending, false)
	got := next("这一组人的系数为 0.215，与预期不同。")[0]
	equal(t, []any{got.State, got.Pending}, []any{Agrees, true})
	// With another number nobody knows which result is meant.
	got = next("这一组人的系数为 0.31，与预期一致。")[0]
	equal(t, []any{got.State, got.Pending, got.Expected}, []any{Unsourced, false, ""})
}

// One long sentence costs no more than many short ones.
func TestLongSentences(t *testing.T) {
	quick(t)
	for _, x := range []string{"0.21 ", "從 20% 升至 21%，增加 1%，", "從 20% 升至 21%，", "增加 1%，", "促進", "不促進 5%", "cause "} {
		l := newLab(t)
		began := spent(t)
		l.write(strings.Repeat(x, 400000/len(x)) + "\n")
		l.mark(Marks{CausalWords: []string{"帶動"}})
		l.report()
		l.search(Query{Results: []ResultLoc{at("old", "speed", "estimate")}, Names: []string{"進"}, Direction: up, Narrowed: "a"})
		if took := spent(t) - began; took > 12*time.Second {
			t.Errorf("%q took %v", x, took)
		}
	}
}

func TestNumberOfALostRun(t *testing.T) {
	l := newLab(t)
	line := "甲组 0.20，乙组 0.215。"
	x := l.write(line + "\n")
	l.mark(Marks{Numbers: []Binding{{ID: "a", Anchor: l.words(line, "0.20"), Value: Formula{Loc: new(at("old", "speed", "estimate"))}},
		{ID: "b", Anchor: l.words(line, "0.215"), Value: Formula{Loc: new(at("new", "speed", "estimate"))}}}})
	l.untrusted["old"] = true
	got := l.report().Numbers
	equal(t, []string{got[0].State, got[0].Note, got[1].State}, []string{NoValue, "result_unusable", Agrees})
	l.claim("c", line, says("0", line, line, measured(at("new", "speed", "estimate"), Supports)))
	bare := *l.Store
	bare.Runs = nil
	_, err := bare.Check(home, l.paper, "body")
	is(t, err, ErrNotWired)
	_, err = bare.Chain(home, x.ofSentence(x.Paragraphs[0].Sentences[0].ID), "sample")
	is(t, err, ErrNotWired)
}

func TestNumbersThatAreNoStatement(t *testing.T) {
	l := newLab(t)
	l.write("正文一句話。\n\n```\nrate from 20% to 21%, a change of 1%, causes 0.5\n```\n")
	r := l.report()
	equal(t, []int{len(r.Numbers), len(r.Shares), len(r.Causal)}, []int{0, 0, 0})
	c := l.number("系数为 0.215/2。", "0.215", Binding{Value: Formula{Loc: new(at("new", "speed", "estimate"))}})
	equal(t, []string{c.State, c.Expected}, []string{Unclear, ""})
}

func TestSameResultInSeveralPlaces(t *testing.T) {
	l := newLab(t)
	value := Formula{Loc: new(at("new", "speed", "estimate"))}
	l.write("正文系数为 0.215。摘要系数为 0.22。\n")
	l.mark(Marks{Numbers: []Binding{{ID: "a", Anchor: l.words("正文系数为 0.215。", "0.215"), Value: value}, {ID: "b", Anchor: l.words("摘要系数为 0.22。", "0.22"), Value: value}}})
	body := l.doc
	o, err := l.Import(home, me, ImportRequest{Head: l.head("talk", 0), Paper: l.paper, Format: Markdown, Data: []byte("演讲系数为 0.23。\n")})
	must(t, err)
	talk := l.open(o.Ref)
	_, err = l.Annotate(home, me, NotesRequest{Head: l.head("talk", 0), Paper: l.paper, Marks: Marks{Numbers: []Binding{{ID: "c", Anchor: Anchor{Document: o.Ref, Sentence: talk.Paragraphs[0].Sentences[0].ID, Span: Span{6, 10}, Text: "0.23"}, Value: value}}}})
	must(t, err)
	r := l.report()
	equal(t, len(r.Numbers), 2)
	equal(t, len(r.Together), 1)
	texts := []string{}
	for _, c := range r.Together[0].Numbers {
		texts = append(texts, c.Number.Text+" "+c.State)
	}
	equal(t, texts, []string{"0.215 ok", "0.22 ok", "0.23 mismatch"})
	equal(t, r.Document, body)
}

func (l *lab) compared(name string) refs.Ref {
	l.t.Helper()
	b, err := os.ReadFile(examples + name)
	must(l.t, err)
	var x struct {
		Request struct {
			ComparisonRequest
			specdiff.Tolerance
		}
		Output json.RawMessage
	}
	must(l.t, json.Unmarshal(b, &x))
	x.Request.ComparisonRequest.Tolerance = &x.Request.Tolerance
	for _, r := range x.Request.runs() {
		l.runs[r.ID], l.digests[r.ID] = &Result{}, r.SHA256
	}
	l.Compare = func(specdiff.SequenceRequest) (any, error) { return x.Output, nil }
	o, err := l.SaveComparison(home, me, SaveComparisonRequest{RequestID: l.head("", 0).RequestID, Paper: l.paper, ComparisonRequest: x.Request.ComparisonRequest})
	must(l.t, err)
	return o.Ref
}

func cell(ref refs.Ref, table, key, field string) ResultLoc {
	return ResultLoc{ref, Locator{Comparison: &ComparisonAt{table, key, field}}}
}

func TestP13_C17_cite_not_estimable_cell(t *testing.T) {
	want := script(t).Expected.Numbers
	l := newLab(t)
	ref := l.compared("comparison-0.0001.json")
	c := l.number("系数为 0.215。", "0.215", Binding{Value: Formula{Loc: new(cell(ref, "cells", "D", "estimate"))}})
	equal(t, []string{c.State, c.Note}, []string{want.Cell, "not_estimable"})
	equal(t, c.Expected, "")
	equal(t, l.number("系数为 0.215。", "0.215", Binding{Value: Formula{Loc: new(cell(ref, "cells", "A", "estimate"))}}).State, Agrees)
	// A number that somebody put into the cell is still not an estimate.
	x, err := load[Comparison](l.disk(), "comparison", ref)
	must(t, err)
	x.Output = json.RawMessage(strings.Replace(string(x.Output), `"missing lag","estimate":null`, `"missing lag","estimate":0.3`, 1))
	q, err := x.value(ComparisonAt{"cells", "D", "estimate"})
	must(t, err)
	equal(t, q.Reason, "not_estimable")
	if !strings.Contains(string(x.Output), "0.3") {
		t.Fatal("the cell was not filled")
	}
	// A denominator of zero gives no number either.
	l.cells["sun/score"], l.cells["moon/score"] = "0", "0.21"
	c = l.number("相对增加 5%。", "5%", Binding{Value: Formula{Op: "percent", Args: []ResultLoc{measuredAt("sun"), measuredAt("moon")}}, Unit: Fraction})
	equal(t, []string{c.State, c.Note}, []string{want.Zero, "zero_denominator"})
}

func TestComparisonValues(t *testing.T) {
	l := newLab(t)
	ref := l.compared("comparison-0.0001.json")
	for _, x := range []struct{ table, key, field, want, reason string }{
		{"cells", "A", "ci.lo", "", "missing"}, {"cells", "A", "estimate", "0.215", ""}, {"cells", "A", "n", "4", ""}, {"cells", "A", "se", "", "missing"}, {"cells", "Z", "n", "", "missing"},
		{"steps", "A>B:sample", "delta", "0.0", ""}, {"steps", "A>B:sample", "interval.lo", "", "not_estimated"}, {"steps", "B>A:sample", "delta", "", "missing"},
		{"total", "", "delta", "0", ""}, {"total", "", "interval.hi", "", "not_estimated"},
	} {
		q, err := l.value(cell(ref, x.table, x.key, x.field))
		must(t, err)
		equal(t, []string{q.Number, q.Reason}, []string{x.want, x.reason})
	}
	is(t, cell(ref, "total", "x", "delta").check(), refs.ErrInvalid)
	filled := func(cell, run string) string {
		return `{"cell":"` + cell + `","run":"` + run + `","run_sha256":"` + runRef(run).SHA256 + `","status":"ok","estimate":1}`
	}
	x := Comparison{Request: ComparisonRequest{OriginalOld: runRef("old"), CommonOld: runRef("old"), CommonNew: runRef("new")}, Output: json.RawMessage(`{"schema":"` + specdiff.SequenceSchema + `","cells":[` +
		filled("A", "old") + "," + filled("B", "old") + "," + filled("C", "new") + `],"steps":[{"from":"A","to":"B","kind":"sample","delta":0.1,"interval":{"status":"estimated","ci":[-0.1,0.3]}}],"total":0.4}`)}
	for field, want := range map[string]string{"delta": "0.1", "interval.lo": "-0.1", "interval.hi": "0.3"} {
		q, err := x.value(ComparisonAt{"steps", "A>B:sample", field})
		must(t, err)
		equal(t, q.Number, want)
	}
	q, err := x.value(ComparisonAt{"total", "", "delta"})
	must(t, err)
	equal(t, q.Number, "0.4")
	for loc, want := range map[string]string{"speed/ci.lo": "0.1", "speed/ci.hi": "0.3", "speed/groups": "3", "warmth/n": ""} {
		term, field, _ := strings.Cut(loc, "/")
		q, err := l.value(at("new", term, field))
		must(t, err)
		equal(t, []string{q.Number, q.Reason}, []string{want, map[bool]string{true: "missing"}[want == ""]})
	}
	q, err = l.compute(Formula{Op: "diff", Args: []ResultLoc{at("new", "warmth", "n"), at("new", "speed", "n")}})
	must(t, err)
	equal(t, q.Reason, "missing")
	l.cells["sun/score"] = "-"
	q, err = l.value(measuredAt("sun"))
	must(t, err)
	equal(t, q.Reason, "missing")
	equal(t, short(big.NewRat(1, 3)), "0.333333333333")
	is(t, cell(ref, "steps", "A>B:sample", "se").check(), refs.ErrInvalid)
	// Another tolerance is another object, and the first one stays as it was.
	other := l.compared("comparison-0.001.json")
	if other.ID == ref.ID {
		t.Fatal("two settings share an object")
	}
	equal(t, l.compared("comparison-0.0001.json"), ref)
	raw, err := l.disk().Resolve(ref)
	must(t, err)
	equal(t, fs.Hash(raw.Content), ref.ID)
}

func TestComparisonRefusals(t *testing.T) {
	l := newLab(t)
	good := ComparisonRequest{OriginalOld: runRef("old"), CommonOld: runRef("old"), CommonNew: runRef("new")}
	table := func(run, sha string) any {
		return map[string]any{"schema": specdiff.SequenceSchema, "cells": []any{map[string]any{"cell": "A", "run": run, "run_sha256": sha, "status": "ok", "estimate": 1}}}
	}
	ask := func(q ComparisonRequest, by refs.Actor) error {
		_, err := l.SaveComparison(home, by, SaveComparisonRequest{RequestID: l.head("", 0).RequestID, Paper: l.paper, ComparisonRequest: q})
		return err
	}
	is(t, ask(good, me), ErrNotWired)
	l.Compare = func(specdiff.SequenceRequest) (any, error) { return table("old", runRef("new").SHA256), nil }
	is(t, ask(good, me), refs.ErrDigest)
	l.Compare = func(specdiff.SequenceRequest) (any, error) { return map[string]any{"schema": "other/v1"}, nil }
	is(t, ask(good, me), refs.ErrDamaged)
	l.Compare = func(specdiff.SequenceRequest) (any, error) { return table("old", runRef("old").SHA256), nil }
	is(t, ask(good, bot), refs.ErrIdentity)
	same := good
	same.CommonNew = runRef("old")
	is(t, ask(same, me), refs.ErrInvalid)
	must(t, ask(good, me))
	// The same comparison is not made a second time.
	called := false
	l.Compare = func(specdiff.SequenceRequest) (any, error) { called = true; return nil, nil }
	must(t, ask(good, me))
	equal(t, called, false)
	l.revoked[runRef("new")] = true
	refused(t, ask(good, me), Revoked)
	equal(t, called, false)
}

func TestCellsOfAFile(t *testing.T) {
	l := newLab(t)
	data := []byte("\ufeffgroup,wave,rate\nfast,1,0.21\nfast,2,0.25\nslow,1,\nslow,2,oops\n")
	l.outputs["out/rate.csv"] = data
	loc := func(key map[string]string, column string) ResultLoc {
		return ResultLoc{runRef("new"), Locator{Output: &OutputAt{"out/rate.csv", fs.Hash(data), key, column}}}
	}
	for _, x := range []struct {
		key          map[string]string
		column       string
		want, reason string
	}{
		{map[string]string{"group": "fast", "wave": "1"}, "rate", "0.21", ""},
		{map[string]string{"group": "fast"}, "rate", "", "ambiguous"},
		{map[string]string{"group": "slow", "wave": "1"}, "rate", "", "missing"},
		{map[string]string{"group": "slow", "wave": "2"}, "rate", "", "not_finite"},
		{map[string]string{"group": "none"}, "rate", "", "missing"},
	} {
		q, err := l.value(loc(x.key, x.column))
		must(t, err)
		equal(t, []string{q.Number, q.Reason}, []string{x.want, x.reason})
	}
	for _, bad := range []ResultLoc{loc(map[string]string{"team": "fast"}, "rate"), loc(map[string]string{"group": "fast", "wave": "1"}, "share")} {
		q, err := l.value(bad)
		must(t, err)
		equal(t, q.Reason != "", true)
	}
	twice := csvCell([]byte("group,rate,rate\nfast,1,2\n"), OutputAt{Key: map[string]string{"group": "fast"}, Column: "rate"})
	equal(t, twice.rat, nil)
	q, err := l.value(loc(nil, ""))
	must(t, err)
	equal(t, q.Reason, "not_a_number")
	bad := loc(nil, "")
	bad.Locator.Output.SHA256 = strings.Repeat("0", 64)
	_, err = l.value(bad)
	is(t, err, refs.ErrDigest)
	bad.Locator.Output.Path = "../rate.csv"
	is(t, bad.check(), refs.ErrInvalid)
	is(t, loc(map[string]string{"group": "fast"}, "").check(), refs.ErrInvalid)
}

func past(t testing.TB, change func(*Past)) Past {
	t.Helper()
	r := script(t).Review
	p := Past{Available: &r.Available}
	for i, v := range r.Versions {
		p.Versions = append(p.Versions, Version{Ref: refs.Ref{Study: home, Kind: "hypothesis", ID: "h", Version: i + 1}, Meaning: Meaning{v[0], v[1], v[2], v[3]}, At: &r.Dates[i]})
	}
	for _, v := range r.Locked {
		p.Locked = append(p.Locked, Meaning{v[0], v[1], v[2], v[3]})
	}
	if change != nil {
		change(&p)
	}
	return p
}

type moment struct {
	Post_Hoc, Restored bool
	Role               string
}

func moments(t testing.TB, p Past) []moment {
	t.Helper()
	all, err := timeline(p)
	must(t, err)
	out := []moment{}
	for _, m := range all {
		out = append(out, moment{m.PostHoc, m.Restored, m.Role})
	}
	return out
}

func TestP13_R16_09(t *testing.T) {
	equal(t, moments(t, past(t, nil)), script(t).Expected.History)
	late := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	got := moments(t, past(t, func(p *Past) { p.Available = &late }))
	equal(t, got[3], moment{false, false, Confirmatory})
	// What a plan had fixed before may come back.
	got = moments(t, past(t, func(p *Past) { p.Locked = []Meaning{p.Versions[0].Meaning} }))
	equal(t, got[3], moment{false, true, Confirmatory})
	got = moments(t, past(t, func(p *Past) { p.Available = nil }))
	equal(t, got[2].Role, Confirmatory)
	// Nobody can say that a version without a time came first.
	got = moments(t, past(t, func(p *Past) { p.Versions[0].At = nil }))
	equal(t, got[0], moment{true, false, Exploratory})
	all, err := timeline(past(t, nil))
	must(t, err)
	equal(t, all[1].Changed, []string{"scope", "moderation"})
}

func TestP13_C15_post_hoc_under_old_id(t *testing.T) {
	early := script(t).Review.Dates[0]
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	l.past["h"] = past(t, nil)
	ask := func(version int, role string) error {
		a := says("0", "快覆提升溫暖。", "快覆提升溫暖")
		a.Hypothesis, a.Role = &l.past["h"].Versions[version-1].Ref, role
		_, err := l.SaveClaim(home, me, l.asks("c", "快覆提升溫暖。", a))
		return err
	}
	must(t, ask(1, Confirmatory))
	refused(t, ask(3, Confirmatory), "post_hoc_hypothesis")
	refused(t, ask(4, Confirmatory), "post_hoc_hypothesis")
	must(t, ask(3, Exploratory))
	// The paper itself has the same bar.
	paper := func(version int, role string) error {
		_, err := l.SavePaper(home, me, PaperRequest{Head: l.head("paper", 1), Plan: Plan{Title: "a", Studies: []Cited{{Study: home, Hypotheses: []HypothesisRole{{l.past["h"].Versions[version-1].Ref, role}}}}}})
		return err
	}
	refused(t, paper(3, Confirmatory), "post_hoc_hypothesis")
	known := l.past["h"]
	short := known
	short.Versions = known.Versions[:2]
	l.past["h"] = short
	lost := known.Versions[3].Ref
	_, err := l.role(lost)
	is(t, err, refs.ErrNotFound)
	l.past["h"] = known
	bare := *l.Store
	bare.Hypotheses = nil
	_, err = bare.role(lost)
	is(t, err, ErrNotWired)
	must(t, paper(3, Exploratory))
	must(t, ask(1, Confirmatory))
	equal(t, l.assess().Claims[0].Assertions[0].Frozen, nil)
	// The result turns out to be older than the first version.
	p := l.past["h"]
	p.Available = &early
	l.past["h"] = p
	equal(t, moments(t, p)[0].Role, Exploratory)
	equal(t, l.assess().Claims[0].Assertions[0].Frozen, []string{"post_hoc_hypothesis"})
}

func TestP13_C17_new_meaning_combination(t *testing.T) {
	p := past(t, nil)
	equal(t, moments(t, p)[2].Post_Hoc, true)
	p.Versions[2].Meaning = p.Versions[1].Meaning
	equal(t, moments(t, p)[2].Post_Hoc, false)
}

func TestP13_R18_07(t *testing.T) {
	s := script(t)
	l := newLab(t)
	plot, err := os.ReadFile(examples + "plot.csv")
	must(t, err)
	_, err = l.NewCard(home, me, CardRequest{Head: l.head("card", 0), Title: "只有图的研究", Media: "image/png", Data: plot,
		Visible: []string{s.Paper.Card.Visible}, Claimed: []string{s.Paper.Card.Claim}, Numbers: []string{"0.2"}})
	must(t, err)
	version := 1
	supply := func(part, sha string) error {
		o, err := l.Supply(home, me, SupplyRequest{Head: l.head("card", version), Part: part, Source: "作者来信", SHA256: sha})
		if err == nil {
			version = o.Ref.Version
		}
		return err
	}
	verify := func(part string, run *refs.Ref) error {
		o, err := l.Verify(home, me, VerifyRequest{Head: l.head("card", version), Part: part, Run: run})
		if err == nil {
			version = o.Ref.Version
		}
		return err
	}
	card := func() Card {
		var c Card
		must(t, l.Journal.Read(home, []refs.Lock{refs.Papers}, func(v *refs.View) error {
			o, err := v.Latest("figure_card", "card")
			if err != nil {
				return err
			}
			c, err = refs.Read[Card](o)
			return err
		}))
		return c
	}
	parts := func() map[string]string {
		out := map[string]string{}
		for k, p := range card().Supplied {
			out[k] = p.State
		}
		return out
	}
	equal(t, parts(), map[string]string{"sample": Absent, "code": Absent, "data": Absent})
	for _, part := range s.Paper.Card.Supply {
		must(t, supply(part, fs.Hash([]byte("data"))))
	}
	equal(t, parts(), s.Expected.Card.Parts)
	equal(t, card().Numbers, []CardNumber{{"0.2", unsourcedText}})
	equal(t, []any{card().Visible, card().Claimed}, []any{[]string{"上升"}, []string{"有因果"}})
	must(t, supply("code", ""))
	equal(t, parts()["code"], Provided)
	run, old := runRef("new"), runRef("lost")
	refused(t, verify("code", &run), "not_in_run")
	is(t, verify("data", &old), refs.ErrNotFound)
	paper := l.desked().paper.Ref
	is(t, verify("data", &paper), refs.ErrKind)
	must(t, verify("data", &run))
	equal(t, parts()["data"], Verified)
	must(t, verify("sample", nil))
	equal(t, parts()["sample"], Provided)
	// Data that was found in a run does not vouch for the number on the figure.
	equal(t, card().Numbers, []CardNumber{{"0.2", unsourcedText}})
	is(t, supply("figure", ""), refs.ErrInvalid)
	is(t, supply("data", "abc"), refs.ErrInvalid)
	is(t, verify("figure", nil), refs.ErrInvalid)
	_, err = l.Verify(home, bot, VerifyRequest{Head: l.head("card", version), Part: "data"})
	is(t, err, refs.ErrIdentity)
	_, err = l.NewCard(home, me, CardRequest{Head: l.head("other", 0), Title: "a", Media: "image/png"})
	is(t, err, refs.ErrInvalid)
	_, err = l.NewCard(home, me, CardRequest{Head: l.head("bare", 0), Title: "a", Media: "image/png", Data: plot})
	must(t, err)
	_, err = l.Verify(home, me, VerifyRequest{Head: l.head("bare", 1), Part: "data", Run: &run})
	refused(t, err, "part_absent")
	l.revoked[run] = true
	refused(t, verify("data", &run), Revoked)
}

func TestP13_V287_marks(t *testing.T) {
	want := script(t).Expected.V287
	old, _, _ := plan(t, "move")
	l := newLab(t)
	x := l.write(strings.Join(old[:3], "") + "\n\n" + old[3] + "\n")
	l.mark(Marks{Margins: []Margin{{ID: "m", Anchor: l.words(old[2], old[2]), Text: "這裡要補一個對照"}}})
	counter := Support{Ref: x.ofSentence(x.Structure.idOf(t, old[3])), Aspect: "inference", Relation: Contradicts, Reviewed: true}
	l.claim("c", old[0], says("0", old[0], "速度和意願相關", counter))
	y := l.write(strings.Join(want.Order, "\n\n") + "\n")
	a := l.assess()
	equal(t, []string{a.Tombstones[0].Text}, []string{want.Tombstone})
	frozen := []int{}
	if len(a.Claims[0].Assertions[0].Frozen) > 0 {
		frozen = append(frozen, slices.Index(old[:], a.Claims[0].Places[0].Text), slices.Index(old[:], a.Tombstones[0].Text))
	}
	equal(t, frozen, want.Frozen)
	places := l.follow2(l.desked().notes["body"].Is.Margins[0].Anchor)
	equal(t, places[0].Text, want.Order[want.Margin_To])
	equal(t, len(y.Alignment.Deleted), 1)
}

// Nothing that a hidden result holds may show, and an answer about it is the
// same whether the place that was asked for exists or not.
func TestHiddenResultsSayNothing(t *testing.T) {
	for _, state := range []string{Protected, Revoked} {
		l := newLab(t)
		line := "回覆越快意願越高 0.31。"
		l.write(line + "\n")
		good, lost := at("new", "speed", "estimate"), at("new", "nothing", "estimate")
		l.claim("c", line, says("0", line, "回覆越快意願越高", measured(good, Contradicts), l.of("a", nil)))
		l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(line, "0.31"), Value: Formula{Loc: &good}}}, Margins: []Margin{{ID: "m", Anchor: l.words(line, "回覆"), Result: &good}}})
		asked := l.scan(Query{Results: []ResultLoc{at("old", "speed", "estimate")}, Names: []string{"回覆"}, Direction: up})
		equal(t, len(asked), 1)
		equal(t, l.assess().states(0)[0], Conflict)
		hide := func(on bool) {
			if state == Revoked {
				l.revoked[good.Ref] = on
			} else {
				l.blinded[good.Ref] = on
			}
		}
		hide(true)
		l.asked = nil
		errs := []string{}
		add := func(err error) {
			refused(t, err, state)
			errs = append(errs, err.Error())
		}
		for i, loc := range []ResultLoc{good, lost, at("new", "speed", "ci.hi")} {
			_, err := l.Mentions(home, l.paper, Query{Results: []ResultLoc{loc}})
			add(err)
			_, err = l.SaveClaim(home, me, ClaimRequest{Head: l.head("d", 0), Paper: l.paper, Anchor: l.words(line, line), Assertions: []Assertion{says("0", line, "回覆", measured(loc, Supports))}})
			add(err)
			_, err = l.Differences(loc, at("old", "speed", "estimate"))
			add(err)
			if i > 0 {
				_, err = l.Annotate(home, me, NotesRequest{Head: l.head("body", 1), Paper: l.paper, Marks: Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(line, "0.31"), Value: Formula{Loc: &loc}}}}})
				add(err)
			}
		}
		slices.Sort(errs)
		equal(t, len(slices.Compact(errs)), 1)
		show := func() string {
			b, err := json.Marshal([]any{l.assess(), l.report(), l.holds(line), l.steps(line, "sample")})
			must(t, err)
			return string(b)
		}
		first := show()
		equal(t, l.asked, nil) // it was never opened
		equal(t, strings.Contains(first, good.Ref.SHA256), false)
		equal(t, strings.Contains(first, hidden(state)), true)
		equal(t, l.assess().Claims[0].Assertions[0].State, "")
		// The same page, whatever the result says.
		l.runs["new"] = report("speed", "0.31", "0.09", 99)
		equal(t, show(), first)
		hide(false)
		equal(t, l.report().Numbers[0].State, Agrees)
	}
}

func TestSourcesAreAskedDownToTheBottom(t *testing.T) {
	l := newLab(t)
	ref := l.compared("comparison-0.0001.json")
	x, err := load[Comparison](l.disk(), "comparison", ref)
	must(t, err)
	loc := cell(ref, "cells", "A", "estimate")
	must(t, l.usable(home, Formula{Loc: &loc}))
	l.revoked[x.Request.CommonNew] = true
	refused(t, l.usable(home, Formula{Loc: &loc}), Revoked)
	l.revoked, l.blinded = map[refs.Ref]bool{}, map[refs.Ref]bool{x.Request.CommonOld: true}
	refused(t, l.usable(home, Formula{Loc: &loc}), Protected)
	source, passage, claim := l.source("a", "published")
	for _, ref := range []refs.Ref{source, passage, claim} {
		l.blinded = map[refs.Ref]bool{ref: true}
		refused(t, l.permitted(claim), Protected)
	}
	bare := &Store{Journal: l.Journal}
	is(t, bare.permitted(claim), ErrNotWired)
	for _, loc := range []ResultLoc{measuredAt("sun"), at("new", "speed", "n"), {runRef("new"), Locator{Output: &OutputAt{Path: "a.csv", SHA256: strings.Repeat("0", 64)}}}} {
		_, err := bare.value(loc)
		is(t, err, ErrNotWired)
	}
}

func TestUsesOfEverything(t *testing.T) {
	l := newLab(t)
	source, passage, _ := l.source("a", "published")
	line := "回覆越快意願越高 0.20。"
	x := l.write(line + "\n")
	old := at("old", "speed", "estimate")
	l.past["h"] = past(t, nil)
	h := l.past["h"].Versions[0].Ref
	a := says("0", line, "回覆越快意願越高", l.of("a", nil), measured(old, Supports))
	a.Hypothesis, a.Role = &h, Confirmatory
	l.claim("c", line, a)
	ref := l.compared("comparison-0.0001.json")
	c, err := load[Comparison](l.disk(), "comparison", ref)
	must(t, err)
	l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(line, "0.20"), Value: Formula{Loc: new(cell(ref, "cells", "A", "estimate"))}}}})
	here := x.ofSentence(x.Paragraphs[0].Sentences[0].ID)
	uses := func(of refs.Ref) []library.Use {
		out, err := l.Uses(home, []refs.Ref{of})
		must(t, err)
		return out
	}
	for _, x := range []struct {
		of      refs.Ref
		element string
	}{{source, "0"}, {passage, "0"}, {l.lit["a"], "0"}, {runRef("old"), "0"}, {h, "0"}, {ref, "n"}, {c.Request.CommonNew, "n"}} {
		equal(t, uses(x.of), []library.Use{{User: here, Element: x.element, Of: x.of}})
	}
	equal(t, uses(runRef("new")), []library.Use{})
	// A claim, a note and an answered question name a result too.
	fresh := at("new", "speed", "estimate")
	q := l.asks("d", line, says("0", line, line))
	q.Result = &fresh
	_, err = l.SaveClaim(home, me, q)
	must(t, err)
	notes := l.desked().notes["body"].Is.Marks
	notes.Margins = []Margin{{ID: "m", Anchor: l.words(line, "回覆"), Result: &fresh}}
	l.mark(notes)
	equal(t, uses(fresh.Ref), []library.Use{{User: here, Element: "", Of: fresh.Ref}, {User: here, Element: "m", Of: fresh.Ref}})
	asked := l.scan(Query{Results: []ResultLoc{at("lost", "speed", "estimate")}, Names: []string{"回覆"}, Direction: up})[0].Ref
	own := l.desked().claims[0].Ref
	_, err = l.Answer(home, me, AnswerRequest{Head: l.head(asked.ID[len("paper/"):], 1), Paper: l.paper, State: Settled, Claim: &own, Assertion: "0", Result: new(measuredAt("sun"))})
	must(t, err)
	equal(t, uses(measuredAt("sun").Ref), []library.Use{{User: here, Element: "0", Of: measuredAt("sun").Ref}})
	bound := l.search(Query{Results: []ResultLoc{fresh, measuredAt("sun")}}).Bound
	equal(t, []string{bound[0].By, bound[1].By}, []string{"claim", "mention"})
	// It follows the sentence, and needs no lock.
	y := l.write("新加的一句話在前面。\n\n" + line + "\n")
	must(t, l.Journal.Read(home, []refs.Lock{refs.Papers}, func(*refs.View) error {
		equal(t, uses(source), []library.Use{{User: y.ofSentence(here.ID[strings.Index(here.ID, "#")+1:]), Element: "0", Of: source}})
		return nil
	}))
	// The library finds the sentence when the source is withdrawn.
	l.Library.Impact = l.Store
	status, err := l.Library.SetStatus(home, me, library.StatusRequest{RequestID: l.head("", 0).RequestID, ID: source.ID, Target: &source, Status: library.Retracted, Reason: "合成", Affected: library.Affected{All: true}})
	must(t, err)
	b, err := json.Marshal(status)
	must(t, err)
	equal(t, strings.Contains(string(b), "paper/body#"), true)
	// A real study never hears about a made-up one.
	got, err := l.Uses(refs.Study{ID: "north"}, []refs.Ref{source})
	must(t, err)
	equal(t, got, []library.Use{})
}

func TestSentencesOfAnotherStudyResolve(t *testing.T) {
	l := newLab(t)
	x := l.write("甲句在这里说明。\n")
	ref := x.ofSentence(x.Paragraphs[0].Sentences[0].ID)
	o, err := l.Resolve(ref)
	must(t, err)
	text, err := refs.Read[string](o)
	must(t, err)
	equal(t, text, "甲句在这里说明。")
	bad := ref
	bad.SHA256 = strings.Repeat("0", 64)
	_, err = l.Resolve(bad)
	is(t, err, refs.ErrDigest)
	bad = ref
	bad.Version = 2
	_, err = l.Resolve(bad)
	is(t, err, refs.ErrNotFound)
	_, err = l.Resolve(x.ref)
	is(t, err, refs.ErrKind)
	// Another way to write the same path is not another name.
	d := l.disk()
	for _, x := range []struct {
		ref  refs.Ref
		want error
	}{
		{refs.Ref{Study: home, Kind: "proposal", ID: "x", Version: 1}, refs.ErrKind},
		{refs.Ref{Study: home, Kind: "paper", ID: "none", Version: 1}, refs.ErrNotFound},
		{refs.Ref{Study: home, Kind: "paper", ID: "./paper", Version: 1, SHA256: l.desked().paper.Ref.SHA256}, refs.ErrNotFound},
		{refs.Ref{Study: home, Kind: "sentence", ID: strings.Replace(ref.ID, "/", "/./", 1), Version: 1, SHA256: ref.SHA256}, refs.ErrNotFound},
		{refs.Ref{Study: home, Kind: "sentence", ID: x.ref.ID, Version: 1}, refs.ErrNotFound},
		{refs.Ref{Study: home, Kind: "comparison", ID: "x", Version: 1}, refs.ErrNotFound},
	} {
		if _, err := d.Resolve(x.ref); !errors.Is(err, x.want) {
			t.Error(x.ref, err)
		}
	}
	comparison := l.compared("comparison-0.0001.json")
	comparison.Version = 1
	_, err = d.Resolve(comparison)
	is(t, err, refs.ErrNotFound)
	_, err = load[Paper](d, "paper", x.ref)
	is(t, err, refs.ErrKind)
}

func TestHiddenHypothesis(t *testing.T) {
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	l.past["h"] = past(t, nil)
	h := l.past["h"].Versions[0].Ref
	a := says("0", "快覆提升溫暖。", "快覆提升溫暖", l.of("a", nil))
	a.Hypothesis, a.Role = &h, Confirmatory
	l.claim("c", "快覆提升溫暖。", a)
	equal(t, l.assess().states(0)[0], Supported)
	l.blinded[h] = true
	got := l.assess().Claims[0].Assertions[0]
	equal(t, got, Judged{ID: "0", Span: a.Span, Text: a.Text, Restricted: protectedText})
	_, err := l.Timeline(h)
	refused(t, err, Protected)
	l.blinded = map[refs.Ref]bool{}
	bare := *l.Store
	bare.Hypotheses = nil
	_, err = bare.Assess(home, l.paper)
	is(t, err, ErrNotWired)
}

// The evidence is still good, but the number beside it may not be shown.
func TestRevokedNumberInAnAssertion(t *testing.T) {
	l := newLab(t)
	line := "回覆越快意願越高 0.20。"
	l.write(line + "\n")
	l.claim("c", line, says("0", line, "意願越高 0.20", l.of("a", nil)), says("1", line, "回覆越快", l.of("a", nil)))
	l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(line, "0.20"), Value: Formula{Loc: new(at("old", "speed", "estimate"))}}}})
	equal(t, l.assess().states(0), []string{Supported, Supported})
	l.revoked[runRef("old")] = true
	a := l.assess()
	equal(t, a.states(0), []string{"", Supported})
	equal(t, a.Claims[0].Assertions[0].Restricted, revokedText)
	equal(t, len(a.Narrow), 1)
	equal(t, []any{a.Narrow[0].Assertion, a.Narrow[0].Reason, a.Narrow[0].Remaining}, []any{"0", Restricted, []refs.Ref{l.lit["a"]}})
}

func TestProtectedAndRevokedNumbers(t *testing.T) {
	line := "回覆 0.20 與意願 0.215。"
	for _, order := range [][2]string{{"0.20", "0.215"}, {"0.215", "0.20"}} {
		l := newLab(t)
		l.write(line + "\n")
		l.claim("c", line, says("0", line, line, l.of("a", nil)))
		numbers := []Binding{}
		for i, x := range order {
			loc := at(map[string]string{"0.20": "old", "0.215": "new"}[x], "speed", "estimate")
			numbers = append(numbers, Binding{ID: strconv.Itoa(i), Anchor: l.words(line, x), Value: Formula{Loc: &loc}})
		}
		l.mark(Marks{Numbers: numbers})
		l.revoked[runRef("old")], l.blinded[runRef("new")] = true, true
		equal(t, l.assess().Claims[0].Assertions[0], Judged{ID: "0", Span: Span{0, len([]rune(line))}, Text: line, Restricted: protectedText})
	}
}

func TestCellsOfDifferentRunsMix(t *testing.T) {
	l := newLab(t)
	ref := l.compared("comparison-0.0001.json")
	line := "系数为 0.215，共 4 组。"
	l.write(line + "\n")
	for size, want := range map[string]string{"A": Supported, "B": MixedRuns} {
		l.claim("c", line, says("0", line, line, measured(cell(ref, "cells", "A", "estimate"), Supports), measured(cell(ref, "cells", size, "n"), Supports)))
		equal(t, l.assess().states(0)[0], want)
	}
}

func TestRunsOfTheArchive(t *testing.T) {
	runs := t.TempDir()
	_, _, err := baseline.Run("../../examples/p06-app/python-A.manifest.json", runs)
	must(t, err)
	dirs, err := os.ReadDir(runs)
	must(t, err)
	dir := filepath.Join(runs, dirs[0].Name())
	v, err := baseline.OpenVerified(dir)
	must(t, err)
	ref := refs.Ref{Study: home, Kind: "run", ID: filepath.Base(dir), SHA256: v.RunSHA256()}
	out := v.Record.Outputs[0]
	v.Close()
	trusted := error(nil)
	a := Archive{refs.Archive{Runs: runs, Trust: func(refs.Study, string, string) error { return trusted }}}
	got, err := a.Result(ref)
	must(t, err)
	if got.Report == nil || got.EndedAt.IsZero() || !slices.Contains(got.Files, RunFile{"output", out.SHA256}) || got.ModelSHA256 == "" {
		t.Fatal(got)
	}
	b, err := a.Output(ref, out.Path, out.SHA256)
	must(t, err)
	equal(t, fs.Hash(b), out.SHA256)
	_, err = a.Output(ref, out.Path, strings.Repeat("0", 64))
	is(t, err, refs.ErrDigest)
	bad := ref
	bad.SHA256 = strings.Repeat("0", 64)
	_, err = a.Result(bad)
	is(t, err, refs.ErrDigest)
	bad = ref
	bad.ID = "../" + ref.ID
	_, err = a.Result(bad)
	is(t, err, refs.ErrNotFound)
	trusted = errors.New("not trusted")
	_, err = a.Result(ref)
	is(t, err, trusted)
	a.Trust = nil
	_, err = a.Result(ref)
	is(t, err, refs.ErrKind)
}

// A result that does not name its unit shows no more than a bare number.
func TestUnitThatNobodyNamed(t *testing.T) {
	l := newLab(t)
	table := []byte("group,rate\nfast,0.215\n")
	l.outputs["o.csv"] = table
	l.cells["sun/score"], l.units["sun/score"] = "0.215", "?"
	for name, r := range map[string]ResultLoc{
		"report": at("new", "speed", "estimate"), "comparison": cell(l.compared("comparison-0.0001.json"), "cells", "A", "estimate"), "measurement": measuredAt("sun"),
		"output": {runRef("new"), Locator{Output: &OutputAt{Path: "o.csv", SHA256: fs.Hash(table), Key: map[string]string{"group": "fast"}, Column: "rate"}}},
	} {
		for _, x := range []struct{ sentence, words, unit, want string }{
			{"占 21.5%。", "21.5%", Fraction, Unconfirmed}, {"占 0.215%。", "0.215%", Percent, Unconfirmed}, {"高 0.215 个百分点。", "0.215 个百分点", Point, Unconfirmed},
			{"占 21.5%。", "21.5%", "", Unconfirmed}, {"系数为 0.215。", "0.215", "", Agrees},
			{"占 0.215 percent。", "0.215 percent", "", Unconfirmed}, {"占 0.215 per cent。", "0.215 per cent", Percent, Unconfirmed}, {"占 21.5 pct。", "21.5 pct", Fraction, Unconfirmed},
			{"占 0.215‰。", "0.215‰", "", Unclear}, {"差 0.215 basis points。", "0.215 basis points", "", Unclear}, {"占千分之 0.215。", "千分之 0.215", "", Unclear},
			{"占 23.5%。", "23.5%", Fraction, Mismatch}, {"高 21.5 个百分点。", "21.5 个百分点", Fraction, UnitMismatch}, {"系数为 0.235。", "0.235", "", Mismatch},
		} {
			if c := l.number(x.sentence, x.words, Binding{Value: Formula{Loc: &r}, Unit: x.unit}); c.State != x.want {
				t.Errorf("%s %s %q: %s %s", name, x.sentence, x.unit, c.State, c.Note)
			}
		}
	}
	for unit, want := range map[string]string{Fraction: "占 21.5%。", Percent: "占 0.215%。", Point: "高 0.215 个百分点。"} {
		l.units["sun/score"] = unit
		for _, sentence := range []string{"占 21.5%。", "占 0.215%。", "高 0.215 个百分点。"} {
			c := l.number(sentence, numbers(sentence)[0].Text, Binding{Value: Formula{Loc: new(measuredAt("sun"))}, Unit: unit})
			equal(t, []any{sentence, c.State == Agrees}, []any{sentence, sentence == want})
			words := strings.NewReplacer("%", " percent", "个百分点", "percentage points").Replace(sentence)
			equal(t, l.number(words, numbers(words)[0].Text, Binding{Value: Formula{Loc: new(measuredAt("sun"))}, Unit: unit}).State, c.State)
		}
	}
}

func TestDeniedNumber(t *testing.T) {
	l := newLab(t)
	l.runs["less"] = report("speed", "-0.215", "0.04", 4)
	plus, minus := Binding{Value: Formula{Loc: new(at("new", "speed", "estimate"))}}, Binding{Value: Formula{Loc: new(at("less", "speed", "estimate"))}}
	for _, x := range []struct {
		sentence string
		b        Binding
		want     string
	}{
		{"意愿没有下降 0.215。", minus, Unclear}, {"意愿未增加 0.215。", plus, Unclear}, {"Goodwill did not decrease by 0.215.", minus, Unclear},
		{"意愿下降 0.215。", minus, Agrees}, {"意愿增加 0.215。", plus, Agrees}, {"Goodwill did decrease by 0.215.", minus, Agrees},
		{"意愿上升或下降 0.215。", minus, Unclear}, {"系数不是 0.215。", plus, Unclear}, {"The estimate is not 0.215.", plus, Unclear},
		{"意愿有 0.215 的下降。", minus, Agrees}, {"意愿有 0.215 的下降。", plus, Mismatch}, {"在没有激励的组里系数为 0.215。", plus, Agrees},
	} {
		if c := l.number(x.sentence, numbers(x.sentence)[0].Text, x.b); c.State != x.want {
			t.Errorf("%s %s", x.sentence, c.State)
		}
	}
	for text, want := range map[string][]string{
		"从20%到21%，没有变化1个百分点。": {"ambiguous"}, "从20%到21%，增加超过2个百分点。": {Mismatch}, "从20%到21%，增加不超过2个百分点。": nil, "from 20 percent to 21 percent, by 2 percentage points": {Mismatch},
	} {
		got := []string{}
		for _, x := range shares(refs.Ref{}, text) {
			got = append(got, x.Problem)
		}
		equal(t, got, list(want))
	}
}

// Words that compare something with a number are checked as they compare.
func TestComparedNumber(t *testing.T) {
	l := newLab(t)
	size := Binding{Value: Formula{Loc: new(at("new", "speed", "n"))}} // it is 4
	for want, sentences := range map[string][]string{
		Agrees: {"样本量超过 3 人。", "样本量超過了 3 人。", "样本量少于 5 人。", "样本量不到 5 人。", "N ≠ 5。", "样本量不等于 5。", "样本量至少 4 人。", "样本量至多 4 人。", "样本量不超过 4 人。", "样本量不少于 4 人。",
			"样本量大于等于 4。", "N <= 4。", `N $\geq 4$。`, "N > 3。", "There are more than 3 groups.", "There are not more than 4 groups.", "There are at least 4 groups.", "N is less than or equal to 4.",
			"The count does not exceed 4.", "The count doesn't exceed 4.", "样本量为 4 人。", "样本量约 4 人。"},
		Mismatch: {"样本量超过 4 人。", "样本量少于 4 人。", "样本量不足 4 人。", "N ≠ 4。", "N != 4。", "样本量不等于 4。", "样本量至少 5 人。", "样本量至多 3 人。", "样本量不超过 3 人。", "样本量不少于 5 人。",
			"N < 4。", "N > 4。", "There are more than 4 groups.", "There are fewer than 4 groups.", "There are at most 3 groups.", "样本量为 5 人。"},
		Unclear: {"样本量有 4 人以上。", "样本量有 4 或更多。", "There are 4 or more groups.", "There are over 4 groups.", "样本量未达到 5 人。", "样本量并没有真的超过 3 人。"},
	} {
		for _, sentence := range sentences {
			c := l.number(sentence, numbers(sentence)[0].Text, size)
			if c.State != want {
				t.Error(sentence, c.State, want)
			}
		}
	}
	l.runs["less"] = report("speed", "-0.215", "0.04", 4)
	for sentence, want := range map[string]string{"意愿下降超过 0.2。": Agrees, "意愿下降超过 0.3。": Mismatch, "意愿增加超过 0.2。": Mismatch, "意愿未下降超过 0.2。": Unclear, "Goodwill fell by more than 0.2.": Agrees} {
		if c := l.number(sentence, numbers(sentence)[0].Text, Binding{Value: Formula{Loc: new(at("less", "speed", "estimate"))}}); c.State != want {
			t.Error(sentence, c.State, want)
		}
	}
}

// A number in brackets is said of the words before them.
func TestNumberBesideItsWords(t *testing.T) {
	l := newLab(t)
	l.runs["less"] = report("speed", "-0.215", "0.04", 4)
	of := func(run, field string) Binding { return Binding{Value: Formula{Loc: new(at(run, "speed", field))}} }
	for _, x := range []struct {
		sentence string
		b        Binding
		want     string
	}{
		{"意愿未增加（0.215）。", of("new", "estimate"), Unclear}, {"意愿增加（0.215）。", of("new", "estimate"), Agrees}, {"意愿增加（0.215）。", of("less", "estimate"), Mismatch},
		{"意愿下降（0.215）。", of("less", "estimate"), Agrees}, {"意愿下降（−0.215）。", of("less", "estimate"), Agrees}, {"意愿下降（0.215）。", of("new", "estimate"), Unclear}, {"意愿增加（−0.215）。", of("less", "estimate"), Unclear},
		{"意愿没有变化（0.215）。", of("new", "estimate"), Unclear}, {"效果不显著（0.215）。", of("new", "estimate"), Agrees}, {"效果未达到显著水平（0.215）。", of("new", "estimate"), Agrees}, {"意愿未显著增加（0.215）。", of("new", "estimate"), Unclear},
		{"意愿未增加（系数为 0.215）。", of("new", "estimate"), Unclear}, {"意愿未增加（甲组，系数为 0.215）。", of("new", "estimate"), Unclear}, {"意愿未增加（见附录（0.215））。", of("new", "estimate"), Unclear},
		{"意愿未增加（甲组）（0.215）。", of("new", "estimate"), Unclear}, {"意愿未增加（甲组） （0.215）。", of("new", "estimate"), Unclear}, {"意愿未增加：0.215。", of("new", "estimate"), Unclear}, {"意愿未增加——0.215。", of("new", "estimate"), Unclear}, {"意愿未增加，乙组的系数（0.215）。", of("new", "estimate"), Agrees},
		{"意愿没有增加（见附录），乙组的系数为 0.215。", of("new", "estimate"), Agrees}, {"Goodwill did not increase (0.215).", of("new", "estimate"), Unclear}, {"Goodwill increased (0.215).", of("new", "estimate"), Agrees},
		{"意愿未增加（n = 4）。", of("new", "n"), Agrees}, {"意愿未增加（区间下限 0.1）。", of("new", "ci.lo"), Agrees},
	} {
		if c := l.number(x.sentence, numbers(x.sentence)[0].Text, x.b); c.State != x.want {
			t.Error(x.sentence, c.State, x.want)
		}
	}
}

func TestRunsOfASavedTable(t *testing.T) {
	q := ComparisonRequest{OriginalOld: runRef("old"), CommonOld: runRef("old"), CommonNew: runRef("new")}
	for name, x := range map[string]struct {
		cell map[string]any
		lost bool
		ok   bool
	}{
		"good":      {map[string]any{"cell": "C", "run": "new", "run_sha256": runRef("new").SHA256, "status": "ok", "estimate": 1}, false, true},
		"no value":  {map[string]any{"cell": "D", "status": "not_estimable"}, false, true},
		"no run":    {map[string]any{"cell": "C", "status": "ok", "estimate": 1}, false, false},
		"no digest": {map[string]any{"cell": "C", "run": "new", "status": "ok", "estimate": 1}, false, false},
		"lost run":  {map[string]any{"cell": "C", "run": "new", "run_sha256": runRef("new").SHA256, "status": "ok", "estimate": 1}, true, false},
	} {
		l := newLab(t)
		called := false
		l.untrusted["old"] = x.lost
		l.Compare = func(specdiff.SequenceRequest) (any, error) {
			called = true
			return map[string]any{"schema": specdiff.SequenceSchema, "cells": []any{x.cell}}, nil
		}
		_, err := l.SaveComparison(home, me, SaveComparisonRequest{RequestID: "x", Paper: l.paper, ComparisonRequest: q})
		if (err == nil) != x.ok || called == x.lost {
			t.Error(name, err, called)
		}
	}
}

func TestSuppliedAfterARunFell(t *testing.T) {
	l := newLab(t)
	_, err := l.NewCard(home, me, CardRequest{Head: l.head("card", 0), Title: "a", Media: "image/png", Data: []byte("x")})
	must(t, err)
	_, err = l.Supply(home, me, SupplyRequest{Head: l.head("card", 1), Part: "code", Source: "作者来信", SHA256: fs.Hash([]byte("code"))})
	must(t, err)
	_, err = l.Verify(home, me, VerifyRequest{Head: l.head("card", 2), Part: "code", Run: new(runRef("new"))})
	must(t, err)
	l.untrusted["new"] = true
	o, err := l.Supply(home, me, SupplyRequest{Head: l.head("card", 3), Part: "data", Source: "作者来信", SHA256: fs.Hash([]byte("data"))})
	must(t, err)
	c, err := refs.Read[Card](o)
	must(t, err)
	equal(t, c.Supplied["code"].State, Provided)
}

// A run vouches for a part of a card as long as it may serve as evidence. What was
// written down stays.
func TestCardAsItIsToday(t *testing.T) {
	l := newLab(t)
	_, err := l.NewCard(home, me, CardRequest{Head: l.head("card", 0), Title: "a", Media: "image/png", Data: []byte("x")})
	must(t, err)
	_, err = l.Supply(home, me, SupplyRequest{Head: l.head("card", 1), Part: "code", Source: "作者来信", SHA256: fs.Hash([]byte("code"))})
	must(t, err)
	_, err = l.Verify(home, me, VerifyRequest{Head: l.head("card", 2), Part: "code", Run: new(runRef("new"))})
	must(t, err)
	states := func() []string {
		c, err := l.Card(home, "card")
		must(t, err)
		return []string{c.Supplied["code"].State, c.Now["code"].State, c.Now["code"].Checked}
	}
	equal(t, states(), []string{Verified, Verified, ""})
	l.untrusted["new"] = true
	equal(t, states(), []string{Verified, Provided, Verified})
	delete(l.untrusted, "new")
	equal(t, states(), []string{Verified, Verified, ""})
	l.runs["new"].Files = nil
	equal(t, states(), []string{Verified, Provided, Verified})
	l.revoked[runRef("new")] = true
	_, err = l.Card(home, "card")
	refused(t, err, Revoked)
}

// A change between two cells needs a value in both, whatever is stated of it.
func TestStepsNeedTheirCells(t *testing.T) {
	q := ComparisonRequest{OriginalOld: runRef("old"), CommonOld: runRef("old"), CommonNew: runRef("new")}
	good := func(cell, run string) map[string]any {
		return map[string]any{"cell": cell, "run": run, "run_sha256": runRef(run).SHA256, "status": "ok", "estimate": 1}
	}
	a, b, c := good("A", "old"), good("B", "old"), good("C", "new")
	none, blank := map[string]any{"cell": "A", "status": "not_estimable"}, good("A", "old")
	delete(blank, "estimate")
	interval := map[string]any{"from": "A", "to": "B", "kind": "sample", "interval": map[string]any{"status": "estimated", "ci": []int{1, 2}}}
	delta := map[string]any{"from": "A", "to": "B", "kind": "sample", "delta": 0, "interval": map[string]any{"status": "not_estimated"}}
	nothing := map[string]any{"from": "A", "to": "B", "kind": "sample", "interval": map[string]any{"status": "not_estimated"}}
	for name, x := range map[string]struct {
		cells []any
		step  map[string]any
		total any
		field string
		ok    bool
	}{
		"interval": {[]any{a, b}, interval, nil, "interval.lo", true}, "delta": {[]any{a, b}, delta, nil, "delta", true}, "total": {[]any{a, c}, nothing, 0, "total", true},
		"nothing stated": {[]any{none}, nothing, nil, "", true}, "end missing": {[]any{a}, interval, nil, "interval.lo", false}, "no estimate": {[]any{none, b}, interval, nil, "interval.hi", false},
		"empty estimate": {[]any{blank, b}, interval, nil, "interval.lo", false}, "end twice": {[]any{a, a, b}, interval, nil, "interval.lo", false}, "delta twice": {[]any{a, b, b}, delta, nil, "delta", false},
		"total twice": {[]any{a, c, c}, nothing, 0, "total", false}, "total missing": {[]any{a}, nothing, map[string]any{"delta": 1}, "total", false},
	} {
		l := newLab(t)
		output := map[string]any{"schema": specdiff.SequenceSchema, "cells": x.cells, "steps": []any{x.step}, "total": x.total}
		l.Compare = func(specdiff.SequenceRequest) (any, error) { return output, nil }
		if _, err := l.SaveComparison(home, me, SaveComparisonRequest{RequestID: "x", Paper: l.paper, ComparisonRequest: q}); (err == nil) != x.ok || err != nil && !errors.Is(err, refs.ErrDamaged) {
			t.Error(name, err)
		}
		if x.field == "" {
			continue
		}
		// One that was stored before is asked the same.
		raw, err := json.Marshal(output)
		must(t, err)
		at := ComparisonAt{"steps", "A>B:sample", x.field}
		if x.field == "total" {
			at = ComparisonAt{"total", "", "delta"}
		}
		v, err := Comparison{"ariadne.comparison/v1", q, raw}.value(at)
		if (v.rat != nil) != x.ok || (err == nil) != x.ok {
			t.Error(name, v, err)
		}
	}
}
