package measure

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Kinds of sources of labels.
const (
	Judged = "judgments" // of the researcher, in a set or in none
	Ran    = "rules"     // what one run of a ruleset gave
)

// Source is where the labels of a layer come from.
type Source struct {
	Kind string    `json:"kind"`
	Set  *refs.Ref `json:"set,omitempty"`
	Run  *refs.Ref `json:"run,omitempty"`
}

// Mapping says which label of one definition is which of another. Whoever gives
// it answers for the two being the same.
type Mapping struct {
	From   refs.Ref          `json:"from"`
	Map    []ruleset.Renamed `json:"map"`
	Reason string            `json:"reason"`
}

// name is what a label is called after the mapping, if it says so.
func (m *Mapping) name(label string) string {
	for _, x := range m.Map {
		if x.From == label {
			return x.To
		}
	}
	return ""
}

type LabelMap struct {
	Mapping
	By refs.Actor `json:"by"`
}

// Layer is what a dataset was labelled as under one version of a definition. The
// log is fixed by its last line and a digest of all until then, and the labels
// themselves by theirs.
type Layer struct {
	Definition   refs.Ref  `json:"definition"`
	UptoSeq      int       `json:"upto_seq"`
	PrefixSHA256 string    `json:"prefix_sha256"`
	Sources      []Source  `json:"sources"`
	LabelMap     *LabelMap `json:"label_map"`
	LabelsSHA256 string    `json:"labels_sha256"`
	// LeftOut are items that are labelled now, but not by one of the sources.
	LeftOut []string `json:"left_out"`
	// Unmapped are items whose labels the definition does not allow after the
	// mapping.
	Unmapped []string `json:"unmapped"`
	// Rulesets are those of the runs among the sources.
	Rulesets []refs.Ref `json:"rulesets"`
}

// same says that two layers hold the same labels, whatever was added to the log
// between them.
func (l Layer) same(o Layer) bool {
	return l.Definition == o.Definition && l.LabelsSHA256 == o.LabelsSHA256
}

// Coding is a snapshot of the labels of a dataset with a layer for each version of
// a definition. A layer can be older than the version, which was made after LastSeq.
type Coding struct {
	Schema  string   `json:"schema"`
	Dataset refs.Ref `json:"dataset"`
	LastSeq int      `json:"last_seq"`
	Layers  []Layer  `json:"layers"`
}

func (c *Coding) layer(definition refs.Ref) *Layer {
	for i := range c.Layers {
		if c.Layers[i].Definition == definition {
			return &c.Layers[i]
		}
	}
	return nil
}

type LayerRequest struct {
	Definition refs.Ref `json:"definition"`
	Sources    []Source `json:"sources"`
	LabelMap   *Mapping `json:"label_map"`
}

// CodingRequest takes a snapshot of the labels as they stand after LastSeq, which
// is the last line that the researcher has seen. A new version keeps the layers
// that it does not name.
type CodingRequest struct {
	library.Head
	Dataset refs.Ref       `json:"dataset"`
	LastSeq int            `json:"last_seq"`
	Layers  []LayerRequest `json:"layers"`
}

// label is the state of an item in a snapshot. From is the event that gave it and
// Set where the researcher judged it. Mapped says that it was judged under the
// definition of the mapping.
type label struct {
	coding.State
	origin
	Mapped bool `json:"mapped"`
}

type origin struct {
	From string    `json:"from"`
	Set  *refs.Ref `json:"set"`
	rule *refs.Ref // whose label it is, as State.Rule
}

// settled is what the researcher said of a merged group whose members differ.
type settled struct {
	Event string `json:"event"`
	Item  string `json:"item"`
	coding.Resolution
}

type labels struct {
	Schema     string    `json:"schema"`
	Definition refs.Ref  `json:"definition"`
	States     []label   `json:"states"`
	Groups     []settled `json:"groups"`
}

// snapshot is a version, which names the items that no label fits.
type snapshot struct {
	refs.Object
	says []ruleset.Sighting
}

func (x *snapshot) told() []ruleset.Sighting { return x.says }

// trace finds the rules that gave those items their labels.
func (x *snapshot) trace(r *Reader) error {
	c, err := refs.Read[Coding](x.Object)
	if err != nil {
		return err
	}
	log, err := r.Log(c.Dataset)
	if err != nil {
		return err
	}
	for i := range c.Layers {
		l, by, items := &c.Layers[i], map[string]*label{}, map[string]bool{}
		from, err := origins(log, l.UptoSeq)
		if err != nil {
			return err
		}
		for _, item := range l.Unmapped {
			by[item], items[item] = &label{State: coding.State{Rule: from[coding.Key{Item: item, Definition: l.LabelMap.From}].rule}}, true
		}
		x.says = append(x.says, l.told(c.Dataset, by, items)...)
	}
	return nil
}

// SaveCoding takes a snapshot. The labels of each layer lie beside it, under the
// digest that it names.
func (s *Store) SaveCoding(study refs.Study, by refs.Actor, q CodingRequest) (refs.Object, error) {
	x := &snapshot{}
	var err error
	if x.Object, err = s.snap(study, by, q); err == nil {
		err = s.Read(study, x.trace)
	}
	if x, err = show(s, study, by, x, err); err != nil {
		return refs.Object{}, err
	}
	return x.Object, nil
}

func (s *Store) snap(study refs.Study, by refs.Actor, q CodingRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if done, ok, err := s.Journal.Answered(s.request(study, by, q.RequestID, "coding", q)); err != nil {
		return refs.Object{}, err
	} else if ok {
		return sole(done, "coding")
	}
	var files [][]byte
	err := s.Read(study, func(r *Reader) (err error) { _, files, err = r.freeze(q, by); return err })
	for _, b := range files {
		if err == nil {
			_, err = s.keep(study, b)
		}
	}
	if err != nil {
		return refs.Object{}, err
	}
	// Whoever wrote to the log since is found out, because it is longer now.
	return s.put(study, by, q.Head, "coding", q, func(r *Reader, tx *refs.Tx) (any, error) {
		x, _, err := r.freeze(q, tx.By())
		return x, err
	})
}

func (r *Reader) freeze(q CodingRequest, by refs.Actor) (Coding, [][]byte, error) {
	out := Coding{Schema: "ariadne.coding/v1", Dataset: q.Dataset, LastSeq: q.LastSeq, Layers: []Layer{}}
	f, err := r.Frame(q.Dataset)
	if err != nil {
		return out, nil, err
	}
	log, err := r.Log(q.Dataset)
	if err != nil {
		return out, nil, err
	}
	if log.Last != q.LastSeq {
		return out, nil, &coding.Outdated{LastSeq: log.Last}
	}
	if q.BaseVersion > 0 {
		if err = r.intact("coding", q.ID); err != nil {
			return out, nil, err
		}
		o, err := r.Version("coding", q.ID, q.BaseVersion)
		if err != nil {
			return out, nil, err
		}
		old, err := refs.Read[Coding](o)
		if err != nil {
			return out, nil, err
		}
		if old.Dataset != q.Dataset {
			return out, nil, invalid("dataset")
		}
		out.Layers = old.Layers
	}
	if len(q.Layers) == 0 {
		return out, nil, invalid("layers")
	}
	prefix, err := r.prefix(q.Dataset, log.Last)
	if err != nil {
		return out, nil, err
	}
	from, err := origins(log, log.Last)
	if err != nil {
		return out, nil, err
	}
	files, named := [][]byte{}, map[refs.Ref]bool{}
	for _, x := range q.Layers {
		if named[x.Definition] {
			return out, nil, invalid("layers")
		}
		named[x.Definition] = true
		l := Layer{Definition: x.Definition, UptoSeq: log.Last, PrefixSHA256: prefix, Sources: list(x.Sources),
			LeftOut: []string{}, Unmapped: []string{}, Rulesets: []refs.Ref{}}
		if x.LabelMap != nil {
			l.LabelMap = &LabelMap{*x.LabelMap, by}
		}
		b, err := r.fill(&l, f, log, from)
		if err != nil {
			return out, nil, err
		}
		files = append(files, b)
		if i := slices.IndexFunc(out.Layers, func(o Layer) bool { return o.Definition == l.Definition }); i >= 0 {
			out.Layers[i] = l
		} else {
			out.Layers = append(out.Layers, l)
		}
	}
	for i := range out.Layers {
		if !named[out.Layers[i].Definition] { // an old one, which may have lost its labels
			if _, err = r.store.labels(r.Study, &out.Layers[i]); err != nil {
				return out, nil, err
			}
		}
	}
	return out, files, nil
}

// prefix is the digest of the log of a dataset until a line.
func (r *Reader) prefix(dataset refs.Ref, upto int) (string, error) {
	lines, err := r.Lines("coding_log", dataset.ID)
	if err != nil {
		return "", err
	}
	if upto < 0 || upto > len(lines) {
		return "", refs.ErrNotFound
	}
	var b bytes.Buffer
	for _, line := range lines[:upto] {
		b.Write(line)
		b.WriteByte('\n')
	}
	return fs.Hash(b.Bytes()), nil
}

// origins finds the judgment that each state goes back to, as it was after some line of
// the log. Locking an item changes its state, but not who judged it.
func origins(log *coding.Log, upto int) (map[coding.Key]origin, error) {
	out := map[coding.Key]origin{}
	for _, e := range log.Events {
		if e.Seq > upto || !one(e.Type, coding.JudgedEvent, coding.ReturnedEvent, coding.AppliedEvent) {
			continue
		}
		var x struct {
			Definition refs.Ref  `json:"definition"`
			Ruleset    *refs.Ref `json:"ruleset"`
		}
		if json.Unmarshal(e.Body, &x) != nil {
			return nil, refs.ErrDamaged
		}
		if e.Type != coding.AppliedEvent { // it took a label of the rules back
			x.Ruleset = nil
		}
		out[coding.Key{Item: e.Item, Definition: x.Definition}] = origin{e.ID, e.Set, x.Ruleset}
	}
	return out, nil
}

// fill writes the labels of a layer: those under its own definition, and of all
// other items those that the mapping translates.
func (r *Reader) fill(l *Layer, f *coding.Frame, log *coding.Log, from map[coding.Key]origin) ([]byte, error) {
	d, err := r.Definition(l.Definition)
	if err != nil {
		return nil, err
	}
	under := []refs.Ref{l.Definition}
	if l.LabelMap != nil {
		if err = r.mappable(l, &d); err != nil {
			return nil, err
		}
		under = append(under, l.LabelMap.From)
	}
	covers, err := r.covering(l, f.Dataset, under)
	if err != nil {
		return nil, err
	}
	out := labels{Schema: "ariadne.labels/v1", Definition: l.Definition, States: []label{}, Groups: []settled{}}
	missing, by := []string{}, map[string]*label{}
	for _, x := range f.Items {
		left := false
		for _, definition := range under {
			old := log.State(x.ID, definition)
			if old == nil {
				continue
			}
			if !covers(old, from[old.Key].Set) {
				left = true
				continue
			}
			s := label{State: *old, origin: from[old.Key]}
			if definition != l.Definition {
				ok, unnamed := s.translate(l, &d, x)
				if missing = append(missing, unnamed...); len(unnamed) > 0 {
					by[x.ID] = &s
				}
				if !ok {
					l.Unmapped = append(l.Unmapped, x.ID)
					break
				}
			}
			out.States, left = append(out.States, s), false
			break
		}
		if left {
			l.LeftOut = append(l.LeftOut, x.ID)
		}
	}
	if slices.Sort(missing); len(missing) > 0 {
		items := map[string]bool{}
		for item := range by {
			items[item] = true
		}
		return nil, &telling{refuse(slices.Compact(missing)...), l.told(f.Dataset, by, items)}
	}
	for _, e := range log.Events {
		var x coding.Resolution
		if e.Type != coding.ResolvedEvent {
			continue
		}
		if err = fs.Decode(e.Body, &x); err != nil {
			return nil, err
		}
		if x.Definition == l.Definition {
			out.Groups = append(out.Groups, settled{e.ID, e.Item, x})
		}
	}
	b, err := json.Marshal(out)
	l.LabelsSHA256 = fs.Hash(b)
	return b, err
}

// covering tells whether a state comes from one of the sources.
func (r *Reader) covering(l *Layer, dataset refs.Ref, under []refs.Ref) (func(*coding.State, *refs.Ref) bool, error) {
	sets, rules, loose := map[string]bool{}, map[refs.Ref]bool{}, false
	for _, x := range l.Sources {
		switch {
		case x.Kind == Judged && x.Run == nil && x.Set == nil && !loose:
			loose = true
		case x.Kind == Judged && x.Run == nil && x.Set != nil && !sets[x.Set.ID]:
			set, err := load[coding.Set](r, "coding_set", *x.Set)
			if err != nil {
				return nil, err
			}
			if set.Dataset != dataset {
				return nil, refuse("other_dataset")
			}
			sets[x.Set.ID] = true
		case x.Kind == Ran && x.Set == nil && x.Run != nil:
			run, err := load[ruleset.Run](r, "rule_run", *x.Run)
			if err != nil {
				return nil, err
			}
			if run.Dataset != dataset {
				return nil, refuse("other_dataset")
			}
			if rules[run.Ruleset] || !slices.Contains(under, run.Definition) {
				return nil, invalid("sources")
			}
			rules[run.Ruleset], l.Rulesets = true, append(l.Rulesets, run.Ruleset)
		default:
			return nil, invalid("sources")
		}
	}
	if len(l.Sources) == 0 {
		return nil, invalid("sources")
	}
	return func(x *coding.State, set *refs.Ref) bool {
		switch {
		case x.Rule != nil:
			return rules[*x.Rule]
		case set != nil:
			return sets[set.ID]
		}
		return loose
	}, nil
}

func (r *Reader) mappable(l *Layer, d *coding.Definition) error {
	m := l.LabelMap
	from, err := r.Definition(m.From)
	if err != nil {
		return err
	}
	known := func(d *coding.Definition, label string) bool {
		return slices.ContainsFunc(d.Labels, func(l coding.Label) bool { return l.ID == label })
	}
	if m.From == l.Definition || len(m.Map) == 0 {
		return invalid("label_map")
	}
	named := map[string]bool{}
	for _, x := range m.Map {
		if named[x.From] || !known(&from, x.From) || !known(d, x.To) {
			return invalid("label_map")
		}
		named[x.From] = true
	}
	if blank(m.Reason) {
		return refuse("reason_missing")
	}
	return nil
}

// translate gives the labels their other names. The definition can still say no
// to them, and then somebody has to judge the item anew.
func (s *label) translate(l *Layer, d *coding.Definition, x *coding.Item) (ok bool, unnamed []string) {
	s.Mapped, s.Definition = true, l.Definition
	if s.Labels == nil {
		return len(d.Judgeable(x)) == 0, nil
	}
	claims := coding.Labels{}
	for _, c := range s.Labels {
		to := l.LabelMap.name(c.Label)
		if to == "" {
			unnamed = append(unnamed, "mapping_missing:"+c.Label)
			continue
		}
		if c.Label = to; !d.Roles {
			c.Roles = nil
		}
		if i := slices.IndexFunc(claims, func(o coding.LabelClaim) bool { return o.Label == to }); i < 0 {
			claims = append(claims, c)
		}
	}
	s.Labels = claims
	return coding.ValidateLabels(d, x, claims) == nil, unnamed
}

// labels reads what a layer holds.
func (s *Store) labels(study refs.Study, l *Layer) (*labels, error) {
	b, err := s.kept(study, l.LabelsSHA256)
	if err != nil {
		return nil, err
	}
	out := &labels{}
	return out, fs.Decode(b, out)
}
