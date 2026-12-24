package coding

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const twelve = "id,text\na,很慢\nb,不错\nc,卡顿\nd,好用\ne,闪退\nf,稳定\ng,耗电\nh,清爽\ni,广告多\nj,省心\nk,发热\nl,顺手\n"

// The order and what is left are the same after any change and a restart.
func TestP11_R07_07_Progress(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	set := l.dev(dataset, "a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l")
	first := l.progress(set, definition)
	equal(t, []any{first.Judged, first.Remaining, len(first.Groups), len(first.Groups[0].Items), first.Current, first.Next}, []any{0, 12, 2, 10, 0, first.Order[0]})
	name := func(i int) string { return l.short(first.Order[i : i+1]) }
	size := func(n int) error {
		return l.SetMode(study, me, ModeRequest{l.next(), set, l.progress(set, definition).LastSeq, Mode{ResearcherFirst, n, PerGroup}})
	}
	shape := func(p Progress) (out []int) {
		for _, g := range p.Groups {
			out = append(out, len(g.Items))
		}
		return out
	}
	must(t, size(3))
	for i := range 4 {
		l.judge(dataset, &set, definition, name(i), "good")
	}
	p := l.progress(set, definition)
	equal(t, []any{p.Judged, p.Remaining, p.Current, p.Next, shape(p)}, []any{4, 8, 1, p.Order[4], []int{3, 3, 3, 3}})

	// A group that is done stays as it was discussed, and the others are cut anew.
	must(t, size(5))
	p = l.progress(set, definition)
	equal(t, []any{p.Judged, p.Remaining, p.Current, p.Next, shape(p)}, []any{4, 8, 1, p.Order[4], []int{3, 5, 4}})
	equal(t, p.Order, first.Order)

	// An item that goes back is the next one, although its group was done.
	_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, &set, definition, []Action{{Type: ReturnedEvent, Item: p.Order[1], Prev: l.state(dataset, definition, name(1)).Seq, Reason: "再看原文"}}})
	must(t, err)
	p = l.progress(set, definition)
	equal(t, []any{p.Judged, p.Remaining, p.Current, p.Next, shape(p)}, []any{3, 9, 0, p.Order[1], []int{3, 5, 4}})
	l2, original := open(t, l.dir), l.record(dataset, name(1))
	equal(t, l2.progress(set, definition), p)
	was := tree(t, l.dir)
	must(t, l2.Raw.Read(study, func(r *rawdata.Reader) error { // to look at the original and come back
		_, err := r.Excerpt(original, library.Span{0, 1}, rawdata.Shown{})
		return err
	}))
	equal(t, tree(t, l.dir), was)
	equal(t, l2.progress(set, definition), p)

	// Another version of the definition starts from nothing.
	next, err := l.SaveDefinition(study, me, DefinitionRequest{Head: l.head(definition.ID, 1), Meaning: tone()})
	must(t, err)
	equal(t, l.progress(set, next.Ref).Remaining, 12)

	names(t, size(0), "mode")
	names(t, l.SetMode(study, me, ModeRequest{l.next(), set, p.LastSeq, Mode{"both", 3, PerGroup}}), "mode")
	names(t, l.SetMode(study, me, ModeRequest{l.next(), set, p.LastSeq, Mode{ResearcherFirst, 3, "never"}}), "mode")
	err = l.SetMode(study, me, ModeRequest{l.next(), set, p.LastSeq - 1, Mode{ResearcherFirst, 3, PerGroup}})
	var old *Outdated
	if !errors.As(err, &old) || old.LastSeq != p.LastSeq {
		t.Fatal(err)
	}
	is(t, err, refs.ErrConflict)
	is(t, l.SetMode(study, bot, ModeRequest{l.next(), set, p.LastSeq, usual}), refs.ErrIdentity)
}

func TestRecut(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		n, size int
		ends    []int
		done    string // the numbers of the finished groups
		want    []int
	}{
		{10, 4, []int{3, 6, 9, 10}, "", []int{4, 8, 10}},
		{10, 4, []int{3, 6, 9, 10}, "0", []int{3, 7, 10}},
		{10, 4, []int{3, 6, 9, 10}, "1", []int{3, 6, 10}},
		{10, 1, []int{3, 6, 9, 10}, "13", []int{1, 2, 3, 6, 7, 8, 9, 10}},
		{10, 20, []int{3, 6, 9, 10}, "0123", []int{3, 6, 9, 10}},
	} {
		i := -1
		got := recut(c.ends, c.size, func(int, int) bool { i++; return strings.Contains(c.done, string(rune('0'+i))) })
		equal(t, got, c.want)
	}
	equal(t, cut(0, 0, 3), []int{})
}

// Two windows show the same item, and the second one must not win unnoticed.
func TestStale(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	set := l.dev(dataset, "a", "b", "c")
	judge := func(id string, list ...Action) ([]Event, error) {
		return l.Judge(study, me, JudgeRequest{id, dataset, &set, definition, list})
	}
	one, two := l.action(dataset, definition, "a", "good"), l.action(dataset, definition, "a", "bad")
	e, err := judge("one", one)
	must(t, err)
	was := tree(t, l.dir)
	fine := l.action(dataset, definition, "b", "bad")
	_, err = judge("two", fine, two)
	var stale *Stale
	if !errors.As(err, &stale) {
		t.Fatal(err)
	}
	is(t, err, refs.ErrConflict)
	equal(t, stale.Latest, []State{l.state(dataset, definition, "a")})
	equal(t, tree(t, l.dir), was) // none of the batch was written

	// Once more the same request gives the first events, another one a conflict.
	again, err := judge("one", one)
	must(t, err)
	equal(t, again, e)
	_, err = judge("one", two)
	is(t, err, refs.ErrConflict)
	equal(t, tree(t, l.dir), was)

	two.Prev = e[0].Seq
	list, err := judge("three", two, fine)
	must(t, err)
	equal(t, []string{list[0].ID, list[1].ID}, []string{dataset.ID + "#" + "3.0", dataset.ID + "#" + "3.1"})

	_, err = judge(l.next(), fine, fine)
	names(t, err, "actions")
	_, err = judge(l.next())
	names(t, err, "actions")
	outside := l.action(dataset, definition, "d", "bad")
	_, err = judge(l.next(), outside)
	is(t, err, refs.ErrNotFound)
	_, err = l.Judge(study, bot, JudgeRequest{l.next(), dataset, &set, definition, []Action{outside}})
	is(t, err, refs.ErrIdentity)
	elsewhere := l.again(dataset)
	_, err = l.Judge(study, me, JudgeRequest{l.next(), elsewhere, &set, definition, []Action{outside}})
	names(t, err, "dataset")
}

func TestActions(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve + "m,NA\n")
	definition := l.define(tone())
	act := func(a Action) error {
		a.Item = l.ids("a")[0]
		a.Prev = l.state(dataset, definition, "a").Seq
		_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{a}})
		return err
	}
	good := l.says(dataset, "a", "good")
	for _, kind := range []string{ReturnedEvent, LockedEvent} {
		refused(t, act(Action{Type: kind, Reason: "因为"}), "not_judged")
	}
	refused(t, act(Action{Type: UnlockedEvent, Reason: "因为"}), "not_locked")
	refused(t, act(Action{Type: JudgedEvent}), "undetermined_reason")
	refused(t, act(Action{Type: JudgedEvent, Labels: good, UndeterminedReason: "看不出"}), "undetermined_reason")
	refused(t, act(Action{Type: JudgedEvent, Labels: good, Evidence: []Evidence{{library.Span{0, 1}, "慢"}}}), "quote_mismatch")
	names(t, act(Action{Type: "applied", Reason: "因为"}), "actions.type")
	must(t, act(Action{Type: JudgedEvent, Labels: good}))
	refused(t, act(Action{Type: JudgedEvent, Labels: l.says(dataset, "a", "bad")}), "reason_missing")
	refused(t, act(Action{Type: ReturnedEvent}), "reason_missing")
	for _, a := range []Action{{Labels: good}, {UndeterminedReason: "看不出"}, {ReasonCode: "speed"}, {Evidence: good[0].Spans}} {
		a.Type, a.Reason = ReturnedEvent, "因为"
		names(t, act(a), "actions.type")
	}

	must(t, act(Action{Type: LockedEvent, Reason: "已和作者核对"}))
	s := l.state(dataset, definition, "a")
	equal(t, []any{s.Labels.IDs(), s.Locked.Reason, s.Status}, []any{[]string{"good"}, "已和作者核对", Labelled})
	for _, a := range []Action{{Type: JudgedEvent, Labels: good, Reason: "因为"}, {Type: ReturnedEvent, Reason: "因为"}, {Type: LockedEvent, Reason: "因为"}} {
		refused(t, act(a), "locked")
	}
	must(t, act(Action{Type: UnlockedEvent, Reason: "作者改口"}))
	if l.state(dataset, definition, "a").Locked != nil {
		t.Fatal("still locked")
	}
	must(t, act(Action{Type: ReturnedEvent, Reason: "因为"}))
	s = l.state(dataset, definition, "a")
	equal(t, []any{s.Status, s.Labels.IDs(), s.Reason}, []any{Returned, []string{}, "因为"})
	refused(t, act(Action{Type: ReturnedEvent, Reason: "因为"}), "not_judged")
	must(t, act(Action{Type: JudgedEvent, UndeterminedReason: "看不出", Reason: "重看"}))
	equal(t, l.state(dataset, definition, "a").Status, Undetermined)

	_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{l.action(dataset, definition, "m", "bad")}})
	refused(t, err, "text_missing")
}

// The clock of the machine can be set back. The order of the log stays, and no
// time in it goes backwards.
func TestClock(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	e := l.judge(dataset, nil, definition, "a", "good")
	file := l.dir + "/" + folder(study, dataset.ID) + "/events.jsonl"
	b, err := os.ReadFile(file)
	must(t, err)
	was, err := e.At.MarshalJSON()
	must(t, err)
	must(t, os.WriteFile(file, []byte(strings.Replace(string(b), string(was), `"2099-01-01T00:00:00Z"`, 1)), 0600))
	if e = l.judge(dataset, nil, definition, "b", "good"); e.At.Year() != 2099 {
		t.Fatal(e.At)
	}
}

// Half of a line at the end is what a power cut left, with or without its end.
// It is no judgment, and it is kept. Whoever reads next clears it away, so that
// neither this dataset nor another one has to wait.
func TestTorn(t *testing.T) {
	t.Parallel()
	half := `{"seq":3,"set":null,"type":"batch","events":[{"item":"x`
	for _, c := range []struct {
		tail string
		want error
		kept string
	}{
		{"", nil, ""}, {half, nil, half}, {half + "\n", nil, half + "\n"}, {strings.Repeat("\x00", 9), nil, strings.Repeat("\x00", 9)},
		// Nobody can tell what this was.
		{half + "\n" + `{"seq":4}` + "\n", refs.ErrDamaged, ""}, {half + "\n" + half, refs.ErrDamaged, ""}, {half + "\n" + half + "\n", refs.ErrDamaged, ""}, {"{}\n" + half, refs.ErrDamaged, ""}, {"12\n", refs.ErrDamaged, ""},
	} {
		l := fresh(t)
		dataset := l.data(twelve)
		elsewhere := l.again(dataset)
		definition := l.define(tone())
		set := l.dev(dataset, "a", "b", "c")
		l.judge(dataset, &set, definition, "a", "good")
		before := l.progress(set, definition)
		whole, err := os.ReadFile(l.file(dataset))
		must(t, err)
		must(t, os.WriteFile(l.file(dataset), append(slices.Clone(whole), c.tail...), 0600))

		l2 := open(t, l.dir)
		l2.calls = 1000
		l2.learn(elsewhere)
		l2.learn(dataset)
		for range 2 {
			is(t, l2.Read(study, func(r *Reader) error {
				g, err := r.Log(dataset)
				if err != nil {
					return err
				}
				equal(t, []int{g.Last, len(g.Torn)}, []int{2, min(1, len(c.kept))})
				for _, name := range g.Torn {
					kept, err := os.ReadFile(l.dir + "/" + folder(study, dataset.ID) + "/torn/" + name)
					must(t, err)
					equal(t, string(kept), c.kept)
				}
				return nil
			}), c.want)
		}
		now, err := os.ReadFile(l.file(dataset))
		must(t, err)
		if c.want != nil {
			equal(t, string(now), string(whole)+c.tail) // nothing is touched
			continue
		}
		equal(t, string(now), string(whole))
		equal(t, l2.progress(set, definition), before)
		l2.judge(elsewhere, nil, definition, "b", "bad")
		l2.judge(dataset, &set, definition, "b", "bad")
		after := l2.progress(set, definition)
		equal(t, []int{after.Judged, after.Remaining, after.LastSeq}, []int{2, 1, 3})
	}
}

func TestDamagedLines(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	set := l.dev(dataset, "a", "b", "c")
	l.judge(dataset, &set, definition, "a", "good")
	whole, err := os.ReadFile(l.file(dataset))
	must(t, err)

	// A line that is there as a whole and does not follow from those before is
	// damage.
	about, err := json.Marshal(Change{definition, "因为", nil})
	must(t, err)
	judged, err := json.Marshal(Judgment{Definition: definition, Labels: Labels{}, Evidence: []Evidence{}, Seen: []refs.Ref{}})
	must(t, err)
	line := func(item, kind string, prev int, body []byte) string {
		return fmt.Sprintf(`{"seq":3,"set":null,"request_id":"x","at":"2025-06-07T00:00:00Z","by":"researcher","item":%q,"type":%q,"prev":%d,"body":%s}`, l.ids(item)[0], kind, prev, body)
	}
	for _, c := range []struct {
		line string
		want error
	}{
		{"{}", refs.ErrDamaged}, {line("b", JudgedEvent, 0, judged), nil}, {line("a", JudgedEvent, 2, judged), nil}, {line("a", LockedEvent, 2, about), nil},
		{line("b", JudgedEvent, 1, judged), refs.ErrDamaged}, {line("a", JudgedEvent, 1, judged), refs.ErrDamaged}, {line("b", LockedEvent, 0, about), refs.ErrDamaged},
		{line("b", ReturnedEvent, 0, about), refs.ErrDamaged}, {strings.Replace(line("b", JudgedEvent, 0, judged), `"seq":3`, `"seq":4`, 1), refs.ErrDamaged},
	} {
		must(t, os.WriteFile(l.file(dataset), append(slices.Clone(whole), c.line+"\n"...), 0600))
		is(t, l.Read(study, func(r *Reader) error { _, err := r.Log(dataset); return err }), c.want)
	}
}

func TestLabelsText(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]Labels{`"undetermined"`: nil, `[]`: {}} {
		var a Action
		must(t, json.Unmarshal([]byte(`{"labels":`+text+`}`), &a))
		equal(t, a.Labels, want)
		b, err := json.Marshal(a.Labels)
		must(t, err)
		equal(t, string(b), text)
	}
	for _, text := range []string{`null`, `"none"`, `[{"label":"a","sure":true}]`} {
		var a Action
		if json.Unmarshal([]byte(`{"labels":`+text+`}`), &a) == nil {
			t.Error("accepted", text)
		}
	}
}

// An event is an object that others can refer to.
func TestEvents(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	list, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{l.action(dataset, definition, "a", "good"), l.action(dataset, definition, "b", "bad")}})
	must(t, err)
	single := l.judge(dataset, nil, definition, "c", "good")
	event := func(id string) (ref refs.Ref) {
		l.read(func(r *Reader) (err error) { ref, err = r.Event(id); return err })
		return ref
	}
	for _, e := range append(list, single) {
		ref := event(e.ID)
		o, err := l.Resolve(ref)
		must(t, err)
		if !strings.Contains(string(o.Content), e.Item) {
			t.Fatal(string(o.Content))
		}
		ref.SHA256 = strings.Repeat("0", 64)
		_, err = l.Resolve(ref)
		is(t, err, refs.ErrDigest)
	}
	ref := event(list[0].ID)
	for _, id := range []string{"", "../datasets/" + dataset.ID + "#2", dataset.ID, dataset.ID + "#0", dataset.ID + "#3", dataset.ID + "#1", dataset.ID + "#1.2", dataset.ID + "#2.0", dataset.ID + "#-1", "../" + dataset.ID + "#1.0", "none#1"} {
		ref.ID = id
		_, err := l.Resolve(ref)
		is(t, err, refs.ErrNotFound)
	}
	for _, change := range []func(*refs.Ref){func(r *refs.Ref) { r.Study.ID = "x/../p11" }, func(r *refs.Ref) { r.Version = 1 }} {
		ref = event(single.ID)
		change(&ref)
		_, err = l.Resolve(ref)
		is(t, err, refs.ErrNotFound)
	}
	_, err = l.Resolve(dataset)
	is(t, err, refs.ErrKind)
	l.read(func(r *Reader) error {
		for _, id := range []string{"x", dataset.ID + "#9", dataset.ID + "#0"} {
			_, err := r.Event(id)
			is(t, err, refs.ErrNotFound)
		}
		ref, err := r.Event(single.ID)
		must(t, err)
		_, x, err := r.about(ref)
		must(t, err)
		equal(t, x.ID, single.Item)
		other := ref
		other.Study.ID = "p12"
		_, _, err = r.about(other)
		is(t, err, refs.ErrStudy)
		ref.SHA256 = strings.Repeat("0", 64)
		_, _, err = r.about(ref)
		is(t, err, refs.ErrDigest)
		return nil
	})
}

// A reference that is not just what it says it is leads nowhere.
func TestForeignReferences(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,account\na,很慢,p\nb,不错,q\nc,卡顿,r\nd,好用,s\n")
	definition := l.define(tone())
	template, err := l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset})
	must(t, err)
	_, err = l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: template.Ref, Selection: Selection{RandomN: 1}})
	is(t, err, refs.ErrKind)
	tries := 0
	var lacking *absent
	if err = l.Retry(func() error { tries++; return &absent{dataset} }); !errors.As(err, &lacking) || tries != 2 {
		t.Fatal(tries, err)
	}

	l.judge(dataset, nil, definition, "a", "good")
	set := l.dev(dataset, "a", "b")
	list, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{l.action(dataset, definition, "c", "good"), l.action(dataset, definition, "d", "good")}})
	must(t, err)
	for _, change := range []struct {
		by   func(*refs.Ref)
		want error
	}{
		{func(*refs.Ref) {}, nil}, {func(r *refs.Ref) { r.Kind = "template" }, refs.ErrKind}, {func(r *refs.Ref) { r.Study.ID = "p12" }, refs.ErrStudy},
		{func(r *refs.Ref) { r.SHA256 = strings.Repeat("0", 64) }, refs.ErrDigest}, {func(r *refs.Ref) { r.Version = 7 }, refs.ErrNotFound}, {func(r *refs.Ref) { r.ID = "none" }, refs.ErrNotFound},
		{func(r *refs.Ref) { r.Version = -1 }, refs.ErrNotFound}, {func(r *refs.Ref) { r.Version = math.MinInt }, refs.ErrNotFound},
	} {
		data, meaning := dataset, definition
		change.by(&data)
		change.by(&meaning)
		for _, try := range []func(*Reader) error{
			func(r *Reader) error { _, err := r.Log(data); return err },
			func(r *Reader) error { _, err := r.Cards(data); return err },
			func(r *Reader) error { _, err := r.References(set, meaning); return err },
			func(r *Reader) error { _, err := r.Progress(set, meaning); return err },
		} {
			err := l.Read(study, try)
			if change.want == refs.ErrDigest && errors.Is(err, refs.ErrNotFound) {
				err = refs.ErrDigest // which is how the raw data puts it
			}
			is(t, err, change.want)
		}
	}
	for _, change := range []struct {
		by   func(*refs.Ref)
		want error
	}{
		{func(r *refs.Ref) { r.Study.ID = "p12" }, refs.ErrStudy}, {func(r *refs.Ref) { r.SHA256 = strings.Repeat("0", 64) }, refs.ErrDigest}, {func(*refs.Ref) {}, nil},
		{func(r *refs.Ref) { r.Version = -1 }, refs.ErrDigest},
	} {
		l.read(func(r *Reader) error {
			ref, err := r.Event(list[0].ID)
			change.by(&ref)
			l.rules.list = []refs.Ref{ref}
			return err
		})
		_, err := l.check(dataset, 1, anyTime)
		is(t, err, change.want)
	}
	// Nothing is written by a reference with a number that the object cannot have.
	was := tree(t, l.dir)
	second, unborn := dataset, l.item(dataset, "a").Capture
	second.Version, unborn.Version = -1, -1
	action := l.action(dataset, definition, "b", "good")
	l.rules.list = nil
	for _, write := range []func() error{
		func() error {
			_, err := l.Judge(study, me, JudgeRequest{l.next(), second, nil, definition, []Action{action}})
			return err
		},
		func() error {
			_, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: second, Selection: Selection{RandomN: 1}})
			return err
		},
		func() error {
			x := l.shows(dataset, "a")
			x.Dataset = second
			_, err := l.SaveDefinition(study, me, DefinitionRequest{Head: l.head("", 0), Meaning: tone(), Examples: []Case{x}})
			return err
		},
		func() error {
			_, err := l.Submit(study, bot, l.grant(second, nil, "a"), SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: second, Definition: definition, Proposals: []Proposal{{Item: l.ids("a")[0]}}})
			return err
		},
		func() error { l.rules.list = []refs.Ref{unborn}; _, err := l.check(dataset, 1, anyTime); return err },
	} {
		is(t, write(), refs.ErrNotFound)
	}
	equal(t, tree(t, l.dir), was)
	l.rules.list = nil

	l.read(func(r *Reader) error {
		parent, _, _ := strings.Cut(list[0].ID, ".")
		for _, id := range []string{parent, parent + ".2", parent + ".-1", parent + ".x", parent + ".0.0", parent + ".9223372036854775807", parent + ".00", "none#1", dataset.ID, dataset.ID + "#1.-1", dataset.ID + "#0"} {
			_, err := r.Event(id)
			is(t, err, refs.ErrNotFound)
		}
		for _, e := range list {
			ref, err := r.Event(e.ID)
			must(t, err)
			_, err = l.Resolve(ref)
			must(t, err)
		}
		return nil
	})
}

// No size makes the groups fail, not even one that is already in the log.
func TestGroupSizes(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(4, ",language", func(i int) string { return "," + []string{"zh", "en"}[i/2] }))
	m := tone()
	m.Valid.Languages = []string{"zh"}
	definition := l.define(m)
	set := l.dev(dataset, "i00", "i01")
	size := func(n int) error {
		return l.SetMode(study, me, ModeRequest{l.next(), set, l.progress(set, definition).LastSeq, Mode{ResearcherFirst, n, PerGroup}})
	}
	must(t, size(1))
	l.judge(dataset, &set, definition, l.short(l.progress(set, definition).Order[:1]), "good")
	names(t, size(1001), "mode")
	must(t, size(1000))
	for _, n := range []int{math.MaxInt, 0, math.MinInt} {
		l.line(dataset, &set, Act{Type: ModeEvent, Body: body(Mode{ResearcherFirst, n, PerGroup})})
		p := l.progress(set, definition)
		equal(t, []int{len(p.Groups), p.Judged, p.Remaining, p.Current}, []int{2, 1, 1, 1})
	}
	equal(t, [][]int{cut(1, 2, math.MaxInt), cut(0, 2, math.MinInt)}, [][]int{{2}, {1, 2}})

	// What nobody has to judge is done, and yet nobody has judged it.
	for items, want := range map[string][]any{"i02 i03": {0, 0, true, 0, -1}, "i00 i02": {0, 0, false, 1, 0}} {
		p := l.progress(l.dev(dataset, strings.Fields(items)...), l.define(m))
		equal(t, []any{p.Judged, p.Groups[0].Judged, p.Groups[0].Done, p.Remaining, p.Current}, want)
	}
}

// Rules and lost cases are the word of the researcher, also when another package
// writes them.
func TestWriteForOthers(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(4, "", nothing))
	definition := l.define(tone())
	l.rare(dataset, anyTime, "i01")
	ruleset := refs.Ref{Study: study, Kind: "ruleset", ID: "rs", Version: 1, SHA256: strings.Repeat("1", 64)}
	for _, plan := range []func(*Reader, *refs.Tx) error{
		func(r *Reader, tx *refs.Tx) error {
			return r.Apply(tx, dataset, definition, ruleset, []Outcome{{l.ids("i00")[0], 0, l.says(dataset, "i00", "bad")}})
		},
		func(r *Reader, tx *refs.Tx) error {
			return r.Burn(tx, []refs.Ref{l.item(dataset, "i01").Capture}, definition, true)
		},
	} {
		write := func(by refs.Actor) error {
			_, err := l.Journal.Write(refs.Request{Study: study, ID: l.next(), Op: "test", By: by, Locks: locks}, func(tx *refs.Tx) error { return plan(l.At(&tx.View, "x"), tx) })
			return err
		}
		was := tree(t, l.dir)
		is(t, write(bot), refs.ErrIdentity)
		equal(t, tree(t, l.dir), was)
		must(t, write(me))
	}

	// What was lost a moment ago, in the same change, is not lost again.
	l.rare(dataset, anyTime, "i02", "i03")
	_, err := l.Journal.Write(refs.Request{Study: study, ID: l.next(), Op: "test", By: me, Locks: locks}, func(tx *refs.Tx) error {
		r := l.At(&tx.View, "x")
		for range 2 {
			if err := r.Burn(tx, []refs.Ref{l.item(dataset, "i02").Capture}, definition, true); err != nil {
				return err
			}
		}
		return nil
	})
	must(t, err)
	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		equal(t, []string{g.Events[g.Last-1].Type, g.Events[g.Last-2].Type}, []string{BurnedEvent, BurnedEvent})
		equal(t, g.Last, 3) // the rule, i01 and i02
		return err
	})
}

// Judgments under several definitions are one line of the log. If one of them
// cannot be written, none is.
func TestJudgeUnder(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, one, two := l.data(twelve), l.define(tone()), l.define(tone())
	l.judge(dataset, nil, one, "a", "good")
	write := func(by refs.Actor, list ...Under) error {
		_, err := l.Journal.Write(refs.Request{Study: study, ID: l.next(), Op: "test", By: by, Locks: locks}, func(tx *refs.Tx) error {
			return l.At(&tx.View, "x").JudgeUnder(tx, dataset, nil, list...)
		})
		return err
	}
	under := func(definition refs.Ref, names ...string) Under {
		x := Under{Definition: definition}
		for _, n := range names {
			x.Actions = append(x.Actions, l.action(dataset, definition, n, "bad"))
		}
		return x
	}
	was, err := os.ReadFile(l.file(dataset))
	must(t, err)
	late := under(two, "a")
	late.Actions[0].Prev = 1
	is(t, write(bot, under(one, "a")), refs.ErrIdentity)
	names(t, write(me), "actions")
	names(t, write(me, under(one, "a"), under(two)), "actions")
	names(t, write(me, under(one, "a"), under(one, "b")), "actions")
	names(t, write(me, under(one, "a"), under(two, "b", "b")), "actions")
	var stale *Stale
	if err = write(me, under(one, "a"), late); !errors.As(err, &stale) || len(stale.Latest) != 1 || stale.Latest[0].Definition != two {
		t.Fatal(err)
	}
	now, err := os.ReadFile(l.file(dataset))
	must(t, err)
	equal(t, string(now), string(was))

	must(t, write(me, under(one, "a", "b"), under(two, "a")))
	now, err = os.ReadFile(l.file(dataset))
	must(t, err)
	rest, ok := strings.CutPrefix(string(now), string(was))
	equal(t, []any{ok, strings.Count(rest, "\n")}, []any{true, 1})
	a, b, other := l.state(dataset, one, "a"), l.state(dataset, one, "b"), l.state(dataset, two, "a")
	equal(t, []any{a.Seq, b.Seq, other.Seq, a.Labels.IDs(), other.Labels.IDs()}, []any{2, 2, 2, []string{"bad"}, []string{"bad"}})
	equal(t, []string{a.Event, b.Event, other.Event}, []string{dataset.ID + "#2.0", dataset.ID + "#2.1", dataset.ID + "#2.2"})
}
