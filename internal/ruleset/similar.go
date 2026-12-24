package ruleset

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Categories in which items can be alike. The core finds the first two, and only
// an assistant or the researcher can say anything about the others.
const (
	Literal    = "literal"
	Structural = "structural"
	Semantic   = "semantic"
	Event      = "event"
	Phenomenon = "phenomenon"
)

var categories = []string{Literal, Structural, Semantic, Event, Phenomenon}

const mostAlike = 50 // of each category

// SimilarQuestion asks for the cases that are like an item. Fields are columns
// that have to agree, and the definition tells which of the cases the researcher
// judged differently.
type SimilarQuestion struct {
	Dataset    refs.Ref  `json:"dataset"`
	Item       string    `json:"item"`
	Definition *refs.Ref `json:"definition"`
	Templates  *refs.Ref `json:"templates"`
	Fields     []string  `json:"fields"`
}

// Alike is a case that is like the item in one way. That says nothing about its
// labels. A counterexample looks alike and is not to be treated alike.
type Alike struct {
	Item       string    `json:"item"`
	Category   string    `json:"category"` // empty if an assistant did not say
	Counter    bool      `json:"counter"`
	By         string    `json:"by"` // core, assistant or researcher
	Reason     string    `json:"reason"`
	Difference string    `json:"difference"`
	Quote      string    `json:"quote"`
	Sim        *float64  `json:"sim"`
	Suggestion *refs.Ref `json:"suggestion"`
}

// Gap is a part that nobody searched.
type Gap struct {
	What  string `json:"what"`
	Count int    `json:"count"`
}

type SimilarCases struct {
	List       []Alike  `json:"list"`
	Removed    []Struck `json:"removed"`
	Unsearched []Gap    `json:"unsearched"`
	Version    int      `json:"version"` // of the changes of the researcher
}

// Struck is a case that the researcher does not find alike.
type Struck struct {
	Item     string `json:"item"`
	Category string `json:"category"`
	Reason   string `json:"reason"`
}

// Curated is what the researcher changed about the cases of an item.
type Curated struct {
	Schema  string   `json:"schema"`
	Dataset refs.Ref `json:"dataset"`
	Item    string   `json:"item"`
	Added   []Alike  `json:"added"`
	Removed []Struck `json:"removed"`
}

// Added is a case that the researcher finds alike.
type Added struct {
	Item       string `json:"item"`
	Category   string `json:"category"`
	Counter    bool   `json:"counter"`
	Reason     string `json:"reason"`
	Difference string `json:"difference"`
	Quote      string `json:"quote"`
}

type CurateRequest struct {
	RequestID   string   `json:"request_id"`
	BaseVersion int      `json:"base_version"`
	Dataset     refs.Ref `json:"dataset"`
	Item        string   `json:"item"`
	Added       []Added  `json:"added"`
	Removed     []Struck `json:"removed"`
}

func similarID(dataset refs.Ref, item string) string {
	return "similar-" + digest([]string{dataset.ID, item})[:32]
}

// Curate replaces the changes of the researcher.
func (s *Store) Curate(study refs.Study, by refs.Actor, q CurateRequest) (refs.Object, error) {
	return saved(s.write(study, by, q.RequestID, "similar", q, nil, func(r *Reader, tx *refs.Tx) error {
		f, err := r.Frame(q.Dataset)
		if err != nil {
			return err
		}
		if _, err = f.Item(q.Item); err != nil {
			return err
		}
		x := Curated{"ariadne.similar/v1", q.Dataset, q.Item, []Alike{}, append([]Struck{}, q.Removed...)}
		about := [][2]string{}
		check := func(item, category, reason string) error {
			if _, err := f.Item(item); err != nil {
				return err
			}
			if about = append(about, [2]string{item, category}); item == q.Item || blank(reason) {
				return invalid("similar")
			}
			return nil
		}
		for _, a := range q.Added {
			if err = check(a.Item, a.Category, a.Reason); err != nil {
				return err
			}
			if !one(a.Category, categories...) {
				return invalid("category")
			}
			x.Added = append(x.Added, Alike{Item: a.Item, Category: a.Category, Counter: a.Counter, By: "researcher", Reason: a.Reason, Difference: a.Difference, Quote: a.Quote})
		}
		for _, a := range q.Removed {
			if err = check(a.Item, a.Category, a.Reason); err != nil {
				return err
			}
		}
		if twice(about) {
			return invalid("similar")
		}
		_, err = r.put(tx, "similar", similarID(q.Dataset, q.Item), q.BaseVersion, x)
		return err
	}))
}

// Similar lists the cases like an item, and what was not searched for them.
func (s *Store) Similar(study refs.Study, q SimilarQuestion) (out SimilarCases, err error) {
	err = s.Read(study, nil, func(r *Reader) error { out, err = r.similar(q); return err })
	return out, err
}

func (r *Reader) similar(q SimilarQuestion) (SimilarCases, error) {
	out := SimilarCases{List: []Alike{}, Removed: []Struck{}, Unsearched: []Gap{}}
	f, err := r.Frame(q.Dataset)
	if err != nil {
		return out, err
	}
	x, err := f.Item(q.Item)
	if err != nil {
		return out, err
	}
	gap := func(what string, n int) {
		if n > 0 {
			out.Unsearched = append(out.Unsearched, Gap{what, n})
		}
	}
	all, err := r.IDs("dataset")
	if err != nil {
		return out, err
	}
	gap("other_datasets", len(all)-1)

	literal, missing, long := r.literal(f, x)
	gap("text_missing", missing)
	gap("too_long_to_compare", long)
	structural, err := r.structural(f, x, &q, gap)
	if err != nil {
		return out, err
	}
	for i, list := range [][]Alike{literal, structural} {
		gap("more_"+categories[i], len(list)-mostAlike)
		out.List = append(out.List, list[:min(len(list), mostAlike)]...)
	}
	if q.Definition != nil {
		if err = r.counter(&out, q); err != nil {
			return out, err
		}
	}
	cards, err := r.Cards(q.Dataset)
	if err != nil {
		return out, err
	}
	closed, found := 0, map[string]bool{}
	for _, c := range cards {
		if c.Item != q.Item {
			continue
		}
		if c.Withheld {
			closed++
			continue
		}
		for _, b := range c.Proposal.Similar {
			found[b.Category] = true
			out.List = append(out.List, Alike{Item: b.Item, Category: b.Category, Counter: b.Relation == "counter", By: "assistant",
				Reason: b.Reason, Difference: b.Difference, Quote: b.Quote, Suggestion: &c.Suggestion})
		}
	}
	gap("suggestions_not_opened", closed)
	for _, c := range categories[2:] {
		if !found[c] {
			gap(c, 1) // nobody proposed any
		}
	}
	return out, r.curate(&out, q)
}

func (r *Reader) curate(out *SimilarCases, q SimilarQuestion) error {
	o, err := r.Latest("similar", similarID(q.Dataset, q.Item))
	if isMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	x, err := refs.Read[Curated](o)
	if err != nil {
		return err
	}
	out.Version, out.Removed = o.Ref.Version, x.Removed
	out.List = slices.DeleteFunc(out.List, func(a Alike) bool {
		return slices.ContainsFunc(x.Removed, func(b Struck) bool { return a.Item == b.Item && a.Category == b.Category })
	})
	out.List = append(out.List, x.Added...)
	return nil
}

// literal finds the items with like texts, those first that are most like it.
func (r *Reader) literal(f *coding.Frame, x *coding.Item) (out []Alike, missing, long int) {
	text, budget := rawdata.Norm(x.Text), mostCompared
	size := utf8.RuneCountInString(text)
	for _, y := range f.Items {
		if y.ID == x.ID {
			continue
		}
		if y.Missing != "" || x.Missing != "" {
			missing++
			continue
		}
		other := rawdata.Norm(y.Text)
		if budget -= size + utf8.RuneCountInString(other); budget < 0 {
			long++
			continue
		}
		if sim := rawdata.Sim(text, other); sim > 0 {
			out = append(out, Alike{Item: y.ID, Category: Literal, By: "core", Reason: "文字相似度 " + strconv.FormatFloat(sim, 'f', 2, 64), Difference: apartFrom(x, y), Sim: &sim})
		}
	}
	slices.SortFunc(out, func(a, b Alike) int { return cmp.Or(cmp.Compare(*b.Sim, *a.Sim), strings.Compare(a.Item, b.Item)) })
	return out, missing, long
}

// structural finds the items that have a template in common with it, or the same
// values in some columns.
func (r *Reader) structural(f *coding.Frame, x *coding.Item, q *SimilarQuestion, gap func(string, int)) ([]Alike, error) {
	of := map[string][]string{}
	if q.Templates == nil {
		gap("templates", 1)
	} else {
		t, err := r.Repeated(*q.Templates)
		if err != nil {
			return nil, err
		}
		if t.Dataset != q.Dataset {
			return nil, invalid("templates")
		}
		of = t.Captures
	}
	if twice(q.Fields) || slices.ContainsFunc(q.Fields, blank) {
		return nil, invalid("fields")
	}
	values := func(y *coding.Item) (list []string) {
		for _, name := range q.Fields {
			if v := value(y, name); v != "" {
				list = append(list, name+"="+v)
			}
		}
		return list
	}
	mine := values(x)
	if len(mine) < len(q.Fields) {
		gap("fields_missing", len(q.Fields)-len(mine))
	}
	out := []Alike{}
	for _, y := range f.Items {
		if y.ID == x.ID {
			continue
		}
		why := []string{}
		for _, t := range of[x.Capture.ID] {
			if slices.Contains(of[y.Capture.ID], t) {
				why = append(why, "同一模板 "+t)
			}
		}
		if len(mine) > 0 && len(mine) == len(q.Fields) && slices.Equal(mine, values(y)) {
			why = append(why, "字段相同 "+strings.Join(mine, " "))
		}
		if len(why) > 0 {
			out = append(out, Alike{Item: y.ID, Category: Structural, By: "core", Reason: strings.Join(why, "，"), Difference: apartFrom(x, y)})
		}
	}
	slices.SortFunc(out, func(a, b Alike) int { return strings.Compare(a.Item, b.Item) })
	return out, nil
}

// counter marks the cases that the researcher judged differently from the item.
func (r *Reader) counter(out *SimilarCases, q SimilarQuestion) error {
	if _, err := r.Definition(*q.Definition); err != nil {
		return err
	}
	l, err := r.Log(q.Dataset)
	if err != nil {
		return err
	}
	judged := func(item string) *coding.State {
		if s := l.State(item, *q.Definition); s != nil && s.Rule == nil && s.Status == coding.Labelled {
			return s
		}
		return nil
	}
	mine := judged(q.Item)
	if mine == nil {
		out.Unsearched = append(out.Unsearched, Gap{"counterexamples", 1}) // there is nothing to compare with
		return nil
	}
	// Two texts say how often, and of whom, in their own ways. What counts between
	// them is the labels, who speaks and how.
	gist := func(l coding.Labels) coding.Labels {
		out := coding.Labels{}
		for _, c := range l {
			x := coding.LabelClaim{Label: c.Label}
			if c.Roles != nil {
				x.Roles = &coding.Roles{Speaker: c.Roles.Speaker, Stance: c.Roles.Stance}
			}
			out = append(out, x)
		}
		return out
	}
	for i := range out.List {
		a := &out.List[i]
		if s := judged(a.Item); s != nil && !same(gist(s.Labels), gist(mine.Labels)) {
			a.Counter = true
			a.Reason += fmt.Sprintf("，但研究者判为 %s，本条判为 %s", named(s.Labels), named(mine.Labels))
		}
	}
	return nil
}

func named(l coding.Labels) string { return cmp.Or(strings.Join(l.IDs(), "、"), "无标签") }

// apartFrom says in what two items differ most plainly: the part of the texts
// between what they begin and end with in common, and what is known of both.
func apartFrom(x, y *coding.Item) string {
	out := []string{}
	add := func(what, a, b string) {
		if a != b && a != "" && b != "" {
			out = append(out, fmt.Sprintf("%s：%s／%s", what, a, b))
		}
	}
	if a, b := middle([]rune(rawdata.Norm(x.Text)), []rune(rawdata.Norm(y.Text))); a != b {
		out = append(out, fmt.Sprintf("文字：“%s”／“%s”", a, b))
	}
	add("版本", x.AppVersion, y.AppVersion)
	add("语言", x.Language, y.Language)
	add("来源", x.Source, y.Source)
	add("时间", value(x, eventAt), value(y, eventAt))
	return cmp.Or(strings.Join(out, "；"), "没有看出差别")
}

const longestPart = 60

func middle(a, b []rune) (string, string) {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	cut := func(r []rune) string {
		if len(r) > longestPart {
			return string(r[:longestPart]) + "…"
		}
		return string(r)
	}
	return cut(a), cut(b)
}
