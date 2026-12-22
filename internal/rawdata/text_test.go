package rawdata

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestP11_R06_06_Revision(t *testing.T) {
	t.Parallel()
	equal(t, Norm("  ＡＢＣ\t１２  好 "), "abc 12 好")
	equal(t, []float64{Sim("abcd", "ABCD"), Sim("abcd", "abce"), Sim("abcdef", "abcdeg"), Sim("", "")}, []float64{1, 0, 1.0 / 3, 1})
	pairs := func(before, after string) []string {
		list, err := Align(before, after)
		must(t, err)
		out := []string{}
		for _, p := range list {
			s := p.Kind
			if p.Old != nil {
				s += " " + p.Old.Text
			}
			if p.New != nil {
				s += "→" + p.New.Text
			}
			for _, c := range p.Candidates {
				s += "|" + c.Text
			}
			out = append(out, s)
		}
		return out
	}
	const a, b = "登录以后马上就闪退回到桌面", "登录以后马上就闪退回到首页"
	equal(t, pairs("更新后"+a+"。客服不理。谢谢！", "更新后"+b+"。新增一句；謝謝；谢谢"),
		[]string{"rewrite 更新后" + a + "→更新后" + b, "deleted 客服不理", "equal 谢谢→谢谢", "added→新增一句", "added→謝謝"})
	// Two sentences are as close as each other, so nobody is chosen.
	equal(t, pairs("abcdefghij。", "abcdefghijk。xabcdefghij。"), []string{"ambiguous abcdefghij|abcdefghijk|xabcdefghij"})
	// The closest goes first, and among equals the first.
	equal(t, pairs("abcdefghijkl。abcdefghijkm", "abcdefghijkn"), []string{"rewrite abcdefghijkl→abcdefghijkn", "deleted abcdefghijkm"})
	// A sentence that moved is no longer in order, so it is not simply equal.
	equal(t, pairs("一。二。三", "三。一。二"), []string{"equal 一→一", "equal 二→二", "rewrite 三→三"})
	equal(t, pairs("", "  \n。好"), []string{"added→好"})
	list, err := Align("𠮷好。坏", "坏")
	must(t, err)
	equal(t, list[1].Old.Span, library.Span{3, 4}) // in code points
	long := strings.Repeat("字。", 2001)
	_, err = Align(long, long)
	is(t, err, ErrTooLarge)
}

// story has a record with two versions of its text.
func story(t testing.TB, first, second string) (*lab, []refs.Ref) {
	l := fresh(t)
	l.enter("one", "2025-05-01", "id,text\n1,"+first+"\n2,别人\n")
	l.enter("two", "2025-06-01", "id,text\n1,"+second+"\n", "one")
	out := []refs.Ref{}
	l.read(func(r *Reader) error {
		for v := 1; v <= 2; v++ {
			ref, _, err := textOf(r, "store:1", v)
			must(t, err)
			out = append(out, ref)
		}
		ref, _, err := textOf(r, "store:2", 1)
		out = append(out, ref)
		return err
	})
	return l, out
}

func TestP11_R07_01_Span(t *testing.T) {
	t.Parallel()
	l, v := story(t, "𠮷更新后闪退。客服不理", "好了")
	l.read(func(r *Reader) error {
		x, err := r.Excerpt(v[0], library.Span{4, 6})
		must(t, err)
		equal(t, []string{x.Before, x.Quote.Quote, x.After}, []string{"𠮷更新后", "闪退", "。客服不理"})
		for _, span := range []library.Span{{-1, 2}, {2, 2}, {4, 99}} {
			_, err := r.Excerpt(v[0], span)
			names(t, err, "span")
		}
		o, err := r.Resolve(v[1])
		must(t, err)
		text, err := refs.Read[Text](o)
		equal(t, []any{text.Text, text.Record, text.First.ID}, []any{"好了", "store:1", capture(l.batch["two"], 0, 2)})
		return err
	})
}

func TestP11_R07_02_Issue(t *testing.T) {
	t.Parallel()
	l, v := story(t, "更新后闪退而且客服不理。广告多", "已经不闪退了。广告多")
	said := func(ref refs.Ref, state string, from int, quote string) Said {
		if quote == "" {
			return Said{Record: ref, State: state}
		}
		return Said{Record: ref, State: state, Quote: &Quote{ref, library.Span{from, from + len([]rune(quote))}, quote}}
	}
	save := func(id string, base int, topic string, list ...Said) (refs.Object, error) {
		return l.SaveIssue(study, me, IssueRequest{library.Head{RequestID: l.id(), ID: id, BaseVersion: base}, topic, list})
	}
	// One sentence, two problems, each with its own story.
	crash, err := save("crash", 0, "闪退", said(v[0], New, 3, "闪退"), said(v[1], Resolved, 2, "不闪退了"))
	must(t, err)
	help, err := save("help", 0, "客服", said(v[0], New, 7, "客服不理"), said(v[1], NotMentioned, 0, ""))
	must(t, err)
	got, err := refs.Read[Issue](crash)
	must(t, err)
	equal(t, []any{got.States[0].At, got.States[1].At, got.States[1].By}, []any{day("2025-05-01"), day("2025-06-01"), me})
	again, err := save("crash", 1, "闪退", said(v[0], New, 3, "闪退"), said(v[1], Uncertain, 2, "不闪退了"))
	must(t, err)
	equal(t, again.Ref.Version, 2)
	l.read(func(r *Reader) error {
		o, err := r.Latest("issue", "help")
		equal(t, o.Ref, help.Ref)
		return err
	})

	// That a sentence is gone never says that the problem is solved.
	l.read(func(r *Reader) error {
		x, err := r.Default(said(v[0], New, 7, "客服不理"), v[1])
		must(t, err)
		equal(t, x, Said{Record: v[1], State: NotMentioned})
		x, err = r.Default(said(v[0], New, 12, "广告多"), v[1])
		must(t, err)
		equal(t, x, said(v[1], Persisting, 7, "广告多"))
		_, err = r.Default(said(v[0], New, 7, "客服不理"), v[2])
		names(t, err, "record")
		return nil
	})
	_, err = save("x", 0, "客服", said(v[1], Resolved, 0, ""))
	refused(t, err, "quote_missing")
	_, err = save("x", 0, "客服", Said{Record: v[1], State: NotMentioned, Quote: &Quote{v[1], library.Span{0, 1}, "已"}})
	refused(t, err, "quote_missing")
	_, err = save("x", 0, "闪退", said(v[1], Resolved, 1, "不闪退了"))
	refused(t, err, "quote_mismatch")
	_, err = save("x", 0, "闪退", said(v[1], Resolved, 9, "多了"))
	refused(t, err, "quote_mismatch")
	_, err = save("x", 0, "闪退", said(v[1], "fixed", 2, "不闪退了"))
	names(t, err, "states")
	_, err = save("x", 0, "闪退", Said{Record: v[1], State: Resolved, Quote: &Quote{v[0], library.Span{3, 5}, "闪退"}})
	names(t, err, "states.quote")
	_, err = save("x", 0, " ", said(v[0], New, 3, "闪退"))
	names(t, err, "topic")

	// A sentence without a subject names where it has it from.
	short := said(v[1], Resolved, 2, "不闪退了")
	short.Antecedent = &Quote{v[0], library.Span{3, 5}, "闪退"}
	_, err = save("short", 0, "闪退", short)
	must(t, err)
	short.Antecedent = &Quote{v[0], library.Span{3, 5}, "客服"}
	_, err = save("x", 0, "闪退", short)
	refused(t, err, "quote_mismatch")
}

func TestP11_R07_17_Template(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	const content = "id,text,account\n" +
		"1,五星好评！物流很快。我的狗喜欢,a\n2,五星好评！物流很快。,b\n3,五星好评！物流很快。真的,c\n" +
		"4,物流很快。五星好评！,d\n5,只有两人,a\n6,只有两人,b\n7,只有两人,b\n8,只有两人,\n9,五星好评！物流很快,\n"
	l.enter("one", "2025-05-01", content)
	l.enter("two", "2025-05-02", "id,text,account\n2,五星好评！物流很快。,b\n", "one")
	ds := l.dataset(l.pick("2025-05-31T00:00:00Z", Latest, "exclude", "one", "two"))
	q := TemplatesRequest{Head: library.Head{RequestID: l.id(), ID: "t"}, Dataset: ds}
	type lists struct {
		Templates
		texts    []Repeated
		uses     []Use
		captures []Parted
	}
	save := func() (x lists) {
		o, err := l.SaveTemplates(study, me, q)
		must(t, err)
		l.read(func(r *Reader) (err error) {
			x.Templates, err = r.Templates(o.Ref)
			return errors.Join(err, r.Repeated(o.Ref, func(y Repeated) error { x.texts = append(x.texts, y); return nil }),
				r.Uses(o.Ref, func(y Use) error { x.uses = append(x.uses, y); return nil }),
				r.Parted(o.Ref, func(y Parted) error { x.captures = append(x.captures, y); return nil }))
		})
		equal(t, []int{x.N, x.Uses, x.Captures}, []int{len(x.texts), len(x.uses), len(x.captures)})
		return x
	}
	got := save()
	found := map[string][]string{}
	for _, x := range got.texts {
		for _, u := range got.uses {
			if u.Template == x.ID {
				found[x.Text] = append(found[x.Text], strings.TrimPrefix(u.Record, "store:")+u.Account)
			}
		}
		equal(t, x.Uses, len(found[x.Text]))
	}
	// Record 4 has both sentences the other way round, and only once.
	equal(t, found, map[string][]string{"五星好评！物流很快": {"1a", "2b", "3c", "9", "2b"}, "五星好评": {"4d"}, "物流很快": {"4d"}})
	first := got.captures[0]
	equal(t, []string{first.Parts[0].Label, first.Parts[1].Label}, []string{Template, Personal})
	equal(t, first.Parts[1].Span, library.Span{10, 15})
	// The captures of both days are there, though the dataset has record 2 once.
	equal(t, []any{got.texts[0].Text, got.texts[0].Accounts, got.uses[1].CapturedAt, got.uses[4].CapturedAt}, []any{"五星好评！物流很快", 3, day("2025-05-01"), day("2025-05-02")})

	q.RequestID, q.BaseVersion = l.id(), 1
	q.Retells = []Relabel{{first.Capture, first.Parts[0].Span, "本人经历"}}
	told := save()
	equal(t, told.captures[0].Parts[0].Label, Retell)
	equal(t, []any{told.texts, told.uses}, []any{got.texts, got.uses})
	for _, bad := range []Relabel{{first.Capture, first.Parts[1].Span, "不是模板"}, {first.Capture, first.Parts[0].Span, ""}, {ds, first.Parts[0].Span, "x"}} {
		q.RequestID, q.BaseVersion, q.Retells = l.id(), 2, []Relabel{bad}
		_, err := l.SaveTemplates(study, me, q)
		names(t, err, "retells")
	}
	// An outdated request leaves the files of the stored versions alone.
	was := tree(t, l.dir)
	q.RequestID, q.BaseVersion, q.Retells, q.Accounts = l.id(), 1, nil, 2
	_, err := l.SaveTemplates(study, me, q)
	var stale *refs.Stale
	if !errors.As(err, &stale) {
		t.Fatal("an outdated request was taken", err)
	}
	equal(t, tree(t, l.dir), was)
	q.RequestID, q.BaseVersion = l.id(), 2
	equal(t, slices.ContainsFunc(save().texts, func(x Repeated) bool { return x.Text == "只有两人" }), true)
	q.Accounts, q.RequestID = 1, l.id()
	_, err = l.SaveTemplates(study, me, q)
	names(t, err, "accounts")
	l.enter("plain", "2025-05-03", "id,text\n1,x\n")
	q.BaseVersion, q.Accounts, q.RequestID, q.Dataset = 3, 3, l.id(), l.dataset(l.pick("2025-05-31T00:00:00Z", Latest, "exclude", "plain"))
	_, err = l.SaveTemplates(study, me, q)
	refused(t, err, "account_column_missing:"+l.batch["plain"].ID)
}
