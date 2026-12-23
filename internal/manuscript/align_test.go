package manuscript

import (
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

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
			changed := differ(cut(old[m.old], m.source), cut(now[m.new], m.target))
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
	equal(t, x.Shifted, []Shift{{b.idOf(t, "上一节列出同一群人的观察。"), Word{"pointer", Span{0, 3}, "上一节"}, "方法", ""}})
	equal(t, x.Order, []string{"方法", "结果", "讨论"})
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

// A translation can share every number with its original.
func TestTwoLanguagesAreNotPaired(t *testing.T) {
	n := "0.1234567 0.2345678 0.3456789 0.4567891 0.5678912 0.6789123 0.7891234"
	pairs, whole := align([]string{"结果为" + n}, []string{"Results: " + n}, nil)
	equal(t, []any{len(pairs), whole}, []any{0, true})
	pairs, _ = align([]string{"结果为" + n}, []string{"估计为" + n}, nil)
	equal(t, []any{len(pairs), pairs[0].how}, []any{1, Edited})
	pairs, _ = align([]string{"结果为" + n}, []string{"Results: " + n}, [][2]int{{0, 0}})
	equal(t, []any{len(pairs), pairs[0].how}, []any{1, Edited})
	_, _, x := next(t, Markdown, "结果为"+n+"\n", "Results: "+n+"\n")
	equal(t, []int{len(x.Pairs), len(x.Pending), len(x.PendingOld)}, []int{0, 1, 1})
}

// A number under another header is another number.
func TestCellsUnderAnotherHeader(t *testing.T) {
	table := func(column, row string) string {
		return "表 1 估计\n\n| 组 | " + column + " | 人数 |\n|---|---|---|\n| " + row + " | 0.20 | 30 |\n| 慢 | 0.10 | 40 |\n"
	}
	how := func(now string) string {
		a, _, x := next(t, Markdown, table("均值", "快"), now)
		out := []string{}
		for _, text := range []string{"0.20", "30", "0.10", "40"} {
			i := slices.IndexFunc(x.Pairs, func(p Pair) bool { return p.Old == a.idOf(t, text) })
			out = append(out, x.Pairs[i].How)
		}
		return strings.Join(out, " ")
	}
	equal(t, how(table("均值", "快")), "same same same same")
	equal(t, how(table("标准差", "快")), "edited same edited same")
	equal(t, how(table("均值", "中")), "edited edited same same")
	equal(t, how("前面加一段。\n\n"+table("均值", "快")), "same same same same")
}

// The parts of a sentence that was cut in two can change places.
func TestFootnoteOfAReversedSplit(t *testing.T) {
	one, two, note := "合成研究的回覆速度和意願在兩組之中相關，", "但實際錄用的情形仍待查證", "\n\n[^a]: 只適用於錄用。"
	old := one + two + "[^a]。" + note
	_, _, x := next(t, Markdown, old, two+"[^a]。\n\n"+one+note)
	equal(t, x.Pairs[0].How+x.Pairs[1].How, Split+Split)
	equal(t, x.Detached, []string{})
	_, b, x := next(t, Markdown, old, two+"。\n\n"+one+"[^a]"+note)
	equal(t, x.Detached, []string{b.Footnotes[0].ID})
	// It stood at the first part here.
	old = one + "[^a]" + two + "。" + note
	_, _, x = next(t, Markdown, old, two+"。\n\n"+one+"[^a]"+note)
	equal(t, x.Detached, []string{})
	_, b, x = next(t, Markdown, old, two+"[^a]。\n\n"+one+note)
	equal(t, x.Detached, []string{b.Footnotes[0].ID})
}

func TestEveryPointerOfASentence(t *testing.T) {
	line := "如上一节所述，下一节再谈。"
	old := "# 甲\n\n第一句在此处。\n\n# 乙\n\n" + line + "\n\n# 丙\n\n第三句在此处。\n"
	words := func(now string) []string {
		_, _, x := next(t, Markdown, old, now)
		out := []string{}
		for _, s := range x.Shifted {
			out = append(out, s.Word.Text+" "+s.Was+">"+s.Now)
		}
		return out
	}
	more := "# 丁\n\n新加的句子在此处。\n\n"
	equal(t, words(old), []string{})
	equal(t, words(strings.Replace(old, "# 丙", more+"# 丙", 1)), []string{"下一节 丙>丁"})
	equal(t, words(strings.Replace(old, "# 乙", more+"# 乙", 1)), []string{"上一节 甲>丁"})
	equal(t, words(more+"# 乙\n\n"+line+"\n\n"+more), []string{"上一节 甲>丁", "下一节 丙>丁"})
	// Of two joined sentences only the one with the words points anywhere.
	first, second, frame := "这是在甲节里写下的前半句话，", "而上一节已经说明了后半句话。", "# 甲\n\n第一句在此处。\n\n%s# 乙\n\n第二句在此处。\n\n# 丙\n\n%s\n"
	_, _, x := next(t, Markdown, fmt.Sprintf(frame, first+"\n\n", second), fmt.Sprintf(frame, "", first+second))
	equal(t, []int{len(x.Pairs), len(x.Shifted)}, []int{4, 0})
}

// Long titles beside every one of many sentences have no end.
func TestShiftsHaveALimit(t *testing.T) {
	text := func(n int, back bool) string {
		parts := []string{}
		for i := range n {
			parts = append(parts, fmt.Sprintf("# "+strings.Repeat("长", 300)+"第%d部分\n\n上一节与这里的第%d件事有关。\n\n", i, i))
		}
		if back {
			slices.Reverse(parts)
		}
		return strings.Join(parts, "")
	}
	for n, whole := range map[int]bool{300: true, 1100: false} {
		_, _, x := next(t, Markdown, text(n, false), text(n, true))
		equal(t, []bool{!x.Partial, len(x.Shifted) == n}, []bool{whole, whole})
	}
}

// Many short sentences that point somewhere, and one that is made of them.
func TestPointersOfOneLongSentence(t *testing.T) {
	quick(t)
	short, long := strings.Builder{}, strings.Builder{}
	short.WriteString("# 甲\n\n正文。\n\n# 乙\n\n")
	long.WriteString("# 甲\n\n正文。\n\n# 乙\n\n")
	for i := range 10000 {
		fmt.Fprintf(&short, "%08d前文\n\n", 10000000+i)
		fmt.Fprintf(&long, "%08d前文", 10000000+i)
	}
	long.WriteString("\n")
	for _, x := range [][2]string{{short.String(), long.String()}, {long.String(), short.String()}} {
		began, before := spent(t), allocated()
		_, _, a := next(t, Markdown, x[0], x[1])
		took, used := spent(t)-began, allocated()-before
		t.Log(len(a.Pairs), took, used>>20)
		equal(t, []any{len(a.Pairs), a.Partial, len(a.Shifted)}, []any{10001, false, 0})
		if took > 10*time.Second || used > 1<<30 {
			t.Error(took, used)
		}
	}
	many := "# 甲\n\n正文。\n\n# 乙\n\n" + strings.Repeat("前文", mostPointed+1)
	_, _, a := next(t, Markdown, many+"。\n", many+"。\n")
	equal(t, []any{len(a.Pairs), a.Partial, len(a.Shifted)}, []any{2, true, 0})
}

// A pair that the researcher names is made, or refused in words.
func TestTiesAreKeptOrRefused(t *testing.T) {
	twin, words := "同一句话写在此处。", "The same words here."
	try := func(old, now string, which int, text string) ([]string, error) {
		a, b := read(t, Markdown, old), read(t, Markdown, now)
		n := a.name(nil, 0)
		s, err := succeed(&a.Structure, &b.Structure, []Tie{{a.Structure.at(a.spots()[which]).ID, text}})
		if err != nil {
			return nil, err
		}
		b.name(s, n)
		out := []string{}
		for _, p := range s.alignment(refs.Ref{}).Pairs {
			out = append(out, p.How+" "+p.Old+" "+b.Structure.sentence(p.New))
		}
		return out, nil
	}
	two := twin + "\n\n" + twin + "\n"
	got, err := try(two, twin+"\n\n"+words+"\n", 0, words)
	must(t, err)
	equal(t, got, []string{Edited + " s3 " + words, Same + " s4 " + twin})
	got, err = try(two, twin+"\n\n"+words+"\n", 1, words)
	must(t, err)
	equal(t, got, []string{Same + " s3 " + twin, Edited + " s4 " + words})
	got, err = try(two, two, 0, twin)
	is(t, err, refs.ErrInvalid) // there are two of them
	// The sentence is still there, or the other one belongs to another sentence.
	_, err = try(two, two+"\n"+words+"\n", 0, words)
	refused(t, err, "anchor_conflict")
	_, err = try(twin+"\n\n另外一句话在此处。\n", "另外一句话在此处。\n", 0, "另外一句话在此处。")
	refused(t, err, "anchor_conflict")
	_, err = try(twin+"\n", "```\nx\n```\n\n表 1 "+words+"\n\n| a |\n|---|\n| b |\n", 0, "b")
	refused(t, err, "anchor_conflict")
	equal(t, len(got), 0)
}

// many writes sentences that are almost the same.
func many(n int, last string) []string {
	out := []string{}
	for i := range n {
		tail := []rune{}
		for k := i; len(tail) < 4; k /= 10 {
			tail = append(tail, []rune("甲乙丙丁戊己庚辛壬癸")[k%10])
		}
		out = append(out, "这一句话和其他所有句子几乎完全一样只差最后几个字而已这里还有更多相同的字"+string(tail)+last)
	}
	return out
}

// What takes too long is left out and said to be, in the same way every time.
func TestAlignmentHasALimit(t *testing.T) {
	quick(t)
	pairs, whole := align(many(600, "旧"), many(600, "新"), nil)
	equal(t, []any{len(pairs), whole}, []any{600, true})
	for i, m := range pairs {
		equal(t, []any{m.old, m.new, m.how}, []any{i, i, Edited})
	}
	for name, x := range map[string][2][]string{
		"alike": {many(mostCompared, "旧"), many(mostCompared, "新")},
		"parts": {{strings.Repeat("甲乙丙丁戊己庚辛", 90000)}, slices.Repeat([]string{strings.Repeat("甲乙丙丁戊己庚辛", 100)}, 900)},
	} {
		began, before := spent(t), allocated()
		pairs, whole := align(x[0], x[1], nil)
		took, used := spent(t)-began, allocated()-before
		t.Log(name, len(pairs), took, used>>20, "MB")
		if whole || took > 20*time.Second || used > 1<<30 {
			t.Error(name, whole, took, used)
		}
		again, _ := align(x[0], x[1], nil)
		if !slices.Equal(again, pairs) {
			t.Error(name, "another result")
		}
	}
}

// allocated counts all bytes that were ever asked for.
func allocated() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.TotalAlloc
}

func TestLongTextsAreCompared(t *testing.T) {
	quick(t)
	pictures := []rune("春夏秋冬山川日月风云花鸟鱼虫松竹梅兰")
	line := func(i int) string {
		out := []rune{}
		for k := i*7919 + 13; len(out) < 24; k = k*31 + 17 {
			out = append(out, pictures[(k>>8&0xffff)%len(pictures)])
		}
		return string(out) + "。\n\n"
	}
	var old, now, tables, other strings.Builder
	for i := range 9000 {
		old.WriteString("# 第" + line(i) + line(i+100000))
		now.WriteString("# 第" + line(i+200000) + line(i+100000))
	}
	for i := range 6000 {
		tables.WriteString("| a | b |\n|---|---|\n| 2024-05-01 | 1 |\n\n" + line(i))
		other.WriteString("| a | b |\n|---|---|\n| 2024-05-01 | 2 |\n\n" + line(i))
	}
	for name, x := range map[string][2]string{"sections": {old.String(), now.String()}, "tables": {tables.String(), other.String()}} {
		began := spent(t)
		_, _, a := next(t, Markdown, x[0], x[1])
		took := spent(t) - began
		t.Log(name, len(a.Pairs), a.Partial, took)
		if took > 20*time.Second || len(a.Pairs) < 6000 {
			t.Error(name, took, len(a.Pairs))
		}
	}
	began := spent(t)
	all := numbers(strings.Repeat("2024-05-01 0.21 ", 30000))
	if took := spent(t) - began; took > 2*time.Second || len(all) != 120000 || all[len(all)-2].Kind != Date || all[len(all)-1].Kind != Value {
		t.Error(took, len(all))
	}
}

// Every place that says something else needs evidence of its own.
func TestReversedAtEachPlace(t *testing.T) {
	for _, x := range []struct {
		old, now string
		holds    [][]string // which assertions together leave no gap
		not      [][]string
	}{
		{"甲組效果不顯著，乙組意願下降。", "甲組效果顯著，乙組意願上升。", [][]string{{"甲組效果顯著", "乙組意願上升"}, {"甲組效果顯著，乙組意願上升"}}, [][]string{{"甲組效果顯著"}, {"乙組意願上升"}, {"顯著", "乙組意願上升"}}},
		{"甲組不顯著且乙組下降。", "甲組顯著且乙組上升。", [][]string{{"甲組顯著且乙組上升"}}, [][]string{{"乙組上升"}, {"上升"}}},
		{"甲組的意願不下降，乙組持平。", "甲組的意願上升，乙組持平。", [][]string{{"上升"}, {"甲組的意願上升"}}, [][]string{{"乙組持平"}}},
		{"甲組效果不顯著，乙組意願持平。", "乙組意願持平，甲組效果顯著。", [][]string{{"甲組效果顯著"}}, [][]string{{"乙組意願持平"}}},
		{"甲組在早先的樣本裡效果不顯著，乙組意願持平。", "甲組效果顯著，乙組意願持平。", [][]string{{"甲組效果顯著", "乙組意願持平"}}, [][]string{{"甲組效果顯著"}, {"乙組意願持平"}}},
	} {
		l := newLab(t)
		y := l.write(x.old + "\n")
		l.write(x.now+"\n", Tie{y.Structure.idOf(t, x.old), x.now})
		for i, sets := range [][][]string{x.holds, x.not} {
			for _, set := range sets {
				list := []Assertion{}
				for k, words := range set {
					list = append(list, says(fmt.Sprint(k), x.now, words, measured(at("new", "speed", "estimate"), Supports)))
				}
				l.claim("c", x.now, list...)
				r, err := l.Reversals(home, l.paper, "body")
				must(t, err)
				equal(t, []any{x.now, set, len(r), r[0].Gap}, []any{x.now, set, 1, i == 1})
			}
		}
	}
}

// What belongs to a number stays with it where a sentence is divided.
func TestNumberAtACut(t *testing.T) {
	first, second, bare := "第一組的迴歸係數為", "0.215且達到顯著水準。", "第一組的迴歸係數為0.215且達到顯著水準。"
	whole := "第一組的迴歸係數為-0.215且達到顯著水準。"
	for _, x := range []struct {
		old, now string
		number   int // the pair that has it
		source   Span
		target   Span
	}{
		{whole, first + "\n\n" + second, 1, Span{9, 23}, Span{0, 13}}, {first + "\n\n" + second, whole, 1, Span{0, 13}, Span{9, 23}},
		{"第一組的樣本比重為 20%，其餘都在第二組。", "第一組的樣本比重為 20\n\n其餘都在第二組。", 0, Span{0, 13}, Span{0, 12}},
		{"第一組都在北方的學校，樣本比重一共是20%。", "第一組都在北方的學校\n\n樣本比重一共是20", 1, Span{11, 21}, Span{0, 9}},
		{"第一組的樣本量超過4人且都來自北方。", "第一組的樣本量超過\n\n4人且都來自北方。", 1, Span{9, 18}, Span{0, 9}},
	} {
		_, _, a := next(t, Markdown, x.old+"\n", x.now+"\n")
		equal(t, len(a.Pairs), 2)
		p := a.Pairs[x.number]
		equal(t, []any{x.now, p.MeaningChanged, p.Source, p.Target}, []any{x.now, true, x.source, x.target})
	}
	half := readingOf("樣本量超過4人").in(Span{5, 7})
	equal(t, []any{len(half), half[0].Kind, half[0].Text, half[0].Span}, []any{1, "number:>4", "4", Span{0, 1}})
	_, _, a := next(t, Markdown, bare+"\n", first+"\n\n"+second+"\n")
	equal(t, []bool{a.Pairs[0].MeaningChanged, a.Pairs[1].MeaningChanged}, []bool{false, false})
	for old, now := range map[string]string{whole: first + "\n\n" + second, first + "\n\n" + second: whole} {
		l := newLab(t)
		x := l.write(old + "\n")
		sentence, number := whole, "-0.215"
		if old != whole {
			sentence, number = second, "0.215"
		}
		bound := l.words(sentence, number)
		l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: bound, Value: Formula{Loc: new(at("new", "speed", "estimate"))}}}})
		l.receive("l", 0, x.ref, now+"\n")
		in, err := l.Received(home, l.paper, "body")
		must(t, err)
		equal(t, len(in.Received[0].NoRun), 1)
		l.write(now + "\n")
		r, err := l.Reversals(home, l.paper, "body")
		must(t, err)
		equal(t, []any{len(r), len(r[0].Is), r[0].Gap}, []any{1, 1, true})
		places := l.follow2(bound)
		equal(t, []any{len(places), places[0].State}, []any{1, Pending})
	}
}

func TestReversedAtItsPlace(t *testing.T) {
	first, second := "甲組的意願下降，乙組的意願上升。", "甲組的意願上升，乙組的意願上升。"
	l := newLab(t)
	x := l.write(first + "\n")
	l.write(second+"\n", Tie{x.Structure.idOf(t, first), second})
	reversal := func(evidence ...Assertion) Reversal {
		l.claim("c", second, evidence...)
		r, err := l.Reversals(home, l.paper, "body")
		must(t, err)
		equal(t, len(r), 1)
		return r[0]
	}
	got := reversal(says("0", second, "乙組的意願上升", l.of("a", nil)))
	equal(t, []any{got.Gap, got.Is[0].Span}, []any{true, Span{5, 7}})
	equal(t, reversal(says("0", second, "甲組的意願上升", l.of("a", nil))).Gap, false)
	for _, x := range []struct {
		a, b    string
		changed bool
	}{
		{"差異顯著，p < 0.05。", "差異顯著，p > 0.05。", true}, {"差異顯著，p < 0.05。", "差異很顯著，p < 0.05。", false}, {"差異顯著，p < 0.05。", "差異顯著，p ＜ 0.05。", false},
		{"甲組的意願下降，乙組的意願上升。", "乙組的意願下降，甲組的意願上升。", true}, {"甲組的意願下降，乙組的意願上升。", "在甲組中意願下降，在乙組中意願上升。", false},
	} {
		a := next2(t, x.a, x.b)
		if a.Pairs[0].MeaningChanged != x.changed {
			t.Error(x)
		}
	}
}

func next2(t *testing.T, a, b string) *Alignment {
	t.Helper()
	p := read(t, Markdown, a+"\n")
	p.name(nil, 0)
	_, _, out := next(t, Markdown, a+"\n", b+"\n", Tie{p.Structure.idOf(t, a), b})
	return out
}

func TestWordsBetweenTheParts(t *testing.T) {
	whole := "對照組的就業意願上升，沒有證據顯示實驗組的就業意願上升。"
	a, b := "對照組的就業意願上升", "證據顯示實驗組的就業意願上升。"
	l := newLab(t)
	l.write(whole + "\n")
	lost := l.words(whole, "沒有")
	l.claim("c", whole, says("0", whole, "沒有證據", l.of("a", nil)), says("1", whole, "沒有", l.of("c", nil)))
	kept := l.words(whole, "實驗組的就業意願")
	y := l.write(a + "\n\n" + b + "\n")
	places := l.follow2(lost)
	equal(t, len(places), 1)
	equal(t, []string{y.said(places[0].Sentence), places[0].State}, []string{b, Pending})
	places = l.follow2(kept)
	equal(t, []any{len(places), places[0].Text, places[0].State}, []any{1, "實驗組的就業意願", Pending})
	r, err := l.Reversals(home, l.paper, "body")
	must(t, err)
	equal(t, len(r), 1)
	equal(t, []any{r[0].NewText, r[0].Was[0].Text, r[0].Gap}, []any{b, "沒", true})
	n := l.assess(l.lit["c"]).Narrow
	equal(t, len(n), 1)
	equal(t, []string{y.said(n[0].Sentence.ID[len("paper/body#"):]), n[0].State}, []string{b, Pending})
	// Words that end a clause stay with it.
	_, _, x := next(t, Markdown, "對照組的就業意願明顯上升並未證實，證據顯示實驗組的就業意願也上升。", "對照組的就業意願明顯上升\n\n證據顯示實驗組的就業意願也上升。")
	equal(t, []any{x.Pairs[0].How, x.Pairs[0].Source, x.Pairs[0].MeaningChanged, x.Pairs[1].Source, x.Pairs[1].MeaningChanged}, []any{Split, Span{0, 17}, true, Span{17, 33}, false})
	// The same two sentences become one that says the opposite.
	m := newLab(t)
	m.write(a + "\n\n" + b + "\n")
	kept = m.words(b, "實驗組的就業意願")
	m.write(whole + "\n")
	r, err = m.Reversals(home, m.paper, "body")
	must(t, err)
	equal(t, len(r), 1)
	equal(t, r[0].Is[0].Text, "沒")
	places = m.follow2(kept)
	equal(t, []any{len(places), places[0].Text}, []any{1, "實驗組的就業意願"})
}

func TestCaptionsGoWithTheirPictures(t *testing.T) {
	l := newLab(t)
	first, second := "![估计为 0.20](a.png)", "![估计为 0.20](b.png)"
	x := l.write("正文一句話。\n\n" + first + "\n\n" + second + "\n")
	ids := func(x *text) map[string]string {
		out := map[string]string{}
		for _, f := range x.Figures {
			out[f.File] = x.paragraph(f.Caption).Sentences[0].ID
		}
		return out
	}
	was := ids(x)
	l.runs["other"] = report("speed", "0.20", "0.04", 5)
	bind := func(file, run string) Binding {
		id := was[file]
		return Binding{ID: file, Anchor: Anchor{Document: x.ref, Sentence: id, Span: Span{4, 8}, Text: "0.20"}, Value: Formula{Loc: new(at(run, "speed", "estimate"))}}
	}
	l.mark(Marks{Numbers: []Binding{bind("a.png", "old"), bind("b.png", "other")}})
	y := l.write("正文一句話。\n\n" + second + "\n\n" + first + "\n")
	equal(t, ids(y), was)
	for _, c := range l.report().Numbers {
		id := c.Sentence.ID[len("paper/body#"):]
		equal(t, []any{was[c.Binding], c.Pending}, []any{id, false})
	}
	uses, err := l.Uses(home, []refs.Ref{runRef("old")})
	must(t, err)
	equal(t, uses[0].User.ID, "paper/body#"+was["a.png"])
	// Another picture under the same words needs another look.
	l.write("正文一句話。\n\n" + strings.Replace(second, "b.png", "c.png", 1) + "\n\n" + first + "\n")
	pending := map[string]bool{}
	for _, c := range l.report().Numbers {
		pending[c.Binding] = c.Pending
	}
	equal(t, pending, map[string]bool{"a.png": false, "b.png": true})
	// The names of two files can look alike.
	k := newLab(t)
	wide := strings.Replace(first, "a.png", "Ａ.png", 1)
	x = k.write("正文一句話。\n\n" + first + "\n\n" + wide + "\n")
	was = ids(x)
	k.mark(Marks{Numbers: []Binding{bind("a.png", "old")}})
	equal(t, ids(k.write("正文一句話。\n\n"+wide+"\n\n"+first+"\n")), was)
	equal(t, k.report().Numbers[1].Pending, false)
	k.write("正文一句話。\n\n" + wide + "\n")
	for _, c := range k.report().Numbers {
		equal(t, c.Binding == "" || c.Pending, true)
	}
	k.write("正文一句話。\n\n" + strings.Replace(first, "a.png", "A.png", 1) + "\n")
	for _, c := range k.report().Numbers {
		equal(t, c.Binding == "" || c.Pending, true)
	}
	// The same for two tables with one title.
	m := newLab(t)
	table := func(group string) string {
		return "表 1 估计为 0.20\n\n| 组 | 值 |\n|---|---|\n| " + group + " | 0.20 |"
	}
	m.write("正文一句話。\n\n" + table("快") + "\n\n" + table("慢") + "\n")
	d := m.open(m.doc)
	c := d.paragraph(d.Tables[0].Caption).Sentences[0].ID
	a := Anchor{Document: m.doc, Sentence: c, Span: Span{8, 12}, Text: "0.20"}
	y = m.write("正文一句話。\n\n" + table("慢") + "\n\n" + table("快") + "\n")
	places := m.follow2(a)
	equal(t, []any{len(places), places[0].State, places[0].Sentence}, []any{1, Confirmed, y.paragraph(y.Tables[1].Caption).Sentences[0].ID})
}

func TestSizeOfWhatIsStored(t *testing.T) {
	size := func(title string) int {
		old, now := &strings.Builder{}, &strings.Builder{}
		for i := range 40 {
			old.WriteString("# " + title + string(rune('一'+i)) + "\n\n前文已经提到这一点" + string(rune('一'+i)) + "号。上文也有这一条" + string(rune('一'+i)) + "号记录。\n\n")
		}
		text := old.String()
		half := strings.Index(text, "# "+title+string(rune('一'+20)))
		now.WriteString(text[half:] + text[:half])
		_, _, x := next(t, Markdown, text, now.String())
		if len(x.Shifted) == 0 {
			t.Fatal("no shifts")
		}
		return len(encoded(t, x))
	}
	if short, long := size("题"), size(strings.Repeat("题", 3000)); long-short > 4*40*3*3000 {
		t.Error(short, long)
	}
	// What long headers cost does not depend on how many cells stand under them.
	table := func(head string, rows int) uint64 {
		text := "|" + strings.Repeat(" "+head+" |", 100) + "\n|" + strings.Repeat("---|", 100) + "\n"
		for i := range rows {
			text += "|" + strings.Repeat(" "+string(rune('一'+i))+" |", 100) + "\n"
		}
		was := allocated()
		next(t, Markdown, "正文。\n\n"+text, "正文二。\n\n"+text)
		return allocated() - was
	}
	long := strings.Repeat("a", 3000)
	few, many := table(long, 40)-table("a", 40), table(long, 300)-table("a", 300)
	if many > few*3/2 {
		t.Error(few, many)
	}
}

// drawn is a DOCX with a caption under a picture, which every program calls
// Picture 1.
func drawn(t testing.TB, inner, rels string, media ...[2]string) []byte {
	t.Helper()
	const space = ` xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:v="urn:schemas-microsoft-com:vml"`
	body := `<w:p><w:r><w:t>正文一句話。</w:t></w:r></w:p><w:p><w:r><w:drawing><x:docPr xmlns:x="urn:x" name="Picture 1"/><a:graphic` + space + `>` + inner +
		`</a:graphic></w:drawing></w:r></w:p><w:p><w:pPr><w:pStyle w:val="Caption"/></w:pPr><w:r><w:t>图 1 估计为 0.20</w:t></w:r></w:p>`
	return zipped(t, append([][2]string{{"[Content_Types].xml", "<Types/>"}, {"word/document.xml", word("document", "<w:body>"+body+"</w:body>")},
		{"word/_rels/document.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels + `</Relationships>`}}, media...)...)
}

func TestPictureOfADocx(t *testing.T) {
	const image = `Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"`
	shows, rel := `<a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><a:blip r:embed="rId1"/></a:graphicData>`, `<Relationship Id="rId1" `+image+` Target="media/image1.png"/>`
	file := func(name, data string) [2]string { return [2]string{"word/media/" + name, data} }
	first := drawn(t, shows, rel, file("image1.png", "one"))
	for name, x := range map[string]struct {
		was, now []byte
		same     bool
	}{
		"same file":     {first, drawn(t, shows, rel+" ", file("image1.png", "one")), true},
		"renamed file":  {first, drawn(t, shows, `<Relationship Id="rId1" `+image+` Target="/word/media/image7.png"/>`, file("image7.png", "one")), true},
		"another file":  {first, drawn(t, shows, rel, file("image1.png", "two")), false},
		"no file":       {drawn(t, shows, rel), drawn(t, shows, rel+" "), false},
		"linked":        {drawn(t, shows, strings.Replace(rel, "/>", ` TargetMode="External"/>`, 1), file("image1.png", "one")), drawn(t, shows, strings.Replace(rel, "/>", ` TargetMode="External" />`, 1), file("image1.png", "one")), false},
		"named twice":   {drawn(t, shows, rel+rel, file("image1.png", "one")), drawn(t, shows, rel+" "+rel, file("image1.png", "one")), false},
		"chart as well": {drawn(t, `<a:graphicData uri="urn:chart"/>`+shows, rel, file("image1.png", "one")), drawn(t, `<a:graphicData uri="urn:chart"/>`+shows, rel+" ", file("image1.png", "one")), false},
		"older drawing": {drawn(t, `<v:imagedata r:id="rId1"/>`, rel, file("image1.png", "one")), drawn(t, `<v:imagedata r:id="rId1"/>`, rel+" ", file("image1.png", "one")), true},
	} {
		l := newLab(t)
		save := func(i int, data []byte) *text {
			q := l.asksImport(i, "")
			q.Format, q.Data = Docx, data
			o, err := l.Import(home, me, q)
			must(t, err)
			l.doc = o.Ref
			return l.open(o.Ref)
		}
		y := save(0, x.was)
		r, caption := at("old", "speed", "estimate"), y.paragraph(y.Figures[0].Caption).Sentences[0].ID
		l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words("图 1 估计为 0.20", "0.20"), Value: Formula{Loc: &r}}}, Margins: []Margin{{ID: "m", Anchor: Anchor{Document: l.doc, Figure: y.Figures[0].ID}, Result: &r}}})
		z := save(1, x.now)
		n := l.report().Numbers
		equal(t, []any{name, len(n), n[0].Pending, z.paragraph(z.Figures[0].Caption).Sentences[0].ID == caption}, []any{name, 1, !x.same, x.same})
		for _, b := range l.search(Query{Results: []ResultLoc{r}}).Bound {
			equal(t, []any{name, b.By, b.State}, []any{name, b.By, map[bool]string{true: Confirmed, false: Pending}[x.same]})
		}
	}
}
