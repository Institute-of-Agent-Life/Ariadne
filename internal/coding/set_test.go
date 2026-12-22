package coding

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// spread has texts that are not alike, one a day.
func spread(n int, columns string, more func(i int) string) string {
	out := "id,text,date" + columns + "\n"
	for i := range n {
		text := ""
		for k := range 8 {
			text += string(rune(0x4e00 + 40*i + k))
		}
		out += fmt.Sprintf("i%02d,%s,%s%s\n", i, text, day("2025-05-01").AddDate(0, 0, i).Format("2006-01-02"), more(i))
	}
	return out
}

func nothing(int) string { return "" }

// check asks for a check set of random cases of a dataset.
func (l *lab) check(dataset refs.Ref, n int, time TimeRule) (refs.Ref, error) {
	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{RandomN: n, Time: time}})
	return o.Ref, err
}

var anyTime = TimeRule{Rule: "none", Reason: "同期"}

// left are the items that a set could not have, by reason.
func (l *lab) left(set refs.Ref) map[string]string {
	l.t.Helper()
	list := map[string][]string{}
	l.read(func(r *Reader) error {
		d, err := r.drawn(set.ID) // the core knows what nobody is told
		for _, x := range d.Excluded {
			list[x.Reason] = append(list[x.Reason], x.Item)
		}
		return err
	})
	out := map[string]string{}
	for why, items := range list {
		out[why] = l.short(items)
	}
	return out
}

func (l *lab) cases(set refs.Ref) string {
	l.t.Helper()
	items := []string{}
	l.read(func(r *Reader) error {
		d, err := r.drawn(set.ID)
		items = d.ids()
		return err
	})
	return l.short(items)
}

// Records are kept apart by account, by words, by template and by translation,
// from both sides: a check set avoids development, and development avoids it.
func TestContamination(t *testing.T) {
	t.Parallel()
	long := func(tail string) string {
		return "这次更新之后每次打开都会闪退三次而且没有任何提示" + tail
	}
	table := "id,text,account,translation_of\n" +
		"base,今天天气不错适合出门,p,\n" + // the example
		"account,完全不同的另外一句话,p,\n" +
		"words,今天天气不错适合出门！,q,\n" +
		"english,fine weather today to go out,r,base\n" +
		"farther,fine weather today to go out!,s,\n" + // through the translation
		"shared1," + long("甲乙丙丁") + "。请尽快修复这个问题。,t,\n" +
		"shared2,我想说的是别的事情，和更新没有关系。请尽快修复这个问题。,u,\n" +
		"shared3,客服态度很好值得表扬一次。请尽快修复这个问题。,v,\n" +
		"free,这一条和谁都没有关系,w,\n" +
		"nameless,没有帐号也没有关系的,,\n"
	want := map[string]string{usedInDefinition: "base", sameGroup: "account farther words", "translation": "english"}

	l := fresh(t)
	dataset := l.data(table)
	l.define(tone(), l.shows(dataset, "base"))
	set, err := l.check(dataset, 5, anyTime)
	must(t, err)
	equal(t, l.left(set), want)
	equal(t, l.cases(set), "free nameless shared1 shared2 shared3")

	// A common template joins what is otherwise not alike.
	l = fresh(t)
	dataset = l.data(table)
	l.define(tone(), l.shows(dataset, "shared1"))
	set, err = l.check(dataset, 1, anyTime)
	must(t, err)
	equal(t, l.left(set), map[string]string{usedInDefinition: "shared1", "translation": "english"})
	_, err = l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset})
	must(t, err)
	set, err = l.check(dataset, 1, anyTime)
	must(t, err)
	got := l.left(set)
	equal(t, got[sameGroup], "shared2 shared3")

	// The other way round nothing says why, and the example costs a confirmation.
	l = fresh(t)
	dataset = l.data(table)
	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{Time: anyTime, Strata: []Stratum{{"s", "positive", Rule{Items: l.ids("base")}, 1}}}})
	must(t, err)
	l.sealed(o.Ref)
	dev, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{RandomN: 5}})
	must(t, err)
	equal(t, l.left(dev.Ref), map[string]string{reserved: "account base farther words", "translation": "english"})
	for _, item := range []string{"base", "account", "words", "farther"} {
		_, err = l.SaveDefinition(study, me, DefinitionRequest{Head: l.head("", 0), Meaning: tone(), Examples: []Case{l.shows(dataset, item)}})
		refused(t, err, "check_set_independence")
		_, err = l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{Purposive: l.ids(item)}})
		refused(t, err, "check_set_independence")
	}
	l.define(tone(), l.shows(dataset, "free"))
}

// Of the texts that are alike none is missed, whatever the order.
func TestAlike(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(3, 1))
	texts := map[string]string{}
	for range 60 {
		base := []rune{}
		for range 4 + random.IntN(90) {
			base = append(base, rune('a'+random.IntN(6)))
		}
		for range 5 { // with small changes
			x := slices.Clone(base)
			for range random.IntN(3) {
				x[random.IntN(len(x))] = rune('a' + random.IntN(6))
			}
			texts[rawdata.Norm(string(x))] = string(x)
		}
	}
	want, got := map[string]bool{}, map[string]bool{}
	for a := range texts {
		for b := range texts {
			if a < b && rawdata.Sim(a, b) >= near {
				want[a+"|"+b] = true
			}
		}
	}
	tried := 0
	alike(texts, func(a, b string) {
		tried++
		if rawdata.Sim(a, b) >= near {
			got[min(a, b)+"|"+max(a, b)] = true
		}
	})
	equal(t, got, want)
	if len(want) < 50 || tried > len(texts)*len(texts)/8 {
		t.Fatal("a weak test", len(want), tried)
	}
}

// Two sets that differ only in which cases they have look the same.
func TestSameFromOutside(t *testing.T) {
	t.Parallel()
	seen := []string{}
	for seed := range uint64(2) {
		l := fresh(t)
		n := seed * 100
		l.seed = func() uint64 { n++; return n }
		dataset := l.data(spread(12, "", nothing))
		set, err := l.check(dataset, 4, anyTime)
		must(t, err)
		set = l.sealed(set)
		b, err := json.Marshal(l.view(set.ID))
		must(t, err)
		seen = append(seen, l.cases(set), strings.NewReplacer(set.SHA256, "", dataset.SHA256, "", l.view(set.ID).ItemsSeal, "").Replace(string(b)))
	}
	if seen[0] == seen[2] {
		t.Fatal("the same cases")
	}
	equal(t, seen[1], seen[3])
}

// A check set keeps away from development in time too, whichever came first.
func TestTime(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(30, "", nothing) + "none,没有时间的一条评论在这里,\n")
	l.dev(dataset, "i10", "i12")
	apart := TimeRule{Rule: "disjoint", GapDays: 2}
	set, err := l.check(dataset, 23, apart)
	must(t, err)
	equal(t, l.left(set), map[string]string{inOtherSet: "i10 i12", tooClose: "i08 i09 i11 i13 i14", "event_time_missing": "none"})
	_, err = l.check(dataset, 24, apart)
	refused(t, err, "frame_too_small")

	l = fresh(t)
	dataset = l.data(spread(30, "", nothing) + "none,没有时间的一条评论在这里,\n")
	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{Time: apart, Strata: []Stratum{{"s", "rare", Rule{Items: l.ids("i10", "i12")}, 2}}}})
	must(t, err)
	l.sealed(o.Ref)
	dev, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{RandomN: 23}})
	must(t, err)
	equal(t, l.left(dev.Ref), map[string]string{reserved: "i08 i09 i10 i11 i12 i13 i14 none"})
	for _, item := range []string{"i08", "i14"} {
		_, err = l.SaveDefinition(study, me, DefinitionRequest{Head: l.head("", 0), Meaning: tone(), Examples: []Case{l.shows(dataset, item)}})
		refused(t, err, "check_set_independence")
	}
	_, err = l.SaveDefinition(study, me, DefinitionRequest{Head: l.head("", 0), Meaning: tone(), Examples: []Case{l.shows(dataset, "none")}})
	refused(t, err, "check_set_independence", "event_time_missing")
	l.define(tone(), l.shows(dataset, "i07"), l.shows(dataset, "i15"))

	// What development used at an unknown time is close to everything.
	l = fresh(t)
	dataset = l.data(spread(30, "", nothing) + "none,没有时间的一条评论在这里,\n")
	l.define(tone(), l.shows(dataset, "none"))
	_, err = l.check(dataset, 3, apart)
	refused(t, err, "time_unverifiable")
	_, err = l.check(dataset, 3, anyTime)
	must(t, err)
}

// What came after a set was sealed can connect it with development.
func TestLateConnection(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,account\na,这次更新很慢。请尽快修复这个问题。,p\nb,客服态度很好。请尽快修复这个问题。,q\nc,找不到入口了。请尽快修复这个问题。,r\nd,一切都还可以的样子,s\n")
	l.define(tone(), l.shows(dataset, "a"))
	set, err := l.check(dataset, 3, anyTime)
	must(t, err)
	set = l.sealed(set)
	_, err = l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset})
	must(t, err)
	set = l.opened(set)
	equal(t, l.short(l.view(set.ID).Details.Burned), "b c")
}

// The judgments and the records that rules came from count as used.
func TestRuleOrigins(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(8, "", nothing))
	definition := l.define(tone())
	e := l.judge(dataset, nil, definition, "i01", "bad")
	l.read(func(r *Reader) error {
		ref, err := r.Event(e.ID)
		must(t, err)
		l.rules.list = append(l.rules.list, ref)
		return nil
	})
	l.rules.list = append(l.rules.list, l.item(dataset, "i02").Capture, l.record(dataset, "i03"))
	set, err := l.check(dataset, 5, anyTime)
	must(t, err)
	equal(t, l.left(set), map[string]string{usedByRule: "i01 i02 i03"})
	l.sealed(set)
	burn := func(accept bool, item string) error {
		_, err := l.Journal.Write(refs.Request{Study: study, ID: l.next(), Op: "test", By: me, Locks: locks}, func(tx *refs.Tx) error {
			if err := l.At(&tx.View, "rule").Burn(tx, []refs.Ref{l.item(dataset, item).Capture}, definition, accept); err != nil {
				return err
			}
			_, err := tx.Put("window", "w"+l.next(), 0, map[string]any{})
			return err
		})
		return err
	}
	refused(t, burn(false, "i04"), "check_set_independence")
	must(t, burn(false, "i01"))
	must(t, burn(true, "i04"))

	l.rules.list = []refs.Ref{definition}
	_, err = l.check(dataset, 1, anyTime)
	is(t, err, refs.ErrKind)
	l.Rules = nil
	_, err = l.check(dataset, 1, anyTime)
	refused(t, err, "rule_origins_unknown")
}

func TestSetRequests(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(9, ",product", func(i int) string { return "," + []string{"x", "y", ""}[i%3] }) + "gone,NA,2025-05-01,x\n")
	fine := func() SetRequest {
		return SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{RandomN: 1, Time: anyTime,
			Strata: []Stratum{{"x", "version", Rule{Fields: map[string][]string{"product": {"x"}, "source": {"store"}}}, 2}, {"word", "rare", Rule{ContainsAny: []string{string(rune(0x4e00 + 40)), "没有的字"}}, 1}}}}
	}
	save := func(change func(*SetRequest)) error {
		q := fine()
		change(&q)
		_, err := l.SaveSet(study, me, q)
		return err
	}
	for field, changes := range map[string][]func(*SetRequest){
		"role":               {func(q *SetRequest) { q.Role = "final" }},
		"strata":             {func(q *SetRequest) { q.Strata[0].ID = other }, func(q *SetRequest) { q.Strata[0].N = -1 }, func(q *SetRequest) { q.Strata[0].ID = "word" }, func(q *SetRequest) { q.Strata[0].ID = "" }},
		"strata.kind":        {func(q *SetRequest) { q.Strata[0].Kind = "other" }},
		"strata.rule":        {func(q *SetRequest) { q.Strata[0].Rule = Rule{} }, func(q *SetRequest) { q.Strata[1].Rule.ContainsAny[0] = " " }},
		"strata.rule.items":  {func(q *SetRequest) { q.Strata[0].Rule.Items = []string{"nobody"} }},
		"strata.rule.fields": {func(q *SetRequest) { q.Strata[0].Rule.Fields["price"] = []string{"1"} }, func(q *SetRequest) { q.Strata[0].Rule.Fields["product"] = nil }},
		"time":               {func(q *SetRequest) { q.Time.Rule = "" }, func(q *SetRequest) { q.Time.GapDays = -1 }, func(q *SetRequest) { q.Time.GapDays = 1 << 40 }, func(q *SetRequest) { q.Role, q.Time.Rule = Dev, "disjoint" }},
		"time.reason":        {func(q *SetRequest) { q.Time.Reason = "" }},
		"random_n":           {func(q *SetRequest) { q.RandomN = -1 }, func(q *SetRequest) { q.Strata, q.RandomN = nil, 0 }, func(q *SetRequest) { q.Purposive = l.ids("i01", "i01") }},
		"purposive":          {func(q *SetRequest) { q.Purposive = []string{"nobody"} }},
	} {
		for _, change := range changes {
			names(t, save(change), field)
		}
	}
	refused(t, save(func(q *SetRequest) { q.Strata[0].N = 4 }), "stratum_too_small:x")
	refused(t, save(func(q *SetRequest) { q.RandomN = 10 }), "frame_too_small")
	refused(t, save(func(q *SetRequest) { q.Purposive = l.ids("gone") }), "purposive_not_independent")
	_, err := l.SaveSet(study, bot, fine())
	is(t, err, refs.ErrIdentity)

	q := fine()
	q.Purposive = l.ids("i08")
	o, err := l.SaveSet(study, me, q)
	must(t, err)
	equal(t, l.left(o.Ref), map[string]string{"text_missing": "gone", Purposive: "i08"})
	was := l.cases(o.Ref)
	q = fine()
	q.Head = l.head(o.Ref.ID, 1)
	q.RandomN = 5
	next, err := l.SaveSet(study, me, q)
	must(t, err)
	if l.cases(next.Ref) == was || next.Ref.Version != 2 {
		t.Fatal("not drawn anew")
	}
	q.Head = l.head(o.Ref.ID, 1)
	_, err = l.SaveSet(study, me, q)
	outdated(t, err)
	q.Head, q.Role, q.Time = l.head(o.Ref.ID, 2), Dev, TimeRule{}
	_, err = l.SaveSet(study, me, q)
	names(t, err, "role")
	q.Head, q.Role, q.Time, q.Dataset = l.head(o.Ref.ID, 2), Check, anyTime, l.again(dataset)
	_, err = l.SaveSet(study, me, q)
	names(t, err, "role")
	is(t, l.Read(study, func(r *Reader) error { _, err := r.usable(dataset); return err }), refs.ErrKind)
	is(t, save(func(q *SetRequest) { q.Dataset = o.Ref }), refs.ErrKind)
	is(t, save(func(q *SetRequest) { q.Dataset.Study.ID = "p12" }), refs.ErrStudy)

	// The cases of a set for development are not taken by another one, unless
	// somebody picks them.
	l = fresh(t)
	dataset = l.data(spread(9, "", nothing) + "gone,NA,2025-05-01\n")
	l.dev(dataset, "i00")
	l.dev(dataset, "i00", "i01")
	o, err = l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Train, Dataset: dataset, Selection: Selection{RandomN: 1}})
	must(t, err)
	if !strings.Contains(l.left(o.Ref)[inOtherSet], "i00") {
		t.Fatal(l.left(o.Ref))
	}
	o, err = l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{Purposive: l.ids("gone")}})
	refused(t, err, "purposive_not_independent")
}

// Whoever looks at many sets finds each case as often as its probability says.
func TestProbability(t *testing.T) {
	t.Parallel()
	free := []*Item{}
	for i := range 10 {
		free = append(free, &Item{ID: fmt.Sprintf("i%d", i)})
	}
	q := SetRequest{Selection: Selection{RandomN: 3, Strata: []Stratum{{"a", "rare", Rule{Items: []string{"i0", "i1", "i2", "i3"}}, 1}, {"b", "rare", Rule{Items: []string{"i3", "i4", "i5"}}, 2}}}}
	found, prob := map[string]int{}, map[string]string{}
	const times = 20000
	for seed := range uint64(times) {
		d := Draw{Seed: seed}
		must(t, d.pick(q, slices.Clone(free)))
		for _, c := range d.Items {
			found[c.Item]++
			prob[c.Item] = c.Prob
		}
	}
	// 1-(1-1/4)(1-3/10), 1-(1-2/2)(1-3/10) and 3/10
	want := map[string]string{"i0": "19/40", "i1": "19/40", "i2": "19/40", "i3": "19/40", "i4": "1", "i5": "1", "i6": "3/10", "i7": "3/10", "i8": "3/10", "i9": "3/10"}
	equal(t, prob, want)
	for item, p := range map[string]float64{"i0": 0.475, "i3": 0.475, "i4": 1, "i9": 0.3} {
		if got := float64(found[item]) / times; got < p-0.015 || got > p+0.015 {
			t.Error(item, got, p)
		}
	}
}
