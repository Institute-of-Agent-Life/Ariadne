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
	g := &groups{node: map[string]int{}}
	if len(from) == 0 {
		return g, nil // nothing to be related to
	}
	frames := []*Frame{}
	if more != nil {
		frames = append(frames, more)
	}
	for _, o := range from {
		for _, f := range o.frames {
			if !slices.Contains(frames, f) {
				frames = append(frames, f)
			}
		}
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
		shared, err := r.Repeated(o.Ref)
		if err != nil {
			return nil, err
		}
		for template, records := range shared.Records {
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

// having lists the groups of some records.
func (g *groups) having(from []origin) map[int]bool {
	out := map[int]bool{}
	for _, o := range from {
		if i := g.of(o.record); i >= 0 {
			out[i] = true
		}
	}
	return out
}

// origin is a record that something in the study was made from.
type origin struct {
	edition
	capture refs.Ref // empty when a rule names a version, which is every capture of it
	when    []moment // never empty, and not only of this origin
	frames  []*Frame // the datasets that show it
	shown   *view    // all that they show of the version, if a rule names it
	text    string   // when no dataset has to show it
	reason  string
	by      *drawn // the set that has it
	overlap bool   // see Overlap
}

func (o origin) dark() bool { return o.by != nil && o.by.dark() }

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
	frames  []*Frame // of all datasets, if a rule names something
	sets    []*drawn
	own     []origin        // the cases of the set that is left out
	certain map[string]bool // the records that a set was certain to draw
}

func (u *used) add(f *Frame, x *Item, o origin) {
	o.edition, o.capture = edition{x.Record, x.Version}, x.Capture
	o.when, o.frames = []moment{momentOf(x.EventAt)}, []*Frame{f}
	u.origins = append(u.origins, o)
}

// used collects the examples of all definitions, what the rules came from and
// the cases of all sets but one, of which only what it lost counts. A set for
// development was shown each time it was drawn, so it counts with all that it
// ever had.
func (r *Reader) used(except string) (*used, error) {
	out := &used{certain: map[string]bool{}}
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
	list, err := r.store.Rules.Used(r.Published())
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
		d, err := r.drawn(id)
		if err != nil {
			return nil, err
		}
		sure, err := r.cases(d)
		if err != nil {
			return nil, err
		}
		given := d.given
		if id == except {
			own := &used{}
			for _, x := range d.ever {
				if own.add(d.frame, x, origin{reason: inOtherSet, by: d}); d.burned[x.ID] {
					given = append(given, x)
				}
			}
			out.own = own.origins
		} else {
			out.sets = append(out.sets, d)
			for _, record := range sure {
				out.certain[record] = true
			}
			for _, x := range d.ever {
				c, _ := d.chosen(x.ID)
				out.add(d.frame, x, origin{reason: inOtherSet, by: d, overlap: c.Via == Overlap})
			}
		}
		for _, x := range given {
			out.add(d.frame, x, origin{reason: inOtherSet, by: d})
		}
	}
	return out, nil
}

// cases finds what a set has, and what it had in earlier draws as far as that
// counts: everything for development, which saw it, and of a check set what it
// lost. It returns the records that were certain to be drawn.
func (r *Reader) cases(d *drawn) (sure []string, err error) {
	d.ever, d.given, d.made = []*Item{}, []*Item{}, []string{}
	_, all, err := versions[Set](r, "coding_set", d.id)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i := len(all) - 1; i >= 0; i-- { // from the last draw on
		sha := all[i].DrawSHA256
		if slices.Contains(d.made, sha) {
			continue
		}
		x, err := reveal[Draw](r, sha)
		if err != nil {
			return nil, err
		}
		to, ids := &d.ever, x.ids()
		if d.set.Role == Check && sha != d.set.DrawSHA256 {
			lost, err := r.losses(d.log, sha)
			if err != nil {
				return nil, err
			}
			to, ids = &d.given, []string{}
			for _, loss := range lost {
				ids = append(ids, loss.Items...)
			}
		}
		if len(ids) == 0 {
			continue
		}
		d.made = append(d.made, sha)
		for _, id := range ids {
			item, err := d.frame.Item(id)
			if err != nil {
				return nil, refs.ErrDamaged
			}
			if c, ok := x.chosen(id); ok && to == &d.ever && c.certain() {
				sure = append(sure, item.Record)
			}
			if !seen[id] {
				seen[id], *to = true, append(*to, item)
			}
		}
	}
	return sure, nil
}

// pointed adds the records behind references to judgments or raw data. What the
// datasets show of them says more than their words: when it was, and whose.
func (r *Reader) pointed(list []refs.Ref, out *used) error {
	views := map[edition]*view{}
	for _, ref := range list {
		o := origin{reason: usedByRule}
		switch ref.Kind {
		case "judgment_event":
			f, x, err := r.about(ref)
			if err != nil {
				return err
			}
			if x != nil {
				out.add(f, x, o)
			}
			continue
		case "record":
			t, err := load[rawdata.Text](r, "record", ref)
			if err != nil {
				return err
			}
			o.edition, o.text = edition{t.Record, t.Version}, t.Text
		case "capture":
			c, err := load[rawdata.Capture](r, "capture", ref)
			if err != nil {
				return err
			}
			o.edition, o.capture = edition{c.Record, c.Version}, ref
		default:
			return refs.ErrKind
		}
		var err error
		if out.frames == nil {
			if out.frames, err = r.frames(); err != nil {
				return err
			}
		}
		if views[o.edition] == nil {
			views[o.edition] = look(out.frames, o.edition)
		}
		o.shown = views[o.edition]
		if o.frames, o.when = o.shown.of(o.capture); len(o.frames) == 0 && ref.Kind == "capture" {
			if o.text, err = r.textOf(ref); err != nil {
				return err
			}
		}
		out.origins = append(out.origins, o)
	}
	return nil
}

// about finds the item of an event, if it is about one.
func (r *Reader) about(ref refs.Ref) (*Frame, *Item, error) {
	if ref.Study != r.Study {
		return nil, nil, refs.ErrStudy
	}
	l, e, err := r.event(ref.ID)
	if err != nil {
		return nil, nil, err
	}
	if l.ref(e) != ref {
		return nil, nil, refs.ErrDigest
	}
	f, err := r.Frame(l.Dataset)
	if err != nil {
		return nil, nil, err
	}
	return f, f.at[e.Item], nil
}

func (r *Reader) frames() ([]*Frame, error) {
	out := []*Frame{}
	err := r.eachDataset(func(ref refs.Ref) error {
		f, err := r.Frame(ref)
		out = append(out, f)
		return err
	})
	return out, err
}
