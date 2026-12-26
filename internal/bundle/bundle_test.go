package bundle

import (
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestCursor(t *testing.T) {
	t.Parallel()
	index := EventIndex{2, 4}
	if index.Cursor(3) != 2 || index.After(3)[0] != 4 {
		t.Fatal("cursor 3 must resolve to 2 then 4")
	}
}

func TestBundle(t *testing.T) {
	t.Parallel()
	f, alone := study.New(t, true), study.New(t, false)
	t04.Write(t, f.Work+"/comparisons/sequence.json", f.Sequence)
	q := Request{Profile: Handoff, Study: Study{ID: "t04", Synthetic: true}, Settings: Settings{IncludeRaw: true}}
	p, e := Preview(f.Runs, f.Work, q)
	if e != nil {
		t.Fatalf("%#v", e)
	}
	if len(p.Items) == 0 {
		t.Fatal("empty handoff")
	}
	for name, fn := range map[string]func(*testing.T, *study.Fixture, Request){"Handoff": handoff, "Raw": rawTest, "Shared": sharedTest, "Pending": pendingTest, "Processes": processes,
		"Ownership": ownershipTest, "Edges": edgesTest, "Contrast": contrastTest, "Steps": stepsTest, "Words": wordsTest, "Absent": absentTest, "Runs": runsTest, "History": historyTest, "Idle": idleTest,
		"Holes": holesTest, "Sources": sourcesTest, "Boundaries": boundariesTest, "Damage": damageTest, "Lean": leanTest, "Received": receivedTest, "Models": modelsTest, "Spelling": spellingTest,
		"Gaps": gapsTest, "Earlier": earlierTest, "Parts": partsTest, "Twins": twinsTest, "Evidence": evidenceTest,
		"Chained": chainedTest, "Cited": citedTest, "Passages": passagesTest, "Undecided": undecidedTest, "Rested": restedTest, "Drafts": draftsTest, "First": firstTest, "Discussions": discussionsTest, "Sealed": sealedTest, "Typed": typedTest, "Loose": looseTest, "BrokenLine": brokenLineTest, "Policies": policiesTest} {
		t.Run(name, func(t *testing.T) { t.Parallel(); fn(t, f, q) })
	}
	for name, fn := range map[string]func(*testing.T, *study.Fixture, Request){"Interrupted": interruptedTest, "Restricted": restrictedTest, "Basis": basisTest, "Sessions": sessionsTest} {
		t.Run(name, func(t *testing.T) { t.Parallel(); fn(t, alone, q) })
	}
	t.Run("Scripts", func(t *testing.T) { t.Parallel(); scriptsTest(t, f.Suite) })
	t.Run("Projections", func(t *testing.T) { t.Parallel(); projections(t, alone) })
}
