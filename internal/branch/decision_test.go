package branch

import (
	"errors"
	"testing"

	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
)

// Earlier decisions belong to an answer. In a stored proposal they are forged.
func TestForgedPrior(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
	if got, e := f.Proposal(p.ID); e != nil || got.Prior != nil {
		t.Fatal(got, e)
	}
	forged := *p
	forged.Prior = []PriorDecision{{Decision: decisions.Decision{Reason: "synthetic"}}}
	must(t, f.Workspace().WriteFile("proposals/"+p.ID+"/proposal.json", encode(forged), 0600))
	if _, e := f.Proposal(p.ID); !errors.Is(e, ErrStale) {
		t.Fatal(e)
	}
}

func TestPin(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	ref, e := f.Pin(decisions.Ref{Kind: "run", ID: f.base})
	must(t, e)
	if len(ref.SHA256) != 64 {
		t.Fatal(ref)
	}
	ref.SHA256 = hash(nil)
	if _, e = f.Pin(ref); !errors.Is(e, ErrStale) {
		t.Fatal("another content", e)
	}
	for _, ref := range []decisions.Ref{{Kind: "run", ID: "none"}, {Kind: "run", ID: "../x"}, {Kind: "note", File: "dispatch.lock", Version: 1}, {Kind: "word", ID: "x"}} {
		if got, e := f.Pin(ref); e == nil {
			t.Error(got)
		}
	}
}
