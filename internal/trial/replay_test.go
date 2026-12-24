package trial

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

// timeSource changes only the record that dates a target, after the binding.
// Neither a time moved into the session nor one moved within it may count.
func timeSource(t *testing.T, f *study.Fixture, a *audit.Result, q specdiff.SequenceRequest) {
	b := newBench(t, f)
	start := b.now.Add(-time.Hour)
	b.begin(t, "one", Handover, func(x *Start) { x.StartedAt = stamp(start) })
	end := End{EndedAt: b.after}
	for _, tc := range []struct {
		k   Kind
		req any
		raw []byte
	}{{Sequence, q, f.Sequence}, {Audit, fields{"run": a.Run}, t04.JSON(t, a)}} {
		for _, inside := range []bool{false, true} {
			id, at := string(tc.k)+"-before", start.Add(-time.Minute)
			if inside {
				id, at = string(tc.k)+"-inside", start.Add(time.Minute)
			}
			_, e := SaveTable(b.Workspace, id, tc.k, tc.req, tc.raw, fixed(stamp(at)))
			t04.Must(t, e)
			ref := bind(t, b.Store, "one", id, tc.k, target(t, b.Store, "workspace/comparisons/"+id+".json", 1))
			check := func() {
				t.Helper()
				if e := b.VerifyEvidence("one", end, *ref); inside {
					t04.Must(t, e)
				} else {
					expect(t, e, WrongTime, "target")
				}
			}
			check()
			saved := b.Workspace + "/comparisons/" + id + ".saved.json"
			disturb(t, saved, set(t, "saved_at", stamp(start.Add(2*time.Minute))), func() {
				expect(t, b.VerifyEvidence("one", end, *ref), WrongDigest, "time_source")
			})
			check()
			old := t04.Read(t, saved)
			remove(t, saved)
			expect(t, b.VerifyEvidence("one", end, *ref), TimeUnknown, "saved_at")
			t04.Write(t, saved, old)
			check()
		}
	}

	// The first preview ended before session two and the second one within it.
	log := b.Workspace + "/events.jsonl"
	events := map[string][]jobs.Event{}
	for line := range bytes.SplitSeq(t04.Read(t, log), []byte("\n")) {
		var ev jobs.Event
		var j jobs.Job
		if json.Unmarshal(line, &ev) == nil && ev.Type == "exited" {
			t04.Must(t, json.Unmarshal(ev.Data, &j))
			events[j.Kind] = append(events[j.Kind], ev)
		}
	}
	if len(events["preview"]) != 2 || len(events["run"]) != 1 {
		t.Fatal(events)
	}
	split := instant(events["preview"][1].At).Add(-time.Nanosecond)
	b.begin(t, "two", Rescue, func(x *Start) { x.StartedAt = stamp(split) })
	for _, tc := range []struct {
		id     string
		k      Kind
		to     *Target
		ev     jobs.Event
		sid    string
		inside bool
	}{
		{"early", Preview, target(t, b.Store, "workspace/proposals/"+f.Proposal+"/previews/1/preview.json", 1), events["preview"][0], "two", false},
		{"late", Preview, target(t, b.Store, "workspace/proposals/"+f.Proposal+"/previews/2/preview.json", 2), events["preview"][1], "two", true},
		{"derived", Run, b.target(t, "one", Run), events["run"][0], "one", true},
	} {
		ref := bind(t, b.Store, tc.sid, tc.id, tc.k, tc.to)
		check := func() {
			t.Helper()
			if e := b.VerifyEvidence(tc.sid, end, *ref); tc.inside {
				t04.Must(t, e)
			} else {
				expect(t, e, WrongTime, "target")
			}
		}
		check()
		moved := tc.ev
		moved.At = stamp(b.now.Add(time.Minute))
		disturb(t, log, swap(string(t04.JSON(t, tc.ev)), string(t04.JSON(t, moved))), func() {
			expect(t, b.VerifyEvidence(tc.sid, end, *ref), WrongDigest, "time_source")
		})
		check()
	}
	var base Evidence
	ref := bind(t, b.Store, "one", "base", Run, target(t, b.Store, "runs/"+b.run+"/run.json", 1))
	t04.Must(t, b.Read("evidence/base.json", &base))
	if base.TimeSource != nil {
		t.Fatal("a base run dates itself", ref, base.TimeSource)
	}
}

// links covers the conclusions that join a derived run to its withdrawal.
func links(t *testing.T, f *study.Fixture) {
	b := newBench(t, f)
	line := 0                  // versions of the mainline so far
	sound := map[string]bool{} // whether each session passed
	choice := func(run string) *record.Decision {
		x := b.withdraw(t, b.choose(t, run, line), 1)
		line = x.Output("mainline").Version
		return x
	}
	// again chooses these runs one after another and goes back to the first.
	again := func(runs ...string) *record.Decision {
		first := line + 1
		var x *record.Decision
		for i, run := range runs {
			x = b.choose(t, run, line)
			line = x.Output("mainline").Version
			if i == 0 {
				first = line
			}
		}
		x = b.withdraw(t, x, first)
		line = x.Output("mainline").Version
		return x
	}
	old := b.ids["C"]                     // the mainline until the first choice
	made := map[string]*record.Decision{} // the withdrawal in each session
	// wider chooses one run twice, the second time for more or with one more note,
	// and then another run. It goes back to one of the first two choices.
	wider := func(scope string, note bool, to int) *record.Decision {
		x := b.chooseFor(t, old, "local", line)
		first := x.Output("mainline").Version
		if note {
			b.note(t, old)
		}
		x = b.chooseFor(t, old, scope, first)
		x = b.choose(t, b.derived, x.Output("mainline").Version)
		x = b.withdraw(t, x, first+to)
		line = x.Output("mainline").Version
		return x
	}
	for _, tc := range []struct {
		name                string
		from                func() *record.Decision
		withdrawn, original bool
	}{
		{"exception", func() *record.Decision { return b.withdraw(t, b.adopt(t)) }, true, true},
		{"mainline", func() *record.Decision { return choice(b.derived) }, true, true},
		{"other-run", func() *record.Decision { return choice(b.run) }, false, false},
		{"rejection", func() *record.Decision { return b.withdraw(t, b.hold(t, record.Reject)) }, false, false},
		{"back", func() *record.Decision { return again(old, b.derived) }, true, true},
		{"elsewhere", func() *record.Decision { return again(b.run, old, b.derived) }, true, false},
		{"kept", func() *record.Decision {
			other := b.adopt(t)
			x := b.withdraw(t, b.adopt(t))
			b.withdraw(t, other)
			return x
		}, false, false},
		{"same", func() *record.Decision { return again(b.derived, old, b.derived) }, false, false},
		{"narrower", func() *record.Decision { return wider("all", false, 0) }, true, false},
		{"fewer-notes", func() *record.Decision { return wider("local", true, 0) }, true, false},
		{"as-before", func() *record.Decision { return wider("all", true, 1) }, true, true},
		{"unchanged", func() *record.Decision { return wider("local", false, 0) }, true, true},
	} {
		for task, code := range map[Task]Code{Rescue: Withdrawn, Demo: Original} {
			id := string(code) + "-" + tc.name
			b.other = map[Kind]func() *Target{Withdraw: func() *Target { made[id] = tc.from(); return b.cite(t, made[id]) }}
			b.session(t, id, task, nil, nil)
			if sound[id] = code == Withdrawn && tc.withdrawn || code == Original && tc.original; sound[id] {
				b.passed(t, id)
			} else {
				b.failed(t, id, code, ReplayMismatch)
			}
		}
	}
	// What was decided since then changes nothing, nor does a later version of a note
	// that the mainline names.
	const original, withdrawn = string(Original) + "-as-before", string(Withdrawn) + "-as-before"
	study := record.Study(b.Study)
	var m decision.Mainline
	t04.Must(t, json.Unmarshal(t04.Read(t, b.Workspace+"/"+record.MainlineFile(study, made[original].Output("mainline").Version)), &m))
	if len(m.Notes) == 0 {
		t.Fatal("no note", m)
	}
	node := slices.Sorted(maps.Keys(m.Notes))[0]
	key := notes.Key{Study: refs.Study(b.Study), Branch: m.Branch, Node: node}
	_, e := notes.Save(b.Workspace, notes.Write{Key: key, BaseVersion: m.Notes[node], Note: notes.Note{Text: "later", RequestID: "later"}})
	t04.Must(t, e)
	all, e := b.Summary()
	t04.Must(t, e)
	for id, want := range sound {
		if got := all.Sessions[id]; (got.Status == Passed) != want {
			t.Error(id, got, want)
		}
	}
	// Without that very version nobody can say that all is as it was. The run that
	// was withdrawn is known all the same.
	file := b.Workspace + "/" + record.NoteFile(study, m.Branch, node, m.Notes[node])
	whole := t04.Read(t, file)
	other := t.TempDir()
	_, e = notes.Save(other, notes.Write{Key: key, Note: notes.Note{Text: "another", RequestID: node}})
	t04.Must(t, e)
	for name, raw := range map[string][]byte{"lost": nil, "changed": swap(`"text":"synthetic"`, `"text":"changed"`)(whole), "rewritten": t04.Read(t, other+"/"+record.NoteFile(study, m.Branch, node, 1))} {
		if remove(t, file); raw != nil {
			if t04.Write(t, file, raw); bytes.Equal(raw, whole) {
				t.Fatal(name, "changed nothing")
			}
		}
		b.failed(t, original, Original, ReplayUnavailable)
		if m := b.metrics(t, original); m.Checks[Original] != Unverified || len(m.Failed) != 1 {
			t.Error(name, m)
		}
		b.passed(t, withdrawn)
		if name != "rewritten" { // which nobody can tell from what it was, if it is only cited now
			b.other = map[Kind]func() *Target{Withdraw: func() *Target { return b.cite(t, made[original]) }}
			b.session(t, name, Demo, nil, nil)
			b.failed(t, name, Original, ReplayUnavailable)
		}
		t04.Write(t, file, whole)
	}
	b.passed(t, original)
}

// unfounded ends the very first choice in a study without a baseline, where nothing
// applied before.
func unfounded(t *testing.T, f *study.Fixture) {
	b := newBench(t, f)
	g := t04.Suite{Bin: f.Bin, Runs: t.TempDir(), IDs: map[string]string{}, Oracle: f.Oracle}
	b.Runs = g.Runs
	var made []*record.Decision
	for i, fixture := range []string{"A", "C"} {
		run := g.Add(t, fixture, fixture, func(t *testing.T, s t04.Source) {
			s.Replace(t, "t04.lineage.json", `"id": "base"`, `"id": "aside"`)
		})
		made = append(made, b.choose(t, run, i))
	}
	x := b.withdraw(t, made[0], 2)
	if first := made[0].Output("mainline").Version; first != 1 {
		t.Fatal("something applied before", first)
	}
	end := window(t, b.Store, "unfounded", b.before, b.after, Demo)
	ref, yes := *bind(t, b.Store, "unfounded", "withdrawn", Withdraw, b.cite(t, x)), true
	t04.Must(t, b.VerifyEvidence("unfounded", end, ref))
	end.Checks = map[Code]Check{Original: {Passed: &yes, ConfirmedBy: "observer", Evidence: []Ref{ref}}}
	b.end(t, "unfounded", end)
	b.failed(t, "unfounded", Original, ReplayMismatch) // so nothing is as it was before
}

// undetermined withdraws an adoption that never applied, because it conflicted with
// another one. Once that one is gone, the same adoption applies and can be undone.
func undetermined(t *testing.T, f *study.Fixture) {
	b := newBench(t, f)
	b.Runs = t.TempDir()
	t04.Copy(t, b.Runs, f.Runs)
	first := b.adopt(t)
	b.proposal, b.derived = derive(t, b, b.derived, b.proposal, branch.Change{Lever: "restore_record", Base: []string{"n0008"}, Remove: []string{"n0008"}}, "n0007", "n0008")
	undone := func(id, status string) {
		t.Helper()
		b.other = map[Kind]func() *Target{Withdraw: func() *Target {
			x := b.adopt(t)
			var a branch.Adoption
			t04.Must(t, json.Unmarshal(t04.Read(t, b.Workspace+"/adoptions/"+x.Output("adoption").ID+".json"), &a))
			if a.Status != status {
				t.Fatal(a.Status, a.Conflicts)
			}
			return b.cite(t, b.withdraw(t, x))
		}}
		b.session(t, id, Demo, nil, nil)
	}
	undone("open", "undetermined")
	b.failed(t, "open", Original, ReplayMismatch)
	b.withdraw(t, first)
	undone("applied", "adopted")
	b.passed(t, "applied")
	b.failed(t, "open", Original, ReplayMismatch)
}

// rescue restores the second of two duplicates.
func rescue(t *testing.T, b *bench, keys ...string) (string, string) {
	t.Helper()
	return derive(t, b, b.run, "base", branch.Change{Lever: "restore_record", Add: keys[1:]}, keys...)
}

// derive changes the selected records of a run through the real proposal, preview,
// authorization and run.
func derive(t *testing.T, b *bench, base, from string, change branch.Change, keys ...string) (string, string) {
	t.Helper()
	d, e := branch.Open(b.Runs, b.Workspace)
	t04.Must(t, e)
	defer d.Close()
	req := t04.SHA([]byte(base + strings.Join(keys, " ")))[:32]
	sel := "sel-" + t04.SHA([]byte(base + "\n" + req))[:32]
	var items []fields
	for _, key := range keys {
		rec, e := lineage.Open(b.Runs + "/" + base).Record(key)
		t04.Must(t, e)
		items = append(items, fields{"run": base, "record": key, "unit": rec.Unit, "start": 0, "end": 1, "text": string([]rune(*rec.Text)[:1]), "record_sha256": t04.SHA([]byte(*rec.Text))})
	}
	t04.Write(t, b.Workspace+"/selections/"+sel+"/selection.json", t04.JSON(t, fields{"schema": "ariadne.selection/v1", "synthetic": true, "id": sel, "request_id": req, "context": fields{"run": base, "study": b.Study.ID, "branch": from}, "items": items}))
	answers := map[string]branch.Answer{}
	for _, k := range []string{"duplicate_capture", "same_account", "same_event", "same_phenomenon", "original_speaker", "text_source"} {
		answers[k] = branch.Answer{Value: "undetermined", Basis: "synthetic"}
	}
	_, e = d.JudgeRequest("judge-"+req, branch.JudgmentInput{Selection: sel, Answers: answers})
	t04.Must(t, e)
	p, e := d.Propose(branch.Input{RequestID: "proposal-" + req, Base: branch.Base{Run: base}, Scope: "record", Changes: []branch.Change{change}, Selection: &branch.Reference{ID: sel}, CreatedBy: "tester", Label: "change", Purpose: "check", Reason: "synthetic"})
	t04.Must(t, e)
	_, e = d.PreviewRequest("preview-"+req, p.ID)
	t04.Must(t, e)
	run, _ := study.Run(t, d, p.ID)
	return p.ID, run
}

func assignment(t *testing.T, f *study.Fixture) {
	runs := t.TempDir()
	t04.Copy(t, runs, f.Runs)
	b := newBench(t, f)
	b.Runs = runs
	b.session(t, "right", Rescue, nil, nil)
	b.passed(t, "right")
	first := b.cite(t, b.made["right"])
	b.proposal, b.derived = rescue(t, b, "n0020", "n0021")
	b.session(t, "swapped", Rescue, nil, nil)
	b.failed(t, "swapped", Restored, NotKept)
	if m := b.metrics(t, "swapped"); len(m.Failed) != 1 {
		t.Fatal("the other rescue is not complete", m)
	}
	b.session(t, "other", Rescue, func(x *Start) { x.Assignment.Record = "n0021" }, nil)
	b.passed(t, "other")
	b.passed(t, "right")
	// Another exception was withdrawn than the one of this run.
	b.other = map[Kind]func() *Target{Withdraw: func() *Target { return first }}
	b.session(t, "mixed", Rescue, func(x *Start) { x.Assignment.Record = "n0021" }, nil)
	b.failed(t, "mixed", Withdrawn, ReplayMismatch)
	b.other = nil
	b.session(t, "none", Rescue, func(x *Start) { x.Assignment = nil }, nil)
	b.failed(t, "none", Restored, EvidenceMissing)
	b.session(t, "base", Rescue, func(x *Start) { x.Assignment.BaseRun = f.IDs["B"] }, nil)
	b.failed(t, "base", Restored, NotKept)
	for _, tc := range []struct {
		task Task
		a    Assignment
	}{{Demo, Assignment{b.run, "n0008"}}, {Rescue, Assignment{"", "n0008"}}, {Rescue, Assignment{b.run, ""}}} {
		var x Start
		study.Load(t, "sessions/old40/start", &x)
		x.Task, x.Assignment = tc.task, &tc.a
		_, e := b.Start("bad", "bad", x)
		expect(t, e, Invalid, "assignment")
	}
}
