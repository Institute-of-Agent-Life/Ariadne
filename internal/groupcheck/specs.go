package groupcheck

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
)

// SpecVersion is a manifest that runs a specification.
type SpecVersion struct {
	Manifest       string  `json:"manifest"`
	ManifestSHA256 string  `json:"manifest_sha256"`
	Supersedes     *string `json:"supersedes"`
	Reason         string  `json:"reason"`
}

// Spec is one way of estimating something, whether anybody ran it or not.
type Spec struct {
	ID       string        `json:"spec_id"`
	Estimand Estimand      `json:"estimand"`
	Versions []SpecVersion `json:"versions"`
}

type GridDraft struct {
	BaseVersion int    `json:"base_version"`
	Specs       []Spec `json:"specs"`
}

var sha256Text = regexp.MustCompile(`^[0-9a-f]{64}$`)

// SaveGrid saves the table of specifications as a new version. It has to keep every
// manifest of the version before, or an attempt would be gone from the count.
func (s *Store) SaveGrid(study refs.Study, by refs.Actor, request string, d GridDraft) ([]Spec, refs.Ref, error) {
	r := refs.Request{Study: study, ID: request, Op: "groupcheck.grid", Body: d, By: by, Locks: ours}
	return put(s, r, gridKind, refs.Sole, d.BaseVersion, func() error { return checkGrid(d.Specs) }, func(tx *refs.Tx) ([]Spec, error) {
		old, err := latestGrid(&tx.View)
		if err != nil && !errors.Is(err, refs.ErrNotFound) {
			return nil, err
		}
		for _, was := range old {
			i := slices.IndexFunc(d.Specs, func(x Spec) bool { return x.ID == was.ID })
			if i < 0 || d.Specs[i].Estimand != was.Estimand || !extends(d.Specs[i].Versions, was.Versions) {
				return nil, invalid("specs." + was.ID)
			}
		}
		return d.Specs, nil
	})
}

func extends(versions, old []SpecVersion) bool {
	if len(versions) < len(old) {
		return false
	}
	return slices.EqualFunc(versions[:len(old)], old, func(a, b SpecVersion) bool {
		return a.Manifest == b.Manifest && a.ManifestSHA256 == b.ManifestSHA256 && a.Reason == b.Reason
	})
}

func checkGrid(specs []Spec) error {
	if len(specs) == 0 {
		return invalid("specs")
	}
	ids, digests := map[string]bool{}, map[string]bool{}
	for _, x := range specs {
		if !fs.ID(x.ID) || ids[x.ID] || blank(x.Estimand.Outcome) || blank(x.Estimand.Term) || x.Versions == nil {
			return invalid("specs." + x.ID)
		}
		ids[x.ID] = true
		before := ""
		for _, v := range x.Versions {
			// Each version replaces the one before it.
			follows := v.Supersedes == nil && before == "" || v.Supersedes != nil && before != "" && *v.Supersedes == before
			if blank(v.Manifest) || blank(v.Reason) || !sha256Text.MatchString(v.ManifestSHA256) || !follows {
				return invalid("specs." + x.ID + ".versions")
			}
			if digests[v.ManifestSHA256] {
				return invalid("specs." + x.ID + ".manifest_sha256." + v.ManifestSHA256)
			}
			before = v.ManifestSHA256
			digests[before] = true
		}
	}
	return nil
}

func latestGrid(v *refs.View) ([]Spec, error) {
	x, err := stored(v, gridKind, refs.Sole, latest)
	if err != nil {
		return nil, err
	}
	return refs.Read[[]Spec](x)
}

// Where a specification stands. Exactly one of them holds.
const (
	Succeeded    = "succeeded"
	Unreadable   = "unreadable" // no attempt succeeded, and nobody can read one of them
	NotAttempted = "not_attempted"
	// Failed is the same word as for a refit.

	// An attempt can also have ended so that it proves nothing.
	Untrusted  = "untrusted"
	Unverified = "unverified_report"
	Mismatch   = "estimand_mismatch"
)

// Outcome is the result of an attempt that succeeded.
type Outcome struct {
	Settings     estmodel.Settings `json:"settings"`
	N            int               `json:"n"`
	SampleSHA256 string            `json:"sample_sha256"`
	Estimate     json.Number       `json:"estimate"`
	SE           json.Number       `json:"se"`
	CI           []json.Number     `json:"ci"`
	Level        json.Number       `json:"level"`
}

// Decided is a decision about a run. WithdrawnBy is empty while it is in force.
type Decided struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	At          string `json:"at"`
	WithdrawnBy string `json:"withdrawn_by"`
}

// Attempt is a run of a specification. One that is unreadable may be part of a
// blind test, so of that one there is only the run, the time and that word.
type Attempt struct {
	Run            string     `json:"run"`
	RunSHA256      string     `json:"run_sha256,omitempty"`
	ManifestSHA256 string     `json:"manifest_sha256,omitempty"`
	EndedAt        *time.Time `json:"ended_at"` // null when nobody can tell
	Outcome        string     `json:"outcome"`
	Result         *Outcome   `json:"result,omitempty"`
	// By is who proposed a derived run, and AuthorizedBy who allowed it. Null says
	// that there is no record of it, and not that it was the researcher.
	By           *string   `json:"by"`
	AuthorizedBy *string   `json:"authorized_by"`
	Decisions    []Decided `json:"decisions"`

	report Estimand
}

type SpecState struct {
	Spec
	State string `json:"state"`
	// Uncertain says that the study has runs that nobody can read or assign, and one
	// of them could be an attempt of this specification.
	Uncertain bool      `json:"uncertain,omitempty"`
	Attempts  []Attempt `json:"attempts"`
	Latest    *Outcome  `json:"latest"` // of the last attempt that succeeded
}

// Step is one attempt in the order of time over a whole group.
type Step struct {
	Spec string `json:"spec_id"`
	Run  string `json:"run"`
}

// SpecGroup holds every specification of one question.
type SpecGroup struct {
	Estimand Estimand    `json:"estimand"`
	Specs    []SpecState `json:"specs"`
	Varies   []string    `json:"varies"` // the settings in which the results differ
	Process  []Step      `json:"process"`
}

type Specs struct {
	Grid   refs.Ref    `json:"grid"`
	Groups []SpecGroup `json:"groups"`
	// Unreadable are the runs that could be of the study and belong to no
	// specification as far as anybody can tell.
	Unreadable []Attempt `json:"unreadable"`
}

// Specs shows where every specification of the study stands, also those that failed
// and those that nobody ran. It does not count results by their direction. The
// result shows estimates. Like every reader of the journal it finishes a change that
// a crash cut short, and starts none.
func (s *Store) Specs(study refs.Study) (*Specs, error) {
	out, specs := &Specs{Groups: []SpecGroup{}, Unreadable: []Attempt{}}, []Spec{}
	err := s.Journal.Read(study, []refs.Lock{refs.Models}, func(v *refs.View) error {
		x, err := stored(v, gridKind, refs.Sole, latest)
		if err == nil {
			out.Grid = x.Ref
			specs, err = refs.Read[[]Spec](x)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	owner := map[string]string{}
	for _, x := range specs {
		for _, v := range x.Versions {
			owner[v.ManifestSHA256] = x.ID
		}
	}
	attempts, err := s.attempts(study, owner)
	if err != nil {
		return nil, err
	}
	of := map[string][]Attempt{}
	for _, a := range attempts {
		id := owner[a.ManifestSHA256]
		if a.Outcome == Unreadable {
			a.ManifestSHA256 = ""
		}
		of[id] = append(of[id], a)
	}
	out.Unreadable = append(out.Unreadable, of[""]...)
	for _, x := range specs {
		i := slices.IndexFunc(out.Groups, func(g SpecGroup) bool { return g.Estimand == x.Estimand })
		if i < 0 {
			i = len(out.Groups)
			out.Groups = append(out.Groups, SpecGroup{Estimand: x.Estimand, Specs: []SpecState{}})
		}
		out.Groups[i].Specs = append(out.Groups[i].Specs, x.state(of[x.ID], len(out.Unreadable) > 0))
	}
	for i := range out.Groups {
		g := &out.Groups[i]
		g.Varies, g.Process = g.varies(), []Step{}
		for _, a := range attempts {
			if id := owner[a.ManifestSHA256]; slices.ContainsFunc(g.Specs, func(x SpecState) bool { return x.ID == id }) {
				g.Process = append(g.Process, Step{id, a.Run})
			}
		}
	}
	return out, nil
}

func (x Spec) state(attempts []Attempt, lost bool) SpecState {
	out := SpecState{Spec: x, State: NotAttempted, Attempts: []Attempt{}}
	for _, a := range attempts {
		if a.Outcome == Succeeded && a.report != x.Estimand {
			a.Outcome, a.Result = Mismatch, nil
		}
		switch {
		case a.Outcome == Succeeded:
			out.State, out.Latest = Succeeded, a.Result
		case out.State == Succeeded:
		case a.Outcome == Unreadable:
			out.State = Unreadable
		case out.State != Unreadable:
			out.State = Failed
		}
		out.Attempts = append(out.Attempts, a)
	}
	out.Uncertain = lost && out.State == NotAttempted
	return out
}

func (g SpecGroup) varies() []string {
	seen, out := map[string]map[string]bool{}, []string{}
	for _, x := range g.Specs {
		if x.Latest == nil {
			continue
		}
		s := x.Latest.Settings
		for field, value := range map[string]any{"terms": s.Terms, "sample": s.Sample, "products": s.Products, "inference": s.Inference, "engine": s.Engine} {
			b, _ := json.Marshal(value)
			if seen[field] == nil {
				seen[field] = map[string]bool{}
			}
			seen[field][string(b)] = true
		}
	}
	for _, field := range []string{"terms", "sample", "products", "inference", "engine"} {
		if len(seen[field]) > 1 {
			out = append(out, field)
		}
	}
	return out
}

// attempts lists the runs of a specification by the time that they ended, and with
// them the runs that nobody can read. Those without a time come last.
func (s *Store) attempts(study refs.Study, owner map[string]string) ([]Attempt, error) {
	log, err := record.All(s.Journal.Root)
	if err != nil {
		return nil, err
	}
	log = log.Of(study)
	out := []Attempt{}
	err = trust.Each(s.Runs, s.Workspace, study, func(f trust.Found) error {
		if f.Err != nil && !errors.Is(f.Err, trust.ErrUntrusted) {
			if a, idle := unreadable(s.Runs, f, owner); !idle {
				out = append(out, a)
			}
			return nil
		}
		r := f.V.Record
		if owner[r.ManifestSHA256] == "" {
			return nil // an ordinary run that the table does not mention
		}
		// Without steps nobody tried to estimate anything, even if the run failed.
		if len(f.V.Manifest.Steps) == 0 {
			return nil
		}
		a := Attempt{Run: f.ID, RunSHA256: f.V.RunSHA256(), ManifestSHA256: r.ManifestSHA256, EndedAt: moment(r.EndedAt), Decisions: decided(log, f.ID)}
		if x := r.Derivation; x != nil {
			a.By, a.AuthorizedBy = s.behind(x)
		}
		switch {
		case r.Status == "failed" || r.Status == "timed_out":
			a.Outcome = Failed
		case f.Err != nil:
			a.Outcome = Untrusted
		default:
			m, err := estmodel.Check(f.V)
			if err != nil {
				a.Outcome = Unverified
				break
			}
			p := m.Report
			a.Outcome, a.report = Succeeded, Estimand{p.Formula.Outcome, p.Term}
			a.Result = &Outcome{m.Expected, p.N, digest(m.Keys), p.Inference.Estimate, p.Inference.SE, p.Inference.CI, p.Inference.Level}
		}
		out = append(out, a)
		return nil
	})
	slices.SortStableFunc(out, func(a, b Attempt) int {
		switch {
		case a.EndedAt == nil || b.EndedAt == nil:
			if (a.EndedAt == nil) == (b.EndedAt == nil) {
				return strings.Compare(a.Run, b.Run)
			}
			if a.EndedAt == nil {
				return 1
			}
			return -1
		}
		return cmp.Or(a.EndedAt.Compare(*b.EndedAt), strings.Compare(a.Run, b.Run))
	})
	return out, err
}

// behind says who proposed and who authorized a derived run, as far as the records
// are still there and are about this very proposal.
func (s *Store) behind(x *baseline.Derivation) (by, authorized *string) {
	if p, err := s.Dispatcher.Proposal(x.Proposal); err == nil && p.ContentSHA256 == x.ContentSHA256 {
		by = &p.CreatedBy
	}
	if a, err := s.Dispatcher.Authorization(x.Authorization); err == nil && 0 <= x.Item && x.Item < len(a.Items) {
		item, ok := a.Items[x.Item], x.SweepKey == ""
		if item.Sweep != "" {
			item, ok = s.swept(item, x.SweepKey)
		}
		ran := branch.Item{Proposal: x.Proposal, ContentSHA256: x.ContentSHA256, BaseRunSHA256: x.BaseRunSHA256, Version: x.Preview.Version, PreviewSHA256: x.Preview.SHA256}
		whole := ran.Proposal != "" && ran.ContentSHA256 != "" && ran.BaseRunSHA256 != "" && ran.Version > 0 && ran.PreviewSHA256 != ""
		if ok && whole && item == ran {
			authorized = &a.By
		}
	}
	return by, authorized
}

// swept finds what an authorized sweep has at a key, if its record is still the one
// that was authorized.
func (s *Store) swept(item branch.Item, key string) (branch.Item, bool) {
	w, err := s.Dispatcher.Sweep(item.Sweep)
	if err != nil || w.SweepSHA256 != item.SweepSHA256 {
		return branch.Item{}, false
	}
	i := slices.IndexFunc(w.Entries, func(e branch.SweepEntry) bool { return e.Key == key })
	if i < 0 {
		return branch.Item{}, false
	}
	return w.Entries[i].Item, true
}

func moment(text string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return nil
	}
	return &t
}

// unreadable says of a run only when it ended, by its receipt, and which manifest it
// has. The manifest is not certain, and is left out when it cannot be read. If it is
// a registered one after all, idle says whether it has no steps.
func unreadable(runs string, f trust.Found, owner map[string]string) (a Attempt, idle bool) {
	a = Attempt{Run: f.ID, Outcome: Unreadable, Decisions: []Decided{}}
	if !f.Ended.IsZero() {
		a.EndedAt = &f.Ended
	}
	root, err := os.OpenRoot(filepath.Join(runs, f.ID))
	if err != nil {
		return a, false
	}
	defer root.Close()
	b, err := root.ReadFile("manifest.json")
	if err != nil {
		return a, false
	}
	a.ManifestSHA256 = fs.Hash(b)
	// As for whoever ran it, null is no step either, and a manifest that does not
	// mention them is none.
	var m map[string]json.RawMessage
	var steps []json.RawMessage
	return a, owner[a.ManifestSHA256] != "" && json.Unmarshal(b, &m) == nil && json.Unmarshal(m["steps"], &steps) == nil && len(steps) == 0
}

// decided lists what the researcher decided about a run.
func decided(log record.Log, run string) []Decided {
	out := []Decided{}
	for _, d := range log {
		about := d.Mainline != nil && d.Mainline.Run == run || d.Exception != nil && d.Exception.Run == run ||
			slices.ContainsFunc(slices.Concat(d.Inputs, d.Outputs), func(r record.Ref) bool { return r.Kind == "run" && r.ID == run })
		if about {
			out = append(out, Decided{d.ID, d.Kind, d.At, log.WithdrawnBy(d.ID)})
		}
	}
	return out
}
