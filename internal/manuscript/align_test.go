package manuscript

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// plan reads the two lists of sentences of a script and the pairs that somebody
// tied together.
func plan(t testing.TB, name string) (old, now []string, ties [][2]int) {
	t.Helper()
	p := script(t).Paper.Plans[name]
	for i, out := range []any{&old, &now, &ties} {
		must(t, json.Unmarshal(p[i], out))
	}
	return old, now, ties
}

// next gives a text its second version and compares the two.
func next(t testing.TB, format, old, now string, ties ...Tie) (*Structure, *Structure, *Alignment) {
	t.Helper()
	a, b := read(t, format, old), read(t, format, now)
	n := a.name(nil, 0)
	s, err := succeed(&a.Structure, &b.Structure, ties)
	must(t, err)
	b.name(s, n)
	return &a.Structure, &b.Structure, s.alignment(refs.Ref{})
}

func (s *Structure) sentence(id string) string {
	for _, p := range s.Paragraphs {
		for _, x := range p.Sentences {
			if x.ID == id {
				return cut(p.Text, x.Span)
			}
		}
	}
	return ""
}

func (s *Structure) idOf(t testing.TB, text string) string {
	t.Helper()
	for _, p := range s.Paragraphs {
		for _, x := range p.Sentences {
			if cut(p.Text, x.Span) == text {
				return x.ID
			}
		}
	}
	t.Fatal("no such sentence", text)
	return ""
}

func TestAlignmentAsExpected(t *testing.T) {
	for name, want := range script(t).Expected.Align {
		old, now, ties := plan(t, name)
		pairs, whole := align(old, now, ties)
		if len(pairs) != len(want) || !whole {
			t.Fatal(name, pairs)
		}
		for i, m := range pairs {
			w := want[i]
			changed := !slices.Equal(signs(cut(old[m.old], m.source)), signs(cut(now[m.new], m.target)))
			if m != (match{w.Old, w.New, w.Source, w.Target, w.How}) || changed != w.Meaning_Changed {
				t.Errorf("%s: got %v %v, want %v", name, m, changed, w)
			}
		}
	}
}

func TestP13_Q1192(t *testing.T) {
	// The pair that shares a claim comes first, and place alone comes last.
	old := []string{"开头的一句话在此。", "甲组的效应比较明显。", "结尾的一句话在此。"}
	now := []string{"开头的一句话在此。", "完全改写过的另外内容。", "结尾的一句话在此。", "The effect is clear."}
	pairs, _ := align(old, now, nil)
	equal(t, pairs[1].how+now[pairs[1].new], Rewritten+now[1])
	pairs, _ = align(old, now, [][2]int{{1, 3}})
	equal(t, pairs[1].how+now[pairs[1].new], Edited+now[3])
	// Without neighbours on both sides place says nothing.
	pairs, _ = align(old[:2], now[:2], nil)
	equal(t, len(pairs), 1)
}

func TestP13_Q7774(t *testing.T) {
	old, now, ties := plan(t, "translation")
	if pairs, _ := align(old, now, nil); len(pairs) != 0 {
		t.Fatal("a translation was guessed", pairs)
	}
	if pairs, _ := align(old, now, ties); len(pairs) != 1 {
		t.Fatal(pairs)
	}
	frame := func(s string) string { return "开头一句在此处。\n\n" + s + "\n\n结尾一句在此处。" }
	a, b, x := next(t, Markdown, frame(old[0]), frame(now[0]))
	equal(t, x.PendingOld, []string{a.idOf(t, old[0])})
	equal(t, x.Pending, []string{b.idOf(t, now[0])})
	equal(t, len(x.Added)+len(x.Deleted), 0)
	a, b, x = next(t, Markdown, frame(old[0]), frame(now[0]), Tie{"s5", now[0]})
	equal(t, a.idOf(t, old[0]), "s5")
	equal(t, x.Pairs[1], Pair{"s5", b.idOf(t, now[0]), Span{0, 14}, Span{0, 35}, Edited, false, Reconfirm})
	p, q := read(t, Markdown, frame(old[0])), read(t, Markdown, frame(now[0]))
	p.name(nil, 0)
	for _, bad := range []Tie{{"s99", now[0]}, {"s5", "Nothing."}} {
		_, err := succeed(&p.Structure, &q.Structure, []Tie{bad})
		is(t, err, refs.ErrInvalid)
	}
}

const handwritten = "手寫推理仍需要排除其他解釋。"

func TestP13_V287(t *testing.T) {
	old, now, _ := plan(t, "move")
	before := "# 方法\n\n" + strings.Join(old[:3], "") + "\n\n" + old[3]
	after := func(list []string) string {
		return "# 方法\n\n" + list[0] + "\n\n# 結果\n\n" + list[1] + "\n\n# 討論\n\n" + list[2]
	}
	want := script(t).Expected.V287
	// The three sentences only went to other places, and the first was then denied.
	_, _, x := next(t, Markdown, before, after(want.Order))
	equal(t, x.Paragraphs[0].Marks, []string{Moved, Split})
	a, b, x := next(t, Markdown, before, after(now), Tie{"s3", now[1]})
	equal(t, x.Paragraphs[0].Marks, []string{Moved, Split, Edited})
	equal(t, len(x.Paragraphs[0].New), want.Split)
	equal(t, x.Paragraphs[1].Marks, []string{Deleted})
	equal(t, a.sentence(x.Deleted[0]), want.Tombstone)
	// The sentence that nobody touched keeps its name and its words.
	equal(t, b.sentence(a.idOf(t, handwritten)), want.Protected)
	equal(t, len(x.Shifted) == 1, want.Shifted)
	equal(t, x.Shifted[0].Word.Text, "上一節")
	equal(t, []string{x.Shifted[0].Was, x.Shifted[0].Now}, []string{"", "結果"})
	// Only moving, and nothing else, leaves every sentence as it was.
	_, _, x = next(t, Markdown, before, "# 方法\n\n"+old[2]+"\n\n"+old[3]+"\n\n# 結果\n\n"+old[0]+"\n\n# 討論\n\n"+old[1])
	equal(t, x.Paragraphs[0].Marks, []string{Moved, Split})
	for _, p := range x.Pairs {
		equal(t, p.Decision, Inherited)
	}
}

func TestP13_R16_06(t *testing.T) {
	old, _, _ := plan(t, "move")
	body := func(note int, order ...int) string {
		s := ""
		for i, k := range order {
			if s += old[k]; k == note {
				s += "[^1]"
			}
			if i+1 < len(order) {
				s += "\n\n"
			}
		}
		return s + "\n\n[^1]: " + "合成註記只適用於原觀察。\n"
	}
	one := strings.ReplaceAll(body(1, 0, 1, 2), "\n\n手", "手")
	_, b, x := next(t, Markdown, one, body(0, 2, 0, 1))
	equal(t, len(x.Detached) == 1, script(t).Expected.V287.Detached)
	equal(t, x.Detached[0], b.Footnotes[0].ID)
	_, _, x = next(t, Markdown, one, body(1, 2, 0, 1))
	equal(t, x.Detached, []string{})
	equal(t, x.Paragraphs[1].Marks, []string{Moved, Split})
}

func TestP13_Q7776(t *testing.T) {
	// The claim was cut in two, and the note went with the wrong half.
	one, two, note := "合成研究的回覆速度和意願在兩組之中相關，", "但實際錄用的情形仍待查證", "\n\n[^a]: 只適用於錄用。"
	_, _, x := next(t, Markdown, one+two+"[^a]。"+note, one+"\n\n"+two+"[^a]。"+note)
	equal(t, x.Pairs[0].How+x.Pairs[1].How, Split+Split)
	equal(t, x.Detached, []string{})
	_, b, x := next(t, Markdown, one+two+"[^a]。"+note, one+"[^a]\n\n"+two+"。"+note)
	equal(t, x.Detached, []string{b.Footnotes[0].ID})
}

func TestP13_Q7775(t *testing.T) {
	old := "# 方法\n\n甲句在这里说明。\n\n# 结果\n\n上一节列出同一群人的观察。\n\n# 讨论\n\n乙句在这里说明。\n"
	swapped := "# 结果\n\n上一节列出同一群人的观察。\n\n# 方法\n\n甲句在这里说明。\n\n# 讨论\n\n乙句在这里说明。\n"
	_, b, x := next(t, Markdown, old, swapped)
	equal(t, x.Shifted, []Shift{{b.idOf(t, "上一节列出同一群人的观察。"), Word{"pointer", Span{0, 3}, "上一节"}, "方法", "", []string{"方法", "结果", "讨论"}}})
	_, _, x = next(t, Markdown, old, old)
	equal(t, x.Shifted, []Shift{})
	// A new title is still the same section.
	_, _, x = next(t, Markdown, old, strings.Replace(old, "# 方法", "# 数据与方法", 1))
	equal(t, x.Shifted, []Shift{})
	equal(t, x.Paragraphs[0].Marks, []string{Kept})
	_, _, x = next(t, Markdown, old, strings.Replace(old, "# 方法\n\n甲句在这里说明。\n\n", "", 1))
	equal(t, len(x.Shifted), 1)
}

func TestP13_Q7777(t *testing.T) {
	old, now, _ := plan(t, "move")
	_, b, x := next(t, Markdown, old[0], now[1], Tie{"s2", now[1]})
	equal(t, x.Pairs[0].MeaningChanged, true)
	equal(t, x.Pairs[0].Decision, Reconfirm)
	equal(t, b.Paragraphs[0].Sentences[0].From, []Origin{{"s2", Span{0, 15}}})
	_, _, x = next(t, Markdown, old[0], old[0])
	equal(t, x.Pairs[0].Decision, Inherited)
	equal(t, x.Pairs[0].MeaningChanged, false)
}

func TestP13_Q7772(t *testing.T) {
	old, now, _ := plan(t, "split")
	before := "# 方法\n\n" + old[0] + "\n\n" + old[1] + handwritten
	after := func(last string) string {
		return "# 方法\n\n" + now[2] + "\n\n" + now[1] + handwritten + "\n\n" + last + now[0]
	}
	a, b, x := next(t, Markdown, before, after("# 討論\n\n"))
	section := func(s *Structure, sentence string) string {
		for _, y := range s.spots() {
			if s.at(y).ID == sentence {
				return s.Sections[y.section].Title
			}
		}
		return ""
	}
	parts := []string{}
	for _, p := range x.Pairs {
		if p.How == Split {
			parts = append(parts, section(b, p.New))
		}
	}
	equal(t, parts, []string{"方法", "討論"})
	equal(t, b.sentence(a.idOf(t, handwritten)), handwritten)
	equal(t, x.Paragraphs[0].Marks, []string{Moved, Split})
	_, _, x = next(t, Markdown, before, after(""))
	equal(t, x.Paragraphs[0].Marks, []string{Moved, Split})
}

func TestP13_C15_split_across_chapters(t *testing.T) {
	old, now, _ := plan(t, "split")
	_, b, x := next(t, Markdown, "# 方法\n\n"+old[0], "# 方法\n\n"+now[2]+"\n\n# 討論\n\n"+now[0])
	equal(t, []int{len(x.Pairs), len(x.Added), len(x.Deleted)}, []int{2, 0, 0})
	for _, p := range x.Pairs {
		equal(t, p.How, Split)
	}
	equal(t, len(b.Sections), 2)
	// A part that is less than eight characters long is no part.
	_, _, x = next(t, Markdown, "前半句说明了主要的情形，后半句", "前半句说明了主要的情形，\n\n后半句")
	equal(t, x.Pairs[0].How, Edited)
}

func TestP13_C17_split_85_15_moved_apart(t *testing.T) {
	old, now, _ := plan(t, "split")
	want := func(order []int, i, j int) {
		t.Helper()
		list := []string{now[order[0]], now[order[1]], now[order[2]]}
		pairs, _ := align(old, list, nil)
		if pairs[0].source != (Span{68, 80}) || pairs[0].new != i || pairs[1].source != (Span{0, 68}) || pairs[1].new != j {
			if pairs[1].source != (Span{68, 80}) || pairs[1].new != i || pairs[0].source != (Span{0, 68}) || pairs[0].new != j {
				t.Fatal(pairs)
			}
		}
	}
	want([]int{0, 1, 2}, 0, 2)
	want([]int{2, 1, 0}, 2, 0)
	// Two parts that make up less than four fifths are no split.
	pairs, _ := align([]string{"甲乙丙丁戊己庚辛壬癸子丑寅卯辰巳午未申酉一二三四五六七八九十"}, []string{"甲乙丙丁戊己庚辛壬", "子丑寅卯辰巳午未申"}, nil)
	for _, m := range pairs {
		if m.how == Split {
			t.Fatal(pairs)
		}
	}
}

func TestP13_C15_incoming_move_and_edit(t *testing.T) {
	old, now, _ := plan(t, "move")
	a, _, x := next(t, Markdown, strings.Join(old[:3], ""), strings.Join(now, "\n\n"), Tie{"s2", now[1]})
	how := map[string]string{}
	for _, p := range x.Pairs {
		how[a.sentence(p.Old)] = p.How
	}
	equal(t, how, map[string]string{old[0]: Edited, old[1]: Same, old[2]: Same})
	// The same sentence moves without being called edited.
	_, _, x = next(t, Markdown, "甲句在这里说明。\n\n乙句在这里说明。\n\n丙句在这里说明。", "丙句在这里说明。\n\n甲句在这里说明。\n\n乙句在这里说明。")
	marks := []string{}
	for _, p := range x.Paragraphs {
		marks = append(marks, strings.Join(p.Marks, "+"))
	}
	equal(t, marks, []string{Kept, Kept, Moved})
}

func TestNamesStay(t *testing.T) {
	table := "表 1 估计\n\n| 组 | 估计 | 标准误 |\n|---|---|---|\n| 快 | 0.20 | 0.04 |\n| 慢 | 0.20 | 0.05 |\n\n"
	grown := "表 2 估计\n\n| 组 | 估计 | 标准误 |\n|---|---|---|\n| 中 | 0.20 | 0.04 |\n| 快 | 0.20 | 0.04 |\n| 慢 | 0.21 | 0.05 |\n\n"
	a, b, x := next(t, Markdown, "甲句。甲句。\n\n"+table+"![图 1](a.png)\n", "甲句。\n\n新表 9。\n\n"+grown+"![图 7](a.png)\n\n甲句。\n")
	cell := func(s *Structure, row, col int) string {
		for _, c := range s.Tables[0].Cells {
			if c.Row == row && c.Col == col {
				return s.paragraph(c.Paragraph).Sentences[0].ID
			}
		}
		return ""
	}
	// The row of the group moved down, and its cells kept their names.
	equal(t, cell(b, 2, 1), cell(a, 1, 1))
	equal(t, cell(b, 3, 2), cell(a, 2, 2))
	if cell(b, 1, 1) == cell(a, 1, 1) || cell(b, 3, 1) == cell(a, 2, 1) {
		t.Fatal("another number has the name of the old one")
	}
	equal(t, b.Tables[0].ID+b.Figures[0].ID, a.Tables[0].ID+a.Figures[0].ID)
	seen := map[string]bool{}
	for _, y := range b.spots() {
		if id := b.at(y).ID; seen[id] {
			t.Fatal("twice", id)
		} else {
			seen[id] = true
		}
	}
	equal(t, x.Partial, false)
	if x.Paragraphs[0].Marks[0] != Moved && x.Paragraphs[0].Marks[0] != Split {
		t.Fatal(x.Paragraphs[0])
	}
}

func TestSameInputSameAlignment(t *testing.T) {
	old := strings.Repeat("甲组的回复比较快。乙组的回复比较慢，差别约为 0.21。\n\n", 40) + "| a | b |\n|---|---|\n| 1 | 1 |\n| 1 | 1 |\n"
	now := strings.Repeat("乙组的回复比较慢，差别约为 0.22。\n\n甲组的回复比较快。\n\n", 45) + "| a | b |\n|---|---|\n| 1 | 1 |\n| 2 | 1 |\n"
	first := ""
	for range 5 {
		_, b, x := next(t, Markdown, old, now)
		if got := encoded(t, b) + encoded(t, x); first == "" {
			first = got
		} else if got != first {
			t.Fatal("another result for the same input")
		}
	}
}
