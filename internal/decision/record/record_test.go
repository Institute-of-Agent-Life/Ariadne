package record

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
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

var zeros = strings.Repeat("0", 64)

func pinned(kind, id string) Ref { return Ref{Kind: kind, ID: id, SHA256: zeros} }

// filled completes a decision of the entry "decision" the way a caller does.
func filled(d Decision) *Intent {
	d.Entry, d.Study, d.At, d.ProposedBy, d.DecidedBy, d.Reason = EntryDecision, Study{"t01", true}, "2025-01-01T00:00:00Z", "proposer", "tester", "合成 <一>"
	d.Seen, d.PreviewSHA256, d.Evidence = &Seen{Objects: []Viewed{}}, new(zeros), []Ref{}
	return NewIntent(d)
}

// ready adds the files and the index.
func ready(in *Intent, files ...File) *Intent {
	planned := []string{}
	for _, f := range files {
		in.Add(f.Path, f.Data)
		planned = append(planned, f.Path)
	}
	in.Index = &File{Path: IndexFile("decision", in.RequestID), Data: encode(map[string]any{"request_id": in.RequestID, "id": in.Decision.ID, "complete": true, "planned": planned, "result_sha256": fs.Hash(encode(in.Decision))})}
	return in
}

func rejection(request string) *Intent {
	return ready(filled(Decision{RequestID: request, Kind: Reject, Hold: &Hold{Target: pinned("proposal", "p"), ClaimSHA256: zeros, Impact: Impact{"proposal", "p"}}}))
}

// choice writes the first two mainlines of the study.
func choice(request string) *Intent {
	files := []File{{"mainline/t01/v1.json", []byte(`{"text":"\u003c一\u003e"}`)}, {"mainline/t01/v2.json", []byte(`{"n":"` + request + `"}`)}}
	d := Decision{RequestID: request, Kind: Mainline, Mainline: &Choice{Run: "r", Scope: "all"}}
	for i, f := range files {
		d.Outputs = append(d.Outputs, Ref{Kind: "mainline", File: f.Path, Version: i + 1, SHA256: fs.Hash(f.Data)})
	}
	return ready(filled(d), files...)
}

func adoption(request string) *Intent {
	f := File{"adoptions/a.json", []byte("{}")}
	d := Decision{RequestID: request, Kind: AdoptException, ExecutedBy: Unknown, Exception: &Exception{Proposal: "p", Run: "r"}, Outputs: []Ref{{Kind: "adoption", ID: "a", SHA256: fs.Hash(f.Data)}}}
	return ready(filled(d), f)
}

func passage(request string) *Intent {
	f := File{"notes/t01/main/n/v3.json", []byte("{}")}
	d := Decision{RequestID: request, Kind: AdoptText, Outputs: []Ref{{Kind: "note", File: f.Path, Version: 3, SHA256: fs.Hash(f.Data)}},
		Text: &Text{SourceNote: NoteKey{"side", "n"}, SourceVersion: 1, SourceEnd: 2, TargetNote: NoteKey{"main", "n"}, TargetBaseVersion: 2, TargetStart: 4, TargetEnd: 4, Op: "insert"}}
	return ready(filled(d), f)
}

func withdrawal(request, target string) *Intent {
	in := filled(Decision{RequestID: request, Kind: Withdraw, Withdraw: &Withdrawal{TargetDecision: target, Carried: []Item{}, NotCarried: []Item{}}})
	in.Decision.At = "2025-01-01T00:00:00.5Z"
	return ready(in)
}

// commit records a decision and closes it.
func commit(t *testing.T, r *os.Root, in *Intent) {
	t.Helper()
	must(t, Commit(r, in, nil))
	must(t, Close(r))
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
			r, in := root(t), choice("one")
			if e := Commit(r, in, func(s string) error {
				if s == stage {
					return errCut
				}
				return nil
			}); !errors.Is(e, errCut) {
				t.Fatal(e)
			}
			must(t, r.WriteFile("decisions/.tmp-"+in.Decision.ID+".json", []byte("{"), 0600))
			if e := Commit(r, rejection("two"), nil); !errors.Is(e, ErrDamaged) {
				t.Fatal("started another decision before the first was complete", e)
			}
			for range 2 {
				must(t, Reconcile(r, stopped(nil)))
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
	must(t, Reconcile(r, stopped(nil)))
	must(t, Commit(r, rejection("one"), nil))
	must(t, Close(r))
	if e := Commit(r, rejection("one"), nil); !errors.Is(e, ErrDamaged) {
		t.Fatal("one request made two decisions", e)
	}
}

// stopped stands for the job store, which asks work to stop.
func stopped(e error) func(Decision) error { return func(Decision) error { return e } }

// A deferral stays open until the work in its scope was asked to stop. Whoever
// cannot ask leaves it to the next.
func TestOpenHold(t *testing.T) {
	r, in := root(t), rejection("one")
	if e := Commit(r, in, func(string) error { return errCut }); !errors.Is(e, errCut) {
		t.Fatal(e)
	}
	open := func() string { t.Helper(); s, e := Unfinished(r); must(t, e); return s }
	for range 2 {
		must(t, Reconcile(r, nil))
		if _, e := Load(r, in.Decision.ID); e != nil || open() != "one" {
			t.Fatal(open(), e)
		}
	}
	if e := Reconcile(r, stopped(errCut)); !errors.Is(e, errCut) || open() != "one" {
		t.Fatal(open(), e)
	}
	n := 0
	for range 2 {
		must(t, Reconcile(r, func(d Decision) error { n++; return nil }))
	}
	if n != 1 || open() != "" {
		t.Fatal(n, open())
	}
	// Any other decision is complete once it is written.
	if e := Commit(r, choice("two"), func(string) error { return errCut }); !errors.Is(e, errCut) {
		t.Fatal(e)
	}
	must(t, Reconcile(r, nil))
	if open() != "" {
		t.Fatal(open())
	}
}

// Completing a decision must not hide a file that somebody changed.
func TestDamagedIntent(t *testing.T) {
	const file = "decisions/intents/one.json"
	rewrite := func(old, next string) func(*testing.T, *os.Root) {
		return func(t *testing.T, r *os.Root) {
			t.Helper()
			text := content(t, r, file)
			if strings.Count(text, old) < 1 {
				t.Fatal("nothing to change", old, text)
			}
			must(t, r.WriteFile(file, []byte(strings.Replace(text, old, next, 1)), 0600))
		}
	}
	for name, damage := range map[string]func(*testing.T, *os.Root){
		"output": func(t *testing.T, r *os.Root) {
			must(t, r.MkdirAll("mainline/t01", 0700))
			must(t, r.WriteFile("mainline/t01/v1.json", []byte("{}"), 0600))
		},
		"intent":          func(t *testing.T, r *os.Root) { must(t, r.WriteFile(file, []byte("{"), 0600)) },
		"marker":          func(t *testing.T, r *os.Root) { must(t, r.WriteFile(open, []byte("../x"), 0600)) },
		"changed content": rewrite(`{"n":"one"}`, `{"n":"two"}`),
		"changed path":    rewrite(`"path":"mainline/t01/v2.json"`, `"path":"mainline/t01/v3.json"`),
		"no files":        rewrite(`{"path":"mainline/t01/v1.json",`, `{"path":"",`),
		"other index":     rewrite(`http-requests/decision/one.json`, `http-requests/adoption/one.json`),
		"index of two":    rewrite(`{"complete":true,"id":"dec-`, `{"complete":true,"id":"dec-0`),
		"open index":      rewrite(`{"complete":true`, `{"complete":false`),
		"other reason":    rewrite(`合成`, `另一`),
		// The index knows of the file, but the decision does not.
		"extra file": func(t *testing.T, r *os.Root) {
			in := choice("one")
			must(t, r.WriteFile(file, encode(ready(NewIntent(in.Decision), append(in.Files, File{"adoptions/x.json", []byte("{}")})...)), 0600))
		},
		"missing file": func(t *testing.T, r *os.Root) {
			in := choice("one")
			must(t, r.WriteFile(file, encode(ready(NewIntent(in.Decision), in.Files[0])), 0600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := root(t)
			if e := Commit(r, choice("one"), func(string) error { return errCut }); !errors.Is(e, errCut) {
				t.Fatal(e)
			}
			damage(t, r)
			if e := Reconcile(r, stopped(nil)); !errors.Is(e, ErrDamaged) {
				t.Fatal(e)
			}
			if all, e := All(r); e != nil || len(all) != 0 {
				t.Fatal(all, e)
			}
		})
	}
}

// What a decision has to say depends on its kind. The same check applies when it
// is written, when it is completed and when it is read.
func TestIncomplete(t *testing.T) {
	hold := func(d *Decision) *Hold { d.Hold = new(*d.Hold); return d.Hold }
	line := func(change func(*Choice)) func(*Decision) {
		return func(d *Decision) { d.Mainline = new(*d.Mainline); change(d.Mainline) }
	}
	for name, c := range map[string]struct {
		in     *Intent
		change func(*Decision)
	}{
		"nothing":         {rejection("one"), func(d *Decision) { d.Hold = nil }},
		"two contents":    {rejection("one"), func(d *Decision) { d.Mainline = &Choice{Run: "r", Scope: "all"} }},
		"also withdraws":  {rejection("one"), func(d *Decision) { d.Withdraw = &Withdrawal{TargetDecision: ID("zero")} }},
		"other kind":      {rejection("one"), func(d *Decision) { d.Kind = Withdraw }},
		"unknown kind":    {rejection("one"), func(d *Decision) { d.Kind = "suggest" }},
		"no scope":        {rejection("one"), func(d *Decision) { hold(d).Impact.Scope = "" }},
		"unknown scope":   {rejection("one"), func(d *Decision) { hold(d).Impact.Scope = "study" }},
		"no scope id":     {rejection("one"), func(d *Decision) { hold(d).Impact.ID = "" }},
		"no claim":        {rejection("one"), func(d *Decision) { hold(d).ClaimSHA256 = "" }},
		"no target":       {rejection("one"), func(d *Decision) { hold(d).Target = Ref{} }},
		"target content":  {rejection("one"), func(d *Decision) { hold(d).Target.SHA256 = "" }},
		"no condition":    {rejection("one"), func(d *Decision) { d.Kind = Defer }},
		"work in a file":  {rejection("one"), func(d *Decision) { d.Outputs = []Ref{pinned("adoption", "x")} }},
		"work, no state":  {rejection("one"), func(d *Decision) { d.Outputs = []Ref{{Kind: "job", ID: "job-x"}} }},
		"nobody":          {rejection("one"), func(d *Decision) { d.DecidedBy = " " }},
		"nobody proposed": {rejection("one"), func(d *Decision) { d.ProposedBy = "" }},
		"no reason":       {rejection("one"), func(d *Decision) { d.Reason = "" }},
		"no study":        {rejection("one"), func(d *Decision) { d.Study.ID = "" }},
		"no time":         {rejection("one"), func(d *Decision) { d.At = "yesterday" }},
		"no entry":        {rejection("one"), func(d *Decision) { d.Entry = "" }},
		"no preview":      {rejection("one"), func(d *Decision) { d.PreviewSHA256 = nil }},
		"nothing seen":    {rejection("one"), func(d *Decision) { d.Seen = nil }},
		"evidence":        {rejection("one"), func(d *Decision) { d.Evidence = []Ref{{Kind: "run", ID: "r"}} }},
		"no evidence":     {rejection("one"), func(d *Decision) { d.Evidence = nil }},
		"other entry":     {rejection("one"), func(d *Decision) { d.Entry, d.PreviewSHA256 = EntryLegacy, nil }},
		"no output":       {choice("one"), func(d *Decision) { d.Outputs = []Ref{} }},
		"one too many":    {choice("one"), func(d *Decision) { d.Outputs = append(d.Outputs, d.Outputs[1]) }},
		"other output":    {choice("one"), func(d *Decision) { d.Outputs = []Ref{pinned("adoption", "x")} }},
		"other study":     {choice("one"), func(d *Decision) { d.Study.ID = "t02" }},
		"other version":   {choice("one"), line(func(c *Choice) { c.BaseVersion = 2 })},
		"no run":          {choice("one"), line(func(c *Choice) { c.Run = "" })},
		"no range":        {choice("one"), line(func(c *Choice) { c.Scope = "" })},
		"no executor":     {adoption("one"), func(d *Decision) { d.ExecutedBy = "" }},
		"no proposal":     {adoption("one"), func(d *Decision) { d.Exception.Proposal = "" }},
		"nothing adopted": {adoption("one"), func(d *Decision) { d.Exception.Run = "" }},
		"no adoption":     {adoption("one"), func(d *Decision) { d.Outputs = []Ref{} }},
		"other note":      {passage("one"), func(d *Decision) { d.Text.TargetNote.Node = "other" }},
		"no source":       {passage("one"), func(d *Decision) { d.Text.SourceVersion = 0 }},
		"no passage":      {passage("one"), func(d *Decision) { d.Text.SourceEnd = 0 }},
		"other place":     {passage("one"), func(d *Decision) { d.Text.TargetEnd = 5 }},
		"other way":       {passage("one"), func(d *Decision) { d.Text.Op = "append" }},
		"itself":          {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw = &Withdrawal{TargetDecision: d.ID} }},
		"nothing ended":   {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw = &Withdrawal{} }},
		"no such":         {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw = &Withdrawal{TargetDecision: ID("none")} }},
		"ends the end":    {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw.TargetDecision = ID("back") }},
		"no way back":     {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw.TargetDecision = ID("line") }},
		"of elsewhere":    {withdrawal("one", ID("zero")), func(d *Decision) { d.Study.ID = "t02" }},
		"point":           {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw = &Withdrawal{TargetDecision: ID("zero"), FromPoint: &Ref{Kind: "note"}} }},
	} {
		r := root(t)
		if c.in.Decision.Withdraw != nil {
			for _, in := range []*Intent{rejection("zero"), rejection("gone"), withdrawal("back", ID("gone")), choice("line")} {
				commit(t, r, in)
			}
		}
		if !c.in.valid(r) {
			t.Fatal(name, "is not whole before the change")
		}
		whole := encode(c.in)
		var bad Intent
		must(t, json.Unmarshal(whole, &bad))
		c.change(&bad.Decision)
		if string(encode(bad)) == string(whole) {
			t.Fatal(name, "changes nothing")
		}
		bad.Study = bad.Decision.Study
		// The index fits, so that only the decision is wrong.
		index := map[string]any{}
		must(t, json.Unmarshal(bad.Index.Data, &index))
		index["result_sha256"] = fs.Hash(encode(bad.Decision))
		bad.Index.Data = encode(index)
		if e := Commit(r, &bad, nil); !errors.Is(e, ErrInvalid) {
			t.Error(name, "written", e)
		}
		must(t, r.MkdirAll("decisions/intents", 0700))
		must(t, r.WriteFile(open, []byte("one"), 0600))
		must(t, r.WriteFile("decisions/intents/one.json", encode(bad), 0600))
		if e := Reconcile(r, stopped(nil)); !errors.Is(e, ErrDamaged) {
			t.Error(name, "completed", e)
		}
		must(t, r.WriteFile(Path(bad.Decision.ID), encode(bad.Decision), 0600))
		if all, e := All(r); !errors.Is(e, ErrDamaged) {
			t.Error(name, "read", all, e)
		}
	}
}

func TestEffective(t *testing.T) {
	r := root(t)
	for _, in := range []*Intent{rejection("one"), rejection("two"), withdrawal("back", ID("one"))} {
		commit(t, r, in)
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
	for name, in := range map[string]*Intent{"a withdrawal": withdrawal("again", ID("back")), "the same twice": withdrawal("again", ID("one"))} {
		must(t, r.WriteFile(Path(in.Decision.ID), encode(in.Decision), 0600))
		if all, e = All(r); !errors.Is(e, ErrDamaged) {
			t.Fatal("ended", name, all, e)
		}
	}
	must(t, r.Remove(Path(ID("again"))))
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
