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
		x, err := r.Excerpt(v[0], library.Span{4, 6}, Shown{})
		must(t, err)
		equal(t, []string{x.Before, x.Quote.Quote, x.After}, []string{"𠮷更新后", "闪退", "。客服不理"})
		for _, span := range []library.Span{{-1, 2}, {2, 2}, {4, 99}} {
			_, err := r.Excerpt(v[0], span, Shown{})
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
		return Said{Record: ref, State: state, Quote: &Quote{ref, library.Span{from, from + len([]rune(quote))}, quote, Shown{}}}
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
		x, err := r.Default(said(v[0], New, 7, "客服不理"), v[1], Shown{})
		must(t, err)
		equal(t, x.Said, Said{Record: v[1], State: NotMentioned})
		x, err = r.Default(said(v[0], New, 12, "广告多"), v[1], Shown{})
		must(t, err)
		equal(t, x.Said, said(v[1], Persisting, 7, "广告多"))
		_, err = r.Default(said(v[0], New, 7, "客服不理"), v[2], Shown{})
		names(t, err, "record")
		return nil
	})
	_, err = save("x", 0, "客服", said(v[1], Resolved, 0, ""))
	refused(t, err, "quote_missing")
	_, err = save("x", 0, "客服", Said{Record: v[1], State: NotMentioned, Quote: &Quote{v[1], library.Span{0, 1}, "已", Shown{}}})
	refused(t, err, "quote_missing")
	_, err = save("x", 0, "闪退", said(v[1], Resolved, 1, "不闪退了"))
	refused(t, err, "quote_mismatch")
	_, err = save("x", 0, "闪退", said(v[1], Resolved, 9, "多了"))
	refused(t, err, "quote_mismatch")
	_, err = save("x", 0, "闪退", said(v[1], "fixed", 2, "不闪退了"))
	names(t, err, "states")
	_, err = save("x", 0, "闪退", Said{Record: v[1], State: Resolved, Quote: &Quote{v[0], library.Span{3, 5}, "闪退", Shown{}}})
	names(t, err, "states.quote")
	_, err = save("x", 0, " ", said(v[0], New, 3, "闪退"))
	names(t, err, "topic")

	// A sentence without a subject names where it has it from.
	short := said(v[1], Resolved, 2, "不闪退了")
	short.Antecedent = &Quote{v[0], library.Span{3, 5}, "闪退", Shown{}}
	_, err = save("short", 0, "闪退", short)
	must(t, err)
	short.Antecedent = &Quote{v[0], library.Span{3, 5}, "客服", Shown{}}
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
	l.enter("after its date", "2025-06-01", "id,text,account\n10,五星好评！物流很快。,e\n", "two")
	ds := l.dataset(l.pick("2025-05-31T00:00:00Z", Latest, "exclude", "one", "two", "after its date"))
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

// One issue is about one record, and where several places fit alike nobody but
// the researcher picks one.
func TestIssueRecord(t *testing.T) {
	t.Parallel()
	l, v := story(t, "abcdefghij。广告多", "abcdefghijk。xabcdefghij。广告多")
	l.enter("three", "2025-07-01", "id,text\n1,广告多\n", "two")
	l.read(func(r *Reader) error {
		ref, _, err := textOf(r, "store:1", 3)
		v = append(v, ref)
		return err
	})
	quote := func(ref refs.Ref, from, to int, text string) *Quote {
		return &Quote{ref, library.Span{from, to}, text, Shown{}}
	}
	save := func(list ...Said) error {
		_, err := l.SaveIssue(study, me, IssueRequest{library.Head{RequestID: l.id()}, "闪退", list})
		return err
	}
	first := Said{Record: v[0], State: New, Quote: quote(v[0], 0, 10, "abcdefghij")}
	names(t, save(first, Said{Record: v[2], State: Resolved, Quote: quote(v[2], 0, 2, "别人")}), "states.record")
	must(t, save(first, Said{Record: v[1], State: Resolved, Quote: quote(v[1], 0, 11, "abcdefghijk")}))
	var unsure Said
	l.read(func(r *Reader) error {
		x, err := r.Default(first, v[1], Shown{})
		must(t, err)
		equal(t, x, Suggestion{Said{Record: v[1], State: Uncertain}, []Quote{*quote(v[1], 0, 11, "abcdefghijk"), *quote(v[1], 12, 23, "xabcdefghij")}, ""})
		unsure = x.Said
		// A quote over two sentences has no single place either.
		both := Said{Record: v[0], State: New, Quote: quote(v[0], 8, 13, "ij。广告")}
		x, err = r.Default(both, v[1], Shown{})
		must(t, err)
		equal(t, []any{x.State, x.Quote, len(x.Candidates)}, []any{Uncertain, nil, 3})
		// Half of what was quoted is gone, so the rest is not simply the same.
		half := Said{Record: v[1], State: New, Quote: quote(v[1], 20, 26, "hij。广告")}
		x, err = r.Default(half, v[3], Shown{})
		must(t, err)
		equal(t, x, Suggestion{Said{Record: v[3], State: Uncertain, Quote: quote(v[3], 0, 3, "广告多")}, []Quote{}, ""})
		// One place is one.
		x, err = r.Default(Said{Record: v[0], State: New, Quote: quote(v[0], 11, 14, "广告多")}, v[1], Shown{})
		equal(t, x, Suggestion{Said{Record: v[1], State: Persisting, Quote: quote(v[1], 24, 27, "广告多")}, []Quote{}, ""})
		must(t, err)
		// Words that are not there say nothing about the next version.
		for _, bad := range []*Quote{quote(v[0], 11, 14, "客服差"), quote(v[0], -3, 14, "广告多"), quote(v[0], 11, 11, ""), quote(v[0], 14, 11, "广告多"), quote(v[0], 50, 53, "广告多")} {
			_, err = r.Default(Said{Record: v[0], State: New, Quote: bad}, v[1], Shown{})
			refused(t, err, "quote_mismatch")
		}
		_, err = r.Default(Said{Record: v[0], State: NotMentioned}, v[1], Shown{})
		return err
	})
	refused(t, save(first, unsure), "quote_missing")
}

// A code for a missing text is no text: nobody said it, and nobody left out a
// problem in it.
func TestMissingText(t *testing.T) {
	t.Parallel()
	type answer struct {
		Templates, Uses, Versions, Seen, Crossings int
		Texts                                      []string
		State                                      string
		Missing                                    Missing
		Changed                                    bool
	}
	run := func(codes map[string]Missing) (out answer) {
		l := fresh(t)
		r := comments("id", "text", "date", "account")
		r.Columns["text"] = Field{Type: "text", MissingCodes: codes}
		l.confirm("one", l.load(snapshot("2025-05-03", nil), upload("a.csv", "id,text,date,account\n1,NA,2025-05-01,a\n2,NA,2025-05-01,b\n3,NA,2025-05-01,c\n4,闪退,2025-05-01,d\n")), r)
		l.confirm("two", l.load(snapshot("2025-06-03", new(l.batch["one"])), upload("a.csv", "id,text,date,account\n1,NA,2025-05-01,a\n2,NA,2025-05-01,b\n3,NA,2025-05-01,c\n4,NA,2025-05-01,d\n")), r)
		const when = "2025-12-31T00:00:00Z"
		ds := l.dataset(l.pick(when, Latest, "include", "one", "two"))
		o, err := l.SaveTemplates(study, me, TemplatesRequest{Head: head(l.id(), "", 0), Dataset: ds})
		must(t, err)
		found, err := refs.Read[Templates](o)
		must(t, err)
		out.Templates, out.Uses = found.N, found.Uses
		w := l.window(WindowSpec{Kind: Rolling, TZ: "UTC", LengthDays: 31, Partial: Assumption, AsOf: day("2025-06-01")})
		var old, next refs.Ref
		l.read(func(r *Reader) error {
			items, err := r.Select(l.pick(when, PerVersion, "include", "one", "two"))
			must(t, err)
			out.Versions = len(items)
			captures, err := r.Select(l.pick(when, PerCapture, "include", "one", "two"))
			must(t, err)
			equal(t, len(captures), 8) // the rows were collected all the same
			track, err := r.Track("store:4", []refs.Ref{l.batch["one"], l.batch["two"]}, later)
			must(t, err)
			equal(t, []int{track.Counts.Captures, track.Counts.Versions}, []int{2, len(track.Versions)})
			out.Seen = len(track.Versions)
			must(t, r.Records(ds, func(x Record) error {
				equal(t, x.TextMissing == "", x.Text != "")
				equal(t, x.Values["text"].Raw, "NA")
				out.Texts = append(out.Texts, x.Text)
				return nil
			}))
			seen, err := r.Observe(ObserveRequest{Dataset: ds, Windows: []refs.Ref{w}})
			must(t, err)
			out.Crossings = len(seen.Windows[0].Crossings)
			d, err := r.Diff(l.batch["two"])
			must(t, err)
			out.Changed = d.Modified[0].TextChanged
			equal(t, len(d.Versions) > 0, out.Changed)
			old, _, err = textOf(r, "store:4", 1)
			must(t, err)
			next, _, err = textOf(r, "store:4", 2)
			must(t, err)
			// Nothing can be read from it, and what was not mentioned before stays open.
			_, err = r.Excerpt(next, library.Span{0, 2}, Shown{})
			quiet, err2 := r.Default(Said{Record: old, State: NotMentioned}, next, Shown{})
			must(t, err2)
			after, err2 := r.Default(Said{Record: next, State: NotMentioned}, old, Shown{})
			must(t, err2)
			if len(codes) > 0 {
				refused(t, err, "text_missing")
				equal(t, []any{quiet.State, quiet.Missing, after.State, after.Missing}, []any{Uncertain, NotVisible, Uncertain, NotVisible})
			} else {
				must(t, err)
				equal(t, []any{quiet.State, quiet.Missing, after.State, after.Missing}, []any{NotMentioned, "", NotMentioned, ""})
			}
			other, _, err := textOf(r, "store:1", 1)
			must(t, err)
			_, err = r.Default(Said{Record: old, State: NotMentioned}, other, Shown{})
			names(t, err, "record")
			_, err = r.Default(Said{Record: old, State: New, Quote: &Quote{next, library.Span{0, 2}, "NA", Shown{}}}, next, Shown{})
			names(t, err, "quote")
			x, err := r.Default(Said{Record: old, State: New, Quote: &Quote{old, library.Span{0, 2}, "闪退", Shown{}}}, next, Shown{})
			out.State, out.Missing = x.State, x.Missing
			return err
		})
		said := []Said{{Record: old, State: New, Quote: &Quote{old, library.Span{0, 2}, "闪退", Shown{}}}, {Record: next, State: NotMentioned}}
		_, err = l.SaveIssue(study, me, IssueRequest{head(l.id(), "", 0), "闪退", said})
		if out.Missing == "" {
			must(t, err)
		} else {
			refused(t, err, "text_missing")
			said = said[:1]
			said[0].Antecedent = &Quote{next, library.Span{0, 2}, "NA", Shown{}}
			_, err = l.SaveIssue(study, me, IssueRequest{head(l.id(), "", 0), "闪退", said})
			refused(t, err, "text_missing")
		}
		return out
	}
	equal(t, run(map[string]Missing{"NA": NotVisible}), answer{0, 0, 1, 1, 0, []string{"", "", "", ""}, Uncertain, NotVisible, false})
	equal(t, run(nil), answer{1, 7, 5, 2, 1, []string{"NA", "NA", "NA", "NA"}, NotMentioned, "", true})
}

// Two batches can read one text in two ways. Who names the capture has it as that
// batch reads it, and who names a dataset as the dataset does.
func TestShown(t *testing.T) {
	t.Parallel()
	const top = "id,text,date\n"
	code, words := map[string]Missing{"NA": NotVisible}, map[string]Missing(nil)
	for name, c := range map[string][3]map[string]Missing{ // may, june and what somebody says of june later
		"becomes words":   {code, words, code},
		"becomes missing": {words, code, words},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			reading := func(codes map[string]Missing) Reading {
				r := comments("id", "text", "date")
				r.Columns["text"] = Field{Type: "text", MissingCodes: codes}
				return r
			}
			l.confirm("may", l.load(snapshot("2025-06-01", nil), upload("a.csv", top+"1,NA,2025-05-10\n2,NA,2025-05-10\n")), reading(c[0]))
			l.confirm("june", l.load(snapshot("2025-07-01", new(l.batch["may"])), upload("a.csv", top+"1,NA,2025-05-10\n2,B,2025-05-10\n")), reading(c[1]))
			ds := l.dataset(l.pick("2025-12-31T00:00:00Z", PerCapture, "include", "may", "june"))
			early := l.dataset(l.pick("2025-06-15T00:00:00Z", PerCapture, "include", "may", "june"))
			alone := l.dataset(l.pick("2025-12-31T00:00:00Z", PerCapture, "include", "may"))
			may, june, other, neighbour := Shown{}, Shown{}, Shown{}, Shown{}
			var text, next refs.Ref
			l.read(func(r *Reader) (err error) {
				text, _, err = textOf(r, "store:1", 1)
				must(t, err)
				next, _, err = textOf(r, "store:2", 2)
				must(t, err)
				return errors.Join(
					r.Captures(l.batch["may"], func(ref refs.Ref, c Capture) error {
						if c.Record == "store:1" {
							may.Capture = &ref
						} else {
							neighbour.Capture = &ref
						}
						return nil
					}),
					r.Captures(l.batch["june"], func(ref refs.Ref, c Capture) error {
						if c.Record == "store:1" {
							june.Capture = &ref
						} else {
							other.Capture = &ref
						}
						return nil
					}))
			})
			try := func(from Shown, missing bool) {
				t.Helper()
				quote := &Quote{text, library.Span{0, 2}, "NA", from}
				_, saved := l.SaveIssue(study, me, IssueRequest{library.Head{RequestID: l.id()}, "x", []Said{{Record: text, State: New, Quote: quote}}})
				_, silent := l.SaveIssue(study, me, IssueRequest{library.Head{RequestID: l.id()}, "x", []Said{{Record: text, State: NotMentioned, Shown: from}}})
				l.read(func(r *Reader) error {
					_, read := r.Excerpt(text, library.Span{0, 2}, from)
					before, err := r.Default(Said{Record: text, State: New, Quote: quote}, text, Shown{Capture: june.Capture, Dataset: &ds})
					must(t, err)
					after, err := r.Default(Said{Record: text, State: NotMentioned, Shown: from}, text, from)
					must(t, err)
					for _, err := range []error{saved, silent, read} {
						if missing {
							refused(t, err, "text_missing")
						} else {
							must(t, err)
						}
					}
					want := NotMentioned
					if missing {
						want = Uncertain
					}
					equal(t, []any{after.State, after.Missing != ""}, []any{want, missing})
					want = Persisting
					if missing || c[1] != nil {
						want = Uncertain
					}
					equal(t, before.State, want)
					return nil
				})
			}
			try(Shown{}, c[0] != nil) // the first capture, as ever
			try(may, c[0] != nil)
			try(june, c[1] != nil)
			// Another reading later does not change what the dataset has.
			_, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: l.batch["june"].ID, BaseVersion: 1, Reading: reading(c[2])})
			must(t, err)
			try(june, c[2] != nil)
			try(Shown{june.Capture, &ds}, c[1] != nil)
			try(Shown{may.Capture, &ds}, c[0] != nil)
			l.read(func(r *Reader) error {
				must(t, r.Records(ds, func(x Record) error {
					if x.Record != "store:1" {
						return nil
					}
					_, err := r.Excerpt(text, library.Span{0, 2}, Shown{&x.Capture, &ds})
					equal(t, err == nil, x.TextMissing == "")
					return nil
				}))
				// The capture has to show this text, and the dataset has to have the capture.
				for field, from := range map[string]Shown{"capture": other, "capture of another record": neighbour, "capture after its date": {june.Capture, &early}, "dataset": {june.Capture, &alone}} {
					_, err := r.Excerpt(text, library.Span{0, 2}, from)
					names(t, err, strings.Fields(field)[0])
				}
				_, err := r.Excerpt(next, library.Span{0, 1}, neighbour) // of the version before
				names(t, err, "capture")
				_, err = r.Excerpt(next, library.Span{0, 1}, other)
				return err
			})
			// What the core suggests can be stored as it is.
			var said Said
			l.read(func(r *Reader) error {
				x, err := r.Default(Said{Record: next, State: New, Quote: &Quote{next, library.Span{0, 1}, "B", other}}, next, other)
				said = x.Said
				return err
			})
			_, err = l.SaveIssue(study, me, IssueRequest{library.Head{RequestID: l.id()}, "x", []Said{said}})
			must(t, err)
			// One state has one place where it is from.
			_, err = l.SaveIssue(study, me, IssueRequest{library.Head{RequestID: l.id()}, "x", []Said{{Record: next, State: New, Quote: &Quote{next, library.Span{0, 1}, "B", Shown{}}, Shown: other}}})
			names(t, err, "capture")
			// An issue without a capture is stored as before.
			o, err := l.SaveIssue(study, me, IssueRequest{library.Head{RequestID: l.id()}, "x", []Said{{Record: next, State: New, Quote: &Quote{next, library.Span{0, 1}, "B", Shown{}}}}})
			must(t, err)
			equal(t, strings.Contains(string(o.Content), "capture") || strings.Contains(string(o.Content), "dataset"), false)
		})
	}
}
