package coding

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// groups joins the records that are not independent of one another: those of one
// account, those with nearly the same words or a common template, and a
// translation with its original. What one record of a group taught somebody, the
// others confirm for the wrong reason.
type groups struct {
	node map[string]int
	up   []int
}

func (g *groups) add(key string) int {
	i, ok := g.node[key]
	if !ok {
		i = len(g.up)
		g.node[key], g.up = i, append(g.up, i)
	}
	return i
}

func (g *groups) root(i int) int {
	for g.up[i] != i {
		g.up[i] = g.up[g.up[i]]
		i = g.up[i]
	}
	return i
}

func (g *groups) join(a, b int) { g.up[g.root(a)] = g.root(b) }

// The kinds of nodes. A record is linked to what it shares with others.
const (
	aRecord   = "r\x00"
	anAccount = "a\x00"
	aTemplate = "t\x00"
	aText     = "x\x00"
)

// of names the group of a record. It has none when nothing is known of it.
func (g *groups) of(record string) int {
	if i, ok := g.node[aRecord+record]; ok {
		return g.root(i)
	}
	return -1
}

// groups reads the relations between the origins and all records of the datasets
// that they are from, and of one more. A link through any other dataset is not
// found.
func (r *Reader) groups(from []origin, more *Frame) (*groups, error) {
	frames := []*Frame{}
	for _, o := range append(slices.Clone(from), origin{frame: more}) {
		if o.frame != nil && !slices.Contains(frames, o.frame) {
			frames = append(frames, o.frame)
		}
	}
	g := &groups{node: map[string]int{}}
	if len(from) == 0 {
		return g, nil // nothing to be related to
	}
	texts := map[string]string{} // one of each that differ after normalizing
	write := func(record, text string) {
		norm := rawdata.Norm(text)
		if _, ok := texts[norm]; !ok {
			texts[norm] = text
		}
		g.join(g.add(aRecord+record), g.add(aText+norm))
	}
	for _, f := range frames {
		for _, x := range f.Items {
			i := g.add(aRecord + x.Record)
			if x.Account != "" {
				g.join(i, g.add(anAccount+x.Source+"\x00"+x.Account))
			}
			if x.Original != "" {
				g.join(i, g.add(aRecord+x.Original))
			}
			if x.Missing == "" {
				write(x.Record, x.Text)
			}
		}
	}
	for _, o := range from {
		g.add(aRecord + o.record)
		if o.text != "" {
			write(o.record, o.text)
		}
	}
	ids, err := r.IDs("template")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		o, err := r.Latest("template", id)
		if err != nil {
			return nil, err
		}
		shared, err := r.sharedIn(o.Ref)
		if err != nil {
			return nil, err
		}
		for template, records := range shared {
			for _, record := range records {
				g.join(g.add(aRecord+record), g.add(aTemplate+template))
			}
		}
	}
	alike(texts, func(a, b string) {
		if x, y := g.root(g.node[aText+a]), g.root(g.node[aText+b]); x != y && rawdata.Sim(texts[a], texts[b]) >= near {
			g.join(x, y)
		}
	})
	return g, nil
}

// near is the similarity from which on two texts are the same content. The
// search below has it as a fraction.
const near = 0.8

const piece = 5 // characters, as in rawdata.Sim

// alike finds the pairs of texts that can be near each other, without comparing
// all of them. Of two sets of n and m pieces that are near, the larger one has
// at most n/0.8 of them, and their rarest n-0.8n+1 and m-0.8m+1 have one in
// common. Whether a pair is near is for the caller to decide.
func alike(texts map[string]string, pair func(a, b string)) {
	type entry struct {
		norm   string
		pieces []string
	}
	list, often := []entry{}, map[string]int{}
	for norm := range texts {
		runes, seen := []rune(norm), map[string]bool{}
		for i := range max(0, len(runes)-piece+1) {
			seen[string(runes[i:i+piece])] = true
		}
		if len(seen) == 0 {
			continue // too short to be near anything but itself
		}
		e := entry{norm: norm}
		for p := range seen {
			e.pieces = append(e.pieces, p)
			often[p]++
		}
		list = append(list, e)
	}
	slices.SortFunc(list, func(a, b entry) int { return cmp.Or(len(a.pieces)-len(b.pieces), strings.Compare(a.norm, b.norm)) })
	with := map[string][]int{}
	for i, e := range list {
		slices.SortFunc(e.pieces, func(a, b string) int { return cmp.Or(often[a]-often[b], strings.Compare(a, b)) })
		n, met := len(e.pieces), map[int]bool{}
		least := (4*n + 4) / 5
		for _, p := range e.pieces[:n-least+1] {
			for _, j := range with[p] {
				if !met[j] && len(list[j].pieces) >= least {
					met[j] = true
					pair(list[j].norm, e.norm)
				}
			}
			with[p] = append(with[p], i)
		}
		list[i].pieces = e.pieces
	}
}

// origin is a record that something in the study was made from.
type origin struct {
	record string
	text   string
	frame  *Frame // nil when a rule names a record without a dataset
	item   *Item
	reason string
	set    string // the case set that has it
	dark   bool   // that is a check set which nobody has opened
}

// Reasons why a record is no longer independent of the work on a study.
const (
	usedInDefinition = "used_in_definition"
	usedByRule       = "used_by_rule"
	inOtherSet       = "in_other_set"
	sameGroup        = "same_group" // as a record with one of the reasons above
	tooClose         = "time_not_isolated"
	timeMissing      = "event_time_missing"
	reserved         = "reserved" // for a check set, which is all that is said
)

// used is everything in a study that a new set must not share records with.
type used struct {
	origins []origin
	sets    []*drawn
}

func (u *used) add(f *Frame, x *Item, o origin) {
	o.frame, o.item, o.record = f, x, x.Record
	u.origins = append(u.origins, o)
}

// used collects the examples of all definitions, what the rules came from and
// the cases of all sets but one.
func (r *Reader) used(except string) (*used, error) {
	out := &used{}
	ids, err := r.IDs("definition")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		_, list, err := versions[Definition](r, "definition", id)
		if err != nil {
			return nil, err
		}
		for _, d := range list {
			for _, e := range d.Examples {
				f, err := r.Frame(e.Dataset)
				if err != nil {
					return nil, err
				}
				x, err := f.Item(e.Item)
				if err != nil {
					return nil, refs.ErrDamaged
				}
				out.add(f, x, origin{reason: usedInDefinition})
			}
		}
	}
	if r.store.Rules == nil {
		return nil, refuse("rule_origins_unknown")
	}
	list, err := r.store.Rules.Used(r.Study)
	if err != nil {
		return nil, err
	}
	if err = r.pointed(list, out); err != nil {
		return nil, err
	}
	if ids, err = r.IDs("coding_set"); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if id == except {
			continue
		}
		d, err := r.drawn(id)
		if err != nil {
			return nil, err
		}
		out.sets = append(out.sets, d)
		for _, c := range d.Items {
			x, err := d.frame.Item(c.Item)
			if err != nil {
				return nil, refs.ErrDamaged
			}
			out.add(d.frame, x, origin{reason: inOtherSet, set: id, dark: d.dark()})
		}
	}
	return out, nil
}

// pointed adds the records behind references to judgments or raw data.
func (r *Reader) pointed(list []refs.Ref, out *used) error {
	for _, ref := range list {
		switch ref.Kind {
		case "judgment_event":
			f, events, err := r.events(ref)
			if err != nil {
				return err
			}
			for _, e := range events {
				if x := f.at[e.Item]; x != nil {
					out.add(f, x, origin{reason: usedByRule})
				}
			}
		case "record":
			t, err := load[rawdata.Text](r, "record", ref)
			if err != nil {
				return err
			}
			out.origins = append(out.origins, origin{record: t.Record, text: t.Text, reason: usedByRule})
		case "capture":
			c, err := load[rawdata.Capture](r, "capture", ref)
			if err != nil {
				return err
			}
			out.origins = append(out.origins, origin{record: c.Record, reason: usedByRule})
		default:
			return refs.ErrKind
		}
	}
	return nil
}
