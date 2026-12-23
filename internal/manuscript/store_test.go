package manuscript

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

// crash ends a write at a point of the journal, with the locks released as if
// the process had died. look runs while the writer still holds them.
func (l *lab) crash(at string, look, write func()) {
	l.t.Helper()
	type died struct{}
	reached := false
	l.Journal.Fault = func(point string) {
		if point == at {
			reached = true
			look()
			panic(died{})
		}
	}
	func() {
		defer func() {
			l.Journal.Fault = nil
			if x := recover(); x != nil && x != (died{}) {
				panic(x)
			}
		}()
		write()
	}()
	if !reached {
		l.t.Fatal("never came to", at)
	}
}

// A reader without a lock sees a change as a whole or not at all, wherever the
// writer stopped.
func TestUsesSeeOnlyWholeChanges(t *testing.T) {
	for at, want := range map[string]int{"committed": 1, "first-output": 1, "outputs": 1, "published": 2} {
		l := newLab(t)
		line := "一句有文獻依據的話。"
		l.write(line + "\n")
		l.claim("c", line, says("0", line, line, l.of("a", nil)))
		sees := func(want int) {
			t.Helper()
			must(t, l.Journal.Read(home, []refs.Lock{refs.Library}, func(*refs.View) error {
				got, err := l.Uses(home, []refs.Ref{l.lit["a"]})
				must(t, err)
				equal(t, []int{len(got), got[0].User.Version}, []int{1, want})
				return nil
			}))
		}
		l.crash(at, func() { sees(want) }, func() { l.write("新加的一段放在前面。\n\n" + line + "\n") })
		sees(want)
		if want == 1 {
			next := refs.Ref{Study: home, Kind: "document", ID: "paper/body", Version: 2}
			_, err := l.disk().Resolve(next)
			is(t, err, refs.ErrNotFound)
		}
		equal(t, l.desked().heads["body"].Version, 2) // whoever takes the lock finishes the change
		sees(2)
		files, err := l.disk().versions(home, "document", "paper/body")
		must(t, err)
		equal(t, len(files), 2)
	}
}

// The folder of the figure cards stands beside the papers and is none of them.
func TestCardsNamedLikeAGroup(t *testing.T) {
	l := newLab(t)
	q := l.mentions()
	l.scan(q)
	show := func() string {
		uses, err := l.Uses(home, []refs.Ref{runRef("old")})
		must(t, err)
		return encoded(t, []any{l.assess(), l.report(), l.search(q), uses})
	}
	first := show()
	for _, id := range []string{"documents", "claims", "annotations", "mentions"} {
		_, err := l.NewCard(home, me, CardRequest{Head: l.head(id, 0), Title: "只有图的研究", Media: "image/png", Data: []byte(id)})
		must(t, err)
	}
	equal(t, json.RawMessage(show()), json.RawMessage(first))
	must(t, l.Journal.Read(home, []refs.Lock{refs.Papers}, func(v *refs.View) error {
		for kind, want := range map[string][]string{"document": {"paper/body"}, "paper": {"paper"}, "figure_card": {"annotations", "claims", "documents", "mentions"}} {
			got, err := v.IDs(kind)
			must(t, err)
			equal(t, got, want)
		}
		return nil
	}))
}

func TestReceiptOfAHiddenDocument(t *testing.T) {
	l := newLab(t)
	q := l.asksImport(0, "第一稿的内容。\n")
	o, err := l.Import(home, me, q)
	must(t, err)
	l.blinded[o.Ref] = true
	again, err := l.Import(home, me, q)
	must(t, err)
	equal(t, []any{again.Ref.SHA256, strings.Contains(string(again.Content), "第一稿")}, []any{"", false})
	_, err = l.Import(home, me, l.asksImport(0, "别的内容。\n"))
	var stale *refs.Stale
	if !errors.As(err, &stale) || strings.Contains(string(stale.Latest.Content), "第一稿") || stale.Latest.Ref.SHA256 != "" {
		t.Fatal(err)
	}
	l.doc = o.Ref
	_, err = l.Ancestors(home, l.paper, "body", Markdown, []byte("第一稿的内容。\n"))
	if err == nil {
		got, _ := l.Ancestors(home, l.paper, "body", Markdown, []byte("第一稿的内容。\n"))
		equal(t, []any{got[0].Same, got[0].Document.SHA256}, []any{0, ""})
	}
	if _, err = l.Store.Check(home, l.paper, "body"); err == nil {
		t.Error("a hidden document was checked")
	}
	if m, err := l.Mentions(home, l.paper, Query{Results: []ResultLoc{at("new", "speed", "estimate")}, Names: []string{"内容"}, Direction: up, Narrowed: "x"}); err == nil && strings.Contains(encoded(t, m), "第一稿") {
		t.Error("a hidden document was searched")
	}
}

func TestOneAnswerInEveryList(t *testing.T) {
	l := newLab(t)
	against := "唯一反證是另一組的反向訪談。"
	x := l.write(plainLine + "\n\n" + against + "\n")
	l.claim("c", plainLine, says("0", plainLine, "快覆", Support{Ref: x.ofSentence(x.Structure.idOf(t, against)), Aspect: "inference", Relation: Contradicts, Reviewed: true}),
		says("1", plainLine, "溫暖", measured(at("new", "speed", "estimate"), Supports)))
	l.write(plainLine + "\n")
	sha := l.desked().claims[0].Ref.SHA256
	equal(t, strings.Contains(encoded(t, l.assess()), sha), true)
	l.blinded[runRef("new")] = true
	got := l.assess()
	equal(t, []any{len(got.Tombstones), strings.Contains(encoded(t, got), sha)}, []any{1, false})
	// A mention with a hidden candidate is bound to nothing that may be shown.
	m := newLab(t)
	q := m.mentions()
	q.Results = append(q.Results, at("new", "speed", "estimate"))
	id := mentionOf(m.scan(q)[0])
	m.settles(id, 1, m.desked().claims[0].Ref, q.Results[1])
	ask := Query{Results: q.Results[1:], Names: q.Names, Direction: up}
	state := func() []any {
		all, err := m.Open(home, m.paper, "")
		must(t, err)
		return []any{all[slices.IndexFunc(all, func(x Asked) bool { return x.Ref.ID == "paper/"+id })].State, len(m.search(ask).Bound)}
	}
	equal(t, state(), []any{Settled, 1})
	for _, ref := range []refs.Ref{runRef("old"), m.desked().claims[0].Ref} {
		m.blinded[ref] = true
		equal(t, state(), []any{Restricted, 0})
		delete(m.blinded, ref)
	}
	equal(t, state(), []any{Settled, 1})
}

func TestDifferencesOfTwoKindsOfStudy(t *testing.T) {
	l := newLab(t)
	real, far := at("old", "speed", "estimate"), at("old", "speed", "estimate")
	real.Ref.Study.Synthetic, far.Ref.Study = false, south
	l.digests["old"] = real.Ref.SHA256
	made := at("new", "speed", "estimate")
	for _, x := range [][2]ResultLoc{{real, made}, {made, real}} {
		_, err := l.Differences(x[0], x[1])
		refused(t, err, "synthetic_mixed")
	}
	got, err := l.Differences(far, made)
	must(t, err)
	equal(t, got.Fields, []string{"estimate", "n"})
}

// stage is a paper in which one sentence and one result are to be hidden. All that
// can be stored of a paper names one of them somewhere.
type stage struct {
	*lab
	first, sentence refs.Ref // the first version, and the newest version of the sentence
	file            File
	mention         string
	supply          SupplyRequest
	verify          VerifyRequest
}

// staged writes a paper with one of everything. What other names, a claim, a
// mention, the marks or a card, says something else.
func staged(t *testing.T, secret, estimate, other string) stage {
	own := func(what string) string { return map[bool]string{false: "丙", true: "丁"}[what == other] }
	l := newLab(t)
	l.runs["new"] = report("speed", estimate, "0.04", 4)
	line, turned := "其中"+secret+"回覆速度提升意願 0.215。", "对照"+secret+"的成绩提升得比较明显。"
	x := l.write("公開的第一句話。\n\n" + line + "\n\n" + turned + "\n\n最後的一句話。\n")
	l.receive("k", 0, x.ref, "公開的第一句話。\n\n"+strings.Replace(line, "0.215", "0.315", 1)+"\n")
	new := at("new", "speed", "estimate")
	found := l.scan(Query{Results: []ResultLoc{new}, Names: []string{"回覆速度"}, Direction: up})
	e, value, state := measured(new, Supports), new, Dismissed
	switch e.Note = own("claim"); other {
	case "claim":
		e.Relation = Contradicts
	case "marks":
		value = at("old", "speed", "estimate")
	case "mention":
		state = Unresolved
	}
	l.claim("c", line, says("0", line, line, e))
	l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(line, "0.215"), Value: Formula{Loc: &value}}}, Margins: []Margin{{ID: "m", Anchor: l.words(line, "其中"), Text: own("marks")}}})
	_, err := l.Answer(home, me, AnswerRequest{Head: l.head(mentionOf(found[0]), 1), Paper: l.paper, State: state, Reason: own("mention")})
	must(t, err)
	l.Compare = func(specdiff.SequenceRequest) (any, error) {
		return map[string]any{"schema": specdiff.SequenceSchema, "cells": []any{map[string]any{"cell": "C", "run": "new", "run_sha256": runRef("new").SHA256, "status": "ok", "estimate": json.Number(estimate)}}}, nil
	}
	_, err = l.SaveComparison(home, me, l.table("table"))
	must(t, err)
	_, err = l.NewCard(home, me, CardRequest{Head: l.head("card", 0), Title: "圖" + own("card"), Media: "image/png", Data: []byte("plot")})
	must(t, err)
	supply := SupplyRequest{Head: l.head("card", 1), Part: "data", Source: "檔案", SHA256: fs.Hash([]byte("data"))}
	_, err = l.Supply(home, me, supply)
	must(t, err)
	run := runRef("new")
	verify := VerifyRequest{Head: l.head("card", 2), Part: "data", Run: &run}
	_, err = l.Verify(home, me, verify)
	must(t, err)
	y := l.write("新的開頭。\n\n公開的第一句話。\n\n" + line + "\n\n" + strings.Replace(turned, "提升", "下降", 1) + "\n\n最後的一句話。\n")
	return stage{l, x.ref, y.ofSentence(y.Structure.idOf(t, line)), y.Source, mentionOf(found[0]), supply, verify}
}

func (l *lab) table(id string) SaveComparisonRequest {
	return SaveComparisonRequest{RequestID: id, Paper: l.paper, ComparisonRequest: ComparisonRequest{OriginalOld: runRef("old"), CommonOld: runRef("old"), CommonNew: runRef("new")}}
}

// refusing takes back one use of one source.
type refusing struct {
	*shelf
	use string
	ref refs.Ref
}

func (r refusing) Check(ref refs.Ref, use string) error {
	if ref == r.ref && use == r.use {
		return ErrRevoked
	}
	return r.shelf.Check(ref, use)
}

// Every function that answers with something is here but two. Uses names who uses a
// source, and its caller asks what may be shown. An archive only reads the files of
// a run, behind the gate. Whatever stands in a hidden place, the answers are the same.
func TestNoAnswerTellsWhatIsHidden(t *testing.T) {
	new := at("new", "speed", "estimate")
	type ask func(l stage) (any, error)
	reads, writes, imports := map[string]ask{}, map[string]ask{}, map[string]ask{}
	for name, f := range map[string]ask{
		"SavePaper": func(l stage) (any, error) {
			return l.SavePaper(home, me, PaperRequest{Head: l.head("paper", 0), Plan: Plan{Title: "另一個"}})
		},
		"Import": func(l stage) (any, error) {
			return l.Import(home, me, l.asksImport(2, "公開的第一句話。\n"))
		},
		"Import stale": func(l stage) (any, error) {
			return l.Import(home, me, l.asksImport(1, "公開的第一句話。\n"))
		},
		"Import from": func(l stage) (any, error) {
			q := l.asksImport(0, "公開的第一句話。\n")
			q.Incoming, q.Ancestor = "m", &l.first
			return l.Import(home, me, q)
		},
		"Annotate": func(l stage) (any, error) {
			a := Anchor{Document: l.doc, Sentence: "s2", Span: Span{0, 3}, Text: "其中甲"}
			return l.Annotate(home, me, NotesRequest{Head: l.head("body", 1), Paper: l.paper, Marks: Marks{Numbers: []Binding{{ID: "n", Anchor: a, Value: Formula{Loc: &new}}}}})
		},
		"Annotate stale": func(l stage) (any, error) {
			return l.Annotate(home, me, NotesRequest{Head: l.head("body", 0), Paper: l.paper})
		},
		"SaveClaim": func(l stage) (any, error) {
			return l.SaveClaim(home, me, ClaimRequest{Head: l.head("d", 0), Paper: l.paper, Anchor: Anchor{Document: l.doc, Sentence: "s2", Span: Span{0, 3}, Text: "其中甲"}})
		},
		"SaveClaim stale": func(l stage) (any, error) {
			return l.SaveClaim(home, me, ClaimRequest{Head: l.head("c", 0), Paper: l.paper})
		},
		"Unfreeze": func(l stage) (any, error) {
			return l.Unfreeze(home, me, ThawRequest{Head: l.head("c", 1), Paper: l.paper, Thaw: Thaw{Assertion: "0", StateSHA256: fs.Hash([]byte("guess")), Reason: "合成"}})
		},
		"NewCard": func(l stage) (any, error) {
			return l.NewCard(home, me, CardRequest{Head: l.head("card", 0), Title: "圖", Media: "image/png", Data: []byte("plot")})
		},
		"Supply": func(l stage) (any, error) {
			return l.Supply(home, me, SupplyRequest{Head: l.head("card", 3), Part: "code", Source: "檔案"})
		},
		"Verify": func(l stage) (any, error) {
			run := runRef("new")
			return l.Verify(home, me, VerifyRequest{Head: l.head("card", 3), Part: "data", Run: &run})
		},
		"Supply again": func(l stage) (any, error) { return l.Supply(home, me, l.supply) },
		"Supply stale": func(l stage) (any, error) {
			return l.Supply(home, me, SupplyRequest{Head: l.head("card", 1), Part: "code", Source: "檔案"})
		},
		"Verify again":         func(l stage) (any, error) { return l.Verify(home, me, l.verify) },
		"SaveComparison":       func(l stage) (any, error) { return l.SaveComparison(home, me, l.table("other")) },
		"SaveComparison again": func(l stage) (any, error) { return l.SaveComparison(home, me, l.table("table")) },
		"Scan": func(l stage) (any, error) {
			return l.Scan(home, me, ScanRequest{RequestID: "scan", Paper: l.paper, Query: Query{Results: []ResultLoc{new}, Names: []string{"成绩"}, Direction: down}})
		},
		"Answer": func(l stage) (any, error) {
			return l.Answer(home, me, AnswerRequest{Head: l.head(l.mention, 2), Paper: l.paper, State: Dismissed, Reason: "合成"})
		},
		"Answer stale": func(l stage) (any, error) {
			return l.Answer(home, me, AnswerRequest{Head: l.head(l.mention, 1), Paper: l.paper, State: Dismissed, Reason: "合成"})
		},
		"Assess":      func(l stage) (any, error) { return l.Assess(home, l.paper) },
		"Assess lost": func(l stage) (any, error) { return l.Assess(home, l.paper, runRef("new")) },
		"Mentions": func(l stage) (any, error) {
			return l.Mentions(home, l.paper, Query{Results: []ResultLoc{new}, Names: []string{"回覆速度"}, Direction: up, Narrowed: "x"})
		},
		"Open":  func(l stage) (any, error) { return l.Open(home, l.paper, "") },
		"Holds": func(l stage) (any, error) { return l.Holds(home, l.sentence) },
		"Holds guess": func(l stage) (any, error) {
			x := l.sentence
			x.SHA256 = fs.Hash([]byte("其中甲"))
			return l.Holds(home, x)
		},
		"Chain":     func(l stage) (any, error) { return l.Chain(home, l.sentence, "model") },
		"Reversals": func(l stage) (any, error) { return l.Reversals(home, l.paper, "body") },
		"Received":  func(l stage) (any, error) { return l.Received(home, l.paper, "body") },
		"Check":     func(l stage) (any, error) { return l.Store.Check(home, l.paper, "body") },
		"Card":      func(l stage) (any, error) { return l.Card(home, "card") },
		"Differences": func(l stage) (any, error) {
			return l.Differences(at("old", "speed", "estimate"), new)
		},
		"Bytes": func(l stage) (any, error) { return l.Bytes(l.doc, l.file) },
		"Bytes guess": func(l stage) (any, error) {
			return l.Bytes(l.doc, File{fs.Hash([]byte("其中甲")), 9})
		},
		"Ancestors": func(l stage) (any, error) {
			return l.Ancestors(home, l.paper, "body", Markdown, []byte("公開的第一句話。\n\n其中甲回覆速度提升意願 0.215。\n"))
		},
		"Resolve": func(l stage) (any, error) { return l.Resolve(l.sentence) },
	} {
		if strings.HasPrefix(name, "Import") {
			imports[name] = f
		} else if one(strings.Fields(name)[0], "SavePaper", "Annotate", "SaveClaim", "Unfreeze", "NewCard", "Supply", "Verify", "SaveComparison", "Scan", "Answer") {
			writes[name] = f
		} else {
			reads[name] = f
		}
	}
	answer := func(l stage, f ask) string {
		x, err := f(l)
		why := ""
		if err != nil {
			why = err.Error()
		}
		var stale *refs.Stale
		if errors.As(err, &stale) {
			x = stale.Latest
		} else if err != nil {
			x = nil
		}
		var objects []refs.Object
		switch x := x.(type) {
		case refs.Object:
			objects = []refs.Object{x}
		case []refs.Object:
			objects = x
		default:
			return encoded(t, x) + why
		}
		out := why
		for _, o := range objects {
			out += encoded(t, o.Ref) + string(o.Content)
		}
		return out
	}
	hide := map[string]func(l stage){
		"paper blinded":         func(l stage) { l.blinded[l.desked().paper.Ref] = true },
		"document not to quote": func(l stage) { l.Access = refusing{l.shelf, Fragment, l.first} },
		"sentence not to quote": func(l stage) { l.Access = refusing{l.shelf, Fragment, l.sentence} },
		"claim blinded":         func(l stage) { l.blinded[l.desked().claims[0].Ref] = true },
		"mention revoked":       func(l stage) { l.revoked[l.desked().mentions[0].Ref] = true },
		"marks blinded":         func(l stage) { l.blinded[l.desked().notes["body"].Ref] = true },
		"card revoked":          func(l stage) { l.revoked[l.version("figure_card", "card", 1)] = true },
		"document not to copy":  func(l stage) { l.Access = refusing{l.shelf, Copy, l.doc} },
		"document blinded":      func(l stage) { l.blinded[l.first] = true },
		"document revoked":      func(l stage) { l.revoked[l.first] = true },
		"sentence blinded":      func(l stage) { l.blinded[l.sentence] = true },
		"sentence revoked":      func(l stage) { l.revoked[l.sentence] = true },
		"run blinded":           func(l stage) { l.blinded[runRef("new")] = true },
		"run revoked":           func(l stage) { l.revoked[runRef("new")] = true },
	}
	// All are asked one after the other, those that could change something at the end.
	run := func(how, secret, estimate, other string) map[string]string {
		l, out := staged(t, secret, estimate, other), map[string]string{}
		if f := hide[how]; f != nil {
			f(l)
		}
		if how == "not wired" {
			l.Access, l.Visibility = nil, nil
		}
		for _, all := range []map[string]ask{reads, writes, imports} {
			for _, name := range sortedKeys(all) {
				out[name] = answer(l, all[name])
			}
		}
		return out
	}
	// These say nothing about the text when it is open either.
	silent := []string{"SavePaper", "NewCard", "Supply", "Supply again", "Supply stale", "Verify", "Verify again", "Card", "SaveComparison", "SaveComparison again", "Differences", "Unfreeze", "Annotate", "SaveClaim", "Holds", "Holds guess", "Bytes guess"}
	open, other := run("", "甲", "0.215", ""), run("", "乙", "0.215", "")
	for name := range open {
		if (open[name] == other[name]) != slices.Contains(silent, name) {
			t.Error(name, open[name], other[name])
		}
	}
	// The answers that tell something of an object by itself.
	told := map[string][]string{
		"claim":   {"SaveClaim stale", "Assess", "Assess lost"},
		"mention": {"Open", "Holds"},
		"marks":   {"Annotate stale", "Check"},
		"card":    {"Supply", "Supply again", "Supply stale", "Verify", "Verify again", "Card"},
	}
	for how := range hide {
		b := map[string]string{}
		a := run(how, "甲", "0.215", "")
		switch what, _, _ := strings.Cut(how, " "); what {
		case "run":
			b = run(how, "甲", "0.415", "")
		case "claim", "mention", "marks", "card":
			b = run(how, "甲", "0.215", what)
			shown := run("", "甲", "0.215", what)
			for _, name := range told[what] {
				if open[name] == shown[name] {
					t.Error(how, name, open[name])
				}
			}
		default:
			b = run(how, "乙", "0.215", "")
		}
		if how == "document not to copy" { // which only one of them does
			equal(t, []bool{a["Bytes"] == b["Bytes"], a["Check"] == b["Check"]}, []bool{true, false})
			continue
		}
		for name := range a {
			if a[name] != b[name] {
				t.Errorf("%s, %s:\n%s\n%s", name, how, a[name], b[name])
			}
		}
	}
	for name, a := range run("not wired", "甲", "0.215", "") {
		if strings.Contains(a, "甲") || strings.Contains(a, "0.215") {
			t.Errorf("%s, not wired:\n%s", name, a)
		}
	}
}

func TestSameRequestSameDecision(t *testing.T) {
	l := newLab(t)
	l.write("一句没有的话。\n")
	scan := ScanRequest{RequestID: "scan", Paper: l.paper, Query: Query{Results: []ResultLoc{at("new", "speed", "estimate")}, Names: []string{"回覆"}, Direction: up}}
	got, err := l.Scan(home, me, scan)
	must(t, err)
	equal(t, len(got), 0)
	l.write("回覆越快意願越高\n")
	got, err = l.Scan(home, me, scan)
	must(t, err)
	equal(t, []int{len(got), len(l.desked().mentions)}, []int{0, 0})
	other := scan
	other.Query.Names = []string{"意願"}
	_, err = l.Scan(home, me, other)
	is(t, err, refs.ErrConflict)

	l.past["h"] = past(t, nil)
	h := l.past["h"].Versions[0].Ref
	head := l.head("late", 0)
	paper := func() PaperRequest { // as it comes in each time
		return PaperRequest{Head: head, Plan: Plan{Title: "a", Studies: []Cited{{Study: home, Hypotheses: []HypothesisRole{{h, Confirmatory}}}, {Study: south}}}}
	}
	_, err = l.NewCard(home, me, CardRequest{Head: l.head("card", 0), Title: "a", Media: "image/png", Data: []byte("x")})
	must(t, err)
	_, err = l.Supply(home, me, SupplyRequest{Head: l.head("card", 1), Part: "code", Source: "作者来信", SHA256: fs.Hash([]byte("code"))})
	must(t, err)
	verify := VerifyRequest{Head: l.head("card", 2), Part: "code", Run: new(runRef("new"))}
	table := SaveComparisonRequest{RequestID: "t", Paper: l.paper, ComparisonRequest: ComparisonRequest{OriginalOld: runRef("old"), CommonOld: runRef("old"), CommonNew: runRef("new")}}
	twin := table
	twin.RequestID = "t2"
	calls := 0
	l.Compare = func(specdiff.SequenceRequest) (any, error) {
		calls++
		return map[string]any{"schema": specdiff.SequenceSchema, "cells": []any{map[string]any{"cell": "C", "run": "new", "run_sha256": runRef("new").SHA256, "status": "ok", "estimate": 1}}}, nil
	}
	send := func() (out []refs.Ref) {
		t.Helper()
		for _, f := range []func() (refs.Object, error){
			func() (refs.Object, error) { return l.SavePaper(home, me, paper()) }, func() (refs.Object, error) { return l.Verify(home, me, verify) },
			func() (refs.Object, error) { return l.SaveComparison(home, me, table) }, func() (refs.Object, error) { return l.SaveComparison(home, me, twin) },
		} {
			o, err := f()
			if err != nil {
				t.Error(err)
			}
			out = append(out, o.Ref)
		}
		return out
	}
	want := send()
	before := calls
	p := l.past["h"]
	p.Available = &script(t).Review.Dates[0]
	l.past["h"] = p
	l.untrusted["new"] = true
	equal(t, send(), want)
	equal(t, calls, before)
	l.blinded[runRef("new")] = true
	for i, r := range send() {
		equal(t, []any{i, r.SHA256 == ""}, []any{i, i > 0})
	}
	table.OriginalNew = new(runRef("old"))
	_, err = l.SaveComparison(home, me, table)
	is(t, err, refs.ErrConflict)
}

// version names a stored version with its digest.
func (l *lab) version(kind, id string, version int) refs.Ref {
	l.t.Helper()
	ref := refs.Ref{Study: home, Kind: kind, ID: id, Version: version}
	b, err := l.disk().read(ref)
	must(l.t, err)
	ref.SHA256 = fs.Hash(b)
	return ref
}

// What an old version said that may not be shown now changes nothing that is told
// about the newest one.
func TestOldVersionTellsNothing(t *testing.T) {
	told := func(note string) string {
		l := newLab(t)
		l.write(plainLine + "\n")
		save := func(note string) {
			e := measured(at("old", "speed", "estimate"), Contradicts) // the library stores the hour with its objects
			e.Note = note
			l.claim("c", plainLine, says("0", plainLine, plainLine, measured(at("new", "speed", "estimate"), Supports), e))
		}
		save(note)
		save("現在的備註")
		l.blinded[l.version("paper_claim", "paper/c", 1)] = true
		links, err := l.Chain(home, l.open(l.doc).ofSentence("s2"), "model")
		must(t, err)
		all := l.assess()
		equal(t, []any{all.Claims[0].Assertions[0].State, len(all.Claims[0].Assertions[0].StateSHA256)}, []any{Conflict, 64})
		return encoded(t, []any{all, l.holds(plainLine), links, l.report()})
	}
	equal(t, told("甲"), told("乙"))
}

// An answer needs the question that it is given to.
func TestAnswerToAHiddenQuestion(t *testing.T) {
	l := newLab(t)
	id := mentionOf(l.scan(l.mentions())[0])
	answer := func(base int) error {
		_, err := l.Answer(home, me, AnswerRequest{Head: l.head(id, base), Paper: l.paper, State: Dismissed, Reason: "说的是另一件事"})
		return err
	}
	first := l.version("mention", "paper/"+id, 1)
	l.revoked[first] = true
	refused(t, answer(1), Revoked)
	delete(l.revoked, first)
	must(t, answer(1))
	// The second has the same words as the first.
	l.blinded[first] = true
	refused(t, answer(2), Protected)
	open, err := l.Open(home, l.paper, "")
	must(t, err)
	equal(t, []string{open[0].State, open[0].TextSHA256, open[0].Reason}, []string{Restricted, "", hidden(Protected)})
}

// A version that repeats another one is shown to those who may see both.
func TestRepeatedVersions(t *testing.T) {
	l := newLab(t)
	l.write(plainLine + "\n")
	l.judge(l.of("a", nil), l.of("d", nil))
	must(t, l.thaw(l.first().StateSHA256))
	first := l.version("paper_claim", "paper/c", 1)
	equal(t, l.first().Restricted, "")
	l.revoked[first] = true
	equal(t, l.first().Restricted, revokedText)
	equal(t, l.holds(plainLine), []string{Restricted})
	is := func(err error) {
		t.Helper()
		refused(t, err, Revoked)
	}
	_, err := l.SaveClaim(home, me, l.asks("c", plainLine, says("0", plainLine, plainLine)))
	is(err)
	_, err = l.Unfreeze(home, me, ThawRequest{Head: l.head("c", 2), Paper: l.paper, Thaw: Thaw{"0", "x", "合成"}})
	is(err)
	delete(l.revoked, first)
	l.claim("c", plainLine, says("0", plainLine, plainLine, l.of("a", nil)))
	l.revoked[first] = true // the third says something else
	equal(t, l.first().Restricted, "")

	_, err = l.NewCard(home, me, CardRequest{Head: l.head("card", 0), Title: "原題", Media: "image/png", Data: []byte("x")})
	must(t, err)
	supply := SupplyRequest{Head: l.head("card", 1), Part: "code", Source: "作者来信", SHA256: fs.Hash([]byte("code"))}
	_, err = l.Supply(home, me, supply)
	must(t, err)
	for _, hide := range []map[refs.Ref]bool{l.revoked, l.blinded} {
		first := l.version("figure_card", "card", 1)
		hide[first] = true
		reason := map[bool]string{true: Revoked, false: Protected}[l.revoked[first]]
		_, err = l.Card(home, "card")
		refused(t, err, reason)
		o, err := l.Supply(home, me, supply)
		must(t, err)
		equal(t, []any{o.Ref.SHA256, strings.Contains(string(o.Content), "原題")}, []any{"", false})
		_, err = l.Supply(home, me, SupplyRequest{Head: l.head("card", 2), Part: "data", Source: "作者来信"})
		refused(t, err, reason)
		_, err = l.Verify(home, me, VerifyRequest{Head: l.head("card", 2), Part: "code", Run: new(runRef("new"))})
		refused(t, err, reason)
		var stale *refs.Stale
		_, err = l.Supply(home, me, SupplyRequest{Head: l.head("card", 1), Part: "data", Source: "作者来信"})
		if !errors.As(err, &stale) || strings.Contains(string(stale.Latest.Content), "原題") {
			t.Error(err)
		}
		delete(hide, first)
	}
	_, err = l.Supply(home, me, SupplyRequest{Head: l.head("card", 2), Part: "data", Source: "作者来信"})
	must(t, err)
}

// An object that may not be shown says nothing in the answers about others.
func TestHiddenByItself(t *testing.T) {
	l := newLab(t)
	line, against := "快覆促進溫暖。", "唯一反證是另一組的反向訪談。"
	x := l.write(line + "\n\n" + against + "\n")
	first := at("new", "speed", "estimate")
	l.claim("a", against, says("0", against, against, measured(first, Supports)))
	l.claim("c", line, says("0", line, line, measured(first, Supports), x.inferred(t, against, Contradicts)))
	told := func() []any {
		links, err := l.Chain(home, l.open(l.doc).ofSentence(l.open(l.doc).Structure.idOf(t, line)), "model")
		must(t, err)
		names := []string{}
		for _, x := range links[1:] {
			names = append(names, x.Kind+" "+x.Assertion+" "+x.Hidden)
		}
		return []any{len(l.report().Causal), len(l.search(Query{Results: []ResultLoc{first}}).Bound), names[0]}
	}
	equal(t, told(), []any{1, 2, "run 0 "})
	claim := l.desked().claims[1].Ref
	l.revoked[claim] = true
	equal(t, told(), []any{0, 1, "evidence  " + revokedText})
	delete(l.revoked, claim)
	// The reason for a deletion, in the marks of another document.
	o, err := l.Import(home, me, ImportRequest{Head: l.head("talk", 0), Paper: l.paper, Format: Markdown, Data: []byte("一句。\n")})
	must(t, err)
	gone := x.ofSentence(x.Structure.idOf(t, against))
	l.write(line + "\n")
	removed := func() bool { return slices.Contains(l.holds(line), CounterRemoved) }
	equal(t, removed(), true)
	_, err = l.Annotate(home, me, NotesRequest{Head: l.head("talk", 0), Paper: l.paper, Marks: Marks{Deletions: []Deletion{{Sentence: gone, Reason: "合成"}}}})
	must(t, err)
	equal(t, []any{removed(), o.Ref.Version}, []any{false, 1})
	l.blinded[l.version("annotation", "paper/talk", 1)] = true
	equal(t, removed(), true)

	// A question that may not be shown is not asked in other words.
	m := newLab(t)
	q := m.mentions()
	id := mentionOf(m.scan(q)[0])
	q.Results = append(q.Results, at("old", "speed", "se"))
	m.blinded[m.version("mention", "paper/"+id, 1)] = true
	equal(t, len(m.scan(q)), 0)
	clear(m.blinded)
	equal(t, len(m.scan(q)), 1)
}
