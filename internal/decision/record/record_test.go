package record

import (
	"errors"
	"fmt"
	"os"
	"testing"
)

var errCut = errors.New("cut")

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func root(t *testing.T) *os.Root {
	r, e := os.OpenRoot(t.TempDir())
	must(t, e)
	t.Cleanup(func() { r.Close() })
	return r
}

func rejection(request string) *Intent {
	in := NewIntent(Decision{RequestID: request, Kind: Reject, Study: Study{"t01", true}, At: "2025-01-01T00:00:00Z", DecidedBy: "tester", Reason: "合成",
		Hold: &Hold{Target: Ref{Kind: "proposal", ID: "p"}, Impact: Impact{"proposal", "p"}}})
	in.Add("adoptions/one.json", []byte(`{"text":"\u003c一\u003e"}`))
	in.Add("notes/t01/base/n/v1.json", []byte(`{"n":1}`))
	in.Index = &File{Path: "http-requests/decision/" + request + ".json", Data: []byte(`{"complete":true}`)}
	return in
}

func withdrawal(request, target string) *Intent {
	return NewIntent(Decision{RequestID: request, Kind: Withdraw, Study: Study{"t01", true}, At: "2025-01-01T00:00:00.5Z", Withdraw: &Withdrawal{TargetDecision: target}})
}

func content(t *testing.T, r *os.Root, name string) string {
	t.Helper()
	b, e := r.ReadFile(name)
	if errors.Is(e, os.ErrNotExist) {
		return ""
	}
	must(t, e)
	return string(b)
}

// Whoever comes next finds either nothing or the whole decision.
func TestInterruptedCommit(t *testing.T) {
	for _, stage := range []string{"decision-intent", "decision-output", "decision-recorded"} {
		t.Run(stage, func(t *testing.T) {
			r, in := root(t), rejection("one")
			if e := Commit(r, in, func(s string) error {
				if s == stage {
					return errCut
				}
				return nil
			}); !errors.Is(e, errCut) {
				t.Fatal(e)
			}
			must(t, r.MkdirAll("adoptions", 0700))
			must(t, r.WriteFile("decisions/.tmp-"+in.Decision.ID+".json", []byte("{"), 0600))
			if e := Commit(r, rejection("two"), nil); !errors.Is(e, ErrDamaged) {
				t.Fatal("started another decision before the first was complete", e)
			}
			for range 2 {
				must(t, Reconcile(r))
				got, e := Load(r, in.Decision.ID)
				must(t, e)
				if string(encode(got)) != string(encode(in.Decision)) {
					t.Fatal(got)
				}
				for _, f := range append(in.Files, *in.Index) {
					if content(t, r, f.Path) != string(f.Data) {
						t.Fatal(f.Path)
					}
				}
			}
			must(t, Commit(r, rejection("two"), nil))
		})
	}
}

func TestNothingPromised(t *testing.T) {
	r := root(t)
	must(t, r.MkdirAll("decisions/intents", 0700))
	must(t, r.WriteFile(open, []byte("one"), 0600))
	must(t, r.WriteFile("decisions/intents/.tmp-one.json", []byte("{"), 0600))
	must(t, Reconcile(r))
	must(t, Commit(r, rejection("one"), nil))
	must(t, Close(r))
	if e := Commit(r, rejection("one"), nil); !errors.Is(e, ErrDamaged) {
		t.Fatal("one request made two decisions", e)
	}
}

// Completing a decision must not hide a file that somebody changed.
func TestDamagedIntent(t *testing.T) {
	for name, damage := range map[string]func(*testing.T, *os.Root){
		"output": func(t *testing.T, r *os.Root) {
			must(t, r.MkdirAll("adoptions", 0700))
			must(t, r.WriteFile("adoptions/one.json", []byte("{}"), 0600))
		},
		"intent": func(t *testing.T, r *os.Root) { must(t, r.WriteFile("decisions/intents/one.json", []byte("{"), 0600)) },
		"marker": func(t *testing.T, r *os.Root) { must(t, r.WriteFile(open, []byte("../x"), 0600)) },
	} {
		t.Run(name, func(t *testing.T) {
			r := root(t)
			if e := Commit(r, rejection("one"), func(string) error { return errCut }); !errors.Is(e, errCut) {
				t.Fatal(e)
			}
			damage(t, r)
			if e := Reconcile(r); !errors.Is(e, ErrDamaged) {
				t.Fatal(e)
			}
			if all, e := All(r); e != nil || len(all) != 0 {
				t.Fatal(all, e)
			}
		})
	}
}

func TestEffective(t *testing.T) {
	r := root(t)
	for _, in := range []*Intent{rejection("one"), rejection("two"), withdrawal("back", ID("one"))} {
		must(t, Commit(r, in, nil))
		must(t, Close(r))
		// The outputs are the same on purpose, and only the index differs.
	}
	all, e := All(r)
	must(t, e)
	if len(all) != 3 || all[2].ID != ID("back") {
		t.Fatal(all)
	}
	if held := all.Holds(); len(held) != 1 || held[0].ID != ID("two") {
		t.Fatal(held)
	}
	if by := all.WithdrawnBy(ID("one")); by != ID("back") {
		t.Fatal(by)
	}
	if len(all.Of(Study{"t01", false})) != 0 {
		t.Fatal("a study and its synthetic twin were mixed")
	}
	must(t, r.WriteFile(Path("dec-x"), []byte("{}"), 0600))
	if _, e = All(r); !errors.Is(e, ErrDamaged) {
		t.Fatal(e)
	}
}

func TestReferences(t *testing.T) {
	for want, ref := range map[string]Ref{
		"runs/r/run.json":                     {Kind: "run", ID: "r"},
		"proposals/p/previews/2/preview.json": {Kind: "preview", ID: "p", Version: 2},
		"notes/t01/base/n/v3.json":            {Kind: "note", File: "notes/t01/base/n/v3.json", Version: 3},
		"mainline/t01/v1.json":                {Kind: "mainline", File: "mainline/t01/v1.json", Version: 1},
		"judgments/j/v1.json":                 {Kind: "judgment", ID: "j", Version: 1},
	} {
		if got, e := ref.Path(); e != nil || got != want {
			t.Error(got, e)
		}
	}
	for _, ref := range []Ref{{Kind: "run", ID: "../x"}, {Kind: "secret", ID: "x"}, {Kind: "preview", ID: "p"}, {Kind: "run", ID: "r", Version: 1},
		{Kind: "note", File: "notes/../jobs/v1.json", Version: 1}, {Kind: "note", File: "jobs/v1.json", Version: 1}, {Kind: "note", File: "notes/t01/base/n/v3.json", Version: 2}, {Kind: "run", ID: "r", File: "notes/v1.json", Version: 1}} {
		if got, e := ref.Path(); e == nil {
			t.Error("accepted", ref, got)
		}
	}
}

func TestSee(t *testing.T) {
	r := root(t)
	if s, e := See(r, "study"); e != nil || s.Events != 0 || s.Objects == nil {
		t.Fatal(s, e)
	}
	must(t, r.MkdirAll("sessions/study", 0700))
	view := func(seq int, run string) string {
		return fmt.Sprintf(`{"seq":%d,"type":"view","pos":{"place":{"branch":"base","run":%q,"run_sha256":"1","map":"tree","object":{"kind":"run","id":%q,"version":"1"}},"version":0}}`, seq, run, run) + "\n"
	}
	log := view(1, "a") + view(2, "b") + `{"seq":3,"type":"leave"}` + "\n" + view(4, "a")
	put := func(text string) { must(t, r.WriteFile("sessions/study/activity.jsonl", []byte(text), 0600)) }
	put(log + view(5, "c")[:20])
	s, e := See(r, "study")
	must(t, e)
	if s.Events != 4 || len(s.Objects) != 2 || s.Objects[0].Run != "b" || s.Objects[0].Seq != 2 || s.Objects[1].Run != "a" || s.Objects[1].Seq != 4 || s.Objects[1].Object.Version != "1" {
		t.Fatalf("%+v", s)
	}
	for _, bad := range []string{log + view(6, "c"), log + "{\n"} {
		put(bad)
		if _, e = See(r, "study"); !errors.Is(e, ErrDamaged) {
			t.Fatal(e)
		}
	}
}
