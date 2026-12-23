package trial

import (
	"encoding/json"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestBinding(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	a := first(t, s)
	s.Clock = fixed("2025-09-02T09:15:00Z")
	x := window(t, s, "s", a.StartedAt, "2025-09-02T10:00:00Z", Retell)
	to := target(t, s, "workspace/"+s.dir()+"/sessions/s/start.json", 1)
	ref := bind(t, s, "s", "session", SessionKind, to)
	t04.Must(t, s.VerifyEvidence("s", x, *ref))
	wrong := *ref
	wrong.SHA256 = "changed"
	expect(t, s.VerifyEvidence("s", x, wrong), WrongDigest, "evidence")
	wrong = *ref
	wrong.Kind = Run
	expect(t, s.VerifyEvidence("s", x, wrong), WrongKind, "kind")
	t04.Must(t, s.VerifyEvidence("s", x, *ref))
	// What it rests on is found by the core, and not said by whoever binds it.
	told, e := s.Evidence("told", "told", Evidence{Kind: SessionKind, Session: "s", Study: s.Study, Target: to, Files: []Target{*to}})
	t04.Must(t, e)
	t04.Must(t, s.VerifyEvidence("s", x, *told))
	extra, e := s.Evidence("query", "query", Evidence{Kind: SessionKind, Session: "s", Study: s.Study, Target: to, Response: json.RawMessage(`{"confirmed":true}`)})
	t04.Must(t, e)
	expect(t, s.VerifyEvidence("s", x, *extra), ReplayUnavailable, "response")
	yes := true
	x.Checks = map[Code]Check{Question: {&yes, []Ref{*extra}, "observer"}}
	_, e = s.End("end", "s", x)
	t04.Must(t, e)
	v, e := s.Summary()
	t04.Must(t, e)
	if v.Sessions["s"].Checks[Question] != Unverified || v.Sessions["s"].Failed[Question] != ReplayUnavailable {
		t.Fatal(v)
	}
}

func TestViewBeforeBinding(t *testing.T) {
	t.Parallel()
	v := record.Ref{Kind: "run", ID: "r"}
	w := &proof{at: "2025-09-01T09:00:00Z", back: v, binding: Evidence{RecordedAt: "2025-09-02T09:30:00Z"}}
	view := &proof{run: v, at: "2025-09-02T09:15:00Z"}
	proofs := map[Kind]*proof{Withdraw: w, View: view}
	end := &End{AdoptedAt: "2025-09-02T09:40:00Z"}
	if reason := assess(OldVersion, end, proofs); reason != "" {
		t.Fatal("later binding invalidated in-session view", reason)
	}
	view.run.ID = "other"
	if reason := assess(OldVersion, end, proofs); reason != WrongVersion {
		t.Fatal(reason)
	}
}
