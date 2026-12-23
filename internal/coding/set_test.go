package coding

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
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
	dev, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{RandomN: 4}})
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
	refused(t, err, "not_enough_items")

	l = fresh(t)
	dataset = l.data(spread(30, "", nothing) + "none,没有时间的一条评论在这里,\n")
	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{Time: apart, Strata: []Stratum{{"s", "rare", Rule{Items: l.ids("i10", "i12")}, 2}}}})
	must(t, err)
	l.sealed(o.Ref)
	dev, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{RandomN: 22}})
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
	lost := l.view(set.ID).Details.Burned
	equal(t, []any{len(lost), l.short(lost[0].Items), lost[0].Time}, []any{1, "b c", false})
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
	refused(t, save(func(q *SetRequest) { q.Strata[0].N = 4 }), "not_enough_items")
	refused(t, save(func(q *SetRequest) { q.RandomN = 10 }), "not_enough_items")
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

// rare asks for a check set of just these cases.
func (l *lab) rare(dataset refs.Ref, time TimeRule, items ...string) refs.Ref {
	l.t.Helper()
	return l.sealed(l.draft(l.head("", 0), dataset, time, items...))
}

func (l *lab) draft(h library.Head, dataset refs.Ref, time TimeRule, items ...string) refs.Ref {
	l.t.Helper()
	o, err := l.SaveSet(study, me, SetRequest{Head: h, Role: Check, Dataset: dataset, Selection: Selection{Time: time, Purposive: l.ids(items...)}})
	must(l.t, err)
	return o.Ref
}

// uses makes something of an item: an example, a set for development, or a rule
// from the raw data.
func (l *lab) uses(way string, dataset refs.Ref, item string, accept bool) (cause refs.Ref, err error) {
	l.t.Helper()
	switch way {
	case "example":
		o, err := l.SaveDefinition(study, me, DefinitionRequest{Head: l.head("", 0), Meaning: tone(), Examples: []Case{l.shows(dataset, item)}, AcceptBurn: accept})
		return o.Ref, err
	case "purposive":
		o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{Purposive: l.ids(item)}, AcceptBurn: accept})
		return o.Ref, err
	}
	if way == "record" {
		return l.burn(l.record(dataset, item), accept)
	}
	return l.burn(l.item(dataset, item).Capture, accept)
}

// burn makes a rule from something.
func (l *lab) burn(from refs.Ref, accept bool) (cause refs.Ref, err error) {
	_, err = l.Journal.Write(refs.Request{Study: study, ID: l.next(), Op: "test", By: me, Locks: locks}, func(tx *refs.Tx) error {
		o, err := tx.Put("window", "w"+l.next(), 0, map[string]any{})
		if cause = o.Ref; err != nil {
			return err
		}
		return l.At(&tx.View, "rule").Burn(tx, []refs.Ref{from}, cause, accept)
	})
	return cause, err
}

// Which closed set lost a case, and to what, shows when that set is opened and
// not before.
func TestLossNamesNoSet(t *testing.T) {
	t.Parallel()
	shape := []string{}
	for hit := range 2 {
		l := fresh(t)
		datasets := []refs.Ref{l.data("id,text\na,很慢\nb,不错\ne,找不到入口\n"), l.data("id,text\nc,卡顿\nd,好用\n")}
		sets := []refs.Ref{l.rare(datasets[0], anyTime, "a"), l.rare(datasets[1], anyTime, "c"), l.rare(datasets[0], anyTime, "b")}
		q := DefinitionRequest{Head: l.head("", 0), Meaning: tone(), Examples: []Case{l.shows(datasets[hit], []string{"a", "c"}[hit])}, AcceptBurn: true}
		o, err := l.SaveDefinition(study, me, q)
		must(t, err)
		status, err := l.Journal.Status(study, q.RequestID)
		must(t, err)
		equal(t, len(status.Outputs), 3)
		seen := ""
		for _, x := range status.Outputs[1:] {
			seen += x.Ref.Kind + " " + x.Ref.ID + "\n"
			for _, word := range []string{sets[0].ID, sets[1].ID, o.Ref.ID} {
				if strings.Contains(string(x.Content), word) {
					t.Error("names", word, string(x.Content))
				}
			}
		}
		l.read(func(r *Reader) error {
			for _, dataset := range datasets {
				g, err := r.Log(dataset)
				must(t, err)
				var x map[string]any
				must(t, json.Unmarshal(g.Events[0].Body, &x))
				seen += fmt.Sprintln(len(g.Events), g.Events[0].Type, g.Events[0].Set, len(x), x["sealed_sha256"] != nil)
			}
			for _, set := range sets {
				v, err := r.Set(set.ID)
				must(t, err)
				equal(t, v.Details, (*Details)(nil))
			}
			return nil
		})
		shape = append(shape, seen)
		for i, set := range sets {
			want := []Loss{}
			if i == hit {
				want = []Loss{{o.Ref, l.ids([]string{"a", "c"}[i]), false}} // the third one lost nothing
			}
			equal(t, l.view(l.opened(set).ID).Details.Burned, want)
		}
	}
	equal(t, shape[0], shape[1])
}

// A record from within the time of a check set ends its isolation, wherever the
// cases are. The cases next to it are lost too.
func TestWithinTheTime(t *testing.T) {
	t.Parallel()
	near := map[string]string{"i00": "", "i01": "i02", "i04": "", "i07": "", "i10": "", "i13": "i12", "i14": ""} // the cases are i02 and i12
	for _, way := range []string{"example", "purposive", "capture", "record"} {
		for item, lost := range near {
			l := fresh(t)
			dataset := l.data(spread(16, "", nothing))
			set := l.rare(dataset, TimeRule{Rule: "disjoint", GapDays: 1}, "i02", "i12")
			cause, err := l.uses(way, dataset, item, false)
			inside := item != "i00" && item != "i14"
			if !inside {
				must(t, err)
			} else {
				refused(t, err, "check_set_independence")
				cause, err = l.uses(way, dataset, item, true)
				must(t, err)
			}
			if way == "example" && inside {
				_, err = l.uses(way, dataset, item, false) // it was used before
				must(t, err)
				_, err = l.uses(way, dataset, "i08", false) // there is nothing left to lose
				must(t, err)
			}
			l.opened(set)
			d := l.view(set.ID).Details
			equal(t, d.Isolated, !inside)
			sets := 0
			l.read(func(r *Reader) error {
				ids, err := r.IDs("coding_set")
				sets = len(ids)
				must(t, err)
				e, err := r.Estimate(l.last(r, set.ID), func(string) string { return No })
				equal(t, e.Isolated, !inside)
				return err
			})
			if !inside {
				equal(t, d.Burned, []Loss{})
				continue
			}
			equal(t, []any{len(d.Burned), d.Burned[0].Cause, l.short(d.Burned[0].Items), d.Burned[0].Time}, []any{1, cause, lost, true})
			copies := 1
			if way == "purposive" {
				copies++
			}
			if lost != "" {
				copies++
			}
			equal(t, sets, copies)
		}
	}

	// Neither has an opened set a case less than before, nor does it matter that
	// another check set had the record.
	l := fresh(t)
	dataset := l.data(spread(16, "", nothing))
	disjoint := TimeRule{Rule: "disjoint", GapDays: 1}
	around, between := l.opened(l.rare(dataset, disjoint, "i02", "i12")), l.rare(dataset, disjoint, "i07")
	cause, err := l.uses("example", dataset, "i07", true)
	must(t, err)
	equal(t, l.view(around.ID).Details.Burned, []Loss{{cause, []string{}, true}})
	equal(t, l.view(l.opened(between).ID).Details.Burned, []Loss{{cause, l.ids("i07"), true}})
	l.read(func(r *Reader) error {
		ids, err := r.IDs("coding_set")
		equal(t, len(ids), 3) // with the copy of i07
		return err
	})

	// A set that was drawn around what development had used stays as it is.
	l = fresh(t)
	dataset = l.data(spread(16, "", nothing))
	definition := l.define(tone(), l.shows(dataset, "i07"))
	set := l.rare(dataset, disjoint, "i02", "i12")
	_, err = l.SaveDefinition(study, me, DefinitionRequest{Head: l.head(definition.ID, 1), Meaning: tone(), Examples: []Case{l.shows(dataset, "i07")}})
	must(t, err)
	_, err = l.SaveDefinition(study, me, DefinitionRequest{Head: l.head(definition.ID, 2), Meaning: tone(), Examples: []Case{l.shows(dataset, "i07"), l.shows(dataset, "i12")}})
	refused(t, err, "check_set_independence")
	l.opened(set)
	equal(t, l.view(set.ID).Details.Isolated, true)
}

// What was used before is one capture of one version at one time. The same record
// from another time is something new.
func TestUsedBefore(t *testing.T) {
	t.Parallel()
	apart := TimeRule{Rule: "disjoint", GapDays: 1}
	for name, later := range map[string]string{"version": "现在已经修好了谢谢,2025-05-10", "time": "昨天更新后一直闪退,2025-05-10"} {
		for _, way := range []string{"example", "purposive", "capture", "record"} {
			l := fresh(t)
			april, one := l.enter("store", "2025-04-02", "id,text,date\nx,昨天更新后一直闪退,2025-04-01\n", nil)
			old := l.pick([]refs.Ref{april}, []refs.Ref{one})
			l.define(tone(), l.shows(old, "x"))
			may, two := l.enter("store", "2025-06-01", "id,text,date\nx,"+later+"\nb,找不到入口,2025-05-10\nc,客服态度很好,2025-05-20\n", &april)
			now := l.pick([]refs.Ref{april, may}, []refs.Ref{one, two})
			set := l.rare(now, apart, "b", "c")

			l.learn(old)
			for _, same := range []string{"example", "purposive", "capture", "record"} {
				if name == "time" && same == "record" {
					continue // which names the later capture as well
				}
				_, err := l.uses(same, old, "x", false)
				must(t, err)
			}
			l.learn(now)
			_, err := l.uses(way, now, "x", false)
			refused(t, err, "check_set_independence")
			_, err = l.uses(way, now, "x", true)
			must(t, err)
			_, err = l.uses(way, now, "x", false) // there is nothing left to lose
			must(t, err)
			d := l.view(l.opened(set).ID).Details
			equal(t, []any{d.Isolated, len(d.Burned), l.short(d.Burned[0].Items)}, []any{false, 1, "b"})
		}
	}

	// The same words from the same time are something new in another capture, and
	// so is the same capture where a dataset tells another time.
	for _, name := range []string{"capture", "time"} {
		l := fresh(t)
		table := "id,text,date,when\nx,昨天更新后一直闪退,2025-04-01,2025-05-10\nb,找不到入口,2025-03-10,2025-05-10\nc,客服态度很好,2025-04-20,2025-05-20\n"
		first, one := l.enter("store", "2025-06-01", table, nil)
		old := l.pick([]refs.Ref{first}, []refs.Ref{one})
		l.define(tone(), l.shows(old, "x"))
		var now refs.Ref
		if name == "capture" {
			second, two := l.enter("store", "2025-07-01", table, &first)
			now = l.pick([]refs.Ref{second}, []refs.Ref{two})
		} else {
			read := reading(table)
			read.Columns["when"], read.Roles.EventAt = rawdata.Field{Type: "date", Format: "YYYY-MM-DD", TZ: "UTC"}, "when"
			later, err := l.Raw.Confirm(study, me, rawdata.FieldsRequest{RequestID: l.next(), Batch: first.ID, BaseVersion: 1, Reading: read})
			must(t, err)
			now = l.pick([]refs.Ref{first}, []refs.Ref{later.Fields.Ref})
		}
		l.rare(now, apart, "b", "c")
		_, err := l.uses("example", now, "x", false)
		refused(t, err, "check_set_independence")
		l.learn(old)
		_, err = l.uses("example", old, "x", false)
		must(t, err)
	}

	// A rule had used what the datasets showed when the set was drawn. A capture or
	// a reading that came later is new, for the same rule by its time alone.
	for _, name := range []string{"record", "capture"} {
		for _, way := range []string{"rule", "example", "purposive"} {
			l := fresh(t)
			table := "id,text,date,when\nx,昨天更新后一直闪退,2025-05-01,2025-05-10\na,一切都好,2025-04-20,2025-04-20\nb,找不到入口,2025-05-10,2025-05-10\nc,客服态度很好,2025-05-20,2025-05-20\n"
			first, one := l.enter("store", "2025-06-01", table, nil)
			old := l.pick([]refs.Ref{first}, []refs.Ref{one})
			rule := map[string]refs.Ref{"record": l.record(old, "x"), "capture": l.item(old, "x").Capture}[name]
			l.rules.list = []refs.Ref{rule}
			set := l.rare(old, apart, "a", "b", "c")
			again := func(accept bool) error { _, err := l.burn(rule, accept); return err }
			must(t, again(false))
			second, two := l.enter("store", "2025-07-01", table, &first) // the same words from the same time
			now := l.pick([]refs.Ref{second}, []refs.Ref{two})
			must(t, again(false))
			_, err := l.uses("example", now, "x", false)
			refused(t, err, "check_set_independence") // which is another use

			if name == "record" {
				second, two = l.enter("store", "2025-08-01", strings.Replace(table, "2025-05-01", "2025-05-10", 1), &second)
				now = l.pick([]refs.Ref{second}, []refs.Ref{two})
			} else {
				read := reading(table)
				read.Columns["when"], read.Roles.EventAt = rawdata.Field{Type: "date", Format: "YYYY-MM-DD", TZ: "UTC"}, "when"
				later, err := l.Raw.Confirm(study, me, rawdata.FieldsRequest{RequestID: l.next(), Batch: first.ID, BaseVersion: 1, Reading: read})
				must(t, err)
				now = l.pick([]refs.Ref{first}, []refs.Ref{later.Fields.Ref})
			}
			use := func(accept bool) error {
				if way == "rule" {
					return again(accept)
				}
				_, err := l.uses(way, now, "x", accept)
				return err
			}
			refused(t, use(false), "check_set_independence")
			must(t, use(true))
			must(t, use(false)) // there is nothing left to lose
			d := l.view(l.opened(set).ID).Details
			l.learn(old)
			equal(t, []any{d.Isolated, len(d.Burned), l.short(d.Burned[0].Items)}, []any{false, 1, "b"})
		}
	}

	// What only a check set has was not used before.
	l := fresh(t)
	table := l.data("id,text,date\na,一切都好,2025-05-01\nb,找不到入口,2025-06-01\nx,昨天更新后一直闪退,2025-05-10\n")
	set := l.rare(table, apart, "a", "b")
	l.opened(l.rare(table, anyTime, "x"))
	_, err := l.uses("example", table, "x", true)
	must(t, err)
	equal(t, l.view(l.opened(set).ID).Details.Isolated, false)

	// A draft for development that is drawn anew uses its cases once.
	l = fresh(t)
	dataset := l.data(spread(16, "", nothing))
	dev := func(h library.Head, items ...string) (refs.Ref, error) {
		o, err := l.SaveSet(study, me, SetRequest{Head: h, Role: Dev, Dataset: dataset, Selection: Selection{Purposive: l.ids(items...)}})
		return o.Ref, err
	}
	first, err := dev(l.head("", 0), "i07")
	must(t, err)
	l.rare(dataset, apart, "i02", "i12")
	_, err = dev(l.head(first.ID, 1), "i07")
	must(t, err)
	_, err = dev(l.head(first.ID, 2), "i07", "i08")
	refused(t, err, "check_set_independence")
}

// The capture that a rule names keeps the account that it had then, whatever
// later captures of the same words say and in whichever order they are read.
func TestNamedCapture(t *testing.T) {
	t.Parallel()
	for _, first := range []bool{true, false} {
		for _, way := range []string{"capture", "record"} {
			l := fresh(t)
			may, one := l.enter("store", "2025-05-01", "id,text,account\nx,登录不了,p\n", nil)
			june, two := l.enter("store", "2025-06-01", "id,text,account,date\nx,登录不了,q,2025-04-01\nb,界面很清楚,p,2025-05-04\nc,客服态度很好,q,2025-05-08\nd,找不到入口,r,2025-05-12\ne,一切都好,s,2025-04-02\nf,没什么可说的,t,2025-05-20\ng,还算可以吧,u,2025-05-24\n", &may)
			now := l.pick([]refs.Ref{may, june}, []refs.Ref{one, two})
			old := l.pick([]refs.Ref{may}, []refs.Ref{one})
			for (old.ID < now.ID) != first {
				old = l.pick([]refs.Ref{may}, []refs.Ref{one})
			}
			from := map[string]refs.Ref{"capture": l.item(old, "x").Capture, "record": l.record(old, "x")}[way]
			l.learn(now)
			before := l.rare(now, anyTime, "b", "d")
			l.rules.list = []refs.Ref{from}
			set, err := l.check(now, 1, TimeRule{Rule: "disjoint", GapDays: 1})
			must(t, err)
			equal(t, l.left(set), map[string]string{usedByRule: "x", sameGroup: "b c", tooClose: "e", reserved: "d"})
			equal(t, l.short(l.view(l.opened(before).ID).Details.Burned[0].Items), "b")
		}
	}
}

// When a capture was, is told by the datasets that have it. Other captures of the
// same words tell it only if none of these does, and then each of their times
// counts.
func TestTimeOfACapture(t *testing.T) {
	t.Parallel()
	for _, own := range []bool{false, true} {
		l := fresh(t)
		table := "id,text,when\nx,登录不了,2025-04-01\n"
		may, one := l.enter("store", "2025-05-01", table, nil)
		june, two := l.enter("store", "2025-06-01", "id,text,date\nx,登录不了,2025-05-10\n", &may)
		july, three := l.enter("store", "2025-07-01", "id,text,date\nx,登录不了,2025-05-20\na,界面很清楚,2025-04-01\nb,客服态度很好,2025-05-10\nc,找不到入口,2025-05-20\nd,一切都好,2025-06-20\n", &june)
		if own {
			r := reading(table)
			r.Columns["when"], r.Roles.EventAt = rawdata.Field{Type: "date", Format: "YYYY-MM-DD", TZ: "UTC"}, "when"
			later, err := l.Raw.Confirm(study, me, rawdata.FieldsRequest{RequestID: l.next(), Batch: may.ID, BaseVersion: 1, Reading: r})
			must(t, err)
			l.pick([]refs.Ref{may}, []refs.Ref{later.Fields.Ref})
		}
		l.rules.list = []refs.Ref{l.item(l.pick([]refs.Ref{may}, []refs.Ref{one}), "x").Capture}
		l.pick([]refs.Ref{may, june}, []refs.Ref{one, two})
		now := l.pick([]refs.Ref{may, june, july}, []refs.Ref{one, two, three})
		set, err := l.check(now, 1, TimeRule{Rule: "disjoint", GapDays: 1})
		must(t, err)
		equal(t, l.left(set)[tooClose], map[bool]string{false: "b c", true: "a"}[own])
	}
}

// What a draft lost stays with that draw. Another draw of the set starts anew,
// and what was lost remains development.
func TestLossOfADraft(t *testing.T) {
	t.Parallel()
	apart := TimeRule{Rule: "disjoint", GapDays: 1}
	for _, anew := range []bool{false, true} {
		l := fresh(t)
		dataset := l.data(spread(30, "", nothing))
		draft := l.draft(l.head("", 0), dataset, apart, "i10")
		cause, err := l.uses("example", dataset, "i11", true)
		must(t, err)
		if anew {
			_, err = l.SaveSet(study, me, SetRequest{Head: l.head(draft.ID, 1), Role: Check, Dataset: dataset, Selection: Selection{Time: anyTime, Purposive: l.ids("i10")}})
			refused(t, err, "purposive_not_independent")
			draft = l.draft(l.head(draft.ID, 1), dataset, apart, "i25")
		}
		set := l.sealed(draft)
		other := func() error {
			_, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{Time: anyTime, Purposive: l.ids("i10")}})
			return err
		}
		refused(t, other(), "purposive_not_independent")
		l.opened(set)
		refused(t, other(), "purposive_not_independent")
		d := l.view(set.ID).Details
		if anew {
			equal(t, []any{d.Isolated, d.Burned}, []any{true, []Loss{}})
		} else {
			equal(t, []any{d.Isolated, d.Burned}, []any{false, []Loss{{cause, l.ids("i10"), true}}})
		}
		l.read(func(r *Reader) error {
			list, err := r.Sets()
			equal(t, len(list), 2)
			for _, x := range list {
				if x.Ref.ID != set.ID {
					equal(t, []any{x.Role, x.Details.Items[0].Item, len(x.Details.Items)}, []any{Dev, l.ids("i10")[0], 1})
				}
			}
			return err
		})
	}
}

// What goes to development because of its time takes along what is related to it,
// and nothing else.
func TestLossSpreads(t *testing.T) {
	t.Parallel()
	apart := TimeRule{Rule: "disjoint", GapDays: 1}
	for _, open := range []bool{true, false} {
		l := fresh(t)
		dataset := l.data(spread(40, ",account", func(i int) string { return "," + map[int]string{10: "p", 25: "p"}[i] }))
		definition := l.define(tone())
		set := l.rare(dataset, apart, "i10", "i25", "i38")
		if open {
			l.opened(set)
		}
		_, err := l.uses("example", dataset, "i11", true)
		must(t, err)
		if !open {
			l.opened(set)
		}
		l.read(func(r *Reader) error {
			list, err := r.References(l.last(r, set.ID), definition)
			for _, x := range list {
				equal(t, x.Standing == Independent, l.short([]string{x.Item}) == "i38")
			}
			return err
		})
		equal(t, l.short(l.view(set.ID).Details.Burned[0].Items), "i10 i25")
	}

	// Two check sets have cases that a template connects later on. What the closed
	// one lost shows in the other one when it is opened, and not before.
	table := strings.Split(spread(40, ",account", func(i int) string { return fmt.Sprint(",p", i) }), "\n")
	for _, i := range []int{10, 25, 26} {
		table[i+1] = strings.Replace(table[i+1], ",2025", "。请尽快修复这个问题。,2025", 1)
	}
	handed := func(l *lab) map[string]string {
		out := map[string]string{}
		l.read(func(r *Reader) error {
			list, err := r.Sets()
			for _, x := range list {
				if x.Role == Dev {
					items := []string{}
					for _, c := range x.Details.Items {
						items = append(items, c.Item)
					}
					out[x.Origin.ID] += l.short(items)
				}
			}
			return err
		})
		return out
	}
	for _, open := range [][]int{{0, 1}, {0}, {1}, {}} {
		l := fresh(t)
		dataset := l.data(strings.Join(table, "\n"))
		sets := []refs.Ref{l.rare(dataset, apart, "i10", "i30"), l.rare(dataset, anyTime, "i25", "i35")}
		for _, k := range open {
			sets[k] = l.opened(sets[k])
		}
		_, err := l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset})
		must(t, err)
		_, err = l.uses("example", dataset, "i11", true)
		must(t, err)
		first := slices.Contains(open, 0)
		want := map[string]string{}
		check := func() {
			t.Helper()
			if first {
				want[sets[0].ID] = "i10"
				if slices.Contains(open, 1) {
					want[sets[1].ID] = "i25"
				}
			}
			equal(t, handed(l), want)
		}
		check()
		for k := range sets {
			if !slices.Contains(open, k) {
				l.opened(sets[k])
				open, first = append(open, k), true
				check()
			}
		}
	}
	for _, draft := range []bool{false, true} {
		l := fresh(t)
		dataset := l.data(strings.Join(table, "\n"))
		first := l.draft(l.head("", 0), dataset, apart, "i10", "i30")
		opened := l.opened(l.rare(dataset, anyTime, "i25", "i35"))
		_, err := l.uses("example", dataset, "i11", true)
		must(t, err)
		if draft { // what an earlier draw lost counts like what the last one lost
			first = l.draft(l.head(first.ID, 1), dataset, apart, "i30")
		}
		closed := l.sealed(first)
		_, err = l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset})
		must(t, err)
		_, err = l.uses("example", dataset, "i13", true)
		must(t, err)
		equal(t, l.view(opened.ID).Details.Burned, []Loss{})
		closed = l.opened(closed)
		for id, want := range map[string]string{closed.ID: "i10", opened.ID: "i25"} {
			lost := l.view(id).Details.Burned
			if draft && id == closed.ID {
				equal(t, len(lost), 0)
				continue
			}
			equal(t, []any{len(lost), l.short(lost[0].Items)}, []any{1, want})
		}
		equal(t, l.view(opened.ID).Details.Burned[0].Cause, closed)
		equal(t, handed(l), map[string]string{closed.ID: "i10", opened.ID: "i25"})
	}

	// A case that a set lost because of its time alone is development, and so is
	// what later turns out to be related to it, in the same draw or the next one.
	for _, again := range []bool{false, true} {
		l := fresh(t)
		dataset := l.data("id,text,date,account\na,这次更新很慢。请尽快修复这个问题。,2025-05-01,p\nb,客服态度很好。请尽快修复这个问题。,2025-06-01,q\nd,一切都还可以的样子,2025-08-01,s\ne,客服找了三次都没有回音,2025-05-02,t\n")
		set := l.draft(l.head("", 0), dataset, apart, "a", "b", "d")
		_, err := l.uses("example", dataset, "e", true)
		must(t, err)
		lost := "a"
		if again {
			set, lost = l.draft(l.head(set.ID, 1), dataset, apart, "b", "d"), ""
		}
		closed := l.sealed(set)
		_, err = l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset, Accounts: 2})
		must(t, err)
		got := ""
		for _, x := range l.view(l.opened(closed).ID).Details.Burned {
			got += l.short(x.Items) + " "
		}
		equal(t, got, strings.TrimLeft(lost+" b ", " "))
		equal(t, handed(l), map[string]string{closed.ID: "a b"})
	}

	// What an earlier draw of a closed set lost, nobody knows before that set is
	// opened. Then it is development for the other check set, whichever of the two
	// is opened first.
	for _, order := range [][]int{{0, 1}, {1, 0}} {
		l := fresh(t)
		dataset := l.data("id,text,date,account\na,这次更新很慢。请尽快修复这个问题。,2025-05-01,p\nb,客服态度很好。请尽快修复这个问题。,2025-06-01,q\nc,找不到入口了,2025-07-01,r\nd,一切都还可以的样子,2025-08-01,s\ne,客服找了三次都没有回音,2025-05-02,t\n")
		definition := l.define(tone())
		draft := l.draft(l.head("", 0), dataset, apart, "a")
		other := l.rare(dataset, anyTime, "b", "d")
		_, err := l.uses("example", dataset, "e", true)
		must(t, err)
		sets := []refs.Ref{other, l.sealed(l.draft(l.head(draft.ID, 1), dataset, apart, "c"))}
		_, err = l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset, Accounts: 2})
		must(t, err)
		l.opened(sets[order[0]])
		if order[0] == 0 {
			equal(t, l.standings(sets[0], definition), map[string]string{"b": Independent, "d": Independent})
			equal(t, handed(l), map[string]string{})
		}
		l.opened(sets[order[1]])
		equal(t, l.standings(sets[0], definition), map[string]string{"b": Development, "d": Independent})
		equal(t, l.standings(sets[1], definition), map[string]string{"c": Independent})
		equal(t, handed(l), map[string]string{sets[0].ID: "b", sets[1].ID: "a"})
	}
}

// standings says of what use the cases of an opened set are for a measurement.
func (l *lab) standings(set, definition refs.Ref) map[string]string {
	l.t.Helper()
	out := map[string]string{}
	l.read(func(r *Reader) error {
		list, err := r.References(l.last(r, set.ID), definition)
		for _, x := range list {
			out[l.short([]string{x.Item})] = x.Standing
		}
		return err
	})
	return out
}

// It makes no difference in which way a rule names where it came from.
func TestOriginsOfRules(t *testing.T) {
	t.Parallel()
	for _, way := range []string{"event", "capture", "record"} {
		l := fresh(t)
		dataset := l.data(spread(12, "", nothing))
		definition := l.define(tone())
		switch way {
		case "event":
			e := l.judge(dataset, nil, definition, "i05", "bad")
			l.read(func(r *Reader) error { ref, err := r.Event(e.ID); l.rules.list = []refs.Ref{ref}; return err })
		case "capture":
			l.rules.list = []refs.Ref{l.item(dataset, "i05").Capture}
		case "record":
			l.rules.list = []refs.Ref{l.record(dataset, "i05")}
		}
		set, err := l.check(dataset, 3, TimeRule{Rule: "disjoint", GapDays: 2})
		must(t, err)
		equal(t, l.left(set), map[string]string{usedByRule: "i05", tooClose: "i03 i04 i06 i07"})
	}

	// The words, the account and the time are those of the version that was named.
	enter := func(l *lab, first string) (old, now refs.Ref, from map[string]refs.Ref) {
		may, one := l.enter("store", "2025-05-01", "id,text,account"+first+"\na,昨天更新后一直闪退真的很烦,p"+strings.Repeat(",2025-04-01", len(first)/5)+"\n", nil)
		old = l.pick([]refs.Ref{may}, []refs.Ref{one})
		from = map[string]refs.Ref{"capture": l.item(old, "a").Capture, "record": l.record(old, "a")}
		equal(t, l.item(old, "a").EventAt == nil, first == "")
		june, two := l.enter("store", "2025-06-01", "id,text,account,date\na,现在已经修好了谢谢,q,2025-04-01\nb,昨天更新后一直闪退真的很烦啊,r,2025-05-02\nc,客服态度很好,p,2025-05-03\nd,找不到入口,q,2025-05-04\ne,一切都好,s,2025-05-05\nf,没什么可说的,t,2025-05-06\n", &may)
		return old, l.pick([]refs.Ref{may, june}, []refs.Ref{one, two}), from
	}
	for _, way := range []string{"capture", "record"} {
		l := fresh(t)
		old, now, from := enter(l, ",date")
		l.rules.list = []refs.Ref{from[way]}
		set, err := l.check(now, 1, TimeRule{Rule: "disjoint", GapDays: 1})
		must(t, err)
		equal(t, l.left(set), map[string]string{usedByRule: "a", sameGroup: "b c d"})

		// No dataset has it. What it says is known, and its time is not.
		must(t, os.Remove(l.dir+"/datasets/"+study.Dir()+"/"+old.ID+".json"))
		l = open(t, l.dir)
		l.calls = 100
		l.learn(now)
		l.rules.list = []refs.Ref{from[way]}
		set, err = l.check(now, 1, anyTime)
		must(t, err)
		left := l.left(set)
		equal(t, []string{left[usedByRule], left[sameGroup]}, []string{"a", "b d"})
		_, err = l.check(now, 1, TimeRule{Rule: "disjoint", GapDays: 1})
		refused(t, err, "time_unverifiable")
	}

	// A dataset that shows it can lack the time. Another one can know it from a
	// later capture of the same words.
	l := fresh(t)
	_, now, from := enter(l, "")
	l.rules.list = []refs.Ref{from["capture"]}
	_, err := l.check(now, 1, TimeRule{Rule: "disjoint", GapDays: 1})
	refused(t, err, "time_unverifiable")
	may, one := l.enter("forum", "2025-05-01", "id,text\nx,登录不了\n", nil)
	first := l.item(l.pick([]refs.Ref{may}, []refs.Ref{one}), "x").Capture
	june, two := l.enter("forum", "2025-06-01", "id,text,date\nx,登录不了,2025-04-01\ny,界面很清楚,2025-05-04\n", &may)
	now = l.pick([]refs.Ref{may, june}, []refs.Ref{one, two})
	for o := now; o.ID <= now.ID; {
		o = l.pick([]refs.Ref{may}, []refs.Ref{one}) // which is read after the other one
	}
	l.learn(now)
	l.rules.list = []refs.Ref{first}
	set, err := l.check(now, 1, TimeRule{Rule: "disjoint", GapDays: 1})
	must(t, err)
	equal(t, l.left(set), map[string]string{usedByRule: "x"})
}

// Whoever drafts a set for development sees each draw of it. What a check set
// has, nobody sees.
func TestEarlierDrafts(t *testing.T) {
	t.Parallel()
	for _, role := range []string{Dev, Train, Check} {
		l := fresh(t)
		dataset := l.data(spread(20, "", nothing))
		draft := func(id string, base int, item string) refs.Ref {
			q := SetRequest{Head: l.head(id, base), Role: role, Dataset: dataset, Selection: Selection{Purposive: l.ids(item)}}
			if role == Check {
				q.Time = anyTime
			}
			o, err := l.SaveSet(study, me, q)
			must(t, err)
			return o.Ref
		}
		first := draft("", 0, "i00")
		draft(first.ID, 1, "i10")
		set, err := l.check(dataset, 1, anyTime)
		must(t, err)
		if role == Check {
			equal(t, l.left(set), map[string]string{reserved: "i10"})
			continue
		}
		equal(t, l.left(set), map[string]string{inOtherSet: "i00 i10"})
		set, err = l.check(dataset, 1, TimeRule{Rule: "disjoint", GapDays: 1})
		must(t, err)
		equal(t, l.left(set)[tooClose], "i01 i02 i03 i04 i05 i06 i07 i08 i09 i11")
	}

	// Its own draws do not stand in the way of a set.
	for _, role := range []string{Dev, Check} {
		l := fresh(t)
		q := SetRequest{Head: l.head("", 0), Role: role, Dataset: l.data(spread(3, "", nothing)), Selection: Selection{RandomN: 2, Time: anyTime}}
		if role == Dev {
			q.Time = TimeRule{}
		}
		for n := 1; n < 4; n++ {
			o, err := l.SaveSet(study, me, q)
			must(t, err)
			q.Head = l.head(o.Ref.ID, n)
		}
	}
}

// Of two check sets that turn out to be related, the one that is opened later is
// not independent of the other one, which stays as it is. What was lost in this
// way is no reason for any other loss. What development really has is one.
func TestRelatedCheckSets(t *testing.T) {
	t.Parallel()
	for _, order := range [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		l := fresh(t)
		dataset := l.data("id,text,account\na,这次更新很慢。请尽快修复这个问题。,p\nb,客服态度很好。请尽快修复这个问题。,q\nc,找不到入口了。请尽快修复这个问题。,r\nx,完全不知道怎么办。请尽快修复这个问题。,s\nd,一切都还可以的样子,t\ne,客服找了三次都没有回音,u\nf,界面比以前清楚多了,v\n")
		definition := l.define(tone())
		cases := [][]string{{"a", "d"}, {"b", "e"}, {"c", "f"}}
		sets := []refs.Ref{}
		for _, items := range cases {
			sets = append(sets, l.rare(dataset, anyTime, items...))
		}
		_, err := l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset})
		must(t, err)
		want := map[int]map[string]string{}
		for i, k := range order {
			l.opened(sets[k])
			want[k] = map[string]string{cases[k][0]: Independent, cases[k][1]: Independent}
			if i > 0 {
				want[k][cases[k][0]] = Development // which has the template in common with the first one
			}
			for k, want := range want {
				equal(t, l.standings(sets[k], definition), want)
			}
		}
		l.read(func(r *Reader) error {
			for i, k := range order { // which an estimate and a share go by as well
				d, err := r.drawn(sets[k].ID)
				must(t, err)
				known, err := r.developed(d)
				must(t, err)
				equal(t, len(known), min(i, 1))
			}
			list, err := r.Sets()
			for _, x := range list {
				if x.Role == Dev {
					equal(t, []any{len(x.Details.Items), x.Details.Items[0].Via}, []any{1, Overlap})
				}
			}
			equal(t, len(list), 5)
			return err
		})

		_, err = l.uses("example", dataset, "x", false)
		refused(t, err, "check_set_independence")
		_, err = l.uses("example", dataset, "x", true)
		must(t, err)
		first := order[0]
		equal(t, l.standings(sets[first], definition), map[string]string{cases[first][0]: Development, cases[first][1]: Independent})
	}

	// It is the same if development has the template too, before the sets are opened.
	for _, order := range [][]int{{0, 1}, {1, 0}} {
		l := fresh(t)
		dataset := l.data("id,text,account\na,这次更新很慢。请尽快修复这个问题。,p\nb,客服态度很好。请尽快修复这个问题。,q\nx,完全不知道怎么办。请尽快修复这个问题。,s\nd,一切都还可以的样子,t\ne,客服找了三次都没有回音,u\n")
		definition := l.define(tone())
		sets := []refs.Ref{l.rare(dataset, anyTime, "a", "d"), l.rare(dataset, anyTime, "b", "e")}
		_, err := l.uses("example", dataset, "x", false)
		must(t, err)
		l.opened(sets[order[0]])
		_, err = l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset})
		must(t, err)
		l.opened(sets[order[1]])
		equal(t, l.standings(sets[0], definition), map[string]string{"a": Development, "d": Independent})
		equal(t, l.standings(sets[1], definition), map[string]string{"b": Development, "e": Independent})
	}
}
