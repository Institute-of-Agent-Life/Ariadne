package decision

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	versionfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// A hypothesis, an explanation and a finding can be rejected like a proposal. The
// decision pins the version, and no work is stopped by it.
func TestRejectThought(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for _, kind := range []string{"hypothesis", "explanation", "finding"} {
		data := []byte(`{"kind":"` + kind + `"}`)
		at := record.Thought(study, kind, "one", 1, versionfs.Hash(data))
		must(t, os.MkdirAll(filepath.Dir(f.work+"/"+at.File), 0700))
		must(t, os.WriteFile(f.work+"/"+at.File, data, 0600))
		ask := func() Request {
			r := f.request(record.Reject)
			r.Hold = &Hold{Target: &record.Ref{Kind: kind, ID: "one", Version: 1}, Impact: record.Impact{Scope: kind, ID: "one"}}
			return r
		}
		d := f.decide(t, ask())
		claim, e := refs.Digest(map[string]any{"kind": kind, "id": "one", "version": 1, "sha256": at.SHA256})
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
