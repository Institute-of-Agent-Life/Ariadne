package trial

import (
	"maps"
	"reflect"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

// The decision suite needs one real run and no derived one.
func TestDecision(t *testing.T) {
	t.Parallel()
	f := t04.New(t)
	f.Load(t, "A")
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *bench)
	}{
		{"Flow", decisionFlow}, {"Shape", decisionShape}, {"Withdrawals", withdrawals}, {"Basis", decisionBasis},
		{"CitedOnce", citedOnce}, {"MetClaims", metClaims}, {"Unreplayable", unreplayable}, {"ChangesGap", changesGap},
	} {
		t.Run(tc.name, func(t *testing.T) { t.Parallel(); tc.run(t, newBench(t, f.Runs, f.Work, f.IDs["A"])) })
	}
}

func material(id string) func(*Start) { return func(x *Start) { x.Material = id } }

// reminded copies the sample session that depended on one reminder.
func reminded(t *testing.T) func(*End) {
	var sample End
	study.Load(t, "sessions/next-reminder/end", &sample)
	return func(x *End) { x.Segments, x.ExternalReminders = sample.Segments, sample.ExternalReminders }
}

func decisionFlow(t *testing.T, s *bench) {
	_, e := s.Materials("registry", 0, Materials{Materials: []Material{{"one", "a", 2}, {"two", "a", 2}}})
	t04.Must(t, e)
	ref := s.session(t, "a", NextDay, material("one"), reminded(t))
	var a Start
	t04.Must(t, s.Read("sessions/a/start.json", &a))
	var v Decision
	study.Load(t, "decisions/incomplete", &v)
	v.Criteria = a.CriteriaLock
	v.PerCriterion[0].Sessions = []SessionRef{ref}
	_, e = s.Decision("decide", "first", v)
	expect(t, e, RetestMissing, "retest")
	retest := s.session(t, "b", NextDay, material("two"), reminded(t))
	v.Retest = &retest
	_, e = s.Decision("decide", "first", v)
	t04.Must(t, e)
	_, e = s.Criteria("late", 1, Criteria{ChosenBy: "researcher"})
	t04.Must(t, e)
	var late Criteria
	t04.Must(t, s.Read("criteria/v2.json", &late))
	v.Criteria = Lock{2, t04.SHA(t04.JSON(t, late))}
	_, e = s.Decision("changed", "other", v)
	expect(t, e, Unlocked, "criteria")
	v.Criteria = a.CriteriaLock
	before, e := s.ReplayDecision("first")
	t04.Must(t, e)
	var correction Correction
	study.Load(t, "sessions/next-reminder/corrections/v1", &correction)
	_, e = s.Correct("adjust", "a", 0, correction)
	t04.Must(t, e)
	after, e := s.ReplayDecision("first")
	t04.Must(t, e)
	latest, e := s.Summary()
	t04.Must(t, e)
	if before.Sessions["a"].Failed[Independent] != Reminder || before.Sessions["a"].Human != 25 || after.Sessions["a"].Human != 25 || latest.Sessions["a"].Human != 30 {
		t.Fatal(before, after, latest)
	}
	rev := Revision{DecisionRef: "first", Rule: "1", Original: "old", Change: "change", Conditions: "when", Affected: "demo", Acceptance: "rerun"}
	rev.Status.Written = &Milestone{"2025-09-30T09:00:00Z", []string{"first"}}
	_, e = s.Revision("r1", "r", 0, rev)
	t04.Must(t, e)
	_, e = s.Revision("r2", "another", 0, rev)
	expect(t, e, Conflict, "rule")
	reset := rev
	reset.Status.Written = nil
	_, e = s.Revision("r3", "r", 1, reset)
	expect(t, e, Conflict, "status")
	rev.Status.Implemented = rev.Status.Written
	_, e = s.Revision("r3", "r", 1, rev)
	t04.Must(t, e)
}

func decisionShape(t *testing.T, b *bench) {
	b.begin(t, "retell", Retell, nil)
	end := b.complete(t, "retell", Retell)
	n := 0
	verify := func(kind string, edit fields) error {
		n++
		id := "d" + string(rune('a'+n/26)) + string(rune('a'+n%26))
		k := DecisionKind
		if kind == "withdraw" {
			k = Withdraw
			b.decide(t, "adopted-"+id, "adopt_exception", b.now, fields{"outputs": []objectRef{b.proposal}})
			linked := fields{"target_decision": "adopted-" + id, "from_point": b.proposal}
			maps.Copy(linked, edit)
			edit = linked
		}
		ref := bind(t, b.Store, "retell", id, k, b.decide(t, id, kind, b.now, edit))
		return b.VerifyEvidence("retell", end, *ref)
	}
	for kind, special := range map[string][]string{
		"defer":    {"target", "claim_sha256", "reopen_condition", "impact"},
		"reject":   {"target", "claim_sha256", "reopen_condition", "impact"},
		"withdraw": {"target_decision", "from_point", "carried", "not_carried"},
	} {
		t04.Must(t, verify(kind, nil))
		for _, field := range append(special, "proposed_by", "executed_by", "decided_by", "inputs", "reason", "evidence", "seen", "preview_sha256", "entry", "at", "outputs") {
			expect(t, verify(kind, fields{field: nil}), Invalid, field)
		}
	}
	for _, tc := range []struct {
		field string
		value any
	}{
		{"decided_by", " "}, {"decided_by", t04.SHA([]byte("executor"))}, {"target", objectRef{"proposal", "p", 0}},
		{"claim_sha256", "synthetic"}, {"preview_sha256", "synthetic"}, {"entry", "tree"}, {"impact", ""}, {"at", "yesterday"},
	} {
		expect(t, verify("reject", fields{tc.field: tc.value}), Invalid, tc.field)
	}
	expect(t, verify("reject", fields{"kind": "refuse"}), WrongKind, "decision")
	expect(t, verify("reject", fields{"schema": "ariadne.decision/v2"}), WrongKind, "decision")
	expect(t, verify("reject", fields{"study": Study{ID: "t04"}}), WrongStudy, "decision")
	// Records older than the decision entry carry explicit nulls.
	t04.Must(t, verify("reject", fields{"entry": "legacy", "preview_sha256": rawNull}))
	t04.Must(t, verify("reject", fields{"entry": "migrated", "preview_sha256": rawNull, "seen": rawNull}))
	expect(t, verify("reject", fields{"preview_sha256": rawNull}), Invalid, "preview_sha256")
	expect(t, verify("reject", fields{"entry": "legacy", "seen": rawNull}), Invalid, "seen")
	b.end(t, "retell", end)
	b.passed(t, "retell")
	// The target digest is pinned, so an incomplete refusal cannot replace it.
	disturb(t, b.Workspace+"/decisions/retell.json", set(t, "decided_by", nil), func() { b.failed(t, "retell", Refusal, WrongDigest) })
	b.passed(t, "retell")
}

func withdrawals(t *testing.T, b *bench) {
	b.session(t, "next", NextDay, nil, nil)
	b.session(t, "retell", Retell, nil, nil)
	b.passed(t, "next")
	b.passed(t, "retell")
	dir := b.Workspace + "/decisions/"
	// The withdrawn decision is not pinned by the evidence. Its loss must show.
	for field, reason := range map[string]Reason{"decided_by": Invalid, "inputs": Invalid, "outputs": Invalid} {
		disturb(t, dir+"adopted-next.json", set(t, field, nil), func() { b.failed(t, "next", OldVersion, reason) })
	}
	disturb(t, dir+"adopted-next.json", set(t, "kind", "refuse"), func() { b.failed(t, "next", OldVersion, Invalid) })
	disturb(t, dir+"adopted-next.json", set(t, "outputs", []objectRef{{"proposal", "p", 2}}), func() { b.failed(t, "next", OldVersion, WrongVersion) })
	disturb(t, dir+"adopted-next.json", set(t, "outputs", []objectRef{{"proposal", "other", 1}}), func() { b.failed(t, "next", OldVersion, WrongVersion) })
	b.passed(t, "next")

	// An incomplete withdrawal leaves the refusal in force. A complete one ends it.
	from := fields{"target_decision": "retell", "from_point": objectRef{"proposal", "p", 1}}
	at := b.now.Add(time.Minute)
	for _, edit := range []fields{{"decided_by": nil}, {"carried": nil}, {"from_point": objectRef{"proposal", "p", 2}}, {"from_point": objectRef{"proposal", "other", 1}}, {"at": stamp(b.now.Add(-time.Minute))}} {
		bad := maps.Clone(from)
		maps.Copy(bad, edit)
		b.decide(t, "undo", "withdraw", at, bad)
		b.passed(t, "retell")
	}
	b.decide(t, "undo", "withdraw", at, from)
	b.failed(t, "retell", Refusal, Invalid)
	b.decide(t, "undo", "withdraw", instant(b.after).Add(time.Minute), from)
	b.passed(t, "retell")

	// The first withdrawal stays valid when it is repeated. The repeat is not.
	end := End{EndedAt: b.after}
	day := instant(b.before).AddDate(0, 0, -1)
	again := fields{"target_decision": "adopted-next", "from_point": b.proposal}
	repeat := bind(t, b.Store, "next", "repeat", Withdraw, b.decide(t, "repeat", "withdraw", day.Add(time.Nanosecond), again))
	expect(t, b.VerifyEvidence("next", end, *repeat), Invalid, "withdrawn")
	b.passed(t, "next")
	// Another spelling may open the file but is not the name of the record.
	alias := b.decide(t, "retell", "reject", b.now, nil)
	alias.Path = "workspace/decisions/RETELL.json"
	expect(t, b.VerifyEvidence("next", end, *bind(t, b.Store, "next", "alias", DecisionKind, alias)), EvidenceMissing, "target")
	nested := bind(t, b.Store, "next", "nested", Withdraw, b.decide(t, "nested", "withdraw", day.Add(time.Nanosecond), fields{"target_decision": "next", "from_point": b.proposal}))
	expect(t, b.VerifyEvidence("next", end, *nested), Invalid, "target_decision")
}

// rework prepares a decision over one failed session and a qualified retest.
func rework(t *testing.T, b *bench) Decision {
	t.Helper()
	_, e := b.Materials("registry", 0, Materials{Materials: []Material{{"one", "a", 2}, {"two", "a", 2}}})
	t04.Must(t, e)
	failed := b.session(t, "a", NextDay, func(x *Start) { x.Material, x.Pair = "one", "a" }, reminded(t))
	retest := b.session(t, "b", NextDay, func(x *Start) { x.Material, x.Pair = "two", "b" }, nil)
	b.failed(t, "a", Independent, Reminder)
	b.passed(t, "b")
	var start Start
	t04.Must(t, b.Read("sessions/a/start.json", &start))
	var v Decision
	study.Load(t, "decisions/incomplete", &v)
	v.Criteria = start.CriteriaLock
	v.PerCriterion[0].Sessions = []SessionRef{failed}
	v.Retest = &retest
	return v
}

func decisionBasis(t *testing.T, b *bench) {
	v := rework(t, b)
	// Version 1 replaces the end and version 2 only its segments, so the
	// result of version 2 still depends on version 1.
	var end End
	t04.Must(t, b.Read("sessions/a/end.json", &end))
	end.ErrorsFound = 7
	_, e := b.Correct("fix-1", "a", 0, Correction{Reason: "recount", End: &end})
	t04.Must(t, e)
	_, e = b.Correct("fix-2", "a", 1, Correction{Reason: "timing", Segments: []Segment{{"hands_on", 11}}})
	t04.Must(t, e)
	two := 2
	v.PerCriterion[0].Sessions[0].Correction = &two
	made, e := b.Decision("decide", "first", v)
	t04.Must(t, e)
	before, e := b.ReplayDecision("first")
	t04.Must(t, e)
	if m := before.Sessions["a"]; m.Human != 11 || m.ErrorsFound != 7 {
		t.Fatal(m)
	}
	same := func() {
		t.Helper()
		after, e := b.ReplayDecision("first")
		t04.Must(t, e)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("replay drifted\n%+v\n%+v", before, after)
		}
	}
	// Later legal changes: the retest material is dropped, a correction is
	// added, and an unrelated session starts.
	_, e = b.Materials("registry-2", 1, Materials{Materials: []Material{{"one", "a", 2}}})
	t04.Must(t, e)
	same()
	_, e = b.Correct("fix-3", "a", 2, Correction{Reason: "timing", Segments: []Segment{{"hands_on", 90}}})
	t04.Must(t, e)
	same()
	b.begin(t, "c", Retell, nil)
	same()
	if m := b.metrics(t, "a"); m.Human != 90 {
		t.Fatal("latest summary ignored the correction", m)
	}
	replay := func(reason Reason, field string) func() {
		return func() {
			t.Helper()
			_, e := b.ReplayDecision("first")
			expect(t, e, reason, field)
		}
	}
	disturb(t, file(b.Store, "sessions/a/corrections/v1.json"), swap(`"errors_found":7`, `"errors_found":8`), replay(WrongDigest, "basis.sessions"))
	disturb(t, file(b.Store, "sessions/a/corrections/v2.json"), swap(`"minutes":11`, `"minutes":12`), replay(WrongDigest, "basis.sessions"))
	disturb(t, file(b.Store, "sessions/b/start.json"), swap(`"order_index":1`, `"order_index":3`), replay(WrongDigest, "basis.sessions"))
	disturb(t, file(b.Store, "sessions/b/end.json"), swap(`"errors_found":1`, `"errors_found":2`), replay(WrongDigest, "basis.sessions"))
	disturb(t, file(b.Store, "sessions/a/corrections/v1.json"), func([]byte) []byte { return []byte("{") }, replay(WrongDigest, "basis.sessions"))
	disturb(t, file(b.Store, "decisions/first.json"), swap(`"tool_outcome":"`, `"tool_outcome":"x`), replay(WrongDigest, "decisions/first.json"))
	disturb(t, b.Workspace+"/decisions/adopted-b.json", set(t, "outputs", []objectRef{{"proposal", "p", 2}}), replay(WrongVersion, "retest"))
	disturb(t, file(b.Store, "requests/registry.json"), swap(`"id":"two"`, `"id":"six"`), replay(WrongDigest, "basis.materials"))
	same()
	if made.Basis == nil || made.Basis.Materials.Version != 1 || len(made.Basis.Materials.Used) != 2 || len(made.Basis.Sessions) != 2 {
		t.Fatalf("basis %+v", made.Basis)
	}
	chain := []string{t04.SHA(t04.Read(t, file(b.Store, "sessions/a/corrections/v1.json"))), t04.SHA(t04.Read(t, file(b.Store, "sessions/a/corrections/v2.json")))}
	if c := made.Basis.Sessions[0].Correction; c == nil || *c != (CorrectionBasis{2, t04.SHA(t04.JSON(t, chain))}) || made.Basis.Sessions[1].Correction != nil {
		t.Fatalf("correction basis %+v", made.Basis.Sessions)
	}
}

func citedOnce(t *testing.T, b *bench) {
	_, e := b.Criteria("two", 1, Criteria{ChosenBy: "observer", Criteria: []Criterion{{"reminders", "alone", "external_reminders", 0}, {"judged", "judged by the researcher", "opinion", "fair"}}})
	t04.Must(t, e)
	v := rework(t, b)
	// The retest and another session form a pair, which a second count of the
	// retest would break.
	mate := b.session(t, "mate", NextDay, func(x *Start) { x.Material, x.Equiv, x.Tool, x.Pair = "far", "b", "new", "b" }, nil)
	v.PerCriterion = []Assessment{{"reminders", false, v.PerCriterion[0].Sessions}, {"judged", true, []SessionRef{*v.Retest, mate}}}
	_, e = b.Decision("decide", "first", v)
	t04.Must(t, e)
	got, e := b.ReplayDecision("first")
	t04.Must(t, e)
	if len(got.Sessions) != 3 || len(got.Pairs) != 1 || got.Pairs[0].Old != "b" {
		t.Fatal(got)
	}
	var made Decision
	t04.Must(t, b.Read("decisions/first.json", &made))
	if len(made.Basis.Sessions) != 3 {
		t.Fatal("retest counted twice", made.Basis.Sessions)
	}
	_, e = b.Correct("fix", "b", 0, Correction{Reason: "timing", Segments: []Segment{}})
	t04.Must(t, e)
	one := 1
	retest := *v.Retest
	retest.Correction = &one
	mixed := v
	mixed.Retest = &retest
	_, e = b.Decision("mixed", "second", mixed)
	expect(t, e, Conflict, "correction")
	mixed.PerCriterion = []Assessment{v.PerCriterion[0], {"judged", true, []SessionRef{retest, mate}}}
	_, e = b.Decision("mixed", "second", mixed)
	t04.Must(t, e)
}

func metClaims(t *testing.T, b *bench) {
	v := rework(t, b)
	refuse := func(reason Reason, field string, edit func(*Decision)) {
		t.Helper()
		x := v
		x.PerCriterion = []Assessment{v.PerCriterion[0]}
		if edit != nil {
			edit(&x)
		}
		_, e := b.Decision("decide", "first", x)
		expect(t, e, reason, field)
	}
	refuse(AnswerMismatch, "per_criterion", func(x *Decision) { x.PerCriterion[0].Met = true })
	refuse(AnswerMismatch, "per_criterion", func(x *Decision) { x.PerCriterion[0].Met, x.Retest, x.Outcome = true, nil, Continue })
	refuse(RetestMissing, "retest", func(x *Decision) { x.Retest = nil })
	name := file(b.Store, "evidence/a-session.json")
	disturb(t, name, swap(`"response":null`, `"response": null`), func() { refuse(WrongDigest, "per_criterion", nil) })
	disturb(t, file(b.Store, "evidence/b-session.json"), swap(`"response":null`, `"response": null`), func() { refuse(WrongDigest, "retest", nil) })
	// A record that no longer shows the version is broken evidence, unlike a
	// participant who chose a wrong one.
	other := set(t, "outputs", []objectRef{{"proposal", "p", 2}})
	disturb(t, b.Workspace+"/decisions/adopted-b.json", other, func() { refuse(WrongVersion, "retest", nil) })
	disturb(t, b.Workspace+"/decisions/adopted-a.json", other, func() { refuse(WrongVersion, "per_criterion", nil) })
	old := t04.Read(t, name)
	remove(t, name)
	refuse(EvidenceMissing, "per_criterion", nil)
	t04.Write(t, name, old)
	// A participant who looked at the wrong version is a result like any other.
	lost := b.session(t, "c", NextDay, func(x *Start) { x.Material, x.Pair = "one", "c" }, func(x *End) {
		ch := x.Checks[OldVersion]
		for i, r := range ch.Evidence {
			if r.Kind == View {
				ch.Evidence[i] = *bind(t, b.Store, "c", "c-elsewhere", View, b.look(t, "elsewhere", objectRef{"proposal", "p", 2}))
			}
		}
	})
	b.failed(t, "c", OldVersion, WrongVersion)
	wrong := v
	wrong.Outcome, wrong.Retest = Continue, nil
	wrong.PerCriterion = []Assessment{{v.PerCriterion[0].ID, true, []SessionRef{lost}}}
	_, e := b.Decision("wrong", "wrong", wrong)
	t04.Must(t, e)
	// The researcher may still stop on a failed session without a retest.
	stop := v
	stop.Outcome, stop.Retest = Stop, nil
	_, e = b.Decision("stop", "stop", stop)
	t04.Must(t, e)
	// Stopping needs no proof, but its replay shows numbers and does.
	whole, e := b.ReplayDecision("stop")
	t04.Must(t, e)
	disturb(t, b.Workspace+"/decisions/adopted-a.json", other, func() {
		_, e := b.ReplayDecision("stop")
		expect(t, e, WrongVersion, "per_criterion")
		again := stop
		_, e = b.Decision("stop-late", "stop-late", again)
		t04.Must(t, e)
	})
	again, e := b.ReplayDecision("stop")
	t04.Must(t, e)
	if !reflect.DeepEqual(whole, again) {
		t.Fatal(whole, again)
	}
	_, e = b.Decision("decide", "first", v)
	t04.Must(t, e)
	got, e := b.ReplayDecision("first")
	t04.Must(t, e)
	if got.Sessions["a"].Failed[Independent] != Reminder || got.Sessions["b"].Status != Passed {
		t.Fatal(got)
	}
	_, e = b.Criteria("text", 1, Criteria{ChosenBy: "observer", Criteria: []Criterion{{"c", "text", "help_requests", "few"}}})
	expect(t, e, Invalid, "threshold")
}

func unreplayable(t *testing.T, b *bench) {
	v := rework(t, b)
	log := b.Workspace + "/events.jsonl"
	good := v
	good.PerCriterion = []Assessment{{v.PerCriterion[0].ID, true, []SessionRef{*v.Retest}}}
	good.Outcome, good.Retest = Continue, nil
	tested := v
	tested.Outcome = Stop
	// Only the replay source of the changes evidence breaks.
	t04.Write(t, log, []byte("{"))
	b.failed(t, "b", Night, ReplayUnavailable)
	_, e := b.Decision("met", "met", good)
	expect(t, e, ReplayUnavailable, "per_criterion")
	_, e = b.Decision("retest", "retest", tested)
	expect(t, e, ReplayUnavailable, "retest")
	remove(t, log)
	b.passed(t, "b")
	_, e = b.Decision("met", "met", good)
	t04.Must(t, e)
	_, e = b.Decision("retest", "retest", tested)
	t04.Must(t, e)
}

// changesGap depends on bundle.Changes reporting a gap in the journal. An empty
// range must never stand for a history that is missing.
func changesGap(t *testing.T, b *bench) {
	b.session(t, "next", NextDay, nil, nil)
	b.passed(t, "next")
	task := b.Workspace + "/tasks/lost/task.json"
	t04.Write(t, task, []byte(`{"schema":"ariadne.task/v1","task_id":"lost"}`))
	b.failed(t, "next", Night, ReplayUnavailable)
	if m := b.metrics(t, "next"); m.Checks[Night] != Unverified {
		t.Fatal(m)
	}
	remove(t, task)
	b.passed(t, "next")
}
