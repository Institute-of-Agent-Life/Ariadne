package trial

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

func TestDecision(t *testing.T) {
	t.Parallel()
	f := study.New(t, false)
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *bench)
	}{
		{"Flow", decisionFlow}, {"Refusals", refusals}, {"Interrupted", interrupted}, {"Versions", versions}, {"Views", views}, {"Damage", damage}, {"Basis", decisionBasis},
		{"CitedOnce", citedOnce}, {"MetClaims", metClaims}, {"Unreplayable", unreplayable}, {"ChangesGap", changesGap},
	} {
		t.Run(tc.name, func(t *testing.T) { t.Parallel(); tc.run(t, newBench(t, f)) })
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

// refusals looks for the reason of a refusal in each kind of decision.
func refusals(t *testing.T, b *bench) {
	var x *record.Decision
	b.other = map[Kind]func() *Target{DecisionKind: func() *Target { return b.cite(t, x) }}
	for _, tc := range []struct {
		id     string
		make   func() *record.Decision
		reason Reason
	}{
		{"deferred", func() *record.Decision { return b.hold(t, record.Defer) }, ""},
		{"rejected", func() *record.Decision { return b.hold(t, record.Reject) }, ""},
		{"adopted", func() *record.Decision { return b.adopt(t) }, AnswerMismatch},
	} {
		x = tc.make()
		b.session(t, tc.id, Retell, nil, nil)
		end := End{EndedAt: b.after}
		t04.Must(t, b.VerifyEvidence(tc.id, end, *b.refs[tc.id][DecisionKind]))
		if tc.reason == "" {
			b.passed(t, tc.id)
		} else {
			b.failed(t, tc.id, Refusal, tc.reason)
		}
		undone := b.withdraw(t, x)
		b.failed(t, tc.id, Refusal, Invalid)
		for k, x := range map[Kind]*record.Decision{Withdraw: x, DecisionKind: undone} {
			expect(t, b.VerifyEvidence(tc.id, end, *bind(t, b.Store, tc.id, tc.id+"-as-"+string(k), k, b.cite(t, x))), WrongKind, "decision")
		}
	}
	// One that was withdrawn after the session is still what was found in it.
	x = b.hold(t, record.Defer)
	b.session(t, "early", Retell, nil, func(x *End) { x.AdoptedAt = stamp(time.Now()); x.EndedAt = x.AdoptedAt })
	b.withdraw(t, x)
	b.passed(t, "early")
	expect(t, b.VerifyEvidence("early", End{EndedAt: stamp(b.now)}, *b.refs["early"][DecisionKind]), WrongTime, "target")

	// The same name stands for another study without the synthetic mark.
	twin := b.Store
	twin.Study.Synthetic = false
	first(t, twin)
	end := window(t, twin, "twin", b.before, b.after, Retell)
	expect(t, twin.VerifyEvidence("twin", end, *bind(t, twin, "twin", "foreign", DecisionKind, b.cite(t, x))), WrongStudy, "decision")
}

// interrupted cuts off the withdrawal of a cited decision. Until somebody completes
// it nobody can tell whether that decision still stood, and looking changes nothing.
func interrupted(t *testing.T, b *bench) {
	x := b.hold(t, record.Reject)
	b.other = map[Kind]func() *Target{DecisionKind: func() *Target { return b.cite(t, x) }}
	of := b.session(t, "retell", Retell, nil, nil)
	b.passed(t, "retell")
	end, ref := End{EndedAt: b.after}, *b.refs["retell"][DecisionKind]
	keep := func(id string) error {
		var v Decision
		study.Load(t, "decisions/incomplete", &v)
		var start Start
		t04.Must(t, b.Read("sessions/retell/start.json", &start))
		v.Criteria, v.Outcome, v.Retest = start.CriteriaLock, Continue, nil
		v.PerCriterion = []Assessment{{v.PerCriterion[0].ID, true, []SessionRef{of}}}
		_, e := b.Decision(id, id, v)
		return e
	}
	t04.Must(t, keep("whole"))

	stop := errors.New("cut")
	d, e := branch.Open(b.Runs, b.Workspace)
	t04.Must(t, e)
	defer d.Close()
	d.Configure = func(s *jobs.Store) {
		s.Fault = func(stage string) error {
			if stage == "decision-intent" {
				return stop
			}
			return nil
		}
	}
	r := decision.Request{RequestID: "cut", Study: record.Study(b.Study), Kind: record.Withdraw, By: "observer", Reason: "synthetic", Withdraw: &decision.Withdraw{TargetDecision: x.ID}}
	p, e := decision.Examine(d, r)
	t04.Must(t, e)
	r.PreviewSHA256 = p.SHA256
	if _, e = decision.Decide(d, r); !errors.Is(e, stop) {
		t.Fatal(e)
	}
	before := tree(t, b.Workspace+"/decisions")
	expect(t, b.VerifyEvidence("retell", end, ref), ReplayUnavailable, "decision")
	b.failed(t, "retell", Refusal, ReplayUnavailable)
	if m := b.metrics(t, "retell"); m.Checks[Refusal] != Unverified {
		t.Fatal(m)
	}
	expect(t, keep("early"), ReplayUnavailable, "per_criterion")
	if !reflect.DeepEqual(before, tree(t, b.Workspace+"/decisions")) {
		t.Fatal("looking completed the withdrawal")
	}

	root, e := os.OpenRoot(b.Workspace)
	t04.Must(t, e)
	defer root.Close()
	t04.Must(t, record.Reconcile(root, nil))
	expect(t, b.VerifyEvidence("retell", end, ref), Invalid, "withdrawn")
	b.failed(t, "retell", Refusal, Invalid)
}

// versions compares what was opened on the next day with the version that the
// withdrawal of the day before points to.
func versions(t *testing.T, b *bench) {
	exception := func() *record.Decision { return b.withdraw(t, b.adopt(t)) }
	line := 0 // versions of the mainline so far
	mainline := func() *record.Decision {
		x := b.withdraw(t, b.choose(t, b.derived, line), 1)
		line = x.Output("mainline").Version
		return x
	}
	// Until the researcher chose, the newest run was the mainline.
	first := b.ids["C"]
	seen := b.at("record", "n0008", "")
	for _, tc := range []struct {
		id     string
		from   func() *record.Decision
		view   string
		on     func(*session.Event) // what was opened there, if not the run
		reason Reason
	}{
		{"exception", exception, b.derived, nil, ""},
		{"exception-base", exception, b.run, nil, WrongVersion},
		{"exception-record", exception, b.derived, seen, ""},
		{"exception-other", exception, b.derived, b.at("run", b.run, ""), ReplayMismatch},
		{"mainline", mainline, first, nil, ""},
		{"mainline-left", mainline, b.derived, nil, WrongVersion},
		{"mainline-record", mainline, first, seen, ""},
		{"mainline-other", mainline, first, b.at("run", b.derived, ""), ReplayMismatch},
		{"mainline-branch", mainline, first, b.at("record", "n0008", "aside"), ReplayMismatch},
		{"rejection", func() *record.Decision { return b.withdraw(t, b.hold(t, record.Reject)) }, b.derived, nil, WrongKind},
		{"text", func() *record.Decision { return b.withdraw(t, b.quote(t), 0) }, b.derived, nil, WrongKind},
	} {
		b.other = map[Kind]func() *Target{Withdraw: func() *Target { return b.cite(t, tc.from()) }, View: func() *Target { return b.look(t, tc.view, tc.on) }}
		if tc.reason == ReplayMismatch { // such a view is no evidence at all
			b.begin(t, tc.id, NextDay, nil)
			_, e := b.End("end-"+tc.id, tc.id, b.complete(t, tc.id, NextDay))
			expect(t, e, ReplayMismatch, "view.place")
			continue
		}
		b.session(t, tc.id, NextDay, nil, nil)
		if tc.reason == "" {
			b.passed(t, tc.id)
		} else {
			b.failed(t, tc.id, OldVersion, tc.reason)
		}
	}
	// What was withdrawn on the same day is not found again on the next one.
	b.begin(t, "same-day", NextDay, func(x *Start) { x.StartedAt = stamp(b.now.Add(-time.Hour)) })
	ref := bind(t, b.Store, "same-day", "today", Withdraw, b.cite(t, exception()))
	expect(t, b.VerifyEvidence("same-day", End{EndedAt: b.after}, *ref), WrongTime, "target")
}

// views accepts only a line that records what the researcher opened, and that the
// session itself counts.
func views(t *testing.T, b *bench) {
	b.begin(t, "next", NextDay, nil)
	end := End{EndedAt: b.after}
	log := "sessions/" + refs.Study(b.Study).Dir() + "/activity.jsonl"
	same := func(*session.Event) {}
	var picked struct{ ID string }
	pair := b.selected(t, b.run)
	t04.Must(t, json.Unmarshal(t04.Read(t, pair), &picked))
	last := "" // the request of the line before
	for i, tc := range []struct {
		change func(*session.Event)
		file   func([]byte) []byte
		reason Reason
		field  string
	}{
		{same, nil, "", ""},
		{func(ev *session.Event) { ev.Pos, ev.Type = nil, "open_study" }, nil, Invalid, "view"},
		{func(ev *session.Event) { ev.Place, ev.Pos = &ev.Pos.Place, nil }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.RequestID = "" }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.RequestID = last }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.Seq-- }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.Actor = "system" }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.Study.Synthetic = !ev.Study.Synthetic }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.Type = "mark_set" }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.Pos.Breakpoint = new(string) }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.Pos.Version = 2 }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.Pos.Discussion = &session.Discussion{} }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.Pos.Place.Context.Study = "other" }, nil, ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.Pos.Place.Object = session.Object{} }, nil, ReplayUnavailable, "view"},
		{same, func(raw []byte) []byte { return bytes.TrimSuffix(raw, []byte("\n")) }, WrongDigest, "target"},
		{same, swap(`,"synthetic":true`, ""), ReplayUnavailable, "view"},
		{same, swap(`"synthetic":true`, `"synthetic":null`), ReplayUnavailable, "view"},
		{func(ev *session.Event) { ev.Pos.Place.RunSHA256 = t04.SHA(nil) }, nil, WrongDigest, "view.run"},
		{func(ev *session.Event) { ev.Pos.Place.Run, ev.Pos.Place.Context.Run = "absent", "absent" }, nil, EvidenceMissing, "run"},
		{func(ev *session.Event) { ev.At = stamp(b.now) }, nil, WrongTime, "target"},
		// What was opened is in the run that the line names, and on its branch.
		{b.at("coefficient", "x", ""), nil, "", ""},
		{b.at("theory_edge", "e-x-y", ""), nil, "", ""},
		{b.at("flow_node", "f-clean", ""), nil, "", ""},
		{b.at("record", "n0008", ""), nil, "", ""},
		{b.at("selection", picked.ID, ""), nil, "", ""},
		{b.at("run", b.derived, ""), nil, ReplayMismatch, "view.place"},
		{func(ev *session.Event) { ev.Pos.Place.Object.Version = t04.SHA(nil) }, nil, ReplayMismatch, "view.place"},
		{b.at("run", b.run, "aside"), nil, ReplayMismatch, "view.place"},
		{b.at("coefficient", "x", "aside"), nil, ReplayMismatch, "view.place"},
		{b.at("coefficient", "absent", ""), nil, ReplayMismatch, "view.place"},
		{b.at("record", "absent", ""), nil, ReplayMismatch, "view.place"},
		{b.at("selection", "absent", ""), nil, ReplayMismatch, "view.place"},
		{b.at("selection", picked.ID, "aside"), nil, ReplayMismatch, "view.place"},
	} {
		ev := b.view(t, b.run)
		whole := t04.Read(t, b.Workspace+"/"+log)
		to := b.edit(t, ev, func(ev *session.Event) { ev.At = stamp(b.Clock()); tc.change(ev) })
		if tc.file != nil {
			raw := t04.Read(t, b.Workspace+"/"+log)
			if bytes.Equal(tc.file(raw), raw) {
				t.Fatal(i, "edit missed")
			}
			t04.Write(t, b.Workspace+"/"+log, tc.file(raw))
		}
		held := t04.Read(t, b.Workspace+"/"+log)
		e := b.VerifyEvidence("next", end, *bind(t, b.Store, "next", fmt.Sprintf("view-%d", i), View, to))
		if tc.reason == "" {
			t04.Must(t, e)
		} else {
			expect(t, e, tc.reason, tc.field)
		}
		if !bytes.Equal(held, t04.Read(t, b.Workspace+"/"+log)) {
			t.Fatal(i, "the log was written")
		}
		// The session says the same about the line. It may write, so it has a copy.
		work := t.TempDir()
		t04.Copy(t, work+"/sessions", b.Workspace+"/sessions")
		list, bad := (&session.Store{Workspace: work, Study: refs.Study(b.Study)}).Events()
		counts := slices.ContainsFunc(list, func(x session.Event) bool { return t04.SHA(t04.JSON(t, x)) == to.SHA256 })
		if (bad != nil) != (tc.reason == ReplayUnavailable) || counts != (tc.reason != ReplayUnavailable && tc.field != "target" || tc.reason == WrongTime) {
			t.Fatal(i, counts, bad, e)
		}
		t04.Write(t, b.Workspace+"/"+log, whole)
		last = ev.RequestID
	}
	// item changes fields of the first excerpt of a selection.
	item := func(change map[string]any) func([]byte) []byte {
		return func(raw []byte) []byte {
			var v struct{ Items []map[string]any }
			t04.Must(t, json.Unmarshal(raw, &v))
			maps.Copy(v.Items[0], change)
			return set(t, "items", v.Items)(raw)
		}
	}
	rec, e := lineage.Open(b.Runs + "/" + b.run).Record("n0007")
	t04.Must(t, e)
	first := string([]rune(*rec.Text)[:2])
	// A selection says itself where it was made and which text it holds.
	for i, change := range []func([]byte) []byte{
		set(t, "synthetic", nil), set(t, "schema", "ariadne.selection/v2"), set(t, "request_id", "another"),
		item(map[string]any{"run": b.derived}), item(map[string]any{"unit": "another"}), item(map[string]any{"text": "別"}), item(map[string]any{"end": 2}), item(map[string]any{"start": 1}), item(map[string]any{"end": 0, "text": ""}),
		func(raw []byte) []byte { return bytes.ReplaceAll(raw, []byte(b.run), []byte(b.derived)) }, swap(`"study":"t04"`, `"study":"other"`), swap(`"branch":"base"`, `"branch":"aside"`),
		set(t, "synthetic", false), set(t, "id", "another"), set(t, "items", []any{}), swap(`"record_sha256":"`, `"record_sha256":"0`), nil,
	} {
		check := func() {
			t.Helper()
			to := b.edit(t, b.view(t, b.run), func(ev *session.Event) { ev.At = stamp(b.Clock()); b.at("selection", picked.ID, "")(ev) })
			if e := b.VerifyEvidence("next", end, *bind(t, b.Store, "next", fmt.Sprintf("pair-%d", i), View, to)); change == nil {
				t04.Must(t, e)
			} else {
				expect(t, e, ReplayMismatch, "view.place")
			}
		}
		if change == nil {
			check()
			continue
		}
		disturb(t, pair, change, check)
	}
	// What was opened is what the selection held then, and not another one that is
	// as good under the same name.
	seen := *bind(t, b.Store, "next", "seen", View, b.look(t, b.run, b.at("selection", picked.ID, "")))
	t04.Must(t, b.VerifyEvidence("next", end, seen))
	var early Ref
	disturb(t, pair, item(map[string]any{"end": 2}), func() {
		early = *bind(t, b.Store, "next", "early", View, b.look(t, b.run, b.at("selection", picked.ID, "")))
	})
	expect(t, b.VerifyEvidence("next", end, early), ReplayUnavailable, "files")
	disturb(t, pair, item(map[string]any{"end": 2, "text": first}), func() {
		expect(t, b.VerifyEvidence("next", end, seen), WrongDigest, "files")
		t04.Must(t, b.VerifyEvidence("next", end, *bind(t, b.Store, "next", "since", View, b.look(t, b.run, b.at("selection", picked.ID, "")))))
	})
	t04.Must(t, b.VerifyEvidence("next", end, seen))
	to := b.look(t, b.run)
	to.Version = 2
	expect(t, b.VerifyEvidence("next", end, *bind(t, b.Store, "next", "second", View, to)), WrongVersion, "target.version")
	other := strings.Replace(log, b.Study.ID, "other", 1)
	t04.Write(t, b.Workspace+"/"+other, t04.Read(t, b.Workspace+"/"+log))
	expect(t, b.VerifyEvidence("next", end, *bind(t, b.Store, "next", "other", View, &Target{"workspace/" + other, to.SHA256, 1})), WrongStudy, "view")
}

// damage changes and removes the files of decisions that sessions rest on.
func damage(t *testing.T, b *bench) {
	b.session(t, "retell", Retell, nil, nil)
	b.session(t, "next", NextDay, nil, nil)
	both := func(retell, next Reason) func() {
		return func() {
			t.Helper()
			for id, x := range map[string]struct {
				code   Code
				reason Reason
			}{"retell": {Refusal, retell}, "next": {OldVersion, next}} {
				if x.reason == "" {
					b.passed(t, id)
					continue
				}
				b.failed(t, id, x.code, x.reason)
				if m := b.metrics(t, id); (m.Checks[x.code] == Unverified) != (x.reason == ReplayUnavailable) {
					t.Fatal(id, m)
				}
			}
		}
	}
	unknown := both(ReplayUnavailable, ReplayUnavailable)
	whole := both("", "")
	whole()
	gone := func(names []string, check func()) {
		t.Helper()
		var old [][]byte
		for _, name := range names {
			old = append(old, t04.Read(t, name))
			remove(t, name)
		}
		check()
		for i, name := range names {
			t04.Write(t, name, old[i])
		}
		whole()
	}
	reason, status := swap(`"reason":"synthetic"`, `"reason":"changed"`), swap(`"status":"adopted"`, `"status":"proposed"`)
	refusal, undone := b.made["retell"], b.made["next"]
	var adopted *record.Decision
	t04.Must(t, json.Unmarshal(t04.Read(t, b.Workspace+"/"+record.Path(undone.Withdraw.TargetDecision)), &adopted))
	for _, x := range []*record.Decision{refusal, undone, adopted} {
		files := b.files(x)
		for i, name := range files {
			change, check := reason, unknown
			if i == 2 {
				change = swap(`"complete":true`, `"complete":false`)
			}
			if i == 0 && x == refusal {
				check = both(WrongDigest, ReplayUnavailable)
			} else if i == 0 && x == undone {
				check = both(ReplayUnavailable, WrongDigest)
			}
			disturb(t, name, change, check)
			gone([]string{name}, unknown)
		}
	}
	output := b.Workspace + "/adoptions/" + adopted.Output("adoption").ID + ".json"
	disturb(t, output, status, unknown)
	gone([]string{output}, unknown)
	// Without a trace of it there was no decision, and the others are whole.
	gone(b.files(refusal), both(EvidenceMissing, ""))
	// All copies agree about something else than was cited.
	b.rewrite(t, refusal, reason, both(WrongDigest, ""))
	b.rewrite(t, adopted, reason, both("", WrongDigest))
	whole()

	// The clock was put back between an adoption and its withdrawal.
	end := End{EndedAt: b.after}
	early := stamp(instant(adopted.At).Add(-time.Minute))
	b.rewrite(t, undone, swap(undone.At, early), func() {
		expect(t, b.VerifyEvidence("next", end, *bind(t, b.Store, "next", "back", Withdraw, b.cite(t, undone))), Invalid, "target_decision")
	})
	// Another spelling may open the file but is not the name of the record.
	alias := b.cite(t, refusal)
	alias.Path = strings.Replace(alias.Path, "/dec-", "/DEC-", 1)
	expect(t, b.VerifyEvidence("next", end, *bind(t, b.Store, "next", "alias", DecisionKind, alias)), EvidenceMissing, "target")
	// The name says where a decision is, and no other file is one.
	intent := target(t, b.Store, "workspace/decisions/intents/"+refusal.RequestID+".json", 1)
	expect(t, b.VerifyEvidence("next", end, *bind(t, b.Store, "next", "intent", DecisionKind, intent)), WrongKind, "decision")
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
	disturb(t, b.files(b.made["b"])[1], swap(`"reason":"synthetic"`, `"reason":"changed"`), replay(ReplayUnavailable, "per_criterion"))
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
	// A decision that nobody can verify is broken evidence, unlike a participant
	// who chose a wrong version.
	other := swap(`"reason":"synthetic"`, `"reason":"changed"`)
	disturb(t, b.files(b.made["a"])[1], other, func() { refuse(ReplayUnavailable, "per_criterion", nil) })
	old := t04.Read(t, name)
	remove(t, name)
	refuse(EvidenceMissing, "per_criterion", nil)
	t04.Write(t, name, old)
	// A participant who looked at the wrong version is a result like any other.
	b.other = map[Kind]func() *Target{View: func() *Target { return b.look(t, b.run) }}
	lost := b.session(t, "c", NextDay, func(x *Start) { x.Material, x.Pair = "one", "c" }, nil)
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
	disturb(t, b.files(b.made["a"])[1], other, func() {
		_, e := b.ReplayDecision("stop")
		expect(t, e, ReplayUnavailable, "per_criterion")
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
	whole := t04.Read(t, log)
	t04.Write(t, log, []byte("{"))
	b.failed(t, "b", Night, ReplayUnavailable)
	_, e := b.Decision("met", "met", good)
	expect(t, e, ReplayUnavailable, "per_criterion")
	_, e = b.Decision("retest", "retest", tested)
	expect(t, e, ReplayUnavailable, "retest")
	t04.Write(t, log, whole)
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
