package measure

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

// Cost is what one mistake about a label costs, as the researcher puts it.
type Cost struct {
	Label         string      `json:"label"`
	FalsePositive json.Number `json:"false_positive"`
	Miss          json.Number `json:"miss"`
}

// ErrorRequest compares the labels of a snapshot with the first judgments that the
// researcher made in an opened set.
type ErrorRequest struct {
	Prediction struct {
		Coding     refs.Ref `json:"coding"`
		Definition refs.Ref `json:"definition"`
	} `json:"prediction"`
	Reference struct {
		Set          refs.Ref `json:"set"`
		UptoSeq      int      `json:"upto_seq"`
		PrefixSHA256 string   `json:"prefix_sha256"`
	} `json:"reference"`
	GroupBy []string `json:"group_by"` // columns
	Costs   []Cost   `json:"costs"`    // of some labels
}

// Tally counts the mistakes about one label. By is the column that the cases have
// Value in, or empty for all of them.
type Tally struct {
	Standing       string  `json:"standing"`
	By             string  `json:"by"`
	Value          string  `json:"value"`
	Label          string  `json:"label"`
	Checked        int     `json:"checked"`
	FalsePositives int     `json:"false_positives"`
	Misses         int     `json:"misses"`
	Undetermined   int     `json:"undetermined"`
	NotCovered     int     `json:"not_covered"`
	Cost           *string `json:"cost"`
}

type Missed struct {
	Label  string `json:"label"`
	Misses int    `json:"misses"`
}

// Accuracy is how many cases of one standing have all labels right. Missed goes
// with it wherever it is shown, since a rare label can be missed every time.
type Accuracy struct {
	Standing string   `json:"standing"`
	Checked  int      `json:"checked"`
	Correct  int      `json:"correct"`
	Missed   []Missed `json:"missed"`
	Text     string   `json:"text"`
}

// Population is the estimated share of one kind of mistake among all that could
// have been drawn. Aside are cases that somebody chose, so they stand for no other.
type Population struct {
	Label   string   `json:"label"`
	Mistake string   `json:"mistake"`
	Value   *string  `json:"value"`
	Low     *string  `json:"low"`
	High    *string  `json:"high"`
	Reasons []string `json:"reasons"`
	Missing []string `json:"missing"` // strata
	Cases   int      `json:"cases"`
	Aside   int      `json:"aside"`
	Scope   string   `json:"scope"`
	Text    string   `json:"text"`
}

// ErrorTable has numbers only. It does not say which items were cases, but a number
// about a single one says what the rules made of it.
type ErrorTable struct {
	Independent bool         `json:"independent"`
	Note        string       `json:"note"`
	Outside     int          `json:"outside"` // cases that the definition is not made for
	Tallies     []Tally      `json:"tallies"`
	Accuracy    []Accuracy   `json:"accuracy"`
	Population  []Population `json:"population"`
	Reasons     []string     `json:"reasons"` // why there is no estimate

	of *table
}

const (
	falsePositive = "false_positive"
	missed        = "miss"
)

// Errors tells how wrong the labels of a snapshot are. Labels that were made with
// the cases cannot be measured by them, so that is refused instead of shown as
// no mistakes.
func (s *Store) Errors(study refs.Study, by refs.Actor, q ErrorRequest) (*ErrorTable, error) {
	var l *Layer
	var c Coding
	err := s.Read(study, func(r *Reader) (err error) {
		if c, err = load[Coding](r, "coding", q.Prediction.Coding); err != nil {
			return err
		}
		if l = c.layer(q.Prediction.Definition); l == nil {
			return refuse("layer_missing")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	given, err := s.labels(study, l)
	if err != nil {
		return nil, err
	}
	beside := []refs.Study{}
	for _, x := range l.Rulesets {
		if x.Study != study && !slices.Contains(beside, x.Study) {
			beside = append(beside, x.Study)
		}
	}
	var t table
	err = s.Rules.Read(study, beside, func(r *ruleset.Reader) error {
		t = table{q: q, layer: l, dataset: c.Dataset, made: c.LastSeq, given: map[string]*label{}, ErrorTable: ErrorTable{of: &t, Independent: true,
			Tallies: []Tally{}, Accuracy: []Accuracy{}, Population: []Population{}, Reasons: []string{}}}
		for i := range given.States {
			t.given[given.States[i].Item] = &given.States[i]
		}
		return t.fill(&Reader{r.Reader, s}, r)
	})
	return show(s, study, by, &t.ErrorTable, err)
}

type table struct {
	ErrorTable
	q          ErrorRequest
	layer      *Layer
	dataset    refs.Ref
	made       int // the last line of the log when the snapshot was made
	definition coding.Definition
	given      map[string]*label
	cases      []reference
	chosen     int // cases that were not drawn by chance
}

// reference is a case with what both sides say of it.
type reference struct {
	coding.Reference
	item  *coding.Item
	guess *label
	drawn bool // by chance
}

func (t *table) fill(r *Reader, rules *ruleset.Reader) error {
	if err := t.read(r, rules); err != nil {
		return err
	}
	columns, costs := []string{""}, map[string][2]*big.Rat{}
	for _, by := range t.q.GroupBy {
		if blank(by) || slices.Contains(columns, by) || !slices.ContainsFunc(t.cases, func(c reference) bool { return c.item.Column(by) != "" }) {
			return invalid("group_by")
		}
		columns = append(columns, by)
	}
	for _, c := range t.q.Costs {
		a, ok := number(c.FalsePositive)
		b, also := number(c.Miss)
		if !ok || !also || a.Sign() < 0 || b.Sign() < 0 || costs[c.Label][0] != nil ||
			!slices.ContainsFunc(t.definition.Labels, func(l coding.Label) bool { return l.ID == c.Label }) {
			return invalid("costs")
		}
		costs[c.Label] = [2]*big.Rat{a, b}
	}
	for _, standing := range []string{coding.Independent, coding.SeenBefore, coding.Development} {
		of := slices.DeleteFunc(slices.Clone(t.cases), func(c reference) bool { return c.Standing != standing })
		if len(of) == 0 {
			continue
		}
		t.Accuracy = append(t.Accuracy, t.accuracy(standing, of))
		for _, by := range columns {
			groups, order := map[string][]reference{}, []string{}
			for _, c := range of {
				value := ""
				if by != "" {
					value = c.item.Column(by)
				}
				if groups[value] == nil {
					order = append(order, value)
				}
				groups[value] = append(groups[value], c)
			}
			slices.Sort(order)
			for _, value := range order {
				for _, l := range t.definition.Labels {
					x := count(l.ID, groups[value])
					x.Standing, x.By, x.Value = standing, by, value
					if c, ok := costs[l.ID]; ok {
						sum := new(big.Rat).Mul(c[0], big.NewRat(int64(x.FalsePositives), 1))
						s := decimal(sum.Add(sum, new(big.Rat).Mul(c[1], big.NewRat(int64(x.Misses), 1))))
						x.Cost = &s
					}
					t.Tallies = append(t.Tallies, x)
				}
			}
		}
	}
	return t.population(r)
}

// told finds the cases of which the numbers alone say what the rules made of them.
func (x *ErrorTable) told() []ruleset.Sighting {
	t, in := x.of, map[string]bool{}
	about := func(label string, of func(reference) bool) {
		for _, c := range t.settled(label, slices.DeleteFunc(slices.Clone(t.cases), func(c reference) bool { return !of(c) })) {
			in[c.Item] = true
		}
	}
	for _, y := range x.Tallies {
		about(y.Label, func(c reference) bool {
			return c.Standing == y.Standing && (y.By == "" || c.item.Column(y.By) == y.Value)
		})
	}
	for _, y := range x.Population {
		about(y.Label, func(c reference) bool { return c.drawn })
	}
	return t.layer.told(t.dataset, t.given, in)
}

// settled looks at the cases of which a rule had a say. If it was as often right or wrong
// as it can have been, each case is known.
func (t *table) settled(label string, cases []reference) (out []reference) {
	open := []reference{}
	for _, c := range cases {
		if c.Status != coding.NotCovered && slices.ContainsFunc(t.layer.Rulesets, func(rules refs.Ref) bool { return t.layer.ruled(c.guess, c.Item, rules) }) {
			open = append(open, c)
		}
	}
	is, not := []reference{}, []reference{}
	for _, c := range open {
		switch {
		case c.Status != coding.Labelled:
		case slices.Contains(c.Labels.IDs(), label):
			is = append(is, c)
		default:
			not = append(not, c)
		}
	}
	all := count(label, open)
	if one(all.Misses, 0, len(is)) {
		out = append(out, is...)
	}
	if one(all.FalsePositives, 0, len(not)) {
		out = append(out, not...)
	}
	return out
}

// read finds the cases, and refuses labels that were made with them.
func (t *table) read(r *Reader, rules *ruleset.Reader) error {
	q := t.q.Reference
	set, err := r.Set(q.Set.ID)
	if err != nil {
		return err
	}
	if set.Dataset != t.dataset {
		return refuse("other_dataset")
	}
	if sha, err := r.prefix(t.dataset, q.UptoSeq); err != nil {
		return err
	} else if sha != q.PrefixSHA256 {
		return refs.ErrDigest
	}
	if t.definition, err = r.Definition(t.q.Prediction.Definition); err != nil {
		return err
	}
	list, err := r.References(q.Set, t.q.Prediction.Definition)
	if err != nil {
		return err
	}
	frame, err := r.Frame(t.dataset)
	if err != nil {
		return err
	}
	log, err := r.Log(t.dataset)
	if err != nil {
		return err
	}
	seq, opened := map[string]int{}, 0
	inside := map[string]bool{} // events of the set, by their number in this log
	for _, e := range log.Events {
		seq[e.ID] = e.Seq
		if e.Set != nil && e.Set.ID == q.Set.ID {
			inside[e.ID] = true
			if e.Type == coding.OpenedEvent {
				opened = e.Seq
			}
		}
	}
	if q.UptoSeq < opened {
		return refuse("set_not_opened")
	}
	chance := map[string]bool{}
	for _, c := range set.Details.Items {
		if chance[c.Item] = c.Prob != ""; c.Prob == "" {
			t.chosen++
		}
	}
	for _, x := range list {
		item, err := frame.Item(x.Item)
		if err != nil {
			return err
		}
		if x.Event != nil {
			if inside[x.Event.ID] = true; seq[x.Event.ID] > q.UptoSeq {
				x.Event, x.Status, x.Labels = nil, coding.NotCovered, nil
			}
		}
		if len(t.definition.Judgeable(item)) > 0 {
			t.Outside++
			continue
		}
		t.cases = append(t.cases, reference{x, item, t.given[x.Item], chance[x.Item]})
	}
	for _, x := range t.given {
		if inside[x.From] {
			return refuse("reference_in_prediction")
		}
	}
	if slices.ContainsFunc(t.layer.Sources, func(x Source) bool { return x.Set != nil && x.Set.ID == q.Set.ID }) {
		return refuse("reference_in_prediction")
	}
	for _, x := range t.layer.Rulesets {
		b, err := rules.Basis(x, t.dataset)
		if err != nil {
			return err
		}
		for _, ref := range slices.Concat(b.Origins, b.MadeFrom) {
			if ref.Kind != "judgment_event" || !inside[ref.ID] {
				continue // the set has given up the cases that a rule was made from captures of
			}
			if at, err := r.Event(ref.ID); err != nil {
				return err
			} else if at == ref { // another study can have an event of that number
				return refuse("rule_from_reference")
			}
		}
	}
	if t.made >= opened {
		t.Independent, t.Note = false, "非独立：标签的快照不早于集合揭开"
	}
	return nil
}

// verdict compares both sides about one label, in the terms of an estimate.
func (c *reference) verdict(label, mistake string) string {
	a, b := statusOf(c.guess), c.Status
	switch {
	case a == coding.NotCovered || b == coding.NotCovered:
		return ""
	case a == coding.Undetermined || b == coding.Undetermined:
		return coding.Undetermined
	}
	says, is := slices.Contains(c.guess.Labels.IDs(), label), slices.Contains(c.Labels.IDs(), label)
	if mistake == falsePositive && says && !is || mistake == missed && is && !says {
		return coding.Yes
	}
	return coding.No
}

func count(label string, of []reference) Tally {
	x := Tally{Label: label}
	for _, c := range of {
		switch c.verdict(label, falsePositive) {
		case "":
			x.NotCovered++
			continue
		case coding.Undetermined:
			x.Undetermined++
			continue
		case coding.Yes:
			x.FalsePositives++
		}
		if x.Checked++; c.verdict(label, missed) == coding.Yes {
			x.Misses++
		}
	}
	return x
}

func (t *table) accuracy(standing string, of []reference) Accuracy {
	out := Accuracy{Standing: standing, Missed: []Missed{}}
	for _, c := range of {
		if a := statusOf(c.guess); a != coding.Labelled || c.Status != coding.Labelled {
			continue
		}
		if out.Checked++; slices.Equal(c.guess.Labels.IDs(), c.Labels.IDs()) {
			out.Correct++
		}
	}
	words := []string{fmt.Sprintf("全对 %d/%d", out.Correct, out.Checked)}
	for _, l := range t.definition.Labels {
		if n := count(l.ID, of).Misses; n > 0 {
			out.Missed = append(out.Missed, Missed{l.ID, n})
			words = append(words, fmt.Sprintf("漏收「%s」%d 条", l.ID, n))
		}
	}
	out.Text = strings.Join(words, "；")
	return out
}

// population estimates the mistakes among all items. That takes cases that all
// were drawn by chance and judged by somebody who had not seen the answer.
func (t *table) population(r *Reader) error {
	if !t.Independent {
		t.Reasons = append(t.Reasons, "snapshot_after_opening")
	}
	if slices.ContainsFunc(t.cases, func(c reference) bool { return c.drawn && c.Standing != coding.Independent }) {
		t.Reasons = append(t.Reasons, "not_all_independent")
	}
	if len(t.Reasons) > 0 {
		return nil
	}
	at := map[string]*reference{}
	for i := range t.cases {
		at[t.cases[i].Item] = &t.cases[i]
	}
	for _, l := range t.definition.Labels {
		for _, mistake := range []string{falsePositive, missed} {
			x, err := r.Estimate(t.q.Reference.Set, func(item string) string {
				if at[item] == nil {
					return coding.Outside
				}
				return at[item].verdict(l.ID, mistake)
			})
			if err != nil {
				return err
			}
			p := Population{l.ID, mistake, x.Value, x.Low, x.High, x.Reasons, x.Missing, x.Cases, len(x.Aside), x.Scope, ""}
			words := []string{}
			if len(p.Reasons) > 0 {
				words = append(words, "无法估计总体")
			}
			if t.chosen > 0 {
				words = append(words, fmt.Sprintf("特意挑选的 %d 条没有入选概率，不计入估计", t.chosen))
			}
			p.Text = strings.Join(words, "；")
			t.Population = append(t.Population, p)
		}
	}
	return nil
}
