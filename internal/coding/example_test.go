package coding

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type sampled struct {
	Main struct {
		Pi       map[string]string
		Both     []string
		Selected []string
		Estimate string
		Overlap  map[string][]string
	}
	Zero struct {
		Missing    []string
		WithRandom string `json:"with_random"`
	}
	Excluded []string
}

type sampleInput struct {
	Accounts     map[string]string
	Translations map[string]string
	Prior        []string
	Strata       []struct {
		ID      string
		Members []string
		N       int
	}
	Seed      uint64
	RandomN   int `json:"random_n"`
	Errors    []string
	Purposive []string
	Zero      []int
	Public    []struct {
		ItemsSeal string `json:"items_seal"`
	}
}

// frame enters the ten items of the sample, one of which is an example already.
func frame(l *lab, in sampleInput) (dataset refs.Ref, strata []Stratum) {
	rows := "id,text,account,translation_of\n"
	for _, k := range slices.Sorted(func(yield func(string) bool) {
		for k := range in.Accounts {
			if !yield(k) {
				return
			}
		}
	}) {
		rows += k + ",第" + strings.Repeat(k, 6) + "条," + in.Accounts[k] + "," + in.Translations[k] + "\n"
	}
	dataset = l.data(rows)
	for _, item := range in.Prior {
		l.define(tone(), l.shows(dataset, item))
	}
	for _, s := range in.Strata {
		strata = append(strata, Stratum{ID: s.ID, Kind: "positive", Rule: Rule{Items: l.ids(s.Members...)}, N: s.N})
	}
	return dataset, strata
}

func TestP11_Q252_Stratified(t *testing.T) {
	t.Parallel()
	in := fixture[sampleInput](t, "sample.json")
	want := fixture[struct{ Sample sampled }](t, "expected.json").Sample
	l := fresh(t)
	l.seed = func() uint64 { return in.Seed }
	dataset, strata := frame(l, in)

	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{Strata: strata, RandomN: in.RandomN}})
	must(t, err)
	set := l.opened(o.Ref)
	d := l.view(set.ID).Details
	pi, both, selected, excluded := map[string]string{}, []string{}, []string{}, []string{}
	for _, c := range d.Items {
		selected = append(selected, c.Item)
		if pi[l.short([]string{c.Item})] = c.Prob; c.Via == Both {
			both = append(both, c.Item)
		}
		equal(t, c.Matched, append([]string{}, want.Main.Overlap[l.short([]string{c.Item})]...))
	}
	for _, x := range d.Excluded {
		excluded = append(excluded, x.Item)
	}
	equal(t, l.short(selected), strings.Join(want.Main.Selected, " "))
	equal(t, l.short(both), strings.Join(want.Main.Both, " "))
	equal(t, l.short(excluded), strings.Join(want.Excluded, " "))
	for k, p := range pi {
		equal(t, p, want.Main.Pi[k])
	}
	equal(t, []int{*d.Strata[0].Size, *d.Strata[1].Size, *d.Strata[2].Size, *d.Eligible}, []int{3, 2, 3, 8})

	l.read(func(r *Reader) error {
		e, err := r.Estimate(set, func(item string) string {
			if slices.Contains(in.Errors, l.short([]string{item})) {
				return Yes
			}
			return No
		})
		must(t, err)
		equal(t, *e.Value, want.Main.Estimate)
		equal(t, e.Scope, "只代表抽样框的 8 条，不含已排除的 2 条")
		return nil
	})
}

func TestSampleWithoutEstimate(t *testing.T) {
	t.Parallel()
	in := fixture[sampleInput](t, "sample.json")
	want := fixture[struct{ Sample sampled }](t, "expected.json").Sample.Zero
	l := fresh(t)
	dataset, strata := frame(l, in)
	yes := func(string) string { return Yes }
	estimate := func(q Selection) (e Estimate, d *Details) {
		o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: q})
		must(t, err)
		set := l.opened(o.Ref)
		l.read(func(r *Reader) (err error) { e, err = r.Estimate(set, yes); return err })
		return e, l.view(set.ID).Details
	}

	// A stratum of which nothing is drawn leaves the whole without an estimate.
	for i := range strata {
		strata[i].N = in.Zero[i]
	}
	e, d := estimate(Selection{Strata: strata})
	if e.Value != nil || e.Low != nil || e.High != nil {
		t.Fatal("estimated without a stratum")
	}
	equal(t, []any{e.Missing, e.Reasons}, []any{want.Missing, []string{"strata_missing"}})
	left := []string{}
	for _, x := range d.Excluded {
		left = append(left, x.Item)
	}
	if !strings.HasPrefix(l.short(left), "i j") {
		t.Fatal(l.short(left))
	}

	// What was picked on purpose says nothing about the rest.
	l2 := fresh(t)
	dataset2, _ := frame(l2, in)
	set := l2.dev(dataset2, in.Purposive...)
	l2.read(func(r *Reader) error {
		e, err := r.Estimate(set, yes)
		must(t, err)
		if e.Value != nil || e.Cases != 0 {
			t.Fatal("estimated from purposive cases")
		}
		equal(t, []any{e.Reasons, e.Aside}, []any{[]string{"no_random_cases", "strata_missing"}, []Exclusion{{Item: l2.ids("g")[0], Reason: Purposive}}})
		return nil
	})

	// The random part alone reaches every stratum.
	l3 := fresh(t)
	dataset3, strata3 := frame(l3, in)
	for i := range strata3 {
		strata3[i].N = in.Zero[i]
	}
	o, err := l3.SaveSet(study, me, SetRequest{Head: l3.head("", 0), Role: Dev, Dataset: dataset3, Selection: Selection{Strata: strata3, RandomN: in.RandomN}})
	must(t, err)
	l3.opened(o.Ref)
	l3.read(func(r *Reader) error {
		d, err := r.drawn(o.Ref.ID)
		must(t, err)
		equal(t, probability(d.Strata[1].N, d.Strata[1].Size, d.RandomN, d.Eligible).RatString(), want.WithRandom)
		return nil
	})
}

func TestSampleSeals(t *testing.T) {
	t.Parallel()
	in := fixture[sampleInput](t, "sample.json")
	private := fixture[struct {
		Draws []struct {
			Salt  string
			Items []string
		}
	}](t, "protected/draws.json")
	equal(t, len(private.Draws), len(in.Public))
	for i, d := range private.Draws {
		equal(t, Seal(d.Salt, d.Items), in.Public[i].ItemsSeal)
	}
}

type journalInput struct {
	Text        map[string]string
	Attempts    []journalAttempt
	Threshold   string
	Suggestions []struct {
		ID, Item, Confidence, Quote, Label string
		Definition                         int
	}
}
type journalAttempt struct {
	journalItem
	Suggestion string
	Items      []journalItem
	Delivery   string
	RequestID  string `json:"request_id"`
	Definition int
}
type journalItem struct {
	Item, Type, Quote, Label string
	Prev                     int
}

type journalOutput struct {
	Persisted int
	Remaining int
	Requests  []struct {
		RequestID string `json:"request_id"`
		Seq       int
		Outcome   string
		Latest    []struct {
			Item            string
			Definition, Seq int
		}
	}
	States     map[string]map[string]journalState
	Conflict   []string
	NotCovered []string `json:"not_covered"`
	Used       struct{ N, Correct int }
	Unused     struct{ N, Correct int }
}

type journalState struct {
	Label string
	Seq   int
	Event string
}

func TestP11_V193_Confidence(t *testing.T) {
	t.Parallel()
	in := fixture[journalInput](t, "journal.json")
	want := fixture[struct{ Journal journalOutput }](t, "expected.json").Journal
	compared(t, in, want)

	// Without the last proposal, and without the judgment of u under the second
	// version, as the other implementation of the sample has it.
	less, now := in, want
	less.Suggestions = in.Suggestions[:len(in.Suggestions)-1]
	now.NotCovered, now.Unused.N, now.Unused.Correct = []string{"w"}, 1, 1
	compared(t, less, now)
	less, now = in, want
	gone := slices.IndexFunc(in.Attempts, func(a journalAttempt) bool { return a.Item == "u" && a.Definition == 2 })
	less.Attempts, now.Requests = slices.Delete(slices.Clone(in.Attempts), gone, gone+1), slices.Delete(slices.Clone(want.Requests), gone, gone+1)
	for i := range now.Requests[gone:] {
		now.Requests[gone+i].Seq--
	}
	now.States = map[string]map[string]journalState{"1": want.States["1"]}
	now.Persisted, now.NotCovered, now.Used.N, now.Used.Correct = want.Persisted-1, []string{"u"}, 0, 0
	compared(t, less, now)
}

func compared(t *testing.T, in journalInput, want journalOutput) {
	t.Helper()
	l := fresh(t)
	table := "id,text,language,date\n"
	for _, k := range slices.Sorted(slices.Values([]string{"u", "v", "w", "x"})) {
		table += k + "," + in.Text[k] + ",zh,2025-05-20\n"
	}
	dataset := l.data(table)
	m := Meaning{Labels: []Label{{ID: "positive", Role: Topic}, {ID: "negative", Role: Topic}}, Statement: "合成語氣分類", Include: []string{"明示"},
		Exclude: []string{"未表達"}, Roles: true, Valid: Valid{From: new(day("2025-05-01")), Languages: []string{"zh"}}}
	first := l.define(m)
	o, err := l.SaveDefinition(study, me, DefinitionRequest{Head: l.head(first.ID, 1), Meaning: m, Examples: []Case{l.shows(dataset, "u")}})
	must(t, err)
	versions := []refs.Ref{first, o.Ref}
	claims := func(item, label string) Labels {
		list := l.says(dataset, item, label)
		list[0].Roles = &Roles{Speaker: Author, Target: "软件", Reporter: "作者", Behaviour: "评价", Stance: Neutral}
		return list
	}

	suggestions := map[string]refs.Ref{}
	open := func(id string) {
		i := slices.IndexFunc(in.Suggestions, func(s struct {
			ID, Item, Confidence, Quote, Label string
			Definition                         int
		}) bool {
			return s.ID == id
		})
		_, err := l.Open(study, me, OpenRequest{RequestID: l.next(), Suggestion: suggestions[id], Item: l.ids(in.Suggestions[i].Item)[0]})
		must(t, err)
	}
	for _, s := range in.Suggestions {
		o, err := l.Submit(study, bot, l.grant(dataset, nil, s.Item), SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: dataset, Definition: versions[s.Definition-1],
			Proposals: []Proposal{{Item: l.ids(s.Item)[0], Labels: claims(s.Item, s.Label), Confidence: s.Confidence, Reason: "依据", Quote: s.Quote}}})
		must(t, err)
		suggestions[s.ID] = o.Ref
	}

	latest := func(err error) []State {
		var stale *Stale
		if !errors.As(err, &stale) {
			t.Fatal(err)
		}
		is(t, err, refs.ErrConflict)
		return stale.Latest
	}
	file := l.dir + "/" + folder(study, dataset.ID) + "/events.jsonl"
	for i, a := range in.Attempts {
		w := want.Requests[i]
		equal(t, a.RequestID, w.RequestID)
		if a.Type == SeenEvent {
			open(a.Suggestion)
			continue
		}
		q := JudgeRequest{RequestID: a.RequestID, Dataset: dataset, Definition: versions[a.Definition-1]}
		if a.Type != "batch" {
			a.Items = []journalItem{a.journalItem}
		}
		for _, x := range a.Items {
			y := Action{Type: x.Type, Item: l.ids(x.Item)[0], Prev: x.Prev, Reason: "判断"}
			if x.Type == JudgedEvent {
				y.Labels, y.Evidence = claims(x.Item, x.Label), []Evidence{{Span: l.says(dataset, x.Item, "x")[0].Spans[0].Span, Quote: x.Quote}}
			}
			q.Actions = append(q.Actions, y)
		}
		if w.Outcome == "torn" {
			// The power went while the line was written, before anybody was told.
			f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
			must(t, err)
			_, err = f.WriteString(`{"seq":5,"set":null,"request_id":"q6","at":"2025-06-07T00:00:00Z","by":"researcher","type":"batch","events":[{"item":`)
			must(t, errors.Join(err, f.Close()))
			continue
		}
		list, err := l.Judge(study, me, q)
		if w.Outcome == "conflict" {
			got := latest(err)
			equal(t, len(got), len(w.Latest))
			for k, x := range w.Latest {
				equal(t, []any{got[k].Item, got[k].Definition, got[k].Seq}, []any{l.ids(x.Item)[0], versions[x.Definition-1], x.Seq})
			}
			continue
		}
		must(t, err)
		equal(t, list[0].Seq, w.Seq)
	}

	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		must(t, err)
		equal(t, []int{g.Last, len(g.Torn)}, []int{want.Persisted, 1})
		for version, items := range want.States {
			for k, x := range items {
				s := g.State(l.ids(k)[0], versions[version[0]-'1'])
				equal(t, []any{s.Labels.IDs(), s.Seq, strings.TrimPrefix(s.Event, dataset.ID)}, []any{[]string{x.Label}, x.Seq, strings.TrimPrefix(x.Event, "tone")})
			}
		}
		if g.State(l.ids("x")[0], first) != nil {
			t.Fatal("nobody judged it")
		}
		return nil
	})
	compare := func(definition refs.Ref) (c Comparison) {
		l.read(func(r *Reader) (err error) { c, err = r.Compare(dataset, nil, definition, in.Threshold); return err })
		return c
	}
	closed := 0
	for _, s := range in.Suggestions {
		closed += s.Definition - 1
	}
	equal(t, len(compare(o.Ref).Withheld), closed) // nobody opened those of the second version

	for _, s := range in.Suggestions {
		if x := l.state(dataset, versions[s.Definition-1], s.Item); x.judged() { // or nobody can open it
			open(s.ID)
		}
	}
	old, now := compare(first), compare(o.Ref)
	conflict := []string{}
	for _, c := range old.Conflicts {
		conflict = append(conflict, c.Item)
	}
	equal(t, conflict, l.ids(want.Conflict...))
	equal(t, []any{now.Used, now.Unused, now.NotCovered, len(now.Conflicts)}, []any{Rate(want.Used), Rate(want.Unused), l.ids(want.NotCovered...), 0})
	equal(t, old.Used, Rate{}) // the first version had no examples
	l.read(func(r *Reader) error {
		_, err := r.Compare(dataset, nil, first, "90%")
		names(t, err, "threshold")
		return nil
	})
}
