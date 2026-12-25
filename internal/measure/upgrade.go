package measure

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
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
// where the consumer has it. Next is the version that comes in its place.
type Swap struct {
	Element string    `json:"element"` // of a model
	Measure refs.Ref  `json:"measure"`
	Next    *refs.Ref `json:"next"`
}

// Consumer is a model or a draft. SHA256 is the digest of all that its change does,
// and Reason says why it cannot be changed.
type Consumer struct {
	Ref    refs.Ref `json:"ref"`
	Swaps  []Swap   `json:"swaps"`
	SHA256 string   `json:"preview_sha256"`
	Reason string   `json:"reason"`
}

// Plan is a chosen consumer with what its change does to it, and to all that refers
// to it.
type Plan struct {
	Consumer
	Model *causal.Preview `json:"model"`
	Draft *causal.Redraft `json:"draft"`
}

// Stalled is a run that read the old version. A run never changes.
type Stalled struct {
	Run  refs.Ref `json:"run"`
	Text string   `json:"text"`
}

const (
	rerun      = "依据旧版本测量，待重跑"
	willRerun  = "依据旧版本测量，升级后将会待重跑"
	usesUnread = "有运行、升级或模型读不出来，可能还有用途没有列出"
	again      = "需重新确认"
)

// UpgradePreview shows what an upgrade would do. The files are those of the new
// version that a run would have to read.
type UpgradePreview struct {
	From refs.Ref `json:"from"`
	To   refs.Ref `json:"to"`
	Diff *Diff    `json:"diff"`
	Files
	Chosen []Plan     `json:"chosen"`
	Kept   []Consumer `json:"kept"` // models and drafts that stay as they are
	Runs   []Stalled  `json:"runs"`
	// Unread is what nobody can read, and Text says so. The lists may lack something
	// then.
	Unread []string `json:"unread"`
	Text   string   `json:"text"`
	SHA256 string   `json:"preview_sha256"`
}

func (p *UpgradePreview) consumers() []Consumer {
	out := []Consumer{}
	for _, c := range p.Chosen {
		out = append(out, c.Consumer)
	}
	return out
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
	return show(s, study, by, p, err)
}

func (s *Store) previewUpgrade(study refs.Study, from, to refs.Ref, consumers []refs.Ref) (*UpgradePreview, error) {
	if from == to || from.ID != to.ID {
		return nil, invalid("to")
	}
	out := &UpgradePreview{From: from, To: to, Chosen: []Plan{}, Kept: []Consumer{}, Runs: []Stalled{}}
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
				out.Runs = append(out.Runs, Stalled{u.Consumer, willRerun})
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
		p, err := s.plan(study, causal.Coded{Measurement: to, ExportSHA256: out.CSVSHA256}, c)
		if err != nil {
			return nil, err
		}
		out.Chosen, left = append(out.Chosen, p), slices.Delete(left, i, i+1)
	}
	if len(left) > 0 {
		if left[0].Kind == "run" {
			return nil, refuse("run_is_history")
		}
		return nil, refuse("no_such_use")
	}
	// A new version of a draft would change what the preview of its model shows.
	slices.SortStableFunc(out.Chosen, func(a, b Plan) int { return strings.Compare(b.Ref.Kind, a.Ref.Kind) })
	short := *out
	short.Chosen = nil // the digest of each covers what counts of it
	out.SHA256 = fs.Digest([]any{short, out.consumers()})
	return out, nil
}

// upgraded says whether anything moved on from a version of a measurement. Lost are
// the upgrades of which nobody can tell.
func (r *Reader) upgraded(from refs.Ref) (moved bool, lost []string, err error) {
	all, err := readLines[Listed](r, "measure_log", refs.Sole)
	for _, x := range all {
		if x.Ref.Kind != "upgrade" {
			continue
		}
		u, err := load[Upgrade](r, "upgrade", x.Ref)
		if err == nil && u.From != from {
			continue
		}
		steps, damaged := readLines[Step](r, "upgrade_step", x.Ref.ID)
		if err != nil || damaged != nil {
			lost = append(lost, x.Ref.ID)
		}
		moved = moved || err == nil && slices.ContainsFunc(steps, func(s Step) bool { return s.State == Done })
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
	out, all := Consumer{Ref: u.Consumer, Swaps: []Swap{}}, []Swap{}
	if u.Consumer.Kind == "model" {
		m, err := resolve[causal.Model](s, u.Consumer)
		if err != nil {
			return out, err
		}
		for _, n := range m.Nodes {
			if n.Measure != nil {
				all = append(all, Swap{n.ID, *n.Measure, nil})
			}
		}
	} else {
		x, err := resolve[causal.Experiment](s, u.Consumer)
		if err != nil {
			return out, err
		}
		for _, m := range x.Measures {
			all = append(all, Swap{"", m, nil})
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

// expected answers for an export that is registered only with the upgrade.
type expected struct {
	causal.CodingSource
	causal.Coded
}

func (x expected) Get(m refs.Ref) (causal.Measurement, error) {
	out, err := x.CodingSource.Get(m)
	if m == x.Measurement {
		out.Exports = append(out.Exports, x.ExportSHA256)
	}
	return out, err
}

// plan works out what the change of one consumer does, down to the versions that it
// makes. It writes nothing.
func (s *Store) plan(study refs.Study, to causal.Coded, c Consumer) (Plan, error) {
	out, at, next := Plan{Consumer: Consumer{Ref: c.Ref, Swaps: slices.Clone(c.Swaps)}}, []refs.Ref{}, []causal.MeasureRequest{}
	for _, x := range c.Swaps {
		if slices.Contains(at, x.Measure) {
			continue
		}
		q, err := s.recoded(x.Measure, to)
		if err != nil {
			return out, err
		}
		at, next = append(at, x.Measure), append(next, q)
	}
	give := func(measures []refs.Ref) {
		for i, x := range out.Swaps {
			out.Swaps[i].Next = &measures[slices.Index(at, x.Measure)]
		}
	}
	models := *s.Causal
	if models.Coding != nil {
		models.Coding = expected{models.Coding, to}
	}
	var err error
	if c.Ref.Kind == "model" {
		var p causal.Preview
		p, err = models.PreviewAhead(study, c.Ref.ID, c.Ref.Version, next, func(measures []refs.Ref) (causal.Op, error) {
			give(measures)
			return out.op()
		})
		out.Model, out.SHA256 = &p, p.SHA256
	} else {
		var q causal.ExperimentRequest
		if q, err = s.draft(c.Ref); err != nil {
			return out, err
		}
		var d causal.Redraft
		d, err = models.DraftAhead(study, next, func(measures []refs.Ref) causal.ExperimentRequest {
			give(measures)
			return out.swapped(q)
		})
		out.Draft, out.SHA256 = &d, fs.Digest(d)
	}
	if why := reasonOf(err); why != "" {
		return Plan{Consumer: Consumer{Ref: c.Ref, Swaps: c.Swaps, Reason: why}}, nil
	}
	return out, err
}

func (c *Consumer) op() (causal.Op, error) {
	ops := []any{}
	for _, x := range c.Swaps {
		ops = append(ops, map[string]any{"kind": "redefine", "element": x.Element, "fields": map[string]any{"measure": x.Next}})
	}
	return json.Marshal(map[string]any{"kind": "batch", "ops": ops})
}

// swapped puts the next versions in the place of the old ones.
func (c *Consumer) swapped(q causal.ExperimentRequest) causal.ExperimentRequest {
	q.Measures = slices.Clone(q.Measures)
	for i, m := range q.Measures {
		if at := slices.IndexFunc(c.Swaps, func(x Swap) bool { return x.Measure == m }); at >= 0 {
			q.Measures[i] = *c.Swaps[at].Next
		}
	}
	return q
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
			_, err = show(s, study, by, p, &UpgradeStale{p})
			return nil, err
		}
		o, err := s.put(study, by, library.Head{RequestID: q.RequestID}, "upgrade", q, func(_ *Reader, tx *refs.Tx) (any, error) {
			return Upgrade{"ariadne.upgrade/v1", q.From, q.To, p.Files, p.consumers(), p.Kept, p.Runs, tx.By(), tx.At()}, nil
		})
		if err != nil {
			return nil, err
		}
		done.Outputs = []refs.Object{o}
	}
	o, err := sole(done, "upgrade")
	if err != nil {
		return nil, err
	}
	return s.ResumeUpgrade(study, by, o.Ref)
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
	if slices.ContainsFunc(out.Steps, func(x Step) bool { return x.State == Done }) {
		for i := range out.Runs {
			out.Runs[i].Text = rerun
		}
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
	p, err = s.ReadUpgrade(study, upgrade)
	if err == nil && slices.ContainsFunc(p.Steps, func(x Step) bool { return x.State == Pending }) {
		return nil, refs.ErrDamaged // the request of a step was used for something else
	}
	return p, err
}

// reasonOf tells what the researcher has to settle from a failure of the machine,
// after which the step stays pending.
func reasonOf(err error) string {
	var no *library.Refused
	var stale *refs.Stale
	var other *causal.PreviewStale
	switch {
	case errors.As(err, &no):
		return no.Reasons[0]
	case errors.As(err, &stale) && stale.Latest.Ref.Kind == "measure":
		return "newer_measure"
	case errors.As(err, &stale):
		return "newer_version"
	case errors.As(err, &other):
		return again
	case errors.Is(err, refs.ErrConflict):
		return "request_conflict"
	case errors.Is(err, refs.ErrInvalid):
		return err.Error()
	}
	return ""
}

// move makes the next version of one consumer, if it still does what was confirmed.
// All its requests follow from what is stored of the upgrade, so after a crash nobody
// makes a second one, and another request of the same id is found out.
func (s *Store) move(study refs.Study, by refs.Actor, u *Upgrade, c Consumer, sub func(...string) string) (refs.Ref, error) {
	if c.Reason != "" {
		return refs.Ref{}, refuse(c.Reason)
	}
	id := sub("move", c.Ref.Kind, c.Ref.ID)
	asked, change, err := s.changing(study, by, u, c, id)
	if err != nil {
		return refs.Ref{}, err
	}
	done, ok, err := asked()
	if err != nil {
		return refs.Ref{}, err
	}
	if !ok {
		to := causal.Coded{Measurement: u.To, ExportSHA256: u.CSVSHA256}
		now, err := s.plan(study, to, c)
		if err != nil {
			return refs.Ref{}, err
		}
		if now.Reason != "" {
			return refs.Ref{}, refuse(now.Reason)
		}
		if fs.Digest(now.Consumer) != fs.Digest(c) {
			return refs.Ref{}, refuse(again)
		}
		for _, x := range c.Swaps {
			if err = s.moveMeasure(study, by, to, x, sub); err != nil {
				return refs.Ref{}, err
			}
		}
		if done, err = change(); err != nil {
			return refs.Ref{}, err
		}
	}
	o, err := sole(done, c.Ref.Kind)
	if err != nil || o.Ref.ID != c.Ref.ID || o.Ref.Version != c.Ref.Version+1 {
		return refs.Ref{}, refuse("request_conflict")
	}
	made := []refs.Ref{o.Ref}
	for _, x := range c.Swaps {
		made = append(made, *x.Next)
	}
	for _, ref := range made { // an earlier request can have stored what is lost by now
		if _, err = s.Journal.Resolve(ref); err != nil {
			return refs.Ref{}, errors.Join(refs.ErrDamaged, err)
		}
	}
	return o.Ref, nil
}

// changing gives the request for the next version of a consumer, to look whether it was
// made and to make it.
func (s *Store) changing(study refs.Study, by refs.Actor, u *Upgrade, c Consumer, id string) (asked func() (refs.Result, bool, error), change func() (refs.Result, error), err error) {
	if c.Ref.Kind == "model" {
		op, err := c.op()
		q := causal.ChangeRequest{RequestID: id, BaseVersion: c.Ref.Version, Op: op, SHA256: c.SHA256, Reason: fmt.Sprintf("测量升级到 %s@%d", u.To.ID, u.To.Version)}
		return func() (refs.Result, bool, error) { return s.Causal.Changed(study, by, c.Ref.ID, q) },
			func() (refs.Result, error) { return s.Causal.Change(study, by, c.Ref.ID, q) }, err
	}
	q, err := s.draft(c.Ref)
	if err != nil {
		return nil, nil, err
	}
	q = c.swapped(q)
	q.RequestID = id
	return func() (refs.Result, bool, error) { return s.Causal.Drafted(study, by, q) },
		func() (refs.Result, error) {
			o, err := s.Causal.SaveExperiment(study, by, q)
			return refs.Result{Outputs: []refs.Object{o}}, err
		}, nil
}

// draft is the request that would store the same draft again.
func (s *Store) draft(ref refs.Ref) (q causal.ExperimentRequest, err error) {
	d, err := s.Causal.Draft(ref)
	if err != nil {
		return q, err
	}
	x := d.Experiment
	q = causal.ExperimentRequest{Head: library.Head{ID: ref.ID, BaseVersion: ref.Version}, Model: x.Model, Design: causal.Design{Edges: x.Edges, Measures: x.Measures,
		Factors: x.Factors, Dropped: d.MissingGroups, Contrasts: x.Contrasts, OrderConditions: x.OrderConditions, Timing: x.Timing}}
	q.Rule.Text, q.Rule.Test = x.Rule.Text, x.Rule.Test
	return q, nil
}

// recoded asks for the next version of an entry of the dictionary. A column stays
// behind, because the run that it is from has read the old version.
func (s *Store) recoded(old refs.Ref, to causal.Coded) (causal.MeasureRequest, error) {
	was, err := resolve[causal.Measure](s, old)
	return causal.MeasureRequest{Head: library.Head{ID: old.ID, BaseVersion: old.Version}, Construct: was.Construct, Kind: was.Kind, Scale: was.Scale, Coding: &to,
		Unit: said(was.Meta.Unit), Direction: said(was.Meta.Direction), Window: said(was.Meta.Window), Timing: said(was.Meta.Timing)}, err
}

// moveMeasure stores the version that was confirmed, unless an earlier step did.
func (s *Store) moveMeasure(study refs.Study, by refs.Actor, to causal.Coded, x Swap, sub func(...string) string) error {
	if _, err := s.Journal.Resolve(*x.Next); err == nil {
		return nil
	} else if !isMissing(err) && !errors.Is(err, refs.ErrDigest) {
		return err
	}
	q, err := s.recoded(x.Measure, to)
	if err != nil {
		return err
	}
	q.RequestID = sub("measure", x.Measure.ID)
	o, err := s.Causal.SaveMeasure(study, by, q)
	if err == nil && o.Ref != *x.Next {
		err = refuse(again)
	}
	return err
}

// said is what the researcher stated of a measure. What a run declares comes from
// that run each time.
func said[T any](k causal.Known[T]) *T {
	if k.From != causal.FromResearcher {
		return nil
	}
	return k.Value
}
