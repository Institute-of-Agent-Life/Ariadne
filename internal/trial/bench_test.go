package trial

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

type fields = map[string]any

var rawNull = json.RawMessage("null")

// bench completes trial sessions around real runs, proposals, previews,
// receipts and events. P05 has no writer yet, so decisions and view events are
// synthesized to its frozen contract.
type bench struct {
	Store
	run, derived  string
	proposal      objectRef
	now           time.Time
	before, after string
	refs          map[string]map[Kind]*Ref
}

func newBench(t *testing.T, runs, work, run string) *bench {
	t.Helper()
	b := &bench{Store: testStore(t), run: run, proposal: objectRef{"proposal", "p", 1}, now: time.Now().UTC(), refs: map[string]map[Kind]*Ref{}}
	b.Runs = runs
	t04.Copy(t, b.Workspace, work)
	b.Clock = fixed(stamp(b.now))
	b.before, b.after = stamp(b.now.Add(-2*time.Hour)), stamp(b.now.Add(2*time.Hour))
	first(t, b.Store)
	return b
}

func derivedBench(t *testing.T, f *study.Fixture) *bench {
	t.Helper()
	b := newBench(t, f.Runs, f.Work, f.IDs["A"])
	b.derived, b.proposal.ID = f.Derived, f.Proposal
	return b
}

func record(s Store, run, kind string, at time.Time) fields {
	v := fields{"schema": "ariadne.decision/v1", "kind": kind, "study": s.Study, "proposed_by": "observer", "executed_by": "observer", "decided_by": "observer", "inputs": []string{run}, "reason": "synthetic", "evidence": []string{}, "seen": []string{}, "preview_sha256": t04.SHA([]byte("preview")), "entry": "decision", "at": stamp(at), "outputs": []any{}}
	switch kind {
	case "defer", "reject":
		v["target"] = objectRef{"proposal", "p", 1}
		v["claim_sha256"] = t04.SHA([]byte("claim"))
		v["reopen_condition"] = "new evidence"
		v["impact"] = "proposal"
	case "withdraw":
		v["carried"], v["not_carried"] = []string{}, []string{}
	}
	return v
}

func (b *bench) decide(t *testing.T, id, kind string, at time.Time, edit fields) *Target {
	t.Helper()
	v := record(b.Store, b.run, kind, at)
	for k, x := range edit {
		if v[k] = x; x == nil {
			delete(v, k)
		}
	}
	name := "workspace/decisions/" + id + ".json"
	t04.Write(t, b.Workspace+"/decisions/"+id+".json", t04.JSON(t, v))
	return target(t, b.Store, name, 1)
}

// withdraw writes an adoption of the object and its withdrawal.
func (b *bench) withdraw(t *testing.T, id string, at time.Time, object objectRef) *Target {
	t.Helper()
	b.decide(t, "adopted-"+id, "adopt_exception", at.Add(-time.Minute), fields{"outputs": []objectRef{object}})
	return b.decide(t, id, "withdraw", at, fields{"target_decision": "adopted-" + id, "from_point": object})
}

func (b *bench) look(t *testing.T, id string, object objectRef) *Target {
	t.Helper()
	place := fields{"branch": "base", "run": b.run, "run_sha256": t04.SHA(t04.Read(t, b.Runs+"/"+b.run+"/run.json")), "map": "tree", "context": fields{}, "object": object}
	pos := fields{"place": place, "viewport": fields{}, "filters": fields{}, "breakpoint": nil, "version": 0, "discussion": nil}
	line := t04.JSON(t, fields{"seq": len(b.refs) + 1, "at": stamp(b.now.Add(time.Minute)), "actor": "researcher", "type": "view", "request_id": id, "pos": pos})
	name := "sessions/" + b.Study.Key() + "/activity.jsonl"
	old, _ := os.ReadFile(b.Workspace + "/" + name)
	t04.Write(t, b.Workspace+"/"+name, append(append(old, line...), '\n'))
	return &Target{"workspace/" + name, t04.SHA(line), object.Version}
}

func (b *bench) target(t *testing.T, id string, task Task, k Kind) *Target {
	t.Helper()
	switch k {
	case Run:
		return target(t, b.Store, "runs/"+b.derived+"/run.json", 1)
	case Preview:
		return target(t, b.Store, "workspace/proposals/"+b.proposal.ID+"/previews/1/preview.json", 1)
	case SessionKind:
		return target(t, b.Store, "workspace/"+b.dir()+"/sessions/"+id+"/start.json", 1)
	case DecisionKind:
		return b.decide(t, id, "reject", b.now, nil)
	case Withdraw:
		at := b.now
		if task == NextDay {
			at = instant(b.before).AddDate(0, 0, -1)
		}
		return b.withdraw(t, id, at, b.proposal)
	case View:
		return b.look(t, id, b.proposal)
	case Changes:
		return nil
	}
	t.Fatal("no real record for", k)
	return nil
}

// begin starts a session of the given task inside the common window.
func (b *bench) begin(t *testing.T, id string, task Task, edit func(*Start)) *Start {
	t.Helper()
	var x Start
	study.Load(t, "sessions/old40/start", &x)
	x.Task, x.StartedAt = task, b.before
	if task == Rescue {
		x.Assignment = &Assignment{b.run, "n0008"}
	}
	if edit != nil {
		edit(&x)
	}
	v, e := b.Start("start-"+id, id, x)
	t04.Must(t, e)
	return v
}

// complete returns an end whose required checks all cite real bindings.
func (b *bench) complete(t *testing.T, id string, task Task) End {
	t.Helper()
	var x End
	study.Load(t, "sessions/next-ok/end", &x)
	x.GoalSetAt, x.AdoptedAt, x.EndedAt = b.before, b.after, b.after
	x.Answers, x.Checks = nil, map[Code]Check{}
	yes := true
	b.refs[id] = map[Kind]*Ref{}
	for code, kinds := range required[task] {
		ch := Check{Passed: &yes, ConfirmedBy: "observer"}
		for _, k := range kinds {
			if b.refs[id][k] == nil {
				b.refs[id][k] = bind(t, b.Store, id, id+"-"+string(k), k, b.target(t, id, task, k))
			}
			ch.Evidence = append(ch.Evidence, *b.refs[id][k])
		}
		x.Checks[code] = ch
	}
	return x
}

func (b *bench) end(t *testing.T, id string, x End) SessionRef {
	t.Helper()
	v, e := b.End("end-"+id, id, x)
	t04.Must(t, e)
	return SessionRef{ID: id, EndSHA256: t04.SHA(t04.JSON(t, v))}
}

func (b *bench) session(t *testing.T, id string, task Task, start func(*Start), end func(*End)) SessionRef {
	t.Helper()
	b.begin(t, id, task, start)
	x := b.complete(t, id, task)
	if end != nil {
		end(&x)
	}
	return b.end(t, id, x)
}

func (b *bench) metrics(t *testing.T, id string) Metrics {
	t.Helper()
	v, e := b.Summary()
	t04.Must(t, e)
	return v.Sessions[id]
}

func (b *bench) passed(t *testing.T, id string) {
	t.Helper()
	if m := b.metrics(t, id); m.Status != Passed {
		t.Fatal("control did not pass", id, m)
	}
}

func (b *bench) failed(t *testing.T, id string, code Code, reason Reason) {
	t.Helper()
	if m := b.metrics(t, id); m.Status == Passed || m.Failed[code] != reason {
		t.Fatalf("%s: want %s at %s, got %+v", id, reason, code, m)
	}
}

// file resolves a path below the trial directory of this study.
func file(s Store, p string) string { return s.Workspace + "/" + s.dir() + "/" + p }

// disturb rewrites one file, runs the check, and restores the original bytes.
func disturb(t *testing.T, name string, edit func([]byte) []byte, check func()) {
	t.Helper()
	old := t04.Read(t, name)
	changed := edit(old)
	if string(changed) == string(old) {
		t.Fatal("edit missed", strings.TrimPrefix(name, os.TempDir()))
	}
	t04.Write(t, name, changed)
	check()
	t04.Write(t, name, old)
}

func swap(old, next string) func([]byte) []byte {
	return func(b []byte) []byte { return []byte(strings.Replace(string(b), old, next, 1)) }
}

// set changes one field of a JSON record. A nil value removes it.
func set(t *testing.T, key string, value any) func([]byte) []byte {
	return func(b []byte) []byte {
		var v map[string]json.RawMessage
		t04.Must(t, json.Unmarshal(b, &v))
		if v[key] = t04.JSON(t, value); value == nil {
			delete(v, key)
		}
		return t04.JSON(t, v)
	}
}
