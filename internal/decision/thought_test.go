package decision

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/reasoning"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	versionfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// thoughts registers one of each kind the way the researcher does.
func (f *fixture) thoughts(t *testing.T) map[string]refs.Ref {
	t.Helper()
	root, e := os.OpenRoot(f.work)
	must(t, e)
	t.Cleanup(func() { root.Close() })
	s := &reasoning.Store{Dispatcher: f.Dispatcher, Clock: now{}, Runs: f.runs, Workspace: f.work}
	s.Journal = &refs.Journal{Root: root, External: s}
	me := refs.Researcher()
	settings := estmodel.Settings{Outcome: "y", Terms: []string{"x"}, FixedEffects: []string{}, Sample: "all", Inference: estmodel.Inference{SEType: "iid"}, Engine: "r", Products: "all"}
	h, e := s.Hypothesize(study, me, reasoning.HypothesisRequest{RequestID: "h", Statement: "合成假设", WouldChangeMind: []reasoning.Change{{ID: "alt", Description: "合成区间反向", EvidenceKind: "run"}},
		Prediction: reasoning.Prediction{Estimand: reasoning.Estimand{Outcome: "y", Term: "x"}, Direction: "positive", Level: "0.95", Settings: reasoning.Settings{Settings: settings}, Sample: reasoning.Sample{Kind: "frame_keys", SHA256: versionfs.Hash(nil)}}})
	must(t, e)
	g, e := s.Find(study, me, reasoning.FindingRequest{RequestID: "f", Group: reasoning.Group{Products: []string{"a"}}, TestSpec: reasoning.TestSpec{Indicator: "g", BaseTerm: "x", InteractionColumn: "x_g"},
		Method: "合成", SearchRange: "合成", CommonFeatures: []string{"合成"}, Counterexamples: []string{"合成"}, Alternatives: []string{"合成"}})
	must(t, e)
	out := map[string]refs.Ref{"hypothesis": {Study: study, Kind: "hypothesis", ID: h.ID, Version: 1, SHA256: h.SHA256}, "finding": {ID: g.ID, SHA256: g.SHA256}}
	x, e := s.Explain(study, me, reasoning.ExplanationRequest{RequestID: "x", Trigger: []reasoning.Trigger{{Ref: out["hypothesis"], What: "合成"}},
		AlternativePredictions: []string{"合成"}, FalsifiableIf: []string{"合成"}, NextStep: "合成", Origin: reasoning.Origin{Kind: "hypothesis", ID: h.ID}})
	must(t, e)
	out["explanation"] = refs.Ref{ID: x.ID, SHA256: x.SHA256}
	return out
}

type now struct{}

func (now) Effective() (clock.Reading, error) {
	at := time.Now()
	return clock.Reading{At: at, Wall: at, Trusted: true}, nil
}

// A hypothesis, an explanation and a finding can be rejected like a proposal. The
// decision pins the version, and no work is stopped by it.
func TestRejectThought(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for kind, x := range f.thoughts(t) {
		at := record.Thought(study, kind, x.ID, 1, x.SHA256)
		data, e := os.ReadFile(f.work + "/" + at.File)
		must(t, e)
		ask := func() Request {
			r := f.request(record.Reject)
			r.Hold = &Hold{Target: &record.Ref{Kind: kind, ID: x.ID, Version: 1}, Impact: record.Impact{Scope: kind, ID: x.ID}}
			return r
		}
		d := f.decide(t, ask())
		claim, e := refs.Digest(map[string]any{"kind": kind, "id": x.ID, "version": 1, "sha256": at.SHA256})
		must(t, e)
		if d.Hold.Target != at || d.Hold.ClaimSHA256 != claim || d.Input(kind) != at {
			t.Errorf("%s: %+v", kind, d.Hold)
		}
		for name, edit := range map[string]func(*Request){
			"no version":     func(r *Request) { r.Hold.Target.Version = 0 },
			"lost version":   func(r *Request) { r.Hold.Target.Version = 2 },
			"other digest":   func(r *Request) { r.Hold.Target.SHA256 = claim },
			"other file":     func(r *Request) { r.Hold.Target.File = "notes/x/v1.json" },
			"other study":    func(r *Request) { r.Study.Synthetic = false },
			"unknown kind":   func(r *Request) { r.Hold.Target.Kind = "rumor" },
			"proposal":       func(r *Request) { r.Hold.Target.Kind = "proposal" },
			"proposal, too":  func(r *Request) { r.Hold.Proposal = "prop-x" },
			"whole branch":   func(r *Request) { r.Hold.Impact = record.Impact{Scope: "branch", ID: "base"} },
			"another object": func(r *Request) { r.Hold.Impact.ID = "two" },
			"no condition":   func(r *Request) { r.Kind = record.Defer },
		} {
			r := ask()
			edit(&r)
			if _, e := Examine(f.Dispatcher, r); e == nil {
				t.Errorf("%s, %s: accepted", kind, name)
			}
		}
		// Its text was changed by hand between the preview and the decision.
		r := ask()
		r.PreviewSHA256 = f.examine(t, r).SHA256
		must(t, os.WriteFile(f.work+"/"+at.File, append(data, '\n'), 0600))
		if _, e = Decide(f.Dispatcher, r); !errors.Is(e, branch.ErrConflict) {
			t.Errorf("%s: %v", kind, e)
		}
		must(t, os.WriteFile(f.work+"/"+at.File, data, 0600))
		p := f.propose(t, f.base, "batch", global)
		if _, e = f.Preview(p.ID); e != nil {
			t.Errorf("%s stopped other work: %v", kind, e)
		}
		f.decide(t, f.withdrawal(d.ID))
		if log := f.log(t); log.WithdrawnBy(d.ID) == "" {
			t.Errorf("%s: not withdrawn", kind)
		}
	}
}
