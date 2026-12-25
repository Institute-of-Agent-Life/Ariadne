package trial

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

func target(t *testing.T, s Store, name string, version int) *Target {
	t.Helper()
	p := s.Workspace + "/" + strings.TrimPrefix(name, "workspace/")
	if strings.HasPrefix(name, "runs/") {
		p = s.Runs + "/" + strings.TrimPrefix(name, "runs/")
	}
	return &Target{name, t04.SHA(t04.Read(t, p)), version}
}

func bind(t *testing.T, s Store, sid, id string, k Kind, v *Target) *Ref {
	t.Helper()
	b := Evidence{Study: s.Study, Kind: k, Session: sid, Target: v}
	if k == Changes {
		b.Request = t04.JSON(t, ChangesRequest{s.Study, 0, 1000})
	}
	r, e := s.Evidence("bind-"+id, id, b)
	t04.Must(t, e)
	return r
}

func window(t *testing.T, s Store, id string, start, finish string, task Task) End {
	t.Helper()
	var a Start
	study.Load(t, "sessions/old40/start", &a)
	a.Task = task
	a.StartedAt = start
	_, e := s.Start("start-"+id, id, a)
	t04.Must(t, e)
	return End{GoalSetAt: start, AdoptedAt: finish, ConfirmedBy: "observer", EndedAt: finish}
}

func stamp(t time.Time) string { return t.Format(time.RFC3339Nano) }

type badReplay struct{}

func (badReplay) Replay(Kind, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`[]`), nil
}

func TestEvidence(t *testing.T) {
	t.Parallel()
	f := study.New(t, false)
	bad := f.Add(t, "bad", "variants/swap-months/C", nil)
	a, e := audit.Run(f.Runs, bad)
	t04.Must(t, e)
	if a.OK() {
		t.Fatal("expected source mismatch")
	}
	var seq specdiff.SequenceTable
	t04.Must(t, json.Unmarshal(f.Sequence, &seq))
	d, e := branch.Open(f.Runs, f.Work)
	t04.Must(t, e)
	_, e = d.Preview(f.Proposal)
	t04.Must(t, e)
	d.Close()
	for _, tc := range []struct {
		k        Kind
		req, raw []byte
	}{{Audit, t04.JSON(t, map[string]string{"run": bad}), t04.JSON(t, a)}, {Sequence, t04.JSON(t, seq.Request), f.Sequence}} {
		t.Run("Save-"+string(tc.k), func(t *testing.T) {
			t.Parallel()
			s := testStore(t)
			s.Runs = f.Runs
			t04.Copy(t, s.Workspace, f.Work)
			first(t, s)
			s.Clock = fixed("2026-01-01T10:15:00Z")
			x := window(t, s, "one", "2026-01-01T10:00:00Z", "2026-01-01T11:00:00Z", Handover)
			t04.Write(t, s.Workspace+"/input", tc.raw)
			for _, when := range []string{"2026-01-01T09:00:00Z", "2026-01-01T10:01:00Z"} {
				id := "table-" + when[11:13]
				kill(t, interrupt{s.Workspace, id, when, tc.k, tc.req})
				if !bytes.Equal(t04.Read(t, s.Workspace+"/comparisons/"+id+".json"), tc.raw) {
					t.Fatal("not published")
				}
				if _, e := os.Stat(s.Workspace + "/comparisons/" + id + ".saved.json"); !os.IsNotExist(e) {
					t.Fatal("save already complete")
				}
				v, e := SaveTable(s.Workspace, id, tc.k, json.RawMessage(tc.req), tc.raw, s.Clock)
				t04.Must(t, e)
				if v.SavedAt != when {
					t.Fatal("time reset", v.SavedAt)
				}
				again, e := SaveTable(s.Workspace, id, tc.k, json.RawMessage(tc.req), tc.raw, time.Now)
				t04.Must(t, e)
				if again.SavedAt != when {
					t.Fatal(again.SavedAt)
				}
				_, e = SaveTable(s.Workspace, id, tc.k, json.RawMessage(tc.req), append(slices.Clone(tc.raw), ' '), time.Now)
				expect(t, e, Conflict, "request_id")
				r := bind(t, s, "one", id, tc.k, target(t, s, "workspace/"+v.Path, 1))
				e = s.VerifyEvidence("one", x, *r)
				if when[11:13] == "09" {
					expect(t, e, WrongTime, "target")
				} else {
					t04.Must(t, e)
				}
			}
		})
	}
	t.Run("Clock", func(t *testing.T) { t.Parallel(); timeEvidence(t, f) })
	t.Run("Samples", func(t *testing.T) { t.Parallel(); samples(t, f, a, seq.Request) })
	t.Run("TimeSource", func(t *testing.T) { t.Parallel(); timeSource(t, f, a, seq.Request) })
	t.Run("Links", func(t *testing.T) { t.Parallel(); links(t, f) })
	t.Run("Undetermined", func(t *testing.T) { t.Parallel(); undetermined(t, f) })
	t.Run("Unfounded", func(t *testing.T) { t.Parallel(); unfounded(t, f) })
	t.Run("Assignment", func(t *testing.T) { t.Parallel(); assignment(t, f) })
}

func timeEvidence(t *testing.T, f *study.Fixture) {
	s := testStore(t)
	s.Runs = f.Runs
	t04.Copy(t, s.Workspace, f.Work)
	first(t, s)
	var rec baseline.Record
	t04.Must(t, json.Unmarshal(t04.Read(t, f.Runs+"/"+f.Derived+"/run.json"), &rec))
	var exit jobs.Event
	var times []string
	log := s.Workspace + "/events.jsonl"
	orig := t04.Read(t, log)
	for line := range bytes.SplitSeq(orig, []byte("\n")) {
		var ev jobs.Event
		if json.Unmarshal(line, &ev) != nil || ev.Type != "exited" {
			continue
		}
		var j jobs.Job
		t04.Must(t, json.Unmarshal(ev.Data, &j))
		if j.Kind == "preview" {
			times = append(times, ev.At)
		} else {
			exit = ev
		}
	}
	if len(times) != 2 || !instant(exit.At).After(instant(rec.EndedAt)) {
		t.Fatal("no real interval")
	}
	s.Clock = fixed(rec.EndedAt)
	end := window(t, s, "one", rec.StartedAt, stamp(instant(times[1]).Add(time.Minute)), Rescue)
	for i := 1; i <= 2; i++ {
		ref := bind(t, s, "one", fmt.Sprintf("p%d", i), Preview, target(t, s, fmt.Sprintf("workspace/proposals/%s/previews/%d/preview.json", f.Proposal, i), i))
		e := s.VerifyEvidence("one", end, *ref)
		if i == 1 {
			expect(t, e, WrongTime, "target")
		} else {
			t04.Must(t, e)
		}
	}
	ref := bind(t, s, "one", "derived", Run, target(t, s, "runs/"+f.Derived+"/run.json", 1))
	t04.Must(t, s.VerifyEvidence("one", end, *ref))
	for i, tc := range []struct {
		field  string
		change func(*jobs.Event)
		reason Reason
	}{
		{"exited", func(v *jobs.Event) { v.At = rec.StartedAt }, Reversed},
		{"exited", func(v *jobs.Event) { v.JobID = jobs.ID("other") }, TimeUnknown},
		{"exited", func(v *jobs.Event) { v.At = stamp(instant(end.EndedAt).Add(time.Minute)) }, WrongTime},
	} {
		ev := exit
		tc.change(&ev)
		modified := bytes.Replace(orig, t04.JSON(t, exit), t04.JSON(t, ev), 1)
		if bytes.Equal(modified, orig) {
			t.Fatal("mutation missed")
		}
		t04.Write(t, log, modified)
		expect(t, s.VerifyEvidence("one", end, *ref), WrongDigest, "time_source")
		id := fmt.Sprintf("changed-%d", i)
		next, e := s.Evidence(id, id, Evidence{Study: s.Study, Kind: Run, Session: "one", Target: target(t, s, "runs/"+f.Derived+"/run.json", 1)})
		if e == nil {
			e = s.VerifyEvidence("one", end, *next)
		}
		expect(t, e, tc.reason, tc.field)
		t04.Write(t, log, orig)
		t04.Must(t, s.VerifyEvidence("one", end, *ref))
	}
	// The pinned line is intact, but the log around it is not.
	cut := bytes.SplitAfterN(orig, []byte("\n"), 3)
	t04.Write(t, log, append(bytes.Clone(cut[0]), cut[2]...))
	expect(t, s.VerifyEvidence("one", end, *ref), TimeUnknown, "exited")
	t04.Write(t, log, orig)
	s.Clock = fixed(exit.At)
	later := window(t, s, "two", exit.At, end.EndedAt, Rescue)
	r := bind(t, s, "two", "later", Run, target(t, s, "runs/"+f.Derived+"/run.json", 1))
	expect(t, s.VerifyEvidence("two", later, *r), WrongTime, "target")
	expect(t, s.VerifyEvidence("two", later, *ref), WrongSession, "session")
	bad := *ref
	bad.SHA256 = "wrong"
	expect(t, s.VerifyEvidence("one", end, bad), WrongDigest, "evidence")
	bad = *ref
	bad.Kind = Preview
	expect(t, s.VerifyEvidence("one", end, bad), WrongKind, "kind")
	bad = *ref
	bad.ID = "absent"
	expect(t, s.VerifyEvidence("one", end, bad), EvidenceMissing, "evidence")
	file := s.Workspace + "/" + s.dir() + "/evidence/derived.json"
	raw := t04.Read(t, file)
	var b Evidence
	t04.Must(t, json.Unmarshal(raw, &b))
	b.Study.Synthetic = false
	t04.Write(t, file, t04.JSON(t, b))
	bad = *ref
	bad.SHA256 = t04.SHA(t04.JSON(t, b))
	expect(t, s.VerifyEvidence("one", end, bad), WrongStudy, "study")
	t04.Write(t, file, raw)
	t04.Must(t, s.VerifyEvidence("one", end, *ref))
	c := bind(t, s, "one", "changes", Changes, nil)
	t04.Must(t, s.VerifyEvidence("one", end, *c))
	s.Replayer = badReplay{}
	expect(t, s.VerifyEvidence("one", end, *c), ReplayMismatch, "response")
	s.Replayer = nil
	t04.Must(t, s.VerifyEvidence("one", end, *c))
}
