package design

import (
	"errors"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// What is incomplete or contradicts itself is refused before anything is
// written.
func TestIncompleteRequests(t *testing.T) {
	t.Parallel()
	l, launch, _ := launched(t)
	material, formal := l.refs["material"], l.keep("measure", "formal")
	pilot := PilotRequest{Trial: Trial{Material: material, Checks: Checks{passed, passed, passed}, Batch: "b", Keys: []string{"x-1"}}}
	source := DomainSource{formal, []string{"observe_unit"}}
	domain := DomainRequest{Unit: "person", Normalize: "exact", Sources: []DomainSource{source}, Confirm: true, Reason: "逐项核对"}
	launch.ID, launch.BaseVersion = "other", 0

	savePilot := func(change func(*PilotRequest)) error {
		q := pilot
		q.Head = l.head("", 0)
		change(&q)
		_, err := l.SavePilot(study, me, q)
		return err
	}
	saveDomain := func(change func(*DomainRequest)) error {
		q := domain
		q.Head = l.head("", 0)
		change(&q)
		_, err := l.SaveDomain(study, me, q)
		return err
	}
	saveLaunch := func(change func(*LaunchRequest)) error {
		q := launch
		q.Head, q.Units = l.head("other", 0), slices.Clone(q.Units)
		change(&q)
		_, err := l.SaveLaunch(study, me, q)
		return err
	}
	saveMaterial := func(change func(*MaterialRequest)) error {
		q := wording(t)
		q.Head = l.head("", 0)
		change(&q)
		_, err := l.SaveMaterial(study, me, q)
		return err
	}
	for name, err := range map[string]error{
		"pilot without a batch":    savePilot(func(q *PilotRequest) { q.Batch = "" }),
		"key twice":                savePilot(func(q *PilotRequest) { q.Keys = []string{"x-1", "x-1"} }),
		"unknown state of a check": savePilot(func(q *PilotRequest) { q.Checks.Order = "fine" }),
		"failure without a change": savePilot(func(q *PilotRequest) {
			q.Checks.Comprehension = failed
			q.Failures = []Failure{{"comprehension", &material, " ", 2}}
		}),
		"unknown normalization":     saveDomain(func(q *DomainRequest) { q.Normalize = "fuzzy" }),
		"confirmed without reason":  saveDomain(func(q *DomainRequest) { q.Reason = "" }),
		"domain without sources":    saveDomain(func(q *DomainRequest) { q.Sources = nil }),
		"source twice":              saveDomain(func(q *DomainRequest) { q.Sources = []DomainSource{source, source} }),
		"source without columns":    saveDomain(func(q *DomainRequest) { q.Sources = []DomainSource{{Source: formal}} }),
		"person in two teams":       saveLaunch(func(q *LaunchRequest) { q.Units = append(q.Units, Unit{q.Units[0].Observe, "T02"}) }),
		"person without a team":     saveLaunch(func(q *LaunchRequest) { q.Units[0].Assign = "" }),
		"unknown state of a review": saveLaunch(func(q *LaunchRequest) { q.Review.State = "soon" }),
		"review without a digest":   saveLaunch(func(q *LaunchRequest) { q.Review.Document = ptr("letter.pdf") }),
		"version twice":             saveMaterial(func(q *MaterialRequest) { q.Versions[1].ID = q.Versions[0].ID }),
		"version without text":      saveMaterial(func(q *MaterialRequest) { q.Versions[0].Text, q.Versions[0].Carries = "", nil }),
		"nothing concluded": func() error {
			_, err := l.Conclude(study, me, ConclusionRequest{RequestID: "c", Alignment: refs.Ref{Study: study, Kind: "alignment_map", ID: "a", Version: 1}, Reason: "x"})
			return err
		}(),
		"accepted without reason": func() error {
			_, err := l.AcceptOverlap(study, me, AcceptRequest{RequestID: "a", Source: formal, Domain: refs.Ref{Study: study, Kind: "unit_domain", ID: "d", Version: 1}})
			return err
		}(),
		"unknown rule for missing values": func() error {
			_, err := Assigned{}.Population(Rule{Missing: "drop"})
			return err
		}(),
	} {
		if !errors.Is(err, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	must(t, savePilot(func(*PilotRequest) {}))
	must(t, saveDomain(func(*DomainRequest) {}))
	must(t, saveLaunch(func(*LaunchRequest) {}))
	must(t, saveMaterial(func(*MaterialRequest) {}))
}
