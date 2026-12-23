package manuscript

import (
	"bytes"
	"errors"
	"fmt"
	iofs "io/fs"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func (l *lab) asksImport(base int, text string) ImportRequest {
	return ImportRequest{Head: l.head("body", base), Paper: l.paper, Format: Markdown, Data: []byte(text)}
}

func (l *lab) receive(name string, base int, ancestor refs.Ref, text string) refs.Ref {
	l.t.Helper()
	q := l.asksImport(base, text)
	q.Incoming, q.Ancestor = name, &ancestor
	o, err := l.Import(home, me, q)
	must(l.t, err)
	return o.Ref
}

func TestP13_R16_01(t *testing.T) {
	want := script(t).Expected.Incoming.Writes
	l := newLab(t)
	l.write("第一稿的内容。\n")
	// Two studies write to the same paper, and its home decides who was first.
	first, err := l.Import(home, me, l.asksImport(1, "从北边改的内容。\n"))
	must(t, err)
	equal(t, first.Ref.Version, want[0].Version)
	_, err = l.Import(home, me, l.asksImport(1, "从南边改的内容。\n"))
	var stale *refs.Stale
	if !errors.As(err, &stale) || stale.Latest.Ref != first.Ref {
		t.Fatal(err)
	}
	equal(t, stale.Latest.Ref.Version, want[1].Version)
	// That comes before a word about sentences that the writer has not seen.
	old := l.asksImport(1, "从南边改的内容。\n")
	old.Anchors = []Tie{{"s99", "从南边改的内容。"}}
	if _, err = l.Import(home, me, old); !errors.As(err, &stale) {
		t.Fatal(err)
	}
	again, err := l.Import(home, me, l.asksImport(2, "从南边改的内容。\n"))
	must(t, err)
	equal(t, again.Ref.Version, want[2].Version)
	// The other study has no paper of this name.
	_, err = l.Import(south, me, l.asksImport(0, "内容。\n"))
	is(t, err, refs.ErrNotFound)
}

// Who asks is looked at before anything in the request, so that a helper learns
// nothing from the answer.
func TestOnlyTheResearcherWrites(t *testing.T) {
	l := newLab(t)
	object := func(_ refs.Object, err error) error { return err }
	list := func(_ []refs.Object, err error) error { return err }
	h := library.Head{RequestID: "x"}
	for i, err := range []error{
		object(l.SavePaper(home, bot, PaperRequest{Head: h})), object(l.Import(home, bot, ImportRequest{Head: h})),
		object(l.Annotate(home, bot, NotesRequest{Head: h})), object(l.SaveClaim(home, bot, ClaimRequest{Head: h})),
		object(l.Unfreeze(home, bot, ThawRequest{Head: h})), list(l.Scan(home, bot, ScanRequest{})),
		object(l.Answer(home, bot, AnswerRequest{Head: h})), object(l.SaveComparison(home, bot, SaveComparisonRequest{})),
		object(l.NewCard(home, bot, CardRequest{Head: h})), object(l.Supply(home, bot, SupplyRequest{Head: h})), object(l.Verify(home, bot, VerifyRequest{Head: h})),
	} {
		if !errors.Is(err, refs.ErrIdentity) {
			t.Error(i, err)
		}
	}
}

func TestWritersAtOnce(t *testing.T) {
	l := newLab(t)
	l.write("第一稿的内容。\n")
	var all sync.WaitGroup
	done := make(chan error, 8)
	for i := range 8 {
		q := l.asksImport(1, "第 "+strconv.Itoa(i)+" 个人改的内容。\n")
		all.Go(func() { _, err := l.Import(home, me, q); done <- err })
	}
	all.Wait()
	close(done)
	won := 0
	for err := range done {
		var stale *refs.Stale
		if err == nil {
			won++
		} else if !errors.As(err, &stale) {
			t.Fatal(err)
		}
	}
	equal(t, won, 1)
}

func TestRepeatedImport(t *testing.T) {
	l := newLab(t)
	q := l.asksImport(0, "第一稿的内容。\n")
	a, err := l.Import(home, me, q)
	must(t, err)
	b, err := l.Import(home, me, q)
	must(t, err)
	equal(t, b.Ref, a.Ref)
	q.Data = []byte("别的内容。\n")
	_, err = l.Import(home, me, q)
	is(t, err, refs.ErrConflict)
	// The same input on another disk gives the same bytes.
	m := newLab(t)
	c, err := m.Import(home, me, m.asksImport(0, "第一稿的内容。\n"))
	must(t, err)
	equal(t, c.Ref, a.Ref)
}

func TestImportRefusals(t *testing.T) {
	l := newLab(t)
	x := l.write("第一稿的内容。\n")
	for name, c := range map[string]struct {
		change func(*ImportRequest)
		want   error
	}{
		"no paper":         {func(q *ImportRequest) { q.Paper = "other" }, refs.ErrNotFound},
		"format":           {func(q *ImportRequest) { q.Format = "pdf" }, refs.ErrInvalid},
		"name":             {func(q *ImportRequest) { q.ID = "Body" }, refs.ErrInvalid},
		"no name":          {func(q *ImportRequest) { q.ID = "" }, refs.ErrInvalid},
		"path":             {func(q *ImportRequest) { q.ID = "../x" }, refs.ErrInvalid},
		"path in incoming": {func(q *ImportRequest) { q.Incoming, q.Ancestor = "../x", &x.ref }, refs.ErrInvalid},
		"ancestor of main": {func(q *ImportRequest) { q.Ancestor = &x.ref }, refs.ErrInvalid},
		"ancestor digest": {func(q *ImportRequest) {
			q.Incoming, q.Ancestor = "l", &x.ref
			r := x.ref
			r.SHA256 = strings.Repeat("0", 64)
			q.Ancestor = &r
		}, refs.ErrDigest},
		"ancestor version":   {func(q *ImportRequest) { r := x.ref; r.Version = 7; q.Incoming, q.Ancestor = "l", &r }, refs.ErrNotFound},
		"ancestor document":  {func(q *ImportRequest) { r := x.ref; r.ID = "paper/other"; q.Incoming, q.Ancestor = "l", &r }, refs.ErrInvalid},
		"tie without before": {func(q *ImportRequest) { q.ID = "other"; q.Anchors = []Tie{{"s2", "第一稿的内容。"}} }, refs.ErrInvalid},
		"damaged file":       {func(q *ImportRequest) { q.Format = Docx }, ErrFile},
	} {
		q := l.asksImport(0, "第一稿的内容。\n")
		c.change(&q)
		if _, err := l.Import(home, me, q); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	q := l.asksImport(0, "第一稿的内容。\n")
	q.Incoming = "l"
	_, err := l.Import(home, me, q)
	refused(t, err, "ancestor_required")
	_, err = l.Import(home, bot, l.asksImport(1, "内容。\n"))
	is(t, err, refs.ErrIdentity)
	equal(t, l.open(l.doc).ref.Version, 1)
}

func TestPaperRefusals(t *testing.T) {
	l := newLab(t)
	x := l.write("第一稿的内容。\n")
	h := refs.Ref{Study: south, Kind: "hypothesis", ID: "h1", Version: 1}
	for name, c := range map[string]struct {
		plan Plan
		id   string
		want error
	}{
		"no title":         {Plan{}, "p", refs.ErrInvalid},
		"reserved":         {Plan{Title: "a"}, "comparisons", refs.ErrInvalid},
		"reserved cards":   {Plan{Title: "a"}, "figure-cards", refs.ErrInvalid},
		"role of document": {Plan{Title: "a", Documents: []PaperDocument{{ID: "body", Role: "slides"}}}, "p", refs.ErrInvalid},
		"other document":   {Plan{Title: "a", Documents: []PaperDocument{{ID: "body", Role: "body", Ref: &x.ref}}}, "p", refs.ErrInvalid},
		"hypothesis study": {Plan{Title: "a", Studies: []Cited{{Study: home, Hypotheses: []HypothesisRole{{h, Exploratory}}}}}, "p", refs.ErrInvalid},
		"hypothesis role":  {Plan{Title: "a", Studies: []Cited{{Study: south, Hypotheses: []HypothesisRole{{h, "main"}}}}}, "p", refs.ErrInvalid},
		"parent":           {Plan{Title: "a", Parent: &x.ref}, "p", refs.ErrInvalid},
	} {
		if _, err := l.SavePaper(home, me, PaperRequest{Head: l.head(c.id, 0), Plan: c.plan}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := l.SavePaper(home, me, PaperRequest{Head: l.head("p", 0), Plan: Plan{Title: "a", Studies: []Cited{{Study: refs.Study{ID: "south"}}}}})
	refused(t, err, "synthetic_mixed")
	_, err = l.SavePaper(home, bot, PaperRequest{Head: l.head("p", 0), Plan: Plan{Title: "a"}})
	is(t, err, refs.ErrIdentity)
	o, err := l.SavePaper(home, me, PaperRequest{Head: l.head("branch", 0), Plan: Plan{Title: "a", Studies: []Cited{{Study: south}}, Parent: new(l.desked().paper.Ref)}})
	must(t, err)
	equal(t, o.Ref.Version, 1)
}

func (l *lab) desked() *desk {
	l.t.Helper()
	d, err := l.desk(home, l.paper)
	must(l.t, err)
	return d
}

func TestDocxFilesBelongTogether(t *testing.T) {
	l := newLab(t)
	data := example(t, "paper.docx")
	q := l.asksImport(0, "")
	q.Format, q.Data = Docx, data
	o, err := l.Import(home, me, q)
	must(t, err)
	d := l.open(o.Ref).Document
	source, err := l.Bytes(o.Ref, d.Source)
	must(t, err)
	extracted, err := l.Bytes(o.Ref, *d.Extracted)
	must(t, err)
	base, err := l.Bytes(o.Ref, d.Base)
	must(t, err)
	if !bytes.Equal(source, data) || d.Source.SHA256 != fs.Hash(data) || d.Converter != converter {
		t.Fatal(d)
	}
	// The base follows from the extract alone, and the extract from the source.
	x, err := refs.Read[Extracted](refs.Object{Content: extracted})
	must(t, err)
	made, _ := x.convert()
	equal(t, string(made), string(base))
	p, err := parse(Docx, source)
	must(t, err)
	equal(t, string(p.extracted), string(extracted))
	equal(t, d.reads(base), true)
	_, err = l.Bytes(o.Ref, File{SHA256: strings.Repeat("0", 64)})
	is(t, err, refs.ErrNotFound)
	// For the other formats the file is its own base.
	x2 := l.asksImport(1, string(example(t, "paper.md")))
	o, err = l.Import(home, me, x2)
	must(t, err)
	d = l.open(o.Ref).Document
	if d.Extracted != nil || d.Base != d.Source {
		t.Fatal(d.Base, d.Source)
	}
	for _, p := range d.Alignment.Pairs {
		equal(t, p.How, Same)
	}
}

func TestFilesAreKeptOnce(t *testing.T) {
	l := newLab(t)
	for i, name := range []string{"paper.docx", "paper.docx", "paper.md", "paper.docx"} {
		q := l.asksImport(i, string(example(t, name)))
		if name == "paper.docx" {
			q.Format = Docx
		}
		o, err := l.Import(home, me, q)
		must(t, err)
		l.doc = o.Ref
	}
	d := l.open(l.doc).Document
	b, err := l.Bytes(l.doc, d.Source)
	must(t, err)
	equal(t, fs.Hash(b), d.Source.SHA256)
	// A file that was changed on the disk is not given out.
	must(t, l.Journal.Root.WriteFile("papers/"+home.Dir()+"/paper/files/"+d.Source.SHA256+".json", []byte(`{"bytes":"eA=="}`), 0o600))
	_, err = l.Bytes(l.doc, d.Source)
	is(t, err, refs.ErrDamaged)
}

func table(first string, number int, estimate string) string {
	n := strconv.Itoa(number)
	return first + "\n\n见表 " + n + "，估计为 " + estimate + "。\n\n表 " + n + " 估计\n\n| 组 | 估计 |\n|---|---|\n| 快 | " + estimate + " |\n"
}

// letters writes the two letters that came back about the first version.
func (l *lab) received(change func(i int, first string, number int, estimate string) string) *Inbox {
	l.t.Helper()
	s := script(l.t).Paper
	x := l.write(table(s.Source.First, s.Source.Table, s.Source.Estimate))
	for i, name := range []string{"l", "r"} {
		p := s.Incoming[i]
		text := table(p.First, p.Table, p.Estimate)
		if change != nil {
			text = change(i, p.First, p.Table, p.Estimate)
		}
		ties := []Tie{}
		if first := strings.SplitN(text, "\n", 2)[0]; first != "" && first != s.Source.First {
			ties = append(ties, Tie{x.Structure.idOf(l.t, s.Source.First), first})
		}
		q := l.asksImport(0, text)
		q.Incoming, q.Ancestor, q.Anchors = name, &x.ref, ties
		_, err := l.Import(home, me, q)
		must(l.t, err)
	}
	in, err := l.Received(home, l.paper, "body")
	must(l.t, err)
	return in
}

func TestP13_Q7773(t *testing.T) {
	s := script(t)
	l := newLab(t)
	in := l.received(nil)
	equal(t, len(in.Conflicts) > 0, s.Expected.Incoming.Conflict)
	c := in.Conflicts[0]
	equal(t, c.Text, s.Paper.Source.First)
	equal(t, []string{c.Versions[0].Text, c.Versions[1].Text}, []string{s.Paper.Incoming[0].First, s.Paper.Incoming[1].First})
	equal(t, c.Ancestor, l.doc)
	// Two people who write the same words do not disagree.
	in = newLab(t).received(func(i int, first string, number int, estimate string) string {
		return table(s.Paper.Incoming[0].First, s.Paper.Source.Table, s.Paper.Source.Estimate)
	})
	equal(t, in.Conflicts, []Clash{})
	// One who deletes what the other rewrites does.
	in = newLab(t).received(func(i int, first string, number int, estimate string) string {
		text := table(s.Paper.Source.First, 1, s.Paper.Source.Estimate)
		if i == 0 {
			return strings.TrimPrefix(text, s.Paper.Source.First)
		}
		return table(first, 1, s.Paper.Source.Estimate)
	})
	equal(t, []any{len(in.Conflicts), in.Conflicts[0].Versions[0].Text}, []any{1, ""})
}

func TestP13_R16_11(t *testing.T) {
	s := script(t)
	in := newLab(t).received(nil)
	missing, renumbered := []string{}, []string{}
	for _, r := range in.Received {
		name := strings.ToUpper(r.Document.ID[strings.Index(r.Document.ID, "@")+1:])
		if len(r.NoRun) > 0 {
			missing = append(missing, name)
		}
		if len(r.Renumbered) > 0 {
			renumbered = append(renumbered, name)
		}
	}
	equal(t, missing, s.Expected.Incoming.Missing)
	equal(t, renumbered, s.Expected.Incoming.Renumbered)
	texts := []string{}
	for _, n := range in.Received[0].NoRun {
		texts = append(texts, n.Number.Text+n.Note)
	}
	equal(t, texts, []string{"0.25找不到运行来源", "0.25找不到运行来源"})
	// With the old number only the name of the table differs.
	in = newLab(t).received(func(i int, first string, number int, estimate string) string {
		return table(first, number, s.Paper.Source.Estimate)
	})
	equal(t, []int{len(in.Received[0].NoRun), len(in.Received[0].Renumbered)}, []int{0, 2})
}

func TestLetterThatDividesASentence(t *testing.T) {
	l := newLab(t)
	first := "甲组的回复比较快而且稳定，乙组的回复比较慢，仍需另行核对。"
	x := l.write(first + "\n\n```\nn = 3\n```\n")
	a, b := "甲组的回复比较快而且稳定，", "乙组的回复比较慢，仍需另行核对。"
	l.receive("l", 0, x.ref, a+"\n\n"+b+"\n\n```\nn = 4\n```\n")
	in, err := l.Received(home, l.paper, "body")
	must(t, err)
	equal(t, in.Received[0].NoRun, []NewNumber{})
	letter := l.open(in.Received[0].Document)
	equal(t, letter.edits()[x.Structure.idOf(t, first)].Text, a+b)
	// What stands in a letter stands nowhere in the main version.
	places, err := l.desked().follow(Anchor{Document: letter.ref, Sentence: letter.Structure.idOf(t, b), Span: Span{0, 2}, Text: "乙组"}, l.doc)
	must(t, err)
	equal(t, places, []Place{})
}

// A text that is too long leaves nothing behind.
func TestTooLongATextIsNotKept(t *testing.T) {
	l := newLab(t)
	l.write("第一句话在此处。\n")
	files := func() int {
		n := 0
		must(t, iofs.WalkDir(l.Journal.Root.FS(), ".", func(_ string, f iofs.DirEntry, err error) error {
			if !f.IsDir() {
				n++
			}
			return err
		}))
		return n
	}
	before := files()
	_, err := l.Import(home, me, l.asksImport(1, strings.Repeat("甲。", mostSentences+1)))
	refused(t, err, "too_many_sentences")
	equal(t, files(), before)
	equal(t, l.desked().heads["body"], l.doc)
}

// Only a result that agrees with the number closes the gap.
func TestIncomingNumberWithARun(t *testing.T) {
	l := newLab(t)
	in := l.received(nil)
	from := in.Received[0].Document
	id := l.open(from).Structure.idOf(t, "见表 2，估计为 0.25。")
	comparison := l.compared("comparison-0.0001.json")
	version := 0
	gaps := func(value ResultLoc) []NewNumber {
		_, err := l.Annotate(home, me, NotesRequest{Head: l.head("body@l", version), Paper: l.paper, Marks: Marks{Numbers: []Binding{{ID: "n", Anchor: Anchor{Document: from, Sentence: id, Span: Span{9, 13}, Text: "0.25"}, Value: Formula{Loc: &value}}}}})
		must(t, err)
		version++
		in, err := l.Received(home, l.paper, "body")
		must(t, err)
		return in.Received[0].NoRun
	}
	told := func(list []NewNumber) []string {
		equal(t, len(list), 2)
		i := slices.IndexFunc(list, func(n NewNumber) bool { return n.Check != nil })
		return []string{list[i].Note, list[i].Check.State, list[i].Check.Note}
	}
	// What a letter says of a number is read in the same way.
	for sentence, want := range map[string]string{"样本量超过 4 人。": Mismatch, "样本量少于 4 人。": Mismatch, "样本量至少 4 人。": "", "意愿未增加（0.215）。": Unclear, "意愿增加（0.215）。": "", "占 0.215 percent。": Unconfirmed} {
		m := newLab(t)
		x := m.write("先前的一句话。\n")
		from := m.receive("l", 0, x.ref, "先前的一句话。\n\n"+sentence+"\n")
		letter, field := m.open(from), "estimate"
		if strings.Contains(sentence, "4") {
			field = "n"
		}
		_, err := m.Annotate(home, me, NotesRequest{Head: m.head("body@l", 0), Paper: m.paper, Marks: Marks{Numbers: []Binding{{ID: "n", Anchor: letter.whole(letter.Structure.idOf(t, sentence)), Value: Formula{Loc: new(at("new", "speed", field))}}}}})
		must(t, err)
		in, err := m.Received(home, m.paper, "body")
		must(t, err)
		if got := in.Received[0].NoRun; len(got) == 0 && want != "" || len(got) > 0 && got[0].Check.State != want {
			t.Error(sentence, got, want)
		}
	}
	good := at("right", "speed", "estimate")
	l.runs["right"] = report("speed", "0.25", "0.04", 4)
	equal(t, len(gaps(good)), 1)
	equal(t, told(gaps(at("new", "speed", "estimate"))), []string{notShownText, Mismatch, ""})
	equal(t, told(gaps(cell(comparison, "cells", "D", "estimate"))), []string{notShownText, NoValue, "not_estimable"})
	equal(t, len(gaps(good)), 1)
	l.untrusted["right"] = true
	equal(t, told(gaps(good)), []string{notShownText, NoValue, "result_unusable"})
	delete(l.untrusted, "right")
	l.blinded[good.Ref] = true
	equal(t, told(gaps(good)), []string{notShownText, Restricted, protectedText})
}

// Numbers are compared by what they are said of.
func TestChangedNumbers(t *testing.T) {
	for _, x := range []struct {
		old, now string
		want     []string
	}{
		{"甲组为 0.2，乙组为 0.3。", "甲组为 0.2，乙组为 0.3。", nil},
		{"甲组为 0.2，乙组为 0.3。", "甲组为 0.3，乙组为 0.2。", []string{"0.3", "0.2"}},
		{"甲组为 0.2，乙组为 0.3。", "乙组为 0.3，甲组为 0.2。", nil},
		{"甲组为 0.2，乙组为 0.3。", "丙组为 0.3，丁组为 0.2。", []string{"0.3", "0.2"}},
		{"甲组为 0.2，乙组为 0.3。", "甲组这次为 0.2，乙组为 0.3。", nil},
		{"甲组为 0.2。", "甲组为 0.2，乙组为 0.2。", []string{"0.2"}},
		{"依次为 0.1、0.2。", "依次为 0.2、0.1。", []string{"0.2", "0.1"}},
		{"占 5%。", "占 5。", []string{"5"}},
		{"p < 0.05。", "p > 0.05。", []string{"0.05"}},
		{"共 4 人。", "超过 4 人。", []string{"4"}}, {"不超过 4 人。", "超过 4 人。", []string{"4"}}, {"不超过 4 人。", "至多 4 人。", nil}, {"N ≠ 4。", "N 为 4。", []string{"4"}},
		{"占 5%。", "占 5 percent。", nil}, {"占 5%。", "占 5‰。", []string{"5‰"}}, {"占 5 percent。", "占 5 percentage points。", []string{"5 percentage points"}},
	} {
		got := []string{}
		old := readingOf(x.old)
		for _, n := range changed(old.in(old.whole()), x.now) {
			got = append(got, n.Text)
		}
		equal(t, got, list(x.want))
	}
	l := newLab(t)
	x := l.write("甲组为 0.2，乙组为 0.3。\n")
	l.receive("l", 0, x.ref, "甲组为 0.3，乙组为 0.2。\n")
	in, err := l.Received(home, l.paper, "body")
	must(t, err)
	equal(t, len(in.Received[0].NoRun), 2)
}

func TestP13_C17_two_incoming_same_base(t *testing.T) {
	l := newLab(t)
	in := l.received(nil)
	equal(t, []refs.Ref{in.Received[0].Ancestor, in.Received[1].Ancestor}, []refs.Ref{l.doc, l.doc})
	// Neither letter moved the main version on.
	d := l.desked()
	equal(t, d.heads["body"] != l.doc, script(t).Expected.Incoming.Main_Advanced)
	equal(t, in.Received[0].Latest, true)
	l.write(table("主稿自己也改了第一句话。", 1, "0.20"))
	in, err := l.Received(home, l.paper, "body")
	must(t, err)
	equal(t, in.Received[0].Latest, false)
	equal(t, len(in.Conflicts), 1)
	// A letter that names another start is refused.
	q := l.asksImport(1, "内容。\n")
	wrong := l.doc
	wrong.SHA256 = strings.Repeat("0", 64)
	q.Incoming, q.Ancestor = "l", &wrong
	_, err = l.Import(home, me, q)
	is(t, err, refs.ErrDigest)
}

func TestAncestorsAreOnlyListed(t *testing.T) {
	l := newLab(t)
	a := l.write("甲句在这里说明。乙句在这里说明。丙句在这里说明。\n")
	b := l.write("甲句在这里说明。全新的一句内容。另外的一句内容。\n")
	got, err := l.Ancestors(home, l.paper, "body", Markdown, []byte("甲句在这里说明。乙句在这里说明。\n"))
	must(t, err)
	equal(t, got, []Likeness{{a.ref, 2, 2}, {b.ref, 1, 2}})
	equal(t, len(l.desked().heads), 1)
	_, err = l.Ancestors(home, l.paper, "talk", Markdown, []byte("甲句在这里说明。\n"))
	is(t, err, refs.ErrNotFound)
}

func TestNamesOfTwoLettersNeverMeet(t *testing.T) {
	l := newLab(t)
	x := l.write("甲句在这里说明。\n")
	a := l.receive("l", 0, x.ref, "甲句在这里说明。来稿加的第一句话。\n")
	b := l.receive("l", 1, x.ref, "甲句在这里说明。完全不同的又一句。\n")
	first, second := l.open(a), l.open(b)
	if first.Structure.idOf(t, "来稿加的第一句话。") == second.Structure.idOf(t, "完全不同的又一句。") {
		t.Fatal("two sentences share a name")
	}
}

func TestP13_Q7781(t *testing.T) {
	s := script(t)
	want := s.Expected.V287
	l := newLab(t)
	old, now, _ := plan(t, "move")
	x := l.write(strings.Join(old[:3], "") + "\n\n" + old[3])
	equal(t, x.said("s4"), old[s.Expected.Q7781.Original-1])
	margin := l.words(old[s.Expected.Q7781.Original], old[s.Expected.Q7781.Original])
	l.mark(Marks{Margins: []Margin{{ID: "m", Anchor: margin, Text: "这里要补一个对照"}}})
	y := l.write(strings.Join(now, "\n\n"))
	d := l.desked()
	kept := d.notes["body"].Is.Margins[0]
	places, err := d.now(kept.Anchor)
	must(t, err)
	order := []string{}
	for _, z := range y.spots() {
		order = append(order, y.Document.at(z).ID)
	}
	equal(t, slices.Index(order, places[0].Sentence), want.Margin_To)
	equal(t, places[0].State, Confirmed)
	// The note still leads back to the place that it was written at.
	equal(t, []any{kept.Anchor.Document, kept.Anchor.Text}, []any{x.ref, old[2]})
	must(t, d.checkAnchor(kept.Anchor))
	other := l.follow2(Anchor{Document: x.ref, Sentence: "s4", Span: Span{0, 3}, Text: "上一節"})
	equal(t, slices.Index(order, other[0].Sentence), 2)
}

func (l *lab) follow2(a Anchor) []Place {
	l.t.Helper()
	places, err := l.desked().now(a)
	must(l.t, err)
	return places
}

func TestAnchorsFollowTheirWords(t *testing.T) {
	l := newLab(t)
	first := "甲组的回复 比较快，系数为 0.21，乙组的回复比较慢，仍需另行核对原始记录。"
	x := l.write(first + "\n")
	a := l.words(first, "系数为 0.21")
	b := l.words(first, "仍需另行核对原始记录")
	// Only white space changed: the words are the same, at another place.
	l.write(strings.Replace(first, "回复 比较快", "回复\n  比较快", 1) + "\n")
	equal(t, l.follow2(a), []Place{{"s2", Span{12, 20}, "系数为 0.21", Confirmed, ""}})
	// Divided: each anchor goes with its own half, and has to be looked at.
	half := strings.Index(first, "乙组")
	y := l.write(first[half:] + "\n\n" + first[:half] + "\n")
	got := l.follow2(a)
	equal(t, []any{len(got), got[0].State, got[0].Text, y.said(got[0].Sentence)}, []any{1, Pending, "系数为 0.21", first[:half]})
	got = l.follow2(b)
	equal(t, []any{len(got), y.said(got[0].Sentence)}, []any{1, first[half:]})
	// Once in doubt it stays so, until somebody anchors it again.
	l.write(first[:half] + "\n")
	equal(t, l.follow2(a)[0].State, Pending)
	equal(t, l.follow2(b), []Place{})
	equal(t, x.ref.Version, 1)
}

func TestHandwrittenIsHeld(t *testing.T) {
	l := newLab(t)
	x := l.write("甲句在这里说明。乙句在这里说明。\n\n其他一段内容。\n")
	l.mark(Marks{Handwritten: []Handwritten{{x.ref, "p1"}}})
	y := l.write("乙句在这里说明。\n\n甲句在这里说明。其他一段内容。\n")
	for text, want := range map[string][]string{"甲句在这里说明。": {"handwritten"}, "乙句在这里说明。": {"handwritten"}, "其他一段内容。": {}} {
		got, err := l.Holds(home, y.ofSentence(y.Structure.idOf(t, text)))
		must(t, err)
		equal(t, got, want)
	}
	got, err := l.Holds(home, x.ofSentence("s3"))
	must(t, err)
	equal(t, got, []string{"not_latest"})
}

func TestMarkRefusals(t *testing.T) {
	l := newLab(t)
	x := l.write("系数为 0.21，共 3 组。\n\n![图 1 走势](a.png)\n")
	line := "系数为 0.21，共 3 组。"
	value := Formula{Loc: new(at("new", "speed", "estimate"))}
	good := Binding{ID: "n", Anchor: l.words(line, "0.21"), Value: value}
	with := func(change func(*Binding)) Marks { b := good; change(&b); return Marks{Numbers: []Binding{b}} }
	for name, c := range map[string]struct {
		marks Marks
		want  error
	}{
		"paragraph":       {Marks{Handwritten: []Handwritten{{x.ref, "p9"}}}, refs.ErrInvalid},
		"other document":  {Marks{Handwritten: []Handwritten{{refs.Ref{Study: home, Kind: "document", ID: "paper/x", Version: 1}, "p1"}}}, refs.ErrInvalid},
		"no such figure":  {Marks{Margins: []Margin{{ID: "m", Anchor: Anchor{Document: x.ref, Figure: "f99"}}}}, refs.ErrInvalid},
		"same id":         {Marks{Margins: []Margin{{ID: "n", Anchor: good.Anchor}}, Numbers: []Binding{good}}, refs.ErrInvalid},
		"two numbers":     {with(func(b *Binding) { b.Anchor = l.words(line, line) }), refs.ErrInvalid},
		"no number":       {with(func(b *Binding) { b.Anchor = l.words(line, "系数") }), refs.ErrInvalid},
		"unit":            {with(func(b *Binding) { b.Unit = "kg" }), refs.ErrInvalid},
		"digits":          {with(func(b *Binding) { b.Digits = new(-1) }), refs.ErrInvalid},
		"no value":        {with(func(b *Binding) { b.Value = Formula{} }), refs.ErrInvalid},
		"loc and op":      {with(func(b *Binding) { b.Value.Op = "diff" }), refs.ErrInvalid},
		"one argument":    {with(func(b *Binding) { b.Value = Formula{Op: "diff", Args: []ResultLoc{*value.Loc}} }), refs.ErrInvalid},
		"unknown op":      {with(func(b *Binding) { b.Value = Formula{Op: "sum", Args: []ResultLoc{*value.Loc, *value.Loc}} }), refs.ErrInvalid},
		"unknown run":     {with(func(b *Binding) { b.Value = Formula{Loc: new(at("lost", "speed", "estimate"))} }), refs.ErrNotFound},
		"field":           {with(func(b *Binding) { b.Value = Formula{Loc: new(at("new", "speed", "beta"))} }), refs.ErrInvalid},
		"margin result":   {Marks{Margins: []Margin{{ID: "m", Anchor: good.Anchor, Result: new(at("lost", "speed", "estimate"))}}}, refs.ErrNotFound},
		"claim kind":      {Marks{Margins: []Margin{{ID: "m", Anchor: good.Anchor, Claim: &x.ref}}}, refs.ErrInvalid},
		"unknown claim":   {Marks{Margins: []Margin{{ID: "m", Anchor: good.Anchor, Claim: &refs.Ref{Study: home, Kind: "paper_claim", ID: "paper/c", Version: 1}}}}, refs.ErrNotFound},
		"reason":          {Marks{Deletions: []Deletion{{x.ofSentence("s2"), " "}}}, refs.ErrInvalid},
		"no such deleted": {Marks{Deletions: []Deletion{{refs.Ref{Study: home, Kind: "sentence", ID: "paper/body#s99", Version: 1}, "a"}}}, refs.ErrNotFound},
		"empty word":      {Marks{CausalWords: []string{""}}, refs.ErrInvalid},
	} {
		if _, err := l.Annotate(home, me, NotesRequest{Head: l.head("body", 0), Paper: l.paper, Marks: c.marks}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := l.Annotate(home, bot, NotesRequest{Head: l.head("body", 0), Paper: l.paper})
	is(t, err, refs.ErrIdentity)
	_, err = l.Annotate(home, me, NotesRequest{Head: l.head("other", 0), Paper: l.paper})
	is(t, err, refs.ErrNotFound)
	l.mark(Marks{Numbers: []Binding{good}})
	// A result that fell away since does not stop another mark.
	l.untrusted["new"] = true
	l.mark(Marks{Numbers: []Binding{good}, CausalWords: []string{"带动"}})
}

// The words before are not written down beside every number of a long sentence.
func TestLongSentenceOfACoauthor(t *testing.T) {
	text := func(first int) string {
		b := &strings.Builder{}
		for i := range 600 {
			fmt.Fprintf(b, "第%s項為 %d.5，", strings.Repeat("甲", 10+i%7), first+i)
		}
		return b.String() + "到此為止。\n"
	}
	l := newLab(t)
	x := l.write(text(0))
	l.receive("k", 0, x.ref, text(1000))
	in, err := l.Received(home, l.paper, "body")
	must(t, err)
	got := in.Received[0]
	equal(t, []any{len(got.NoRun), got.Partial, got.NoRun[0].Was != "…", got.NoRun[599].Was}, []any{600, true, true, "…"})
	if n := len(encoded(t, in)); n > 2*mostShown {
		t.Error(n)
	}
}
