package simulate

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/verify"
)

// clinic stands for the packages that a protocol needs besides this one.
type clinic struct{ hypothesis refs.Object }

func (clinic) Effective() (clock.Reading, error) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	return clock.Reading{Wall: now, At: now, Trusted: true}, nil
}

func (c clinic) Resolve(r refs.Ref) (refs.Object, error) {
	if r != c.hypothesis.Ref {
		return refs.Object{}, refs.ErrNotFound
	}
	return c.hypothesis, nil
}

func (clinic) Open(refs.Ref) ([]verify.Material, error) {
	return []verify.Material{{Path: "input.csv", Open: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("unit,y\nu1,1\nu2,2\n")), nil
	}}}, nil
}

// soon runs something that takes the locks of a study. If it takes one that it
// holds already, it would wait for ever.
func soon(t testing.TB, what string, do func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- do() }()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal(what, "waits for a lock that it holds itself")
	}
}

// A protocol reads the results of this package while it holds the locks of the
// study, when it is saved, locked and shown.
func TestProtocolReadsAResult(t *testing.T) {
	l := fresh(t)
	l.arithmetic(team(0))
	p := plan(t, "simulation.json", l.analyse(nil))
	result, r := l.finish(l.save(p, 0))
	if r.Verdict != Pass {
		t.Fatal(r.Verdict)
	}
	c := clinic{refs.Object{Ref: refs.Ref{Study: study, Kind: "hypothesis", ID: "h", Version: 1, SHA256: fs.Hash([]byte("{}"))}, Content: []byte("{}")}}
	l.Design.Journal.External = refs.Registry{planKind: l.Store, resultKind: l.Store, "hypothesis": c}
	s := &verify.Store{Design: l.Design, Clock: c, Sources: c}
	source := l.put("dataset", "data", "data")
	x, err := s.Seal(study, me, verify.SealRequest{RequestID: "seal", Source: source, Columns: []string{"unit"}})
	must(t, err)
	var snapshot refs.Ref
	must(t, l.Design.Read(study, func(r *design.Reader) error {
		o, err := r.Version("snapshot", x.Snapshot.ID, 0)
		snapshot = o.Ref
		return err
	}))
	var saved verify.Saved
	soon(t, "saving", func() (err error) {
		saved, err = s.Save(study, me, verify.SaveRequest{Head: design.Head{RequestID: "save", ID: "p"}, Draft: verify.Draft{Schema: "ariadne.protocol/v1",
			Origin: verify.Origin{Branch: "explore", Reason: "worth a test"}, Hypothesis: &c.hypothesis.Ref, StopRule: "one attempt",
			Arms:             []verify.Arm{{ID: "main", Analysis: &p.Analysis, SimulationResult: &result}},
			RevisionCriteria: []verify.Criterion{{ID: "k1", Arm: "main", Comparison: "primary", Kind: verify.Judgment, Evidence: "difference", WouldChange: "narrow it"}},
			Data:             verify.Data{Snapshot: &snapshot, PublishedN: 2}, Caps: verify.Caps{Attempts: 1, Minutes: 1}, Reveal: verify.Rule{When: "manual", Absent: "wait"}}})
		return err
	})
	soon(t, "the page of a draft", func() error {
		p, err := s.Page(study, "p", 1)
		if len(p.Lacks) != 0 {
			t.Error(p.Lacks)
		}
		return err
	})
	soon(t, "the lock", func() error {
		_, err := s.Lock(study, me, verify.LockRequest{RequestID: "lock", ID: "p", BaseVersion: 1, ProtocolSHA256: saved.ProtocolSHA256})
		return err
	})
	soon(t, "the preparation", func() error {
		r, err := s.Readiness(study, "p", 1, "main", nil)
		if r.Simulation.Verdict != Pass || r.Simulation.Analysis != p.Analysis {
			t.Error(r.Simulation)
		}
		return err
	})
}
