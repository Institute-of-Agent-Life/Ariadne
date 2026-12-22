package trial

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestSaveChild(t *testing.T) {
	raw := os.Getenv("TRIAL_SAVE")
	if raw == "" {
		return
	}
	var x interrupt
	t04.Must(t, json.Unmarshal([]byte(raw), &x))
	_, e := SaveTable(x.Work, x.ID, x.Kind, x.Request, t04.Read(t, x.Work+"/input"), fixed(x.When))
	var bad *Error
	if e != nil && !errors.As(e, &bad) {
		t.Fatal(e)
	}
	os.Stdout.WriteString("result " + string(t04.JSON(t, bad)) + "\n")
}

// tree lists every file with its content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	t04.Must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), "._") {
			out[strings.TrimPrefix(p, dir)] = string(t04.Read(t, p))
		}
		return e
	}))
	return out
}

// TestSpelling runs unchanged on volumes that do and do not ignore case. It
// measures and reports which kind it got.
func TestSpelling(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	t04.Write(t, s.Workspace+"/probe", nil)
	_, e := os.Stat(s.Workspace + "/PROBE")
	t.Log("volume ignores case:", e == nil)

	// Separate processes race for names that could share one file.
	raw := []byte(`{"schema":"ariadne.audit-result/v1","run":"test"}`)
	t04.Write(t, s.Workspace+"/input", raw)
	ids := []string{"x", "X", "x.SAVED", "x.SAVING", "x.saved", "x.saving"}
	outputs := make([]chan string, len(ids))
	for i, id := range ids {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSaveChild$")
		cmd.Env = append(os.Environ(), "TRIAL_SAVE="+string(t04.JSON(t, interrupt{s.Workspace, id, "2025-09-02T09:00:00Z", Audit, json.RawMessage(`{"run":"test"}`)})))
		outputs[i] = make(chan string, 1)
		go func() {
			b, e := cmd.CombinedOutput()
			if e != nil {
				b = append(b, e.Error()...)
			}
			outputs[i] <- string(b)
		}()
	}
	for i, id := range ids {
		want := `result {"code":"invalid","field":"table"}`
		if id == "x" {
			want = "result null"
		}
		if got := <-outputs[i]; !strings.Contains(got, want) {
			t.Fatal(id, got)
		}
	}
	files, e := os.ReadDir(s.Workspace + "/comparisons")
	t04.Must(t, e)
	var names []string
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), "._") {
			names = append(names, f.Name())
		}
	}
	if !slices.Equal(names, []string{"x.json", "x.lock", "x.saved.json"}) || string(t04.Read(t, s.Workspace+"/comparisons/x.json")) != string(raw) {
		t.Fatal(names)
	}
	again, e := SaveTable(s.Workspace, "x", Audit, map[string]string{"run": "test"}, raw, fixed("2025-09-03T09:00:00Z"))
	t04.Must(t, e)
	if again.SavedAt != "2025-09-02T09:00:00Z" {
		t.Fatal("first time lost", again.SavedAt)
	}

	x := first(t, s)
	a, e := s.Start("start", "one", x)
	t04.Must(t, e)
	end := End{EndedAt: "2025-09-02T10:00:00Z"}
	done, e := s.End("end", "one", end)
	t04.Must(t, e)
	cited := SessionRef{ID: "one", EndSHA256: t04.SHA(t04.JSON(t, done))}
	stop := Decision{Criteria: a.CriteriaLock, DecidedBy: "observer", Outcome: Stop, HypothesisOutcome: "open", ToolOutcome: "failed", Reason: "synthetic", PerCriterion: []Assessment{{"independent", false, []SessionRef{cited}}}}
	upper := stop
	cited.ID = "ONE"
	upper.PerCriterion = []Assessment{{"independent", false, []SessionRef{cited}}}
	bound := Evidence{Study: s.Study, Session: "one", Kind: SessionKind, Target: target(t, s, "workspace/"+s.dir()+"/sessions/one/start.json", 1)}
	misbound := bound
	misbound.Session = "ONE"
	rule := Revision{DecisionRef: "first", Rule: "1", Original: "old", Change: "new", Acceptance: "rerun"}
	second := rule
	second.DecisionRef = "FIRST"
	named := x
	named.Participant.Code = "S01"
	start := func(req, id string, v Start) func() error {
		return func() error { _, e := s.Start(req, id, v); return e }
	}
	decide := func(req, id string, v Decision) func() error {
		return func() error { _, e := s.Decision(req, id, v); return e }
	}
	evidence := func(req, id string, v Evidence) func() error {
		return func() error { _, e := s.Evidence(req, id, v); return e }
	}
	revise := func(req, id string, v Revision) func() error {
		return func() error { _, e := s.Revision(req, id, 0, v); return e }
	}
	adopt := func(req, id string) func() error {
		return func() error { _, e := s.Adoption(req, id, Adoption{}); return e }
	}
	lower := x
	lower.Participant.Code = "s01"
	for _, tc := range []struct {
		name, field string
		bad, good   func() error
	}{
		{"request", "request_id", adopt("ADOPT", "v321"), adopt("adopt", "v321")},
		{"adoption", "id", adopt("adopt-2", "V321"), nil},
		{"session", "start", start("two", "ONE", x), start("two", "two", x)},
		{"participant", "start", start("three", "three", named), start("three", "three", lower)},
		{"end", "end", func() error { _, e := s.End("end-2", "TWO", end); return e }, func() error { _, e := s.End("end-2", "two", end); return e }},
		{"correction", "correction", func() error {
			_, e := s.Correct("fix", "ONE", 0, Correction{Reason: "r", Segments: []Segment{}})
			return e
		}, nil},
		{"evidence", "id", evidence("bind", "PROOF", bound), evidence("bind", "proof", bound)},
		{"evidence session", "id", evidence("bind-2", "proof-2", misbound), nil},
		{"decision", "id", decide("decide", "FIRST", stop), decide("decide", "first", stop)},
		{"cited session", "id", decide("decide-2", "second", upper), nil},
		{"replay", "id", func() error { _, e := s.ReplayDecision("FIRST"); return e }, func() error {
			// The right id gets as far as the session, which never had evidence.
			_, e := s.ReplayDecision("first")
			expect(t, e, EvidenceMissing, "per_criterion")
			return nil
		}},
		{"revision", "revision", revise("revise", "RULE", rule), revise("revise", "rule", rule)},
		{"decision reference", "revision", revise("revise-2", "other", second), nil},
		{"read", "path", func() error { return s.Read("decisions/FIRST.json", &Decision{}) }, func() error { return s.Read("decisions/first.json", &Decision{}) }},
	} {
		before := tree(t, s.Workspace)
		if e := tc.bad(); e == nil {
			t.Fatal("accepted", tc.name)
		} else {
			expect(t, e, Invalid, tc.field)
		}
		if !reflect.DeepEqual(before, tree(t, s.Workspace)) {
			t.Fatal("refused after writing", tc.name)
		}
		if tc.good != nil {
			if e := tc.good(); e != nil {
				t.Fatal(tc.name, e)
			}
		}
	}
	expect(t, revise("revise-3", "other", rule)(), Conflict, "rule")
	ref := Ref{SessionKind, "PROOF", t04.SHA(t04.Read(t, file(s, "evidence/proof.json")))}
	expect(t, s.VerifyEvidence("one", End{EndedAt: "2100-01-01T00:00:00Z"}, ref), Invalid, "id")
	expect(t, s.VerifyEvidence("ONE", End{EndedAt: "2100-01-01T00:00:00Z"}, ref), Invalid, "id")
}
