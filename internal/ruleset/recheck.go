package ruleset

import (
	"cmp"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Ways in which items share a mistake.
const (
	SameRule     = "rule"
	SameClause   = "clause"
	SameTemplate = "template"
)

// Recheck is a copy of all items that a mistake can have reached, to be judged
// anew. Until it is applied as a whole no label changes.
type Recheck struct {
	Schema  string    `json:"schema"`
	Ruleset refs.Ref  `json:"ruleset"`
	Dataset refs.Ref  `json:"dataset"`
	Item    string    `json:"item"` // that was found wrong
	Same    string    `json:"same"`
	Items   []Copied  `json:"items"`
	Reason  string    `json:"reason"`
	At      time.Time `json:"at"`
}

// Copied is an item with its state when the copy was made. The ruleset is the one that
// the mistake reached it by, and the rule the one that it had these labels from, null
// if they were the word of the researcher.
type Copied struct {
	Dataset    refs.Ref      `json:"dataset"`
	Definition refs.Ref      `json:"definition"`
	Ruleset    refs.Ref      `json:"ruleset"`
	Item       string        `json:"item"`
	Seq        int           `json:"state_seq"`
	Labels     coding.Labels `json:"labels"`
	Rule       *refs.Ref     `json:"rule"`
}

// recheckLine is one line of the log of a recheck. The first is the copy.
type recheckLine struct {
	Seq     int        `json:"seq"`
	Copy    *Recheck   `json:"copy,omitempty"`
	Judged  *Rejudged  `json:"judged,omitempty"`
	Applied *Written   `json:"applied,omitempty"`
	By      refs.Actor `json:"by"`
	At      time.Time  `json:"at"`
}

// Rejudged is a judgment in the copy. Place counts its items from one.
type Rejudged struct {
	Place              int           `json:"place"`
	Prev               int           `json:"prev"` // of the judgment before, or zero
	Labels             coding.Labels `json:"labels"`
	UndeterminedReason string        `json:"undetermined_reason"`
	Reason             string        `json:"reason"`
}

// Written says that the copy was written back.
type Written struct {
	CopySHA256 string `json:"copy_sha256"`
	Datasets   []Sent `json:"datasets"`
}

// Sent is the event of a dataset that has the judgments of a copy about it.
type Sent struct {
	Dataset refs.Ref `json:"dataset"`
	Seq     int      `json:"seq"`
}

type RecheckRequest struct {
	RequestID string   `json:"request_id"`
	Ruleset   refs.Ref `json:"ruleset"`
	Dataset   refs.Ref `json:"dataset"`
	Item      string   `json:"item"`
	Same      string   `json:"same"`
	Reason    string   `json:"reason"`
}

// OpenRecheck copies what a mistake can have reached. An audit has to have found
// the mistake. It returns the id of the copy.
func (s *Store) OpenRecheck(study refs.Study, by refs.Actor, q RecheckRequest) (string, error) {
	id := "recheck-" + fs.Hash([]byte(q.RequestID))[:16]
	_, err := s.write(study, by, q.RequestID, "recheck", q, []refs.Study{q.Ruleset.Study}, func(r *Reader, tx *refs.Tx) error {
		ref, b, err := r.batch(q.Ruleset, q.Dataset)
		if err != nil {
			return err
		}
		a, err := r.audit(ref)
		if err != nil {
			return err
		}
		if a.outcome(q.Item) != Wrong {
			return refuse("no_error_found")
		}
		if !one(q.Same, SameRule, SameClause, SameTemplate) {
			return invalid("same")
		}
		x := Recheck{"ariadne.recheck/v1", q.Ruleset, q.Dataset, q.Item, q.Same, []Copied{}, q.Reason, tx.At()}
		if x.Items, err = r.reached(b, q.Item, q.Same); err != nil {
			return err
		}
		return r.enter(tx, id, recheckLine{Copy: &x})
	})
	return id, err
}

func (r *Reader) enter(tx *refs.Tx, id string, x recheckLine) error {
	x.By, x.At = tx.By(), tx.At()
	if _, err := tx.Append("recheck", id, func(seq int) any { x.Seq = seq; return x }); err != nil {
		return err
	}
	return r.seal(tx, "recheck", id)
}

// reached lists the items of all runs that got labels by the same rule as an item,
// by the same part of a rule, or with the same template.
func (r *Reader) reached(b *Run, item, same string) ([]Copied, error) {
	marks, err := r.marks(b, same)
	if err != nil {
		return nil, err
	}
	mine := marks[item]
	if len(mine) == 0 {
		return nil, refuse("no_" + same) // nothing that others could have in common with it
	}
	in := r.having(b.Items[slices.IndexFunc(b.Items, func(p Place) bool { return p.Item == item })].Rules)
	if same == SameTemplate { // which any ruleset can have come across
		in = func(Stored) bool { return true }
	}
	out := []Copied{}
	err = r.runs(in, nil, func(_ refs.Ref, x *Run) error {
		marks, err := r.marks(x, same)
		if err != nil {
			return err
		}
		l, err := r.Log(x.Dataset)
		if err != nil {
			return err
		}
		for _, p := range x.Items {
			if p.Destination != Applied || !slices.ContainsFunc(marks[p.Item], func(m string) bool { return slices.Contains(mine, m) }) {
				continue
			}
			c := Copied{Dataset: x.Dataset, Definition: x.Definition, Ruleset: x.Ruleset, Item: p.Item}
			if slices.ContainsFunc(out, func(y Copied) bool { return y.Dataset == c.Dataset && y.Definition == c.Definition && y.Item == c.Item }) {
				continue // two versions of a ruleset labelled it, one after the other
			}
			if now := l.State(p.Item, x.Definition); now != nil {
				c.Seq, c.Labels, c.Rule = now.Seq, now.Labels, now.Rule
			}
			out = append(out, c)
		}
		return nil
	})
	return out, err
}

// marks names for each labelled item of a run what it has in common with others, as
// the run has written it down.
func (r *Reader) marks(b *Run, same string) (map[string][]string, error) {
	out := map[string][]string{}
	hits := func(each func(Place) error) error {
		for _, p := range b.Items {
			if p.Destination == Applied {
				if err := each(p); err != nil {
					return err
				}
			}
		}
		return nil
	}
	switch same {
	case SameRule:
		return out, hits(func(p Place) error {
			for _, rule := range p.Rules {
				out[p.Item] = append(out[p.Item], digest(rule))
			}
			return nil
		})
	case SameTemplate:
		if b.Templates == nil {
			return out, nil
		}
		t, err := r.Repeated(*b.Templates)
		if err != nil {
			return nil, err
		}
		f, err := r.Frame(b.Dataset)
		if err != nil {
			return nil, err
		}
		return out, hits(func(p Place) error {
			x, err := f.Item(p.Item)
			if err == nil {
				out[p.Item] = t.Captures[x.Capture.ID]
			}
			return err
		})
	}
	rules := []string{}
	for _, s := range b.Steps {
		rules = append(rules, digest(s.Rule))
	}
	return out, hits(func(p Place) error {
		for _, f := range p.Findings {
			for _, part := range f.Parts { // of a script nobody could name any
				out[p.Item] = append(out[p.Item], rules[f.Step-1]+part)
			}
		}
		return nil
	})
}

// Rechecked is a copy with how far it got.
type Rechecked struct {
	ID string `json:"id"`
	Recheck
	Judgments  []*Rejudged `json:"judgments"` // of each item, null if there is none yet
	Seqs       []int       `json:"seqs"`
	Left       int         `json:"left"`
	Datasets   []Portion   `json:"datasets"`
	CopySHA256 string      `json:"copy_sha256"` // of the copy and all judgments
	Applied    bool        `json:"applied"`
}

// Portion is the part of a copy that is about one dataset. It goes back as one
// event, whose number is zero as long as there is none.
type Portion struct {
	Sent
	Items int `json:"items"`
	Left  int `json:"left"`
}

func (x *Rechecked) portion(dataset refs.Ref) *Portion {
	i := slices.IndexFunc(x.Datasets, func(p Portion) bool { return p.Dataset == dataset })
	if i < 0 {
		i, x.Datasets = len(x.Datasets), append(x.Datasets, Portion{Sent: Sent{Dataset: dataset}})
	}
	return &x.Datasets[i]
}

func (r *Reader) recheck(id string) (*Rechecked, error) {
	lines, err := r.whole(r.Study, "recheck", id)
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, refs.ErrNotFound
	}
	out := &Rechecked{ID: id, Datasets: []Portion{}}
	for i, b := range lines {
		x, err := line[recheckLine](b)
		if err != nil || (i == 0) != (x.Copy != nil) {
			return nil, refs.ErrDamaged
		}
		switch {
		case x.Copy != nil:
			out.Recheck = *x.Copy
			out.Judgments, out.Seqs = make([]*Rejudged, len(out.Items)), make([]int, len(out.Items))
		case x.Judged != nil:
			k := x.Judged.Place - 1
			if k < 0 || k >= len(out.Items) {
				return nil, refs.ErrDamaged
			}
			out.Judgments[k], out.Seqs[k] = x.Judged, x.Seq
		case x.Applied != nil:
			out.Applied = true
			for _, s := range x.Applied.Datasets {
				out.portion(s.Dataset).Seq = s.Seq
			}
		default:
			return nil, refs.ErrDamaged
		}
	}
	for i, c := range out.Items {
		at := out.portion(c.Dataset)
		if at.Items++; out.Judgments[i] == nil {
			at.Left++
			out.Left++
		}
	}
	out.CopySHA256 = digest([]any{out.Recheck, out.Judgments})
	return out, nil
}

// Rechecked shows a copy.
func (s *Store) Rechecked(study refs.Study, by refs.Actor, id string) (out *Rechecked, err error) {
	err = s.show(study, by, nil, func(r *Reader) ([]part, error) {
		out, err = r.recheck(id)
		return []part{{shown: out}}, err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

type RejudgeRequest struct {
	RequestID string `json:"request_id"`
	ID        string `json:"id"`
	Rejudged
}

// Rejudge judges an item in a copy.
func (s *Store) Rejudge(study refs.Study, by refs.Actor, q RejudgeRequest) error {
	_, err := s.write(study, by, q.RequestID, "recheck_judge", q, nil, func(r *Reader, tx *refs.Tx) error {
		x, err := r.recheck(q.ID)
		if err != nil {
			return err
		}
		if x.Applied {
			return refuse("already_applied")
		}
		if q.Place < 1 || q.Place > len(x.Items) {
			return invalid("place")
		}
		if x.Seqs[q.Place-1] != q.Prev {
			return refs.ErrConflict
		}
		if blank(q.Reason) {
			return refuse("reason_missing")
		}
		if (q.Labels == nil) == blank(q.UndeterminedReason) {
			return invalid("labels") // either labels, or why there can be none
		}
		c := x.Items[q.Place-1]
		d, err := r.Definition(c.Definition)
		if err != nil {
			return err
		}
		f, err := r.Frame(c.Dataset)
		if err != nil {
			return err
		}
		i, err := f.Item(c.Item)
		if err != nil {
			return err
		}
		if q.Labels != nil {
			if err = coding.ValidateLabels(&d, i, q.Labels); err != nil {
				return err
			}
		}
		return r.enter(tx, q.ID, recheckLine{Judged: &q.Rejudged})
	})
	return err
}

type WriteBackRequest struct {
	RequestID  string `json:"request_id"`
	ID         string `json:"id"`
	CopySHA256 string `json:"copy_sha256"`
}

// WriteBack makes the judgments of a copy those of its items, all or none. If any
// item has changed since, or was locked, it lists those and writes nothing.
func (s *Store) WriteBack(study refs.Study, by refs.Actor, q WriteBackRequest) error {
	_, err := s.write(study, by, q.RequestID, "recheck_apply", q, nil, func(r *Reader, tx *refs.Tx) error {
		x, err := r.recheck(q.ID)
		if err != nil {
			return err
		}
		switch {
		case x.Applied:
			return refuse("already_applied")
		case x.Left > 0:
			return refuse("not_all_judged")
		case x.CopySHA256 != q.CopySHA256:
			return refs.ErrConflict
		}
		changed, told, of := []coding.State{}, []part{}, map[refs.Ref][]coding.Under{}
		for i, c := range x.Items {
			l, err := r.Log(c.Dataset)
			if err != nil {
				return err
			}
			now := l.State(c.Item, c.Definition)
			if now == nil {
				now = &coding.State{Key: coding.Key{Item: c.Item, Definition: c.Definition}}
			}
			if now.Seq != c.Seq || now.Locked != nil {
				changed, told = append(changed, *now), append(told, part{*now, about{dataset: c.Dataset}})
			}
			k := slices.IndexFunc(of[c.Dataset], func(u coding.Under) bool { return u.Definition == c.Definition })
			if k < 0 {
				k, of[c.Dataset] = len(of[c.Dataset]), append(of[c.Dataset], coding.Under{Definition: c.Definition})
			}
			j, at := x.Judgments[i], &of[c.Dataset][k]
			at.Actions = append(at.Actions, coding.Action{Type: coding.JudgedEvent, Item: c.Item, Prev: c.Seq,
				Labels: j.Labels, UndeterminedReason: j.UndeterminedReason, Reason: j.Reason})
		}
		if len(changed) > 0 {
			slices.SortFunc(changed, func(a, b coding.State) int { return cmp.Compare(a.Item, b.Item) })
			return &telling{&coding.Stale{Latest: changed}, told}
		}
		done := Written{q.CopySHA256, []Sent{}}
		for _, p := range x.Datasets {
			if err = r.JudgeUnder(tx, p.Dataset, nil, of[p.Dataset]...); err != nil {
				return err
			}
			l, err := r.Log(p.Dataset)
			if err != nil {
				return err
			}
			done.Datasets = append(done.Datasets, Sent{p.Dataset, l.Last})
		}
		return r.enter(tx, q.ID, recheckLine{Applied: &done})
	})
	return err
}
