package trial

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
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
	line := 0 // versions of the mainline so far
	choice := func(run string) *record.Decision {
		x := b.withdraw(t, b.choose(t, run, line), 1)
		line = x.Output("mainline").Version
		return x
	}
	for _, tc := range []struct {
		name string
		from func() *record.Decision
		ok   bool
	}{
		{"exception", func() *record.Decision { return b.withdraw(t, b.adopt(t)) }, true},
		{"mainline", func() *record.Decision { return choice(b.derived) }, true},
		{"other-run", func() *record.Decision { return choice(b.run) }, false},
		{"rejection", func() *record.Decision { return b.withdraw(t, b.hold(t, record.Reject)) }, false},
	} {
		for task, code := range map[Task]Code{Rescue: Withdrawn, Demo: Original} {
			id := string(code) + "-" + tc.name
			b.other = map[Kind]func() *Target{Withdraw: func() *Target { return b.cite(t, tc.from()) }}
			b.session(t, id, task, nil, nil)
			if tc.ok {
				b.passed(t, id)
			} else {
				b.failed(t, id, code, ReplayMismatch)
			}
		}
	}
}

// rescue restores the second of two duplicates through the real proposal,
// preview, authorization and run.
func rescue(t *testing.T, b *bench, keys ...string) (string, string) {
	t.Helper()
	d, e := branch.Open(b.Runs, b.Workspace)
	t04.Must(t, e)
	defer d.Close()
	req := t04.SHA([]byte(keys[1]))[:32]
	sel := "sel-" + t04.SHA([]byte(b.run + "\n" + req))[:32]
	var items []fields
	for _, key := range keys {
		rec, e := lineage.Open(b.Runs + "/" + b.run).Record(key)
		t04.Must(t, e)
		items = append(items, fields{"run": b.run, "record": key, "unit": rec.Unit, "start": 0, "end": 1, "text": string([]rune(*rec.Text)[:1]), "record_sha256": t04.SHA([]byte(*rec.Text))})
	}
	t04.Write(t, b.Workspace+"/selections/"+sel+"/selection.json", t04.JSON(t, fields{"schema": "ariadne.selection/v1", "synthetic": true, "id": sel, "request_id": req, "context": fields{"run": b.run, "study": b.Study.ID, "branch": "base"}, "items": items}))
	answers := map[string]branch.Answer{}
	for _, k := range []string{"duplicate_capture", "same_account", "same_event", "same_phenomenon", "original_speaker", "text_source"} {
		answers[k] = branch.Answer{Value: "undetermined", Basis: "synthetic"}
	}
	_, e = d.JudgeRequest("judge-"+req, branch.JudgmentInput{Selection: sel, Answers: answers})
	t04.Must(t, e)
	p, e := d.Propose(branch.Input{RequestID: "proposal-" + req, Base: branch.Base{Run: b.run}, Scope: "record", Changes: []branch.Change{{Lever: "restore_record", Add: keys[1:]}}, Selection: &branch.Reference{ID: sel}, CreatedBy: "tester", Label: "restore", Purpose: "check", Reason: "synthetic"})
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
