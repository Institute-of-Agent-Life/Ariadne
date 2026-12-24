package measure

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// UpgradeRequest moves some users of one version of a measurement to another. All
// others stay with what they have.
type UpgradeRequest struct {
	RequestID string     `json:"request_id"`
	From      refs.Ref   `json:"from"`
	To        refs.Ref   `json:"to"`
	Consumers []refs.Ref `json:"consumers"` // models and drafts
	SHA256    string     `json:"preview_sha256"`
}

// Swap is an entry of the dictionary that has its values from the old version,
// where the consumer has it.
type Swap struct {
	Element string   `json:"element"` // of a model
	Measure refs.Ref `json:"measure"`
}

type Consumer struct {
	Ref   refs.Ref `json:"ref"`
	Swaps []Swap   `json:"swaps"`
}

// Stalled is a run that read the old version. A run never changes.
type Stalled struct {
	Run  refs.Ref `json:"run"`
	Text string   `json:"text"`
}

const (
	rerun      = "依据旧版本测量，待重跑"
	usesUnread = "有运行或升级读不出来，可能还有用途没有列出"
)

// UpgradePreview shows what an upgrade would do. The files are those of the new
// version that a run would have to read.
type UpgradePreview struct {
	From refs.Ref `json:"from"`
	To   refs.Ref `json:"to"`
	Diff *Diff    `json:"diff"`
	Files
	Chosen []Consumer `json:"chosen"`
	Kept   []Consumer `json:"kept"` // models and drafts that stay as they are
	Runs   []Stalled  `json:"runs"`
	// Unread are runs and upgrades of which nobody can tell, and Text says so. The
	// lists may lack something then.
	Unread []string `json:"unread"`
	Text   string   `json:"text"`
	SHA256 string   `json:"preview_sha256"`
}

// UpgradeStale says that something changed since the preview was shown.
type UpgradeStale struct {
	Now *UpgradePreview `json:"now"`
}

func (*UpgradeStale) Error() string { return "预览之后有变化，请重新确认" }

// States of a consumer in an upgrade.
const (
	Pending = "pending"
	Done    = "done"
	Failed  = "failed"
)

// Upgrade is what was asked for. How far it came is in its steps.
type Upgrade struct {
	Schema string   `json:"schema"`
	From   refs.Ref `json:"from"`
	To     refs.Ref `json:"to"`
	Files
	Consumers []Consumer `json:"consumers"`
	Kept      []Consumer `json:"kept"`
	Runs      []Stalled  `json:"runs"`
	By        refs.Actor `json:"by"`
	At        time.Time  `json:"at"`
}

// Step is how it ended for one consumer.
type Step struct {
	Seq      int       `json:"seq"`
	Consumer refs.Ref  `json:"consumer"`
	State    string    `json:"state"`
	Output   *refs.Ref `json:"output"`
	Reason   string    `json:"reason"`
}

// Progress is an upgrade as it stands.
type Progress struct {
	Ref refs.Ref `json:"ref"`
	Upgrade
	Steps []Step `json:"steps"` // one for each consumer
}

// PreviewUpgrade shows every consumer that there is, chosen or not.
func (s *Store) PreviewUpgrade(study refs.Study, by refs.Actor, from, to refs.Ref, consumers []refs.Ref) (*UpgradePreview, error) {
	p, err := s.previewUpgrade(study, from, to, consumers)
	if err != nil {
		return nil, err
	}
	return show(s, study, by, p, p.Diff.told)
}

func (s *Store) previewUpgrade(study refs.Study, from, to refs.Ref, consumers []refs.Ref) (*UpgradePreview, error) {
	if from == to || from.ID != to.ID {
		return nil, invalid("to")
	}
	out := &UpgradePreview{From: from, To: to, Chosen: []Consumer{}, Kept: []Consumer{}, Runs: []Stalled{}}
	var err error
	if out.Diff, err = s.diff(study, from, to); err != nil {
		return nil, err
	}
	r, err := s.result(study, to)
	if err != nil {
		return nil, err
	}
	csv, note, _, err := r.files()
	if err != nil {
		return nil, err
	}
	out.Files = Files{hash(csv), hash(note)}
	uses, unread, err := s.Uses(study, from)
	if err != nil {
		return nil, err
	}
	if out.Unread = list(unread); len(unread) > 0 {
		out.Text = usesUnread
	}
	left := slices.Clone(consumers)
	for _, u := range uses {
		switch u.Consumer.Kind {
		case "run":
			if u.Confirmed {
				out.Runs = append(out.Runs, Stalled{u.Consumer, rerun})
			}
			continue
		case "model", "experiment":
		default:
			continue // an entry of the dictionary goes with whoever uses it
		}
		c, err := s.consumer(u, from)
		if err != nil {
			return nil, err
		}
		i := slices.Index(left, u.Consumer)
		if i < 0 {
			out.Kept = append(out.Kept, c)
			continue
		}
		out.Chosen, left = append(out.Chosen, c), slices.Delete(left, i, i+1)
	}
	if len(left) > 0 {
		if left[0].Kind == "run" {
			return nil, refuse("run_is_history")
		}
		return nil, refuse("no_such_use")
	}
	out.SHA256 = fs.Digest(out)
	return out, nil
}

// upgraded says whether anything moved on from a version of a measurement. Lost are
// the upgrades that cannot be read.
func (r *Reader) upgraded(from refs.Ref) (moved bool, lost []string, err error) {
	all, err := readLines[Listed](r, "measure_log", refs.Sole)
	for _, x := range all {
		if x.Ref.Kind != "upgrade" {
			continue
		}
		u, err := load[Upgrade](r, "upgrade", x.Ref)
		if err != nil {
			lost = append(lost, x.Ref.ID)
		}
		moved = moved || u.From == from
	}
	return moved, lost, err
}

func resolve[T any](s *Store, ref refs.Ref) (T, error) {
	o, err := s.Journal.Resolve(ref)
	if err != nil {
		var none T
		return none, err
	}
	return refs.Read[T](o)
}

// consumer finds where a model or a draft names the old version.
func (s *Store) consumer(u Use, from refs.Ref) (Consumer, error) {
	out, all := Consumer{u.Consumer, []Swap{}}, []Swap{}
	if u.Consumer.Kind == "model" {
		m, err := resolve[causal.Model](s, u.Consumer)
		if err != nil {
			return out, err
		}
		for _, n := range m.Nodes {
			if n.Measure != nil {
				all = append(all, Swap{n.ID, *n.Measure})
			}
		}
	} else {
		x, err := resolve[causal.Experiment](s, u.Consumer)
		if err != nil {
			return out, err
		}
		for _, m := range x.Measures {
			all = append(all, Swap{"", m})
		}
	}
	for _, x := range all {
		m, err := resolve[causal.Measure](s, x.Measure)
		if err != nil {
			return out, err
		}
		if m.Coding != nil && m.Coding.Measurement == from {
			out.Swaps = append(out.Swaps, x)
		}
	}
	return out, nil
}

// Upgrade carries out just what a preview showed, one consumer after the other.
// The same request goes on where an earlier one was cut short.
func (s *Store) Upgrade(study refs.Study, by refs.Actor, q UpgradeRequest) (*Progress, error) {
	if !by.IsResearcher() {
		return nil, refs.ErrIdentity
	}
	done, ok, err := s.Journal.Answered(s.request(study, by, q.RequestID, "upgrade", q))
	if err != nil {
		return nil, err
	}
	if !ok {
		p, err := s.previewUpgrade(study, q.From, q.To, q.Consumers)
		if err != nil {
			return nil, err
		}
		if len(p.Chosen) == 0 {
			return nil, invalid("consumers")
		}
		if p.SHA256 != q.SHA256 {
			if err = s.noting(study, by, p.Diff.told); err != nil {
				return nil, err
			}
			return nil, &UpgradeStale{p}
		}
		o, err := s.put(study, by, library.Head{RequestID: q.RequestID}, "upgrade", q, func(_ *Reader, tx *refs.Tx) (any, error) {
			return Upgrade{"ariadne.upgrade/v1", q.From, q.To, p.Files, p.Chosen, p.Kept, p.Runs, tx.By(), tx.At()}, nil
		})
		if err != nil {
			return nil, err
		}
		done.Outputs = []refs.Object{o}
	}
	return s.ResumeUpgrade(study, by, done.Outputs[0].Ref)
}

// ReadUpgrade shows how far an upgrade came.
func (s *Store) ReadUpgrade(study refs.Study, upgrade refs.Ref) (*Progress, error) {
	out := &Progress{Ref: upgrade, Steps: []Step{}}
	steps := []Step{}
	err := s.Read(study, func(r *Reader) (err error) {
		if out.Upgrade, err = load[Upgrade](r, "upgrade", upgrade); err != nil {
			return err
		}
		steps, err = readLines[Step](r, "upgrade_step", upgrade.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, x := range steps {
		if (x.State == Done) != (x.Output != nil) {
			return nil, refs.ErrDamaged
		}
	}
	for _, c := range out.Consumers {
		x := Step{Consumer: c.Ref, State: Pending}
		if i := slices.IndexFunc(steps, func(s Step) bool { return s.Consumer == c.Ref }); i >= 0 {
			x = steps[i]
		}
		out.Steps = append(out.Steps, x)
	}
	return out, nil
}

// ResumeUpgrade does what is still pending. A consumer that cannot be moved is
// marked with the reason, and the others go on.
func (s *Store) ResumeUpgrade(study refs.Study, by refs.Actor, upgrade refs.Ref) (*Progress, error) {
	p, err := s.ReadUpgrade(study, upgrade)
	if err != nil {
		return nil, err
	}
	sub := func(part ...string) string { return "upgrade-" + fs.Digest(append([]string{upgrade.ID}, part...))[:40] }
	if _, err = s.Export(study, by, ExportRequest{sub("export"), p.To}); err != nil {
		return nil, err
	}
	for i, x := range p.Steps {
		if x.State != Pending {
			continue
		}
		x.State = Done
		ref, err := s.move(study, by, &p.Upgrade, p.Consumers[i], sub)
		if reason := reasonOf(err); reason != "" {
			x.State, x.Reason = Failed, reason
		} else if err != nil {
			return nil, err
		} else {
			x.Output = &ref
		}
		_, err = s.write(study, by, sub("step", x.Consumer.Kind, x.Consumer.ID), "upgrade_step", x, func(_ *Reader, tx *refs.Tx) error {
			return add(tx, "upgrade_step", upgrade.ID, func(seq int) any { x.Seq = seq; return x })
		})
		if err != nil {
			return nil, err
		}
	}
	return s.ReadUpgrade(study, upgrade)
}

// reasonOf tells what the researcher has to settle from a failure of the machine,
// after which the step stays pending.
func reasonOf(err error) string {
	var no *library.Refused
	var stale *refs.Stale
	switch {
	case errors.As(err, &no):
		return no.Reasons[0]
	case errors.As(err, &stale):
		return "newer_version"
	case errors.Is(err, refs.ErrInvalid):
		return err.Error()
	}
	return ""
}

// move makes the next version of one consumer. Its request has an id of its own,
// so that after a crash nobody makes a second one.
func (s *Store) move(study refs.Study, by refs.Actor, u *Upgrade, c Consumer, sub func(...string) string) (refs.Ref, error) {
	id := sub("move", c.Ref.Kind, c.Ref.ID)
	if done, err := s.Journal.Status(study, id); err == nil {
		return done.Outputs[0].Ref, nil
	} else if !isMissing(err) {
		return refs.Ref{}, err
	}
	next := map[refs.Ref]refs.Ref{}
	for _, x := range c.Swaps {
		if _, ok := next[x.Measure]; ok {
			continue
		}
		ref, err := s.moveMeasure(study, by, u, x.Measure, sub)
		if err != nil {
			return refs.Ref{}, err
		}
		next[x.Measure] = ref
	}
	if c.Ref.Kind == "experiment" {
		return s.moveDraft(study, by, c, next, id)
	}
	ops := []any{}
	for _, x := range c.Swaps {
		ops = append(ops, map[string]any{"kind": "redefine", "element": x.Element, "fields": map[string]any{"measure": next[x.Measure]}})
	}
	op, err := json.Marshal(map[string]any{"kind": "batch", "ops": ops})
	if err != nil {
		return refs.Ref{}, err
	}
	p, err := s.Causal.Preview(study, c.Ref.ID, causal.PreviewRequest{BaseVersion: c.Ref.Version, Op: op})
	if err != nil {
		return refs.Ref{}, err
	}
	done, err := s.Causal.Change(study, by, c.Ref.ID, causal.ChangeRequest{RequestID: id, BaseVersion: c.Ref.Version, Op: op, SHA256: p.SHA256,
		Reason: fmt.Sprintf("测量升级到 %s@%d", u.To.ID, u.To.Version)})
	if err != nil {
		return refs.Ref{}, err
	}
	return done.Outputs[0].Ref, nil
}

func (s *Store) moveDraft(study refs.Study, by refs.Actor, c Consumer, next map[refs.Ref]refs.Ref, id string) (refs.Ref, error) {
	d, err := s.Causal.Draft(c.Ref)
	if err != nil {
		return refs.Ref{}, err
	}
	x := d.Experiment
	q := causal.ExperimentRequest{Head: library.Head{RequestID: id, ID: c.Ref.ID, BaseVersion: c.Ref.Version}, Model: x.Model, Design: causal.Design{Edges: x.Edges,
		Factors: x.Factors, Dropped: d.MissingGroups, Contrasts: x.Contrasts, OrderConditions: x.OrderConditions, Timing: x.Timing}}
	q.Rule.Text, q.Rule.Test = x.Rule.Text, x.Rule.Test
	for _, m := range x.Measures {
		if to, ok := next[m]; ok {
			m = to
		}
		q.Measures = append(q.Measures, m)
	}
	o, err := s.Causal.SaveExperiment(study, by, q)
	return o.Ref, err
}

// moveMeasure makes the next version of an entry of the dictionary, or finds the one
// that an earlier upgrade made. A column stays behind, because the run that it
// is from has read the old version.
func (s *Store) moveMeasure(study refs.Study, by refs.Actor, u *Upgrade, old refs.Ref, sub func(...string) string) (refs.Ref, error) {
	was, err := resolve[causal.Measure](s, old)
	if err != nil {
		return refs.Ref{}, err
	}
	q := causal.MeasureRequest{Head: library.Head{RequestID: sub("measure", old.ID), ID: old.ID, BaseVersion: old.Version}, Construct: was.Construct, Kind: was.Kind,
		Scale: was.Scale, Coding: &causal.Coded{Measurement: u.To, ExportSHA256: u.CSVSHA256}, Unit: said(was.Meta.Unit), Direction: said(was.Meta.Direction),
		Window: said(was.Meta.Window), Timing: said(was.Meta.Timing)}
	var last refs.Object
	err = s.Journal.Read(study, []refs.Lock{refs.Library, refs.Models}, func(v *refs.View) (err error) { last, err = v.Latest("measure", old.ID); return err })
	if err != nil {
		return refs.Ref{}, err
	}
	if last.Ref == old {
		o, err := s.Causal.SaveMeasure(study, by, q)
		return o.Ref, err
	}
	now, err := refs.Read[causal.Measure](last)
	if err != nil {
		return refs.Ref{}, err
	}
	same := func(m causal.Measure) string {
		return fs.Digest([]any{m.Construct, m.Kind, m.Scale, m.Coding, said(m.Meta.Unit), said(m.Meta.Direction), said(m.Meta.Window), said(m.Meta.Timing)})
	}
	if was.Coding = q.Coding; same(now) != same(was) {
		return refs.Ref{}, refuse("newer_measure")
	}
	return last.Ref, nil
}

// said is what the researcher stated of a measure. What a run declares comes from
// that run each time.
func said[T any](k causal.Known[T]) *T {
	if k.From != causal.FromResearcher {
		return nil
	}
	return k.Value
}
