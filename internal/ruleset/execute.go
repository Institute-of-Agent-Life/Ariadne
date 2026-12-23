package ruleset

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Run is what an approved version did to a dataset. A version runs on a dataset
// once, so this is one batch: what is sampled, explained and counted refers to it.
type Run struct {
	Schema     string    `json:"schema"`
	Ruleset    refs.Ref  `json:"ruleset"`
	Dataset    refs.Ref  `json:"dataset"`
	Definition refs.Ref  `json:"definition"`
	Mapping    *Stated   `json:"mapping"`
	Scopes     []Scope   `json:"scopes"` // of all approvals
	Templates  *refs.Ref `json:"templates"`
	Scripts    []Receipt `json:"scripts"`
	// EffectSeq is the approval that this rests on, and SourceSeq that of the study
	// that the ruleset is from.
	EffectSeq    int          `json:"effect_seq"`
	SourceSeq    int          `json:"source_seq"`
	Denominators Denominators `json:"denominators"`
	Shares       Shares       `json:"shares"`
	Near         []string     `json:"near"` // hits that have a near miss in their group
	Execution
	By refs.Actor `json:"by"`
	At time.Time  `json:"at"`
}

type RunRequest struct {
	RequestID string    `json:"request_id"`
	Ruleset   refs.Ref  `json:"ruleset"`
	Dataset   refs.Ref  `json:"dataset"`
	Templates *refs.Ref `json:"templates"`
	Jobs      []string  `json:"jobs"`
}

// Batch is a run as it stands now. Before says that the ruleset was withdrawn
// after the run was decided, so its labels wait for the word of this study.
type Batch struct {
	Ref    refs.Ref       `json:"ref"`
	Before bool           `json:"before_withdrawal"`
	Note   string         `json:"note"`
	Steps  []Stage        `json:"steps"`
	Counts map[string]int `json:"counts"`
	Denominators
}

const beforeWithdrawal = "撤回前已处理"

var errRan = errors.New("这一批已经执行过")

func batchID(ruleset, dataset refs.Ref) (string, error) { return key("run", ruleset, dataset) }

// Run labels the items of a dataset that an approved ruleset applies to, and
// writes down where every other item ended. The same batch is not run again.
func (s *Store) Run(study refs.Study, by refs.Actor, q RunRequest) (Batch, error) {
	if err := s.run(study, by, q); err != nil && !errors.Is(err, errRan) {
		return Batch{}, err
	}
	var out Batch
	err := s.Read(study, []refs.Study{q.Ruleset.Study}, func(r *Reader) (err error) { out, err = r.Batch(q.Ruleset, q.Dataset); return err })
	return out, err
}

func (s *Store) run(study refs.Study, by refs.Actor, q RunRequest) error {
	beside := []refs.Study{q.Ruleset.Study}
	if _, known, err := s.answered(study, by, q.RequestID, "rule_run", q, beside); err != nil || known {
		return err
	}
	receipts, err := s.receipts(q.Jobs)
	if err != nil {
		return err
	}
	_, err = s.write(study, by, q.RequestID, "rule_run", q, beside, func(r *Reader, tx *refs.Tx) error {
		id, err := batchID(q.Ruleset, q.Dataset)
		if err != nil {
			return err
		}
		if _, err = r.Latest("rule_run", id); err == nil {
			return errRan
		} else if !isMissing(err) {
			return err
		}
		return r.execute(tx, id, q, receipts)
	})
	return err
}

func (r *Reader) execute(tx *refs.Tx, id string, q RunRequest, receipts []Receipt) error {
	own, err := r.inForce(q.Ruleset)
	if err != nil {
		return err
	}
	source, err := r.force(q.Ruleset.Study, q.Ruleset)
	if err != nil {
		return err
	}
	last := own[len(own)-1]
	x := Run{Schema: "ariadne.rule-run/v1", Ruleset: q.Ruleset, Dataset: q.Dataset, Mapping: last.Approval.Mapping, Scopes: []Scope{}, Templates: q.Templates,
		Scripts: receipts, EffectSeq: last.Seq, SourceSeq: source.approvals[len(source.approvals)-1].Seq, By: tx.By(), At: tx.At()}
	for _, e := range own {
		x.Scopes = append(x.Scopes, e.Approval.Scope)
	}
	scripts, err := r.accepted(q.Ruleset, q.Dataset, receipts)
	if err != nil {
		return err
	}
	with := setup{Templates: q.Templates, Scopes: x.Scopes, Scripts: scripts}
	if x.Mapping != nil {
		with.Mapping = &x.Mapping.Mapping
	}
	m, err := r.machine(q.Ruleset, q.Dataset, with)
	if err != nil {
		return err
	}
	if err = previewed(own, q.Dataset, q.Templates, receipts); err != nil {
		return err
	}
	done := m.run(m.set.Steps)
	x.Definition, x.Denominators, x.Shares, x.Near = m.target, done.denominators(), m.shares(done), m.beside(done)
	list := []coding.Outcome{}
	for i := range done.Items {
		p := &done.Items[i]
		if p.Destination != Applied {
			continue
		}
		o := coding.Outcome{Item: p.Item, Claims: p.Labels}
		if old := m.log.State(p.Item, m.target); old != nil {
			o.Prev = old.Seq
		}
		list = append(list, o)
	}
	x.Execution = *done
	if len(list) > 0 {
		if err = r.Apply(tx, q.Dataset, m.target, q.Ruleset, list); err != nil {
			return err
		}
	}
	_, err = tx.Put("rule_run", id, 0, x)
	return err
}

// batch reads a run.
func (r *Reader) batch(ruleset, dataset refs.Ref) (refs.Ref, *Run, error) {
	id, err := batchID(ruleset, dataset)
	if err != nil {
		return refs.Ref{}, nil, err
	}
	o, err := r.Latest("rule_run", id)
	if err != nil {
		return refs.Ref{}, nil, err
	}
	x, err := refs.Read[Run](o)
	if err == nil && (x.Ruleset != ruleset || x.Dataset != dataset) {
		err = refs.ErrDamaged
	}
	return o.Ref, &x, err
}

// Batch shows a run without its items.
func (r *Reader) Batch(ruleset, dataset refs.Ref) (Batch, error) {
	ref, x, err := r.batch(ruleset, dataset)
	if err != nil {
		return Batch{}, err
	}
	out := Batch{Ref: ref, Steps: x.Steps, Counts: x.Counts, Denominators: x.Denominators}
	own, err := r.force(r.Study, ruleset)
	if err != nil {
		return out, err
	}
	source, err := r.force(ruleset.Study, ruleset)
	if err == nil && (own.withdrawn != nil || source.withdrawn != nil) {
		out.Before, out.Note = true, beforeWithdrawal
	}
	return out, err
}

// Denominators are those of a dataset under a ruleset. As long as the ruleset did
// not run on it, which takes an approval, it leaves nothing out, and no more so
// once the study has taken back what a withdrawn one did.
func (r *Reader) Denominators(ruleset, dataset refs.Ref) (Denominators, error) {
	f, err := r.Frame(dataset)
	if err != nil {
		return Denominators{}, err
	}
	all := Denominators{len(f.Items), len(f.Items)}
	_, x, err := r.batch(ruleset, dataset)
	if isMissing(err) {
		return all, nil
	}
	if err != nil {
		return Denominators{}, err
	}
	_, last, err := r.adoption(ruleset)
	if isMissing(err) {
		err = refs.ErrDamaged // nothing runs without one
	}
	if err != nil || last.Decision == AcceptCorrection {
		return all, err
	}
	return x.Denominators, nil
}

// Queued is an item of a run with what the rules made of it then, and what it is
// now, null if it is nothing yet.
type Queued struct {
	Place
	Now *Old `json:"now"`
}

// Queue shows the items of a run that ended in one place.
func (s *Store) Queue(study refs.Study, by refs.Actor, ruleset, dataset refs.Ref, destination string) (out []Queued, err error) {
	if !one(destination, destinations...) {
		return nil, invalid("destination")
	}
	err = s.show(study, by, []refs.Study{ruleset.Study}, func(r *Reader) (answer, error) {
		_, x, err := r.batch(ruleset, dataset)
		if err != nil {
			return answer{}, err
		}
		l, err := r.Log(dataset)
		if err != nil {
			return answer{}, err
		}
		out = []Queued{}
		see := answer{dataset, x.Definition, ruleset, []string{}}
		for _, p := range x.Items {
			if p.Destination != destination {
				continue
			}
			if p.told(x.Steps) {
				see.items = append(see.items, p.Item)
			}
			out = append(out, Queued{p, before(l.State(p.Item, x.Definition))})
		}
		return see, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Basis is all that the labels of a run rest on, so that whoever measures with them
// can tell what they were made from.
type Basis struct {
	Rules    []refs.Ref `json:"rules"`
	Origins  []refs.Ref `json:"origins"` // the judgments that the rules came from
	MadeFrom []refs.Ref `json:"made_from"`
	Mapping  *Stated    `json:"mapping"`
}

// Basis needs the study of the ruleset beside its own.
func (r *Reader) Basis(ruleset, dataset refs.Ref) (Basis, error) {
	_, x, err := r.batch(ruleset, dataset)
	if err != nil {
		return Basis{}, err
	}
	set, err := load[Ruleset](r, "ruleset", ruleset)
	if err != nil {
		return Basis{}, err
	}
	out := Basis{Rules: []refs.Ref{}, Origins: []refs.Ref{}, MadeFrom: []refs.Ref{}, Mapping: x.Mapping}
	add := func(to *[]refs.Ref, list []refs.Ref) {
		for _, ref := range list {
			if !slices.Contains(*to, ref) {
				*to = append(*to, ref)
			}
		}
	}
	for _, s := range set.Steps {
		if s.Rule == nil {
			continue
		}
		rule, err := load[Rule](r, "rule", *s.Rule)
		if err != nil {
			return Basis{}, err
		}
		out.Rules = append(out.Rules, *s.Rule)
		add(&out.Origins, rule.Origin.Judgments)
		add(&out.MadeFrom, rule.MadeFrom)
	}
	return out, nil
}

// SwapRequest asks what would change if two steps, counted from one, changed their
// places.
type SwapRequest struct {
	Question
	I int `json:"i"`
	J int `json:"j"`
}

// Swapped compares two orders of the same steps. Equal numbers can hide different
// items, so all that differ are listed.
type Swapped struct {
	First    int       `json:"first"` // step that lets different items through, or zero
	At       []string  `json:"at"`    // the items in which it differs
	Original []Listed  `json:"original"`
	Swapped  []Listed  `json:"swapped"`
	Changed  []Changed `json:"changed"`
	Same     bool      `json:"same"`
}

// Listed are the items that came to a step and those that went on.
type Listed struct {
	Step string   `json:"step"`
	In   []string `json:"in"`
	Out  []string `json:"out"`
}

// Changed is an item that ends differently.
type Changed struct {
	Item     string `json:"item"`
	Original Answer `json:"original"`
	Swapped  Answer `json:"swapped"`
}

func (s *Store) Swap(study refs.Study, by refs.Actor, q SwapRequest) (out *Swapped, err error) {
	receipts, err := s.receipts(q.Jobs)
	if err != nil {
		return nil, err
	}
	err = s.show(study, by, q.beside(), func(r *Reader) (answer, error) {
		m, _, err := r.posed(&q.Question, receipts)
		if err != nil {
			return answer{}, err
		}
		if n := len(m.set.Steps); q.I < 1 || q.J < 1 || q.I > n || q.J > n || q.I == q.J {
			return answer{}, invalid("steps")
		}
		see := answer{q.Dataset, m.target, q.Ruleset, nil}
		out, see.items = m.swap(q.I-1, q.J-1)
		return see, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// swap also names the items of which the lists say what a rule made of them: those
// that end differently, and those that a step took out once a rule had seen them.
func (m *machine) swap(i, j int) (*Swapped, []string) {
	steps := slices.Clone(m.set.Steps)
	steps[i], steps[j] = steps[j], steps[i]
	a, b := m.run(m.set.Steps), m.run(steps)
	out := &Swapped{At: []string{}, Original: listed(a), Swapped: listed(b), Changed: []Changed{}}
	for k := range steps {
		if at := apart(out.Original[k].Out, out.Swapped[k].Out); len(at) > 0 {
			out.First, out.At = k+1, at
			break
		}
	}
	seen, taken := []string{}, func(p *Place, by []Stage) bool { return p.told(by) && p.Left <= len(by) }
	for k, x := range a.Items {
		y := b.Items[k]
		changed := x.Destination != y.Destination || !identical(x.Labels, y.Labels)
		if changed {
			out.Changed = append(out.Changed, Changed{x.Item, Answer{x.Destination, x.Labels}, Answer{y.Destination, y.Labels}})
		}
		if changed || taken(&x, a.Steps) || taken(&y, b.Steps) {
			seen = append(seen, x.Item)
		}
	}
	slices.SortFunc(out.Changed, func(a, b Changed) int { return cmp.Compare(a.Item, b.Item) })
	out.Same = len(out.Changed) == 0
	return out, seen
}

func listed(x *Execution) []Listed {
	out := []Listed{}
	for k, s := range x.Steps {
		in, on := x.Lists(k + 1)
		out = append(out, Listed{s.ID, in, on})
	}
	return out
}

// apart lists what is in only one of two lists.
func apart(a, b []string) []string {
	in := map[string]int{}
	for _, x := range a {
		in[x]++
	}
	for _, x := range b {
		in[x]--
	}
	out := []string{}
	for x, n := range in {
		if n != 0 {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, strings.Compare)
	return out
}

// Shares says which part of the hits comes from where.
type Shares struct {
	Hits      int       `json:"hits"`
	Strata    []Stratum `json:"strata"`
	Templates bool      `json:"templates"` // whether somebody looked for them
}

// Stratum is the hits that have one value of a column, empty if it is not known.
type Stratum struct {
	By    string `json:"by"` // source, language, app_version or template
	Value string `json:"value"`
	Hits  int    `json:"hits"`
}

func (m *machine) shares(x *Execution) Shares {
	out := Shares{Strata: []Stratum{}, Templates: m.templates != nil}
	of := map[[2]string]int{}
	for i, p := range x.Items {
		if p.Destination != Applied {
			continue
		}
		out.Hits++
		at := m.frame.Items[i]
		of[[2]string{"source", at.Source}]++
		of[[2]string{"language", at.Language}]++
		of[[2]string{"app_version", at.AppVersion}]++
		list, ok := m.found(at)
		for _, t := range list {
			of[[2]string{"template", t}]++
		}
		if ok && len(list) == 0 {
			of[[2]string{"template", ""}]++
		}
	}
	for k, n := range of {
		out.Strata = append(out.Strata, Stratum{k[0], k[1], n})
	}
	slices.SortFunc(out.Strata, func(a, b Stratum) int { return cmp.Or(strings.Compare(a.By, b.By), strings.Compare(a.Value, b.Value)) })
	return out
}

// beside lists the hits of which some other item of the same group just missed: one
// of the same record, text or template.
func (m *machine) beside(x *Execution) []string {
	groups := func(i *coding.Item) []string {
		out := []string{"record:" + i.Record}
		if i.Missing == "" {
			out = append(out, "text:"+rawdata.Norm(i.Text))
		}
		list, _ := m.found(i)
		for _, t := range list {
			out = append(out, "template:"+t)
		}
		return out
	}
	missed := map[string]bool{}
	for _, c := range m.missed(x) {
		i, _ := m.frame.Item(c.Item)
		for _, g := range groups(i) {
			missed[g] = true
		}
	}
	out := []string{}
	for i, p := range x.Items {
		if p.Destination == Applied && slices.ContainsFunc(groups(m.frame.Items[i]), func(g string) bool { return missed[g] }) {
			out = append(out, p.Item)
		}
	}
	return out
}
